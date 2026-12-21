package pluginruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gide/internal/pluginproto"
	"gide/internal/pluginregistry"
)

// fakeSidecar implements the sidecar half of the protocol over pipes.
type fakeSidecar struct {
	name string

	protocolVersion int // 0 = match host
	contributions   []pluginproto.Contribution
	executeOutput   func(command string) string

	mu       sync.Mutex // guards killed, shutdown
	killed   bool
	shutdown bool
}

// shutdownReceived reports whether the sidecar received host.shutdown. The
// flag is written by the serve goroutine, so reading it unsynchronised would
// race with that write (-race caught exactly this in CI).
func (f *fakeSidecar) shutdownReceived() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.shutdown
}

func (f *fakeSidecar) serve(hostToSidecarR *os.File, sidecarToHostW *os.File) {
	reader := pluginproto.NewScanner(hostToSidecarR)
	writer := bufio.NewWriter(sidecarToHostW)
	defer func() {
		_ = sidecarToHostW.Close()
		f.mu.Lock()
		f.killed = true
		f.mu.Unlock()
	}()
	send := func(id *int64, method string, params any) error {
		data, err := pluginproto.NewMessage(id, method, params)
		if err != nil {
			return err
		}
		_, err = writer.Write(data)
		if err != nil {
			return err
		}
		return writer.Flush()
	}
	version := f.protocolVersion
	if version == 0 {
		version = pluginproto.ProtocolVersion
	}
	for {
		message, err := pluginproto.ReadMessage(reader)
		if err != nil {
			return
		}
		var id = message.ID
		switch message.Method {
		case "host.hello":
			if err := send(id, "plugin.hello", pluginproto.PluginInfo{
				Name: f.name, Version: "1.0.0", ProtocolVersion: version,
			}); err != nil {
				return
			}
			if f.contributions != nil {
				if err := send(nil, "plugin.contributions", pluginproto.ContributionsParams{
					Commands: f.contributions,
				}); err != nil {
					return
				}
			}
		case "host.execute":
			var params pluginproto.ExecuteParams
			if err := json.Unmarshal(message.Params, &params); err != nil {
				return
			}
			output := ""
			if f.executeOutput != nil {
				output = f.executeOutput(params.Command)
			}
			if err := send(id, "host.execute.result", pluginproto.ExecuteResult{
				OK: true, Output: output,
			}); err != nil {
				return
			}
		case "host.shutdown":
			f.mu.Lock()
			f.shutdown = true
			f.mu.Unlock()
			return
		}
	}
}

// spawnFake returns a SpawnFunc serving one fake sidecar per extension.
func spawnFake(f *fakeSidecar) SpawnFunc {
	return func(_ context.Context, _ pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error) {
		hostToSidecarR, hostToSidecarW, err := os.Pipe()
		if err != nil {
			return nil, nil, err
		}
		sidecarToHostR, sidecarToHostW, err := os.Pipe()
		if err != nil {
			return nil, nil, err
		}
		go f.serve(hostToSidecarR, sidecarToHostW)
		return sidecarToHostR, hostToSidecarW, nil
	}
}

func testRegistry(t *testing.T, root string, entries ...pluginregistry.Extension) {
	t.Helper()
	path := pluginregistry.ProjectFilePath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file := map[string]pluginregistry.Extension{}
	for _, extension := range entries {
		file[extension.Name] = extension
	}
	data, err := json.Marshal(map[string]any{"extensions": file})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConformanceHappyPath(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{
		Name: "demo", Command: "demo", Args: []string{"--serve"},
	})
	fake := &fakeSidecar{name: "demo", contributions: []pluginproto.Contribution{
		{ID: "demo.greet", Title: "Greet"},
	}, executeOutput: func(string) string { return "hello from plugin" }}
	runtime := NewWithSpawn(spawnFake(fake))
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	commands := runtime.Commands()
	if len(commands) != 1 || commands[0].ID != "demo.greet" || commands[0].Plugin != "demo" {
		t.Fatalf("commands = %+v", commands)
	}
	output, err := runtime.Execute(context.Background(), "demo.greet")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if output != "hello from plugin" {
		t.Fatalf("output = %q", output)
	}
}

func TestConformanceProtocolMismatchRejected(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "future", Command: "future"})
	fake := &fakeSidecar{name: "future", protocolVersion: 2}
	runtime := NewWithSpawn(spawnFake(fake))
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if commands := runtime.Commands(); len(commands) != 0 {
		t.Fatalf("mismatched sidecar must contribute nothing: %+v", commands)
	}
}

func TestConformanceGarbageSidecarRejected(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "bad", Command: "bad"})
	runtime := NewWithSpawn(func(_ context.Context, _ pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error) {
		hostToSidecarR, hostToSidecarW, _ := os.Pipe()
		_ = hostToSidecarR // host never writes to a garbage sidecar
		sidecarToHostR, sidecarToHostW, _ := os.Pipe()
		go func() {
			_, _ = sidecarToHostW.WriteString("this is not json\n")
			_, _ = sidecarToHostW.WriteString("also not json\n")
			_ = sidecarToHostW.Close() // EOF lets the handshake fail fast
		}()
		return sidecarToHostR, hostToSidecarW, nil
	})
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if commands := runtime.Commands(); len(commands) != 0 {
		t.Fatalf("garbage sidecar must contribute nothing: %+v", commands)
	}
}

func TestConformanceDeadSidecarDropsContributions(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "dies", Command: "dies"})
	var kill func()
	fake := &fakeSidecar{name: "dies", contributions: []pluginproto.Contribution{
		{ID: "dies.cmd", Title: "Dies"},
	}}
	runtime := NewWithSpawn(func(_ context.Context, _ pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error) {
		hostToSidecarR, hostToSidecarW, _ := os.Pipe()
		sidecarToHostR, sidecarToHostW, _ := os.Pipe()
		go fake.serve(hostToSidecarR, sidecarToHostW)
		// Simulate process death by closing the pipe the sidecar reads:
		// its loop ends, the deferred close releases stdout, and the host
		// read loop observes EOF like a killed child process.
		kill = func() { _ = hostToSidecarR.Close() }
		return sidecarToHostR, hostToSidecarW, nil
	})
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if commands := runtime.Commands(); len(commands) != 1 {
		t.Fatalf("commands before death = %+v", commands)
	}
	kill()
	// The read loop notices EOF and drops contributions; EOF propagation
	// needs a scheduling quantum, so poll with a short grace.
	for i := 0; i < 200; i++ {
		if len(runtime.Commands()) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(runtime.Commands()) != 0 {
		t.Fatal("dead sidecar contributions must be dropped")
	}
	// With contributions removed the command no longer exists; executing
	// it reports the missing command rather than a stale sidecar.
	if _, err := runtime.Execute(context.Background(), "dies.cmd"); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("execute on dead sidecar = %v", err)
	}
}

func TestConformanceInvalidContributionRejected(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "badcmd", Command: "badcmd"})
	fake := &fakeSidecar{name: "badcmd", contributions: []pluginproto.Contribution{
		{ID: "NOT LOWERCASE!", Title: "Bad"},
	}}
	runtime := NewWithSpawn(spawnFake(fake))
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if commands := runtime.Commands(); len(commands) != 0 {
		t.Fatalf("invalid contribution must be rejected: %+v", commands)
	}
}

func TestConformanceMultiplePluginsIsolated(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root,
		pluginregistry.Extension{Name: "good", Command: "good"},
		pluginregistry.Extension{Name: "bad", Command: "bad"},
	)
	good := &fakeSidecar{name: "good", contributions: []pluginproto.Contribution{
		{ID: "good.cmd", Title: "Good"},
	}, executeOutput: func(string) string { return "ok" }}
	bad := &fakeSidecar{name: "bad", protocolVersion: 2}
	runtime := NewWithSpawn(func(_ context.Context, ext pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error) {
		if ext.Name == "good" {
			return spawnFake(good)(context.Background(), ext)
		}
		return spawnFake(bad)(context.Background(), ext)
	})
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	commands := runtime.Commands()
	if len(commands) != 1 || commands[0].Plugin != "good" {
		t.Fatalf("one good plugin must survive: %+v", commands)
	}
}

func TestConformanceOutputTruncation(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "verbose", Command: "verbose"})
	fake := &fakeSidecar{name: "verbose", contributions: []pluginproto.Contribution{
		{ID: "verbose.flood", Title: "Flood"},
	}, executeOutput: func(string) string {
		return strings.Repeat("x", pluginproto.MaxOutputBytes*2)
	}}
	runtime := NewWithSpawn(spawnFake(fake))
	defer runtime.Close(context.Background())

	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	output, err := runtime.Execute(context.Background(), "verbose.flood")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(output) != pluginproto.MaxOutputBytes {
		t.Fatalf("output length = %d, want %d", len(output), pluginproto.MaxOutputBytes)
	}
}

func TestConformanceShutdownNotification(t *testing.T) {
	root := t.TempDir()
	testRegistry(t, root, pluginregistry.Extension{Name: "sh", Command: "sh"})
	fake := &fakeSidecar{name: "sh", contributions: []pluginproto.Contribution{
		{ID: "sh.cmd", Title: "Sh"},
	}}
	runtime := NewWithSpawn(spawnFake(fake))
	if err := runtime.Load(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !fake.shutdownReceived() {
		t.Fatal("sidecar must receive host.shutdown")
	}
}
