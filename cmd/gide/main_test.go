package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gide/internal/build"
	"gide/internal/event"
	"gide/internal/spring"
	"gide/internal/ui"
	"gide/internal/viewmodel"
)

func testConfigArgs(t testing.TB, args []string) []string {
	return append([]string{"-config", filepath.Join(t.TempDir(), "config.json")}, args...)
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want options
	}{
		{name: "default", want: options{projectPath: "."}},
		{name: "project", args: []string{"./spring-app"}, want: options{projectPath: "./spring-app"}},
		{name: "version", args: []string{"-version"}, want: options{projectPath: ".", showVersion: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseArgs(test.args, &bytes.Buffer{})
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("parseArgs() = %#v, want %#v", got, test.want)
			}
		})
	}
	if _, err := parseArgs([]string{"one", "two"}, &bytes.Buffer{}); err == nil {
		t.Fatal("parseArgs() should reject multiple project paths")
	}
}

func TestResolveProjectPath(t *testing.T) {
	path := t.TempDir()
	got, err := resolveProjectPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("resolveProjectPath() = %q, want an absolute path", got)
	}
	file := filepath.Join(path, "pom.xml")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveProjectPath(file); err == nil {
		t.Fatal("resolveProjectPath() should reject a file")
	}
	if _, err := resolveProjectPath(filepath.Join(path, "missing")); err == nil {
		t.Fatal("resolveProjectPath() should reject a missing path")
	}
}

func TestRunVersionDoesNotStartUI(t *testing.T) {
	var stdout bytes.Buffer
	err := runWithUI(context.Background(), []string{"-version"}, &stdout, &bytes.Buffer{}, func(string, *event.Bus, ...ui.Option) ui.App {
		t.Fatal("UI should not start for -version")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "GoIDE dev (built unknown)\n" {
		t.Fatalf("version output = %q", stdout.String())
	}
}

func TestRunVersionIncludesBuildMetadata(t *testing.T) {
	originalVersion, originalBuildTime := version, buildTime
	defer func() { version, buildTime = originalVersion, originalBuildTime }()
	version, buildTime = "1.2.3", "2026-11-27T00:00:00Z"
	var stdout bytes.Buffer
	if err := runWithUI(context.Background(), []string{"-version"}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "GoIDE 1.2.3 (built 2026-11-27T00:00:00Z)\n" {
		t.Fatalf("version output = %q", stdout.String())
	}
}

func TestRunPassesEventBusAndLanguageServerToUI(t *testing.T) {
	var received *event.Bus
	var optionCount int
	userInterface := &fakeUI{
		run:   func(context.Context) error { return nil },
		close: func(context.Context) error { return nil },
	}
	err := runWithUI(context.Background(), testConfigArgs(t, nil), &bytes.Buffer{}, &bytes.Buffer{}, func(_ string, bus *event.Bus, options ...ui.Option) ui.App {
		received = bus
		optionCount = len(options)
		return userInterface
	})
	if err != nil {
		t.Fatal(err)
	}
	if received == nil {
		t.Fatal("UI did not receive the shared event bus")
	}
	if optionCount != 8 {
		t.Fatalf("UI option count = %d, want 8", optionCount)
	}
	if err := received.Publish(context.Background(), event.Event{Type: event.ActionRequested}); !errors.Is(err, event.ErrClosed) {
		t.Fatalf("event bus was not closed: %v", err)
	}
}

func TestRunClosesUIAfterFailure(t *testing.T) {
	wantErr := errors.New("UI failed")
	closed := false
	userInterface := &fakeUI{
		run: func(context.Context) error { return wantErr },
		close: func(context.Context) error {
			closed = true
			return nil
		},
	}
	err := runWithUI(context.Background(), testConfigArgs(t, nil), &bytes.Buffer{}, &bytes.Buffer{}, func(string, *event.Bus, ...ui.Option) ui.App {
		return userInterface
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("runWithUI() error = %v, want %v", err, wantErr)
	}
	if !closed {
		t.Fatal("runWithUI() did not close UI")
	}
}

func TestRunPropagatesCloseFailure(t *testing.T) {
	wantErr := errors.New("close failed")
	userInterface := &fakeUI{
		run:   func(context.Context) error { return nil },
		close: func(context.Context) error { return wantErr },
	}
	err := runWithUI(context.Background(), testConfigArgs(t, nil), &bytes.Buffer{}, &bytes.Buffer{}, func(string, *event.Bus, ...ui.Option) ui.App {
		return userInterface
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("runWithUI() error = %v, want %v", err, wantErr)
	}
}

func TestRunCanceledContextStillClosesUI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	closed := false
	userInterface := &fakeUI{
		run: func(ctx context.Context) error { return ctx.Err() },
		close: func(context.Context) error {
			closed = true
			return nil
		},
	}
	err := runWithUI(ctx, testConfigArgs(t, nil), &bytes.Buffer{}, &bytes.Buffer{}, func(string, *event.Bus, ...ui.Option) ui.App {
		return userInterface
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runWithUI() error = %v, want context canceled", err)
	}
	if !closed {
		t.Fatal("runWithUI() did not close UI after cancellation")
	}
}

func TestRunRejectsInvalidProjectBeforeStartingUI(t *testing.T) {
	err := runWithUI(context.Background(), testConfigArgs(t, []string{filepath.Join(t.TempDir(), "missing")}), &bytes.Buffer{}, &bytes.Buffer{}, func(string, *event.Bus, ...ui.Option) ui.App {
		t.Fatal("UI should not start for an invalid project")
		return nil
	})
	if err == nil {
		t.Fatal("runWithUI() should reject a missing project")
	}
}

func TestRunWiresRunnerEventsAndLifecycle(t *testing.T) {
	original := newSpringRunner
	defer func() { newSpringRunner = original }()
	var order []string
	runner := &fakeSpringRunner{close: func() { order = append(order, "Runner") }}
	var output func(string)
	var stateChange func(spring.RunState)
	newSpringRunner = func(_ string, write func(string), change func(spring.RunState)) (spring.Runner, error) {
		output = write
		stateChange = change
		return runner, nil
	}
	var received []event.EventType
	userInterface := &fakeUI{
		run: func(context.Context) error {
			output("application output")
			stateChange(spring.Running)
			return nil
		},
		close: func(context.Context) error {
			order = append(order, "UI")
			return nil
		},
	}
	err := runWithUI(context.Background(), testConfigArgs(t, []string{t.TempDir()}), &bytes.Buffer{}, &bytes.Buffer{}, func(_ string, bus *event.Bus, options ...ui.Option) ui.App {
		subscription, err := bus.Subscribe(context.Background(), event.RunOutput, event.RunStateChanged)
		if err != nil {
			t.Fatal(err)
		}
		userInterface.run = func(ctx context.Context) error {
			output("application output")
			stateChange(spring.Running)
			for range 2 {
				select {
				case notification := <-subscription.Events:
					received = append(received, notification.Type)
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
					t.Fatal("runner event was not published")
				}
			}
			return nil
		}
		return userInterface
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(received) != 2 || received[0] != event.RunOutput || received[1] != event.RunStateChanged {
		t.Fatalf("received events = %#v", received)
	}
	if len(order) != 2 || order[0] != "UI" || order[1] != "Runner" {
		t.Fatalf("close order = %#v", order)
	}
}

func TestRunReopensGeneratedProjectWithFreshServices(t *testing.T) {
	root := t.TempDir()
	firstPath := filepath.Join(root, "first")
	secondPath := filepath.Join(root, "second")
	for _, path := range []string{firstPath, secondPath} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	var buses []*event.Bus
	originalBuilder := newProjectBuilder
	defer func() { newProjectBuilder = originalBuilder }()
	var builderPaths []string
	newProjectBuilder = func(path string) (build.Builder, error) {
		builderPaths = append(builderPaths, path)
		return nil, errors.New("build tool unavailable")
	}
	err := runWithUI(context.Background(), testConfigArgs(t, []string{firstPath}), &bytes.Buffer{}, &bytes.Buffer{}, func(name string, bus *event.Bus, options ...ui.Option) ui.App {
		names = append(names, name)
		buses = append(buses, bus)
		call := len(names)
		return &fakeUI{
			run: func(context.Context) error {
				if call == 1 {
					return bus.Publish(context.Background(), event.Event{Type: event.ProjectOpened, Payload: viewmodel.Project{Name: "second", Root: secondPath}})
				}
				return nil
			},
			close: func(context.Context) error { return nil },
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "first" || names[1] != "second" {
		t.Fatalf("opened project names = %#v", names)
	}
	if len(builderPaths) != 2 || builderPaths[0] != firstPath || builderPaths[1] != secondPath {
		t.Fatalf("builder project paths = %#v", builderPaths)
	}
	if buses[0] == buses[1] {
		t.Fatal("project sessions shared an event bus")
	}
	for _, bus := range buses {
		if err := bus.Publish(context.Background(), event.Event{Type: event.ActionRequested}); !errors.Is(err, event.ErrClosed) {
			t.Fatalf("project event bus was not closed: %v", err)
		}
	}
}

type fakeSpringRunner struct{ close func() }

func (*fakeSpringRunner) Run(context.Context, spring.RunConfig) error { return nil }
func (*fakeSpringRunner) Stop(context.Context) error                  { return nil }
func (*fakeSpringRunner) State() spring.RunState                      { return spring.Stopped }
func (r *fakeSpringRunner) Close(context.Context) error {
	r.close()
	return nil
}

type fakeUI struct {
	run   func(context.Context) error
	close func(context.Context) error
}

func (f *fakeUI) Run(ctx context.Context) error {
	return f.run(ctx)
}

func (f *fakeUI) Close(ctx context.Context) error {
	return f.close(ctx)
}

func TestParseArgsWait(t *testing.T) {
	options, err := parseArgs([]string{"--wait", "COMMIT_EDITMSG"}, io.Discard)
	if err != nil {
		t.Fatalf("parseArgs() error = %v", err)
	}
	if options.waitPath != "COMMIT_EDITMSG" {
		t.Fatalf("waitPath = %q", options.waitPath)
	}
	if options.projectPath != "." {
		t.Fatalf("projectPath = %q", options.projectPath)
	}
	options, err = parseArgs([]string{"."}, io.Discard)
	if err != nil {
		t.Fatalf("parseArgs() error = %v", err)
	}
	if options.waitPath != "" {
		t.Fatalf("waitPath = %q", options.waitPath)
	}
}

func TestStdinToTempFile(t *testing.T) {
	path, err := stdinToTempFile(strings.NewReader("piped content\n"))
	if err != nil {
		t.Fatalf("stdinToTempFile() error = %v", err)
	}
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read temporary file: %v", err)
	}
	if string(data) != "piped content\n" {
		t.Fatalf("temporary content = %q", data)
	}
	if _, err := stdinToTempFile(strings.NewReader("")); err == nil {
		t.Fatal("stdinToTempFile() should reject empty stdin")
	}
}
