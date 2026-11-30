package lsp

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	springJarFilename          = "spring-boot-language-server.jar"
	springExtensionJarFilename = "jdt-ls-extension.jar"
	maxVSIXArchiveSize         = int64(512 * 1024 * 1024)
	maxVSIXExtractedSize       = int64(512 * 1024 * 1024)
	maxVSIXEntrySize           = int64(128 * 1024 * 1024)
	maxVSIXEntries             = 10000
	maxSpringManifestSize      = int64(1024 * 1024)
	springBundleSymbolicName   = "Bundle-SymbolicName"
	springExtensionBundleName  = "org.springframework.tooling.jdt.ls.extension"
)

var springExtensionBundles = map[string]string{
	springExtensionJarFilename:                 springExtensionBundleName,
	"jdt-ls-commons.jar":                       "org.springframework.tooling.jdt.ls.commons",
	"io.projectreactor.reactor-core.jar":       "io.projectreactor.reactor-core",
	"org.reactivestreams.reactive-streams.jar": "org.reactivestreams.reactive-streams",
	"sts-gradle-tooling.jar":                   "org.springframework.tooling.gradle",
	"commons-lsp-extensions.jar":               "",
	"xml-ls-extension.jar":                     "",
}

// ErrSpringBootNotConfigured indicates that neither an explicit Spring Boot LS
// jar nor a VSIX from which it can be installed was supplied.
var ErrSpringBootNotConfigured = errors.New("Spring Boot LS is not configured: set SpringBootJar or SpringBootVSIX")

func installSpringBootJar(ctx context.Context, config JDTLSConfig) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if config.SpringBootJar != "" {
		return installSpringJarFile(ctx, config.JDTLSHome, config.SpringBootJar)
	}
	if config.SpringBootVSIX == "" {
		return "", ErrSpringBootNotConfigured
	}
	extension, err := extractSpringExtensionFromVSIX(ctx, config.SpringBootVSIX)
	if err != nil {
		return "", fmt.Errorf("extract Spring Boot LS from VSIX %q: %w", config.SpringBootVSIX, err)
	}
	plugins, _, err := springPluginPaths(config.JDTLSHome)
	if err != nil {
		return "", err
	}
	installed := ""
	for _, jar := range extension {
		destination := filepath.Join(plugins, jar.filename)
		if err := validateSpringExtensionJarBytes(jar.data, jar.bundleName); err != nil {
			return "", fmt.Errorf("validate %s from VSIX: %w", jar.filename, err)
		}
		written, err := writeSpringJar(ctx, plugins, destination, bytes.NewReader(jar.data), "")
		if err != nil {
			return "", err
		}
		if jar.filename == springJarFilename {
			installed = written
		}
	}
	if installed == "" {
		return "", errors.New("Spring Boot extension installation did not produce the JDT-LS extension bundle")
	}
	return installed, nil
}

func installSpringJarFile(ctx context.Context, home, source string) (string, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return "", fmt.Errorf("inspect Spring Boot jar %q: %w", source, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Spring Boot jar %q is not a regular file", source)
	}
	if info.Size() > maxVSIXEntrySize {
		return "", fmt.Errorf("Spring Boot jar %q is too large: %d bytes (maximum %d)", source, info.Size(), maxVSIXEntrySize)
	}
	plugins, destination, err := springPluginPaths(home)
	if err != nil {
		return "", err
	}
	if sameFile(source, destination) {
		if err := validateSpringJar(destination); err != nil {
			return "", err
		}
		return destination, nil
	}
	file, err := os.Open(source)
	if err != nil {
		return "", fmt.Errorf("open Spring Boot jar %q: %w", source, err)
	}
	defer file.Close()
	return writeSpringJar(ctx, plugins, destination, file, springExtensionBundleName)
}

func installSpringJarBytes(ctx context.Context, home string, data []byte) (string, error) {
	if err := validateSpringJarBytes(data); err != nil {
		return "", err
	}
	plugins, destination, err := springPluginPaths(home)
	if err != nil {
		return "", err
	}
	return writeSpringJar(ctx, plugins, destination, bytes.NewReader(data), "")
}

func springPluginPaths(home string) (plugins, destination string, err error) {
	info, err := os.Lstat(home)
	if err != nil {
		return "", "", fmt.Errorf("inspect JDT-LS home %q: %w", home, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("JDT-LS home %q is not a real directory", home)
	}
	plugins = filepath.Join(home, "plugins")
	info, err = os.Lstat(plugins)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("JDT-LS plugins path %q is not a real directory", plugins)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(plugins, 0755); err != nil {
			return "", "", fmt.Errorf("create JDT-LS plugins directory %q: %w", plugins, err)
		}
	} else {
		return "", "", fmt.Errorf("inspect JDT-LS plugins directory %q: %w", plugins, err)
	}
	destination = filepath.Join(plugins, springJarFilename)
	if info, err := os.Lstat(destination); err == nil {
		if !info.Mode().IsRegular() {
			return "", "", fmt.Errorf("Spring Boot plugin destination %q is not a regular file", destination)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("inspect Spring Boot plugin destination %q: %w", destination, err)
	}
	return plugins, destination, nil
}

func writeSpringJar(ctx context.Context, plugins, destination string, source io.Reader, bundleName string) (string, error) {
	file, err := os.CreateTemp(plugins, ".spring-boot-language-server-*.jar")
	if err != nil {
		return "", fmt.Errorf("create temporary Spring Boot plugin in %q: %w", plugins, err)
	}
	temporary := file.Name()
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
		_ = os.Remove(temporary)
	}()
	if err := file.Chmod(0644); err != nil {
		return "", fmt.Errorf("set permissions on temporary Spring Boot plugin %q: %w", temporary, err)
	}
	if err := copyWithContext(ctx, file, source, maxVSIXEntrySize); err != nil {
		return "", fmt.Errorf("install Spring Boot plugin %q: %w", destination, err)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("flush Spring Boot plugin %q: %w", temporary, err)
	}
	if err := file.Close(); err != nil {
		closed = true
		return "", fmt.Errorf("close Spring Boot plugin %q: %w", temporary, err)
	}
	closed = true
	if err := validateSpringExtensionJar(temporary, bundleName); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, destination); err != nil {
		return "", fmt.Errorf("move Spring Boot plugin to %q: %w", destination, err)
	}
	info, err := os.Lstat(destination)
	if err != nil {
		return "", fmt.Errorf("inspect installed Spring Boot plugin %q: %w", destination, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("installed Spring Boot plugin %q is not a regular file", destination)
	}
	return destination, nil
}

func sameFile(first, second string) bool {
	firstAbs, firstErr := filepath.Abs(first)
	secondAbs, secondErr := filepath.Abs(second)
	return firstErr == nil && secondErr == nil && filepath.Clean(firstAbs) == filepath.Clean(secondAbs)
}

type springExtensionJar struct {
	filename   string
	bundleName string
	data       []byte
}

func extractSpringBootJarFromVSIX(ctx context.Context, filename string) ([]byte, error) {
	extension, err := extractSpringExtensionFromVSIX(ctx, filename)
	if err != nil {
		return nil, err
	}
	for _, jar := range extension {
		if jar.filename == springJarFilename {
			return jar.data, nil
		}
	}
	return nil, errors.New("VSIX does not contain the Spring Boot JDT-LS extension bundle")
}

func extractSpringExtensionFromVSIX(ctx context.Context, filename string) ([]springExtensionJar, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, fmt.Errorf("inspect VSIX: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("VSIX is not a regular file")
	}
	if info.Size() > maxVSIXArchiveSize {
		return nil, fmt.Errorf("VSIX is too large: %d bytes (maximum %d)", info.Size(), maxVSIXArchiveSize)
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("open VSIX: %w", err)
	}
	defer file.Close()
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, fmt.Errorf("read VSIX as ZIP: %w", err)
	}
	if err := validateZipEntriesContext(ctx, archive.File, maxVSIXExtractedSize, maxVSIXEntrySize); err != nil {
		return nil, err
	}
	entries := make(map[string]*zip.File)
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name, err := safeArchivePath(entry.Name)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(name, "extension/jars/") || strings.Contains(strings.TrimPrefix(name, "extension/jars/"), "/") {
			continue
		}
		base := path.Base(name)
		if !strings.EqualFold(filepath.Ext(base), ".jar") {
			continue
		}
		identity := strings.ToLower(base)
		if _, exists := entries[identity]; exists {
			return nil, fmt.Errorf("VSIX contains multiple extension/jars/%s entries", base)
		}
		entries[identity] = entry
	}
	main, ok := entries[strings.ToLower(springExtensionJarFilename)]
	if !ok {
		if legacy, exists := entries[strings.ToLower(springJarFilename)]; exists {
			main = legacy
		} else {
			return nil, errors.New("VSIX does not contain extension/jars/jdt-ls-extension.jar; standalone spring-boot-language-server-*-exec.jar builds cannot be mounted as JDT-LS OSGi extensions")
		}
	} else if _, exists := entries[strings.ToLower(springJarFilename)]; exists {
		return nil, errors.New("VSIX contains multiple Spring Boot JDT-LS extension bundles")
	} else {
		for filename := range springExtensionBundles {
			if _, exists := entries[strings.ToLower(filename)]; !exists {
				return nil, fmt.Errorf("VSIX is missing required extension jar %s", filename)
			}
		}
	}
	extension := make([]springExtensionJar, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		base := path.Base(entry.Name)
		bundleName, supported := springExtensionBundles[strings.ToLower(base)]
		if strings.EqualFold(base, springJarFilename) {
			bundleName, supported = springExtensionBundleName, true
		}
		if !supported {
			return nil, fmt.Errorf("VSIX contains unsupported Spring Boot extension jar %q", entry.Name)
		}
		filename := strings.ToLower(base)
		if entry == main {
			filename = springJarFilename
			bundleName = springExtensionBundleName
		}
		data, err := readSpringArchiveEntry(ctx, entry)
		if err != nil {
			return nil, err
		}
		if err := validateSpringExtensionJarBytes(data, bundleName); err != nil {
			return nil, fmt.Errorf("validate %s from VSIX: %w", entry.Name, err)
		}
		extension = append(extension, springExtensionJar{filename: filename, bundleName: bundleName, data: data})
	}
	return extension, nil
}

func readSpringArchiveEntry(ctx context.Context, entry *zip.File) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s in VSIX: %w", entry.Name, err)
	}
	data, readErr := io.ReadAll(io.LimitReader(contextReader{ctx: ctx, reader: reader}, maxVSIXEntrySize+1))
	closeErr := reader.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read %s from VSIX: %w", entry.Name, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close %s from VSIX: %w", entry.Name, closeErr)
	}
	if int64(len(data)) > maxVSIXEntrySize {
		return nil, fmt.Errorf("%s in VSIX exceeds the %d byte file limit", entry.Name, maxVSIXEntrySize)
	}
	return data, ctx.Err()
}

func validateSpringJar(filename string) error {
	info, err := os.Lstat(filename)
	if err != nil {
		return fmt.Errorf("inspect Spring Boot jar %q: %w", filename, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Spring Boot jar %q is not a regular file", filename)
	}
	if info.Size() > maxVSIXEntrySize {
		return fmt.Errorf("Spring Boot jar %q is too large: %d bytes (maximum %d)", filename, info.Size(), maxVSIXEntrySize)
	}
	file, err := os.Open(filename)
	if err != nil {
		return fmt.Errorf("open Spring Boot jar %q: %w", filename, err)
	}
	defer file.Close()
	if err := validateSpringJarReader(file, info.Size()); err != nil {
		return fmt.Errorf("validate Spring Boot jar %q: %w", filename, err)
	}
	return nil
}

func validateSpringJarBytes(data []byte) error {
	if int64(len(data)) > maxVSIXEntrySize {
		return fmt.Errorf("Spring Boot jar is too large: %d bytes (maximum %d)", len(data), maxVSIXEntrySize)
	}
	if err := validateSpringJarReader(bytes.NewReader(data), int64(len(data))); err != nil {
		return fmt.Errorf("validate Spring Boot jar: %w", err)
	}
	return nil
}

func validateSpringJarReader(file io.ReaderAt, size int64) error {
	manifest, err := readSpringManifest(file, size)
	if err != nil {
		return err
	}
	return validateSpringBundleManifest(manifest, springExtensionBundleName)
}

func validateSpringExtensionJar(filename, expectedBundleName string) error {
	info, err := os.Lstat(filename)
	if err != nil {
		return fmt.Errorf("inspect Spring Boot jar %q: %w", filename, err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxVSIXEntrySize {
		return fmt.Errorf("Spring Boot jar %q must be a regular file no larger than %d bytes", filename, maxVSIXEntrySize)
	}
	file, err := os.Open(filename)
	if err != nil {
		return fmt.Errorf("open Spring Boot jar %q: %w", filename, err)
	}
	defer file.Close()
	if err := validateSpringExtensionJarReader(file, info.Size(), expectedBundleName); err != nil {
		return fmt.Errorf("validate Spring Boot jar %q: %w", filename, err)
	}
	return nil
}

func validateSpringExtensionJarBytes(data []byte, expectedBundleName string) error {
	if int64(len(data)) > maxVSIXEntrySize {
		return fmt.Errorf("Spring Boot jar is too large: %d bytes (maximum %d)", len(data), maxVSIXEntrySize)
	}
	if err := validateSpringExtensionJarReader(bytes.NewReader(data), int64(len(data)), expectedBundleName); err != nil {
		return fmt.Errorf("validate Spring Boot jar: %w", err)
	}
	return nil
}

func validateSpringExtensionJarReader(file io.ReaderAt, size int64, expectedBundleName string) error {
	manifest, err := readSpringManifest(file, size)
	if err != nil {
		return err
	}
	return validateSpringBundleManifest(manifest, expectedBundleName)
}

func readSpringManifest(file io.ReaderAt, size int64) ([]byte, error) {
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return nil, fmt.Errorf("read jar as ZIP: %w", err)
	}
	if err := validateZipEntries(archive.File, maxVSIXExtractedSize, maxVSIXEntrySize); err != nil {
		return nil, err
	}
	var manifest *zip.File
	for _, entry := range archive.File {
		if !entry.FileInfo().IsDir() && strings.EqualFold(path.Clean(entry.Name), "META-INF/MANIFEST.MF") {
			if manifest != nil {
				return nil, errors.New("jar contains multiple META-INF/MANIFEST.MF entries")
			}
			manifest = entry
		}
	}
	if manifest == nil {
		return nil, errors.New("jar is missing META-INF/MANIFEST.MF")
	}
	reader, err := manifest.Open()
	if err != nil {
		return nil, fmt.Errorf("open jar manifest: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, maxSpringManifestSize+1))
	closeErr := reader.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read jar manifest: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close jar manifest: %w", closeErr)
	}
	if int64(len(data)) > maxSpringManifestSize {
		return nil, fmt.Errorf("jar manifest exceeds the %d byte limit", maxSpringManifestSize)
	}
	return data, nil
}

func validateSpringBundleManifest(manifest []byte, expectedBundleName string) error {
	if expectedBundleName == "" {
		return nil
	}
	bundleName := manifestValue(manifest, springBundleSymbolicName)
	symbolicName, _, _ := strings.Cut(bundleName, ";")
	if strings.TrimSpace(symbolicName) != expectedBundleName {
		return fmt.Errorf("jar manifest %s must be %q, got %q", springBundleSymbolicName, expectedBundleName, strings.TrimSpace(symbolicName))
	}
	return nil
}

func validateZipEntries(entries []*zip.File, totalLimit, fileLimit int64) error {
	return validateZipEntriesContext(context.Background(), entries, totalLimit, fileLimit)
}

func validateZipEntriesContext(ctx context.Context, entries []*zip.File, totalLimit, fileLimit int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(entries) > maxVSIXEntries {
		return fmt.Errorf("archive contains too many entries: %d (maximum %d)", len(entries), maxVSIXEntries)
	}
	var total int64
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := safeArchivePath(entry.Name); err != nil {
			return err
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return fmt.Errorf("archive entry %q is not a regular file", entry.Name)
		}
		if entry.UncompressedSize64 > uint64(fileLimit) {
			return fmt.Errorf("archive entry %q is too large: %d bytes (maximum %d)", entry.Name, entry.UncompressedSize64, fileLimit)
		}
		if total > totalLimit-int64(entry.UncompressedSize64) {
			return fmt.Errorf("archive uncompressed size exceeds the %d byte limit", totalLimit)
		}
		total += int64(entry.UncompressedSize64)
	}
	return nil
}

func safeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") || strings.Contains(name, ":") {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	if path.IsAbs(name) || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return "", fmt.Errorf("unsafe absolute archive path %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe parent traversal in archive path %q", name)
		}
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	return cleaned, nil
}

func manifestValue(manifest []byte, name string) string {
	lines := strings.Split(strings.ReplaceAll(string(manifest), "\r\n", "\n"), "\n")
	var currentName string
	var currentValue strings.Builder
	found := ""
	flush := func() {
		if strings.EqualFold(currentName, name) && found == "" {
			found = strings.TrimSpace(currentValue.String())
		}
		currentName = ""
		currentValue.Reset()
	}
	for _, line := range lines {
		if line == "" {
			flush()
			break
		}
		if line[0] == ' ' || line[0] == '\t' {
			currentValue.WriteString(strings.TrimLeft(line, " \t"))
			continue
		}
		flush()
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			currentName = ""
			continue
		}
		currentName = strings.TrimSpace(key)
		currentValue.WriteString(strings.TrimSpace(value))
	}
	flush()
	return found
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

func copyWithContext(ctx context.Context, destination io.Writer, source io.Reader, limit int64) error {
	written, err := io.Copy(destination, io.LimitReader(contextReader{ctx: ctx, reader: source}, limit+1))
	if err != nil {
		return err
	}
	if written > limit {
		return fmt.Errorf("source exceeds the %d byte limit", limit)
	}
	return ctx.Err()
}
