package lsp

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOfficialRuntimeArchive(t *testing.T) {
	archive := strings.TrimSpace(os.Getenv("GIDE_TEST_RUNTIME_ARCHIVE"))
	if archive == "" {
		t.Skip("set GIDE_TEST_RUNTIME_ARCHIVE to test a complete runtime.zip")
	}
	resolver := RuntimeResolver{HomeDir: t.TempDir(), ExecutableDir: t.TempDir(), ArchivePath: archive}
	paths, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := validateSpringJar(paths.SpringBootJar); err != nil {
		t.Fatal(err)
	}
	for filename, bundleName := range springExtensionBundles {
		if filename == springExtensionJarFilename {
			continue
		}
		if err := validateSpringExtensionJar(filepath.Join(paths.JDTLSHome, "plugins", filename), bundleName); err != nil {
			t.Fatalf("validate %s: %v", filename, err)
		}
	}
}

func TestRuntimeResolverExtractsArchiveOnce(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "bin")
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(executable, 0o755); err != nil {
		t.Fatal(err)
	}
	configuration := platformConfigurationNames()[0]
	archive := filepath.Join(executable, "runtime.zip")
	writeTestFile(t, archive, makeTestArchive(t, makeCompleteRuntimeEntries(t, configuration)...))
	resolver := RuntimeResolver{HomeDir: home, ExecutableDir: executable}
	paths, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(paths.JDTLSHome, home+string(filepath.Separator)) || !regularPath(paths.SpringBootJar) {
		t.Fatalf("runtime paths = %#v", paths)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(paths.JDTLSHome), ".complete")); err != nil {
		t.Fatalf("completion marker: %v", err)
	}
	again, err := resolver.Resolve(context.Background())
	if err != nil || again != paths {
		t.Fatalf("cached runtime = %#v, %v", again, err)
	}
}

func TestRuntimeResolverSerializesConcurrentExtraction(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "bin")
	if err := os.MkdirAll(executable, 0o755); err != nil {
		t.Fatal(err)
	}
	configuration := platformConfigurationNames()[0]
	writeTestFile(t, filepath.Join(executable, "runtime.zip"), makeTestArchive(t, makeCompleteRuntimeEntries(t, configuration)...))
	resolver := RuntimeResolver{HomeDir: filepath.Join(root, "home"), ExecutableDir: executable}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const workers = 6
	results := make(chan RuntimePaths, workers)
	errors := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			paths, err := resolver.Resolve(ctx)
			results <- paths
			errors <- err
		}()
	}
	group.Wait()
	close(results)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	var first RuntimePaths
	for paths := range results {
		if first.JDTLSHome == "" {
			first = paths
		} else if paths != first {
			t.Fatalf("concurrent runtimes differ: %#v and %#v", first, paths)
		}
	}
}

func TestRuntimeResolverKeepsPreviousFingerprintCache(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "bin")
	if err := os.MkdirAll(executable, 0o755); err != nil {
		t.Fatal(err)
	}
	configuration := platformConfigurationNames()[0]
	firstEntries := makeCompleteRuntimeEntries(t, configuration)
	secondEntries := makeCompleteRuntimeEntries(t, configuration)
	for index := range secondEntries {
		if secondEntries[index].name == "jdtls/plugins/"+springJarFilename {
			secondEntries[index].data = append(secondEntries[index].data, []byte("upgrade")...)
		}
	}
	firstArchive := filepath.Join(executable, "runtime-v1.zip")
	secondArchive := filepath.Join(executable, "runtime-v2.zip")
	writeTestFile(t, firstArchive, makeTestArchive(t, firstEntries...))
	writeTestFile(t, secondArchive, makeTestArchive(t, secondEntries...))
	resolver := RuntimeResolver{HomeDir: filepath.Join(root, "home"), ExecutableDir: executable, ArchivePath: firstArchive}
	first, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resolver.ArchivePath = secondArchive
	second, err := resolver.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.JDTLSHome == second.JDTLSHome {
		t.Fatalf("runtime upgrade reused fingerprint directory %q", first.JDTLSHome)
	}
	for _, paths := range []RuntimePaths{first, second} {
		if !regularPath(paths.SpringBootJar) {
			t.Fatalf("cached runtime is incomplete: %#v", paths)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(paths.JDTLSHome), ".complete")); err != nil {
			t.Fatalf("cached runtime marker: %v", err)
		}
	}
	firstJar, err := os.ReadFile(first.SpringBootJar)
	if err != nil {
		t.Fatal(err)
	}
	secondJar, err := os.ReadFile(second.SpringBootJar)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(firstJar, secondJar) {
		t.Fatal("upgraded runtime jar did not change")
	}
}

func TestRuntimeResolverRejectsMissingExplicitArchive(t *testing.T) {
	resolver := RuntimeResolver{
		HomeDir: t.TempDir(), ExecutableDir: t.TempDir(),
		ArchivePath: filepath.Join(t.TempDir(), "missing.zip"),
	}
	if _, err := resolver.Resolve(context.Background()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Resolve() error = %v", err)
	}
}

func TestRuntimeResolverUsesAdjacentDistribution(t *testing.T) {
	executable := t.TempDir()
	home := filepath.Join(executable, "jdtls")
	configuration := platformConfigurationNames()[0]
	for _, directory := range []string{"plugins", configuration} {
		if err := os.MkdirAll(filepath.Join(home, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(home, "plugins", "org.eclipse.equinox.launcher_1.0.jar"), []byte("launcher"))
	writeCompleteRuntimeSpring(t, home)
	writeTestFile(t, filepath.Join(home, configuration, "config.ini"), []byte("configuration"))
	paths, err := (RuntimeResolver{HomeDir: filepath.Join(t.TempDir(), "cache"), ExecutableDir: executable}).Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if paths.JDTLSHome != home {
		t.Fatalf("JDTLSHome = %q, want %q", paths.JDTLSHome, home)
	}
}

func TestRuntimeLockHonorsCancellation(t *testing.T) {
	home := t.TempDir()
	locked := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unlock()
	done := make(chan error, 1)
	go func() {
		done <- withRuntimeLock(context.Background(), home, func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := withRuntimeLock(ctx, home, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock error = %v", err)
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeResolverRejectsUnsafeArchives(t *testing.T) {
	tests := []struct {
		name  string
		entry testArchiveEntry
	}{
		{name: "parent traversal", entry: testArchiveEntry{name: "../escape", data: []byte("bad")}},
		{name: "absolute path", entry: testArchiveEntry{name: "/escape", data: []byte("bad")}},
		{name: "windows path", entry: testArchiveEntry{name: `C:\escape`, data: []byte("bad")}},
		{name: "symlink", entry: testArchiveEntry{name: "jdtls/link", mode: os.ModeSymlink, data: []byte("target")}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			executable := filepath.Join(root, "bin")
			if err := os.MkdirAll(executable, 0o755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(executable, "runtime.zip"), makeTestArchive(t, test.entry))
			resolver := RuntimeResolver{HomeDir: filepath.Join(root, "home"), ExecutableDir: executable}
			if _, err := resolver.Resolve(context.Background()); err == nil {
				t.Fatal("unsafe runtime archive was accepted")
			}
			if _, err := os.Lstat(filepath.Join(root, "escape")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("archive escaped its destination: %v", err)
			}
		})
	}
}

func TestRuntimeResolverHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	resolver := RuntimeResolver{HomeDir: t.TempDir(), ExecutableDir: t.TempDir()}
	if _, err := resolver.Resolve(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Resolve() error = %v", err)
	}
}

func TestEmbeddedRuntimeContainsOfficialConfigurations(t *testing.T) {
	configurations := []struct {
		name     string
		fragment string
	}{
		{name: "config_linux", fragment: "org.eclipse.equinox.launcher.gtk.linux.x86_64"},
		{name: "config_linux_arm", fragment: "org.eclipse.equinox.launcher.gtk.linux.aarch64"},
		{name: "config_mac", fragment: "org.eclipse.equinox.launcher.cocoa.macosx.x86_64"},
		{name: "config_mac_arm", fragment: "org.eclipse.equinox.launcher.cocoa.macosx.aarch64"},
		{name: "config_win", fragment: "org.eclipse.equinox.launcher.win32.win32.x86_64"},
	}
	for _, configuration := range configurations {
		t.Run(configuration.name, func(t *testing.T) {
			data, err := runtimeAssets.ReadFile("resources/jdtls/" + configuration.name + "/config.ini")
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, required := range []string{configuration.fragment, "org.eclipse.jdt.ls.core_1.57.0.202602261110.jar", "osgi.framework=file\\:plugins/org.eclipse.osgi_"} {
				if !strings.Contains(text, required) {
					t.Fatalf("official configuration is missing %q", required)
				}
			}
		})
	}
	license, err := runtimeAssets.ReadFile("resources/jdtls/LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(license), "Eclipse Public License - v 2.0\n") {
		t.Fatal("embedded JDT-LS license is not EPL 2.0")
	}
}

func TestEmbeddedRuntimeConfigurationIsInstalledIdempotently(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "jdtls")
	if err := installEmbeddedRuntime(context.Background(), destination); err != nil {
		t.Fatal(err)
	}
	configuration := platformConfigurationNames()[0]
	filename := filepath.Join(destination, configuration, "config.ini")
	before, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := installEmbeddedRuntime(context.Background(), destination); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged embedded configuration was rewritten")
	}
}

func TestEmbeddedRuntimeRejectsSymlinkDirectory(t *testing.T) {
	root := t.TempDir()
	destination := filepath.Join(root, "jdtls")
	external := filepath.Join(root, "external")
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(external, 0o755); err != nil {
		t.Fatal(err)
	}
	configuration := platformConfigurationNames()[0]
	if err := os.Symlink(external, filepath.Join(destination, configuration)); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if err := installEmbeddedRuntime(context.Background(), destination); err == nil {
		t.Fatal("embedded runtime followed a configuration symlink")
	}
	if _, err := os.Stat(filepath.Join(external, "config.ini")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external directory was modified: %v", err)
	}
}

func TestCompleteRuntimeRequiresConfigurationFile(t *testing.T) {
	home := t.TempDir()
	configuration := platformConfigurationNames()[0]
	for _, directory := range []string{"plugins", configuration} {
		if err := os.MkdirAll(filepath.Join(home, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(home, "plugins", "org.eclipse.equinox.launcher_1.0.jar"), []byte("launcher"))
	writeCompleteRuntimeSpring(t, home)
	if _, ok := completeRuntime(home); ok {
		t.Fatal("empty configuration directory was accepted")
	}
	writeTestFile(t, filepath.Join(home, configuration, "config.ini"), []byte("configuration"))
	if _, ok := completeRuntime(home); !ok {
		t.Fatal("complete runtime was rejected")
	}
}

type runtimeProviderFunc func(context.Context) (RuntimePaths, error)

func (f runtimeProviderFunc) Resolve(ctx context.Context) (RuntimePaths, error) { return f(ctx) }

func TestJDTLSRuntimeProviderResolvesBeforeActivation(t *testing.T) {
	fixture := newJDTLSFixture(t)
	process, _ := newScriptedJDTLSProcess(t, sendImportProgress)
	var calls atomic.Int32
	provider := runtimeProviderFunc(func(context.Context) (RuntimePaths, error) {
		calls.Add(1)
		return RuntimePaths{JDTLSHome: fixture.home, SpringBootJar: fixture.springJar}, nil
	})
	client, err := NewJDTLSClient(JDTLSConfig{
		JavaPath: "mock-java", Workspace: fixture.workspace, Runtime: provider,
		ImportTimeout: 500 * time.Millisecond, ActivationTimeout: 10 * time.Millisecond,
	}, WithJavaRunner(successfulJavaRunner(nil)), WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) {
		return process, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("runtime provider calls = %d", calls.Load())
	}
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
