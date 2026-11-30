package lsp

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	maxRuntimeArchiveSize   = int64(1024 * 1024 * 1024)
	maxRuntimeExtractedSize = int64(1024 * 1024 * 1024)
	maxRuntimeEntrySize     = int64(512 * 1024 * 1024)
	maxRuntimeEntries       = 50000
)

//go:embed resources/jdtls
var runtimeAssets embed.FS

type RuntimePaths struct {
	JDTLSHome     string
	SpringBootJar string
}

type RuntimeResolver struct {
	HomeDir       string
	ExecutableDir string
	ArchivePath   string
}

func (r RuntimeResolver) Resolve(ctx context.Context) (RuntimePaths, error) {
	if err := ctx.Err(); err != nil {
		return RuntimePaths{}, err
	}
	home, executable, archive, err := r.paths()
	if err != nil {
		return RuntimePaths{}, err
	}
	explicitArchive := strings.TrimSpace(r.ArchivePath) != "" || strings.TrimSpace(os.Getenv("GIDE_RUNTIME_ARCHIVE")) != ""
	if info, err := os.Lstat(archive); err == nil {
		if !info.Mode().IsRegular() {
			return RuntimePaths{}, fmt.Errorf("runtime archive %q is not a regular file", archive)
		}
		return resolveRuntimeArchive(ctx, home, archive)
	} else if !errors.Is(err, os.ErrNotExist) || explicitArchive {
		return RuntimePaths{}, fmt.Errorf("inspect runtime archive %q: %w", archive, err)
	}

	for _, root := range []string{
		filepath.Join(executable, "runtime", "jdtls"),
		filepath.Join(executable, "runtime"),
		filepath.Join(executable, "jdtls"),
	} {
		if paths, ok := completeRuntime(root); ok {
			return paths, nil
		}
	}
	if paths, ok := completeRuntime(filepath.Join(home, "jdtls")); ok {
		return paths, nil
	}

	if err := withRuntimeLock(ctx, home, func() error {
		return installEmbeddedRuntime(ctx, filepath.Join(home, "jdtls"))
	}); err != nil {
		return RuntimePaths{}, fmt.Errorf("install embedded JDT-LS configuration: %w", err)
	}
	paths := RuntimePaths{JDTLSHome: filepath.Join(home, "jdtls")}
	paths.SpringBootJar = findRuntimeSpringJar(paths.JDTLSHome)
	if paths.SpringBootJar == "" {
		return RuntimePaths{}, fmt.Errorf("language server runtime is incomplete in %q: place runtime.zip beside the executable or set GIDE_JDTLS_HOME and GIDE_SPRING_BOOT_JAR (GIDE_SPRING_BOOT_VSIX is also supported)", home)
	}
	return paths, nil
}

func (r RuntimeResolver) paths() (home, executable, archive string, err error) {
	home = strings.TrimSpace(r.HomeDir)
	if home == "" {
		home = os.Getenv("GIDE_RUNTIME_DIR")
	}
	if home == "" {
		home, err = os.UserHomeDir()
		if err != nil {
			return "", "", "", fmt.Errorf("locate runtime directory: %w", err)
		}
		home = filepath.Join(home, ".gide", "runtime")
	}
	executable = strings.TrimSpace(r.ExecutableDir)
	if executable == "" {
		var path string
		path, err = os.Executable()
		if err != nil {
			return "", "", "", fmt.Errorf("locate executable directory: %w", err)
		}
		executable = filepath.Dir(path)
	}
	archive = strings.TrimSpace(r.ArchivePath)
	if archive == "" {
		archive = os.Getenv("GIDE_RUNTIME_ARCHIVE")
	}
	if archive == "" {
		archive = filepath.Join(executable, "runtime.zip")
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return "", "", "", fmt.Errorf("resolve runtime directory: %w", err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return "", "", "", fmt.Errorf("resolve executable directory: %w", err)
	}
	archive, err = filepath.Abs(archive)
	return home, executable, archive, err
}

func resolveRuntimeArchive(ctx context.Context, home, archive string) (RuntimePaths, error) {
	digest, err := hashRuntimeArchive(ctx, archive)
	if err != nil {
		return RuntimePaths{}, err
	}
	root := filepath.Join(home, fmt.Sprintf("%x", digest))
	paths, complete := completeRuntimeArchive(root)
	if complete {
		return paths, nil
	}
	if err := withRuntimeLock(ctx, home, func() error {
		paths, complete = completeRuntimeArchive(root)
		if complete {
			return nil
		}
		if _, err := os.Lstat(root); err == nil {
			return fmt.Errorf("incomplete runtime cache %q; remove it before retrying", root)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return extractRuntimeArchive(ctx, archive, root)
	}); err != nil {
		return RuntimePaths{}, fmt.Errorf("unpack language server runtime: %w", err)
	}
	paths, complete = completeRuntimeArchive(root)
	if !complete {
		return RuntimePaths{}, fmt.Errorf("runtime archive %q does not contain a complete JDT-LS distribution and %s", archive, springJarFilename)
	}
	return paths, nil
}

func hashRuntimeArchive(ctx context.Context, filename string) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	info, err := os.Lstat(filename)
	if err != nil {
		return digest, fmt.Errorf("inspect runtime archive: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxRuntimeArchiveSize {
		return digest, fmt.Errorf("runtime archive must be a regular file no larger than %d bytes", maxRuntimeArchiveSize)
	}
	file, err := os.Open(filename)
	if err != nil {
		return digest, fmt.Errorf("open runtime archive: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx: ctx, reader: file}); err != nil {
		return digest, fmt.Errorf("hash runtime archive: %w", err)
	}
	copy(digest[:], hash.Sum(nil))
	return digest, ctx.Err()
}

func extractRuntimeArchive(ctx context.Context, archive, destination string) error {
	info, err := os.Lstat(archive)
	if err != nil {
		return err
	}
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	reader, err := zip.NewReader(file, info.Size())
	if err != nil {
		return fmt.Errorf("read runtime ZIP: %w", err)
	}
	if len(reader.File) > maxRuntimeEntries {
		return fmt.Errorf("runtime archive contains too many entries: %d", len(reader.File))
	}
	var total int64
	seen := make(map[string]bool, len(reader.File))
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := safeArchivePath(entry.Name)
		if err != nil {
			return err
		}
		identity := strings.ToLower(name)
		if seen[identity] {
			return fmt.Errorf("runtime archive contains duplicate path %q", entry.Name)
		}
		seen[identity] = true
		if name == ".complete" {
			return errors.New("runtime archive contains a reserved completion marker")
		}
		if !entry.FileInfo().IsDir() && (!entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(maxRuntimeEntrySize)) {
			return fmt.Errorf("runtime archive entry %q is not a supported regular file", entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		size := int64(entry.UncompressedSize64)
		if size > maxRuntimeExtractedSize-total {
			return fmt.Errorf("runtime archive exceeds the %d byte extraction limit", maxRuntimeExtractedSize)
		}
		total += size
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(destination), ".runtime-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for _, entry := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, _ := safeArchivePath(entry.Name)
		target := filepath.Join(staging, filepath.FromSlash(name))
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := extractRuntimeFile(ctx, entry, target); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(staging, ".complete"), []byte("ok\n"), 0o644); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(staging, destination)
}

func extractRuntimeFile(ctx context.Context, entry *zip.File, target string) error {
	reader, err := entry.Open()
	if err != nil {
		return fmt.Errorf("open runtime entry %q: %w", entry.Name, err)
	}
	defer reader.Close()
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, io.LimitReader(contextReader{ctx: ctx, reader: reader}, maxRuntimeEntrySize+1))
	closeErr := file.Close()
	if copyErr != nil {
		return fmt.Errorf("extract runtime entry %q: %w", entry.Name, copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	return ctx.Err()
}

func installEmbeddedRuntime(ctx context.Context, destination string) error {
	return fs.WalkDir(runtimeAssets, "resources/jdtls", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relative := strings.TrimPrefix(name, "resources/jdtls/")
		if relative == name || relative == "" {
			return nil
		}
		target := filepath.Join(destination, filepath.FromSlash(relative))
		if entry.IsDir() {
			return ensureRuntimeDirectory(destination, relative)
		}
		if err := ensureRuntimeDirectory(destination, filepath.Dir(relative)); err != nil {
			return err
		}
		data, err := runtimeAssets.ReadFile(name)
		if err != nil {
			return err
		}
		return writeRuntimeFileIfChanged(target, data)
	})
}

func writeRuntimeFileIfChanged(target string, data []byte) error {
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("runtime file %q is not a regular file", target)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if current, err := os.ReadFile(target); err == nil && bytes.Equal(current, data) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".runtime-file-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, target)
}

func ensureRuntimeDirectory(root, relative string) error {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(root, 0o755); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("runtime directory %q is not a real directory", root)
	}
	current := root
	parts := strings.FieldsFunc(filepath.Clean(relative), func(r rune) bool { return r == filepath.Separator })
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0o755); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("runtime directory %q is not a real directory", current)
		}
	}
	return nil
}

func completeRuntimeArchive(root string) (RuntimePaths, bool) {
	if !regularPath(filepath.Join(root, ".complete")) {
		return RuntimePaths{}, false
	}
	return completeRuntime(filepath.Join(root, "jdtls"))
}

func completeRuntime(home string) (RuntimePaths, bool) {
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return RuntimePaths{}, false
	}
	launchers, err := filepath.Glob(filepath.Join(home, "plugins", "org.eclipse.equinox.launcher_*.jar"))
	if err != nil || !hasRegularFile(launchers) {
		return RuntimePaths{}, false
	}
	jar := findRuntimeSpringJar(home)
	if jar == "" {
		jar = findRuntimeSpringJar(filepath.Dir(home))
	}
	if jar == "" || !completeSpringExtension(home) {
		return RuntimePaths{}, false
	}
	configurationFound := false
	for _, configuration := range platformConfigurationNames() {
		if runtimeDirectory(filepath.Join(home, configuration)) && regularPath(filepath.Join(home, configuration, "config.ini")) {
			configurationFound = true
			break
		}
	}
	if !configurationFound || jar == "" {
		return RuntimePaths{}, false
	}
	return RuntimePaths{JDTLSHome: home, SpringBootJar: jar}, true
}

func platformConfigurationNames() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"config_win"}
	case "darwin":
		if runtime.GOARCH == "arm64" {
			return []string{"config_mac_arm"}
		}
		return []string{"config_mac"}
	default:
		if runtime.GOARCH == "arm64" {
			return []string{"config_linux_arm"}
		}
		return []string{"config_linux"}
	}
}

func findRuntimeSpringJar(root string) string {
	for _, candidate := range []string{
		filepath.Join(root, "plugins", springJarFilename),
		filepath.Join(root, springJarFilename),
	} {
		if regularPath(candidate) {
			return candidate
		}
	}
	return ""
}

func completeSpringExtension(home string) bool {
	for filename := range springExtensionBundles {
		destination := filename
		if filename == springExtensionJarFilename {
			destination = springJarFilename
		}
		if !regularPath(filepath.Join(home, "plugins", destination)) {
			return false
		}
	}
	return true
}

func regularPath(filename string) bool {
	info, err := os.Lstat(filename)
	return err == nil && info.Mode().IsRegular()
}

func runtimeDirectory(dirname string) bool {
	info, err := os.Lstat(dirname)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func hasRegularFile(filenames []string) bool {
	for _, filename := range filenames {
		if regularPath(filename) {
			return true
		}
	}
	return false
}

func withRuntimeLock(ctx context.Context, home string, action func() error) error {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(home, ".extract.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := lockRuntimeFile(ctx, file); err != nil {
		return err
	}
	defer unlockRuntimeFile(file)
	return action()
}
