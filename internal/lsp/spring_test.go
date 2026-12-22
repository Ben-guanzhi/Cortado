package lsp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testArchiveEntry struct {
	name            string
	data            []byte
	mode            os.FileMode
	directory       bool
	rawUncompressed *uint64
}

func makeTestArchive(t *testing.T, entries ...testArchiveEntry) []byte {
	t.Helper()
	for _, entry := range entries {
		if entry.rawUncompressed != nil {
			return makeRawTestArchive(t, entries)
		}
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		mode := entry.mode
		if mode == 0 {
			mode = 0644
		}
		if entry.directory {
			mode |= os.ModeDir
		}
		header.SetMode(mode)
		if entry.rawUncompressed == nil {
			output, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := output.Write(entry.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func makeRawTestArchive(t *testing.T, entries []testArchiveEntry) []byte {
	t.Helper()
	var archive bytes.Buffer
	var central bytes.Buffer
	for _, entry := range entries {
		if entry.rawUncompressed == nil {
			t.Fatal("raw archive helper requires an uncompressed size")
		}
		name := []byte(entry.name)
		offset := uint32(archive.Len())
		local := make([]byte, 30)
		binary.LittleEndian.PutUint32(local[0:4], 0x04034b50)
		binary.LittleEndian.PutUint16(local[4:6], 20)
		binary.LittleEndian.PutUint16(local[6:8], 0)
		binary.LittleEndian.PutUint16(local[8:10], 0)
		binary.LittleEndian.PutUint32(local[22:26], uint32(*entry.rawUncompressed))
		binary.LittleEndian.PutUint16(local[26:28], uint16(len(name)))
		archive.Write(local)
		archive.Write(name)

		header := make([]byte, 46)
		binary.LittleEndian.PutUint32(header[0:4], 0x02014b50)
		binary.LittleEndian.PutUint16(header[4:6], 20)
		binary.LittleEndian.PutUint16(header[6:8], 20)
		binary.LittleEndian.PutUint16(header[10:12], 0)
		binary.LittleEndian.PutUint32(header[24:28], uint32(*entry.rawUncompressed))
		binary.LittleEndian.PutUint16(header[28:30], uint16(len(name)))
		binary.LittleEndian.PutUint32(header[42:46], offset)
		central.Write(header)
		central.Write(name)
	}
	centralOffset := uint32(archive.Len())
	archive.Write(central.Bytes())
	end := make([]byte, 22)
	binary.LittleEndian.PutUint32(end[0:4], 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:10], uint16(len(entries)))
	binary.LittleEndian.PutUint16(end[10:12], uint16(len(entries)))
	binary.LittleEndian.PutUint32(end[12:16], uint32(central.Len()))
	binary.LittleEndian.PutUint32(end[16:20], centralOffset)
	archive.Write(end)
	return archive.Bytes()
}

func makeSpringJar(t *testing.T, manifest string, extras ...testArchiveEntry) []byte {
	t.Helper()
	entries := make([]testArchiveEntry, 0, len(extras)+1)
	if manifest != "" {
		entries = append(entries, testArchiveEntry{name: "META-INF/MANIFEST.MF", data: []byte(manifest)})
	}
	entries = append(entries, extras...)
	return makeTestArchive(t, entries...)
}

func validSpringManifest() string {
	return "Manifest-Version: 1.0\r\nBundle-SymbolicName: org.springframework.tooling.jdt.ls.extension;singleton:=true\r\n\r\n"
}

func writeTestFile(t *testing.T, filename string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(filename, data, 0644); err != nil {
		t.Fatal(err)
	}
	return filename
}

func makeCompleteRuntimeEntries(t *testing.T, configuration string) []testArchiveEntry {
	entries := []testArchiveEntry{
		{name: "jdtls/plugins/org.eclipse.equinox.launcher_1.0.jar", data: []byte("launcher")},
		{name: "jdtls/" + configuration + "/config.ini", data: []byte("configuration")},
	}
	for filename, bundleName := range springExtensionBundles {
		manifest := "Manifest-Version: 1.0\r\n\r\n"
		if bundleName != "" {
			manifest = "Manifest-Version: 1.0\r\nBundle-SymbolicName: " + bundleName + "\r\n\r\n"
		}
		destination := filename
		if filename == springExtensionJarFilename {
			destination = springJarFilename
		}
		entries = append(entries, testArchiveEntry{name: "jdtls/plugins/" + destination, data: makeSpringJar(t, manifest)})
	}
	return entries
}

func writeCompleteRuntimeSpring(t *testing.T, home string) {
	for filename, bundleName := range springExtensionBundles {
		manifest := "Manifest-Version: 1.0\r\n\r\n"
		if bundleName != "" {
			manifest = "Manifest-Version: 1.0\r\nBundle-SymbolicName: " + bundleName + "\r\n\r\n"
		}
		destination := filename
		if filename == springExtensionJarFilename {
			destination = springJarFilename
		}
		writeTestFile(t, filepath.Join(home, "plugins", destination), makeSpringJar(t, manifest))
	}
}

func TestInstallSpringBootJarFromVSIX(t *testing.T) {
	jar := makeSpringJar(t, validSpringManifest(), testArchiveEntry{name: "spring/boot/LanguageServer.class", data: []byte("class")})
	vsix := makeTestArchive(t,
		testArchiveEntry{name: "extension/package.json", data: []byte(`{"name":"vscode-spring-boot"}`)},
		testArchiveEntry{name: "extension/jars/" + springJarFilename, data: jar},
	)
	vsixPath := writeTestFile(t, filepath.Join(t.TempDir(), "spring.vsix"), vsix)
	home := t.TempDir()
	installed, err := installSpringBootJar(context.Background(), JDTLSConfig{JDTLSHome: home, SpringBootVSIX: vsixPath})
	if err != nil {
		t.Fatal(err)
	}
	if installed != filepath.Join(home, "plugins", springJarFilename) {
		t.Fatalf("installed path = %q", installed)
	}
	data, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, jar) {
		t.Fatal("installed jar differs from VSIX jar")
	}
	if err := validateSpringJar(installed); err != nil {
		t.Fatal(err)
	}
}

func TestOfficialSpringExtensionVSIX(t *testing.T) {
	filename := strings.TrimSpace(os.Getenv("GIDE_TEST_SPRING_VSIX"))
	if filename == "" {
		t.Skip("set GIDE_TEST_SPRING_VSIX to test an official Spring Boot extension VSIX")
	}
	extension, err := extractSpringExtensionFromVSIX(context.Background(), filename)
	if err != nil {
		t.Fatal(err)
	}
	if len(extension) != len(springExtensionBundles) {
		t.Fatalf("extension jars = %d, want %d", len(extension), len(springExtensionBundles))
	}
	for _, jar := range extension {
		if err := validateSpringExtensionJarBytes(jar.data, jar.bundleName); err != nil {
			t.Fatalf("validate %s: %v", jar.filename, err)
		}
	}
	home := t.TempDir()
	installed, err := installSpringBootJar(context.Background(), JDTLSConfig{JDTLSHome: home, SpringBootVSIX: filename})
	if err != nil {
		t.Fatal(err)
	}
	if installed != filepath.Join(home, "plugins", springJarFilename) {
		t.Fatalf("installed path = %q", installed)
	}
	for filename := range springExtensionBundles {
		destination := filename
		if filename == springExtensionJarFilename {
			destination = springJarFilename
		}
		if !regularPath(filepath.Join(home, "plugins", destination)) {
			t.Fatalf("missing installed extension jar %s", destination)
		}
	}
}

func TestInstallSpringExtensionFromVSIX(t *testing.T) {
	entries := []testArchiveEntry{{name: "extension/package.json", data: []byte(`{"name":"vscode-spring-boot"}`)}}
	for filename, bundleName := range springExtensionBundles {
		manifest := "Manifest-Version: 1.0\r\n\r\n"
		if bundleName != "" {
			manifest = "Manifest-Version: 1.0\r\nBundle-SymbolicName: " + bundleName + "\r\n\r\n"
		}
		entries = append(entries, testArchiveEntry{name: "extension/jars/" + filename, data: makeSpringJar(t, manifest)})
	}
	vsixPath := writeTestFile(t, filepath.Join(t.TempDir(), "spring.vsix"), makeTestArchive(t, entries...))
	home := t.TempDir()
	installed, err := installSpringBootJar(context.Background(), JDTLSConfig{JDTLSHome: home, SpringBootVSIX: vsixPath})
	if err != nil {
		t.Fatal(err)
	}
	if installed != filepath.Join(home, "plugins", springJarFilename) {
		t.Fatalf("installed path = %q", installed)
	}
	for filename := range springExtensionBundles {
		destination := filename
		if filename == springExtensionJarFilename {
			destination = springJarFilename
		}
		if !regularPath(filepath.Join(home, "plugins", destination)) {
			t.Fatalf("missing installed extension jar %s", destination)
		}
	}
}

func TestVSIXRejectsStandaloneSpringBootLauncher(t *testing.T) {
	vsix := makeTestArchive(t, testArchiveEntry{
		name: "extension/language-server/spring-boot-language-server-2.4.1-SNAPSHOT-exec.jar",
		data: makeSpringJar(t, "Manifest-Version: 1.0\r\nMain-Class: BootLanguageServerBootApp\r\n\r\n"),
	})
	filename := writeTestFile(t, filepath.Join(t.TempDir(), "standalone.vsix"), vsix)
	_, err := extractSpringBootJarFromVSIX(context.Background(), filename)
	if err == nil || !strings.Contains(err.Error(), "cannot be mounted") {
		t.Fatalf("standalone launcher error = %v", err)
	}
}

func TestExplicitSpringBootJarSkipsVSIX(t *testing.T) {
	jar := makeSpringJar(t, validSpringManifest())
	source := writeTestFile(t, filepath.Join(t.TempDir(), "explicit.jar"), jar)
	home := t.TempDir()
	installed, err := installSpringBootJar(context.Background(), JDTLSConfig{
		JDTLSHome:      home,
		SpringBootJar:  source,
		SpringBootVSIX: filepath.Join(t.TempDir(), "does-not-exist.vsix"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(installed)
	if err != nil || !bytes.Equal(data, jar) {
		t.Fatalf("installed jar = %q, %v", data, err)
	}
}

func TestSpringBootConfigurationRequired(t *testing.T) {
	_, err := installSpringBootJar(context.Background(), JDTLSConfig{JDTLSHome: t.TempDir()})
	if !errors.Is(err, ErrSpringBootNotConfigured) {
		t.Fatalf("error = %v", err)
	}
}

func TestVSIXRejectsUnsafePaths(t *testing.T) {
	jar := makeSpringJar(t, validSpringManifest())
	for _, name := range []string{
		"../escape.jar",
		"/absolute.jar",
		`extension\..\escape.jar`,
		"C:/absolute.jar",
		"extension/../../escape.jar",
	} {
		t.Run(name, func(t *testing.T) {
			vsix := makeTestArchive(t,
				testArchiveEntry{name: name, data: jar},
				testArchiveEntry{name: "extension/jars/" + springJarFilename, data: jar},
			)
			filename := writeTestFile(t, filepath.Join(t.TempDir(), "unsafe.vsix"), vsix)
			_, err := extractSpringBootJarFromVSIX(context.Background(), filename)
			if err == nil || !strings.Contains(err.Error(), "unsafe") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestVSIXRejectsNonRegularJarEntry(t *testing.T) {
	vsix := makeTestArchive(t, testArchiveEntry{
		name: "extension/jars/" + springJarFilename,
		data: []byte("target.jar"),
		mode: os.ModeSymlink | 0777,
	})
	filename := writeTestFile(t, filepath.Join(t.TempDir(), "symlink.vsix"), vsix)
	_, err := extractSpringBootJarFromVSIX(context.Background(), filename)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("error = %v", err)
	}
}

func TestVSIXRejectsOversizedEntriesAndTotal(t *testing.T) {
	oversized := uint64(maxVSIXEntrySize + 1)
	vsix := makeTestArchive(t, testArchiveEntry{
		name:            "extension/jars/" + springJarFilename,
		rawUncompressed: &oversized,
	})
	filename := writeTestFile(t, filepath.Join(t.TempDir(), "large-entry.vsix"), vsix)
	if _, err := extractSpringBootJarFromVSIX(context.Background(), filename); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized entry error = %v", err)
	}

	entries := make([]testArchiveEntry, 0, 5)
	for index := 0; index < 5; index++ {
		size := uint64(maxVSIXEntrySize)
		entries = append(entries, testArchiveEntry{name: "extension/large" + string(rune('0'+index)), rawUncompressed: &size})
	}
	filename = writeTestFile(t, filepath.Join(t.TempDir(), "large-total.vsix"), makeTestArchive(t, entries...))
	if _, err := extractSpringBootJarFromVSIX(context.Background(), filename); err == nil || !strings.Contains(err.Error(), "uncompressed size exceeds") {
		t.Fatalf("oversized total error = %v", err)
	}
}

func TestVSIXRejectsOversizedArchiveAndTooManyEntries(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "sparse.vsix")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxVSIXArchiveSize + 1); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractSpringBootJarFromVSIX(context.Background(), filename); err == nil || !strings.Contains(err.Error(), "VSIX is too large") {
		t.Fatalf("archive size error = %v", err)
	}

	entries := make([]testArchiveEntry, maxVSIXEntries+1)
	for index := range entries {
		entries[index] = testArchiveEntry{name: "extension/dir/" + strings.Repeat("x", index%5+1) + string(rune(index%26+'a')), directory: true}
	}
	filename = writeTestFile(t, filepath.Join(t.TempDir(), "many.vsix"), makeTestArchive(t, entries...))
	if _, err := extractSpringBootJarFromVSIX(context.Background(), filename); err == nil || !strings.Contains(err.Error(), "too many entries") {
		t.Fatalf("entry count error = %v", err)
	}
}

func TestSpringJarRequiresBundleSymbolicName(t *testing.T) {
	for _, test := range []struct {
		name string
		jar  []byte
	}{
		{name: "not zip", jar: []byte("not a jar")},
		{name: "missing manifest", jar: makeSpringJar(t, "")},
		{name: "missing bundle", jar: makeSpringJar(t, "Manifest-Version: 1.0\r\n\r\n")},
		{name: "empty bundle", jar: makeSpringJar(t, "Bundle-SymbolicName: \r\n\r\n")},
		{name: "empty symbolic name", jar: makeSpringJar(t, "Bundle-SymbolicName: ;singleton:=true\r\n\r\n")},
		{name: "bundle only in named section", jar: makeSpringJar(t, "Manifest-Version: 1.0\r\n\r\nName: fake\r\nBundle-SymbolicName: fake\r\n\r\n")},
		{name: "unsafe jar path", jar: makeSpringJar(t, validSpringManifest(), testArchiveEntry{name: "../escape.class", data: []byte("x")})},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateSpringJarBytes(test.jar); err == nil {
				t.Fatal("invalid jar was accepted")
			}
		})
	}
	continued := makeSpringJar(t, "Manifest-Version: 1.0\r\nBundle-SymbolicName: org.springframework.tooling.jdt.ls.\r\n extension\r\n\r\n")
	if err := validateSpringJarBytes(continued); err != nil {
		t.Fatalf("continued manifest was rejected: %v", err)
	}
}

func TestSpringJarMustBeRegularFile(t *testing.T) {
	home := t.TempDir()
	if _, err := installSpringJarFile(context.Background(), home, t.TempDir()); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory source error = %v", err)
	}
	jar := makeSpringJar(t, validSpringManifest())
	source := writeTestFile(t, filepath.Join(t.TempDir(), "source.jar"), jar)
	link := filepath.Join(t.TempDir(), "link.jar")
	if err := os.Symlink(source, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := installSpringJarFile(context.Background(), home, link); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("symlink source error = %v", err)
	}
	// The plugins directory may not exist yet on a fresh install (the
	// previous install failed before creating it); MkdirAll creates both.
	if err := os.MkdirAll(filepath.Join(home, "plugins", springJarFilename), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := installSpringJarFile(context.Background(), home, source); err == nil || !strings.Contains(err.Error(), "destination") {
		t.Fatalf("directory destination error = %v", err)
	}
}

func TestSpringArchiveRejectsDuplicateJars(t *testing.T) {
	jar := makeSpringJar(t, validSpringManifest())
	vsix := makeTestArchive(t,
		testArchiveEntry{name: "extension/jars/" + springExtensionJarFilename, data: jar},
		testArchiveEntry{name: "extension/jars/" + springExtensionJarFilename, data: jar},
	)
	filename := writeTestFile(t, filepath.Join(t.TempDir(), "duplicates.vsix"), vsix)
	if _, err := extractSpringBootJarFromVSIX(context.Background(), filename); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("duplicate jar error = %v", err)
	}
}
