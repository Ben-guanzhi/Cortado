package spring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"gide/internal/build"
)

const (
	StopGracePeriod = 5 * time.Second
	maxOutputLine   = 1 << 20
)

var (
	ErrAlreadyRunning = errors.New("Spring Boot application is already running")
	ErrNotRunning     = errors.New("Spring Boot application is not running")
)

type RunState uint8

const (
	Stopped RunState = iota
	Starting
	Running
	Stopping
	Failed
)

func (s RunState) String() string {
	switch s {
	case Starting:
		return "STARTING"
	case Running:
		return "RUNNING"
	case Stopping:
		return "STOPPING"
	case Failed:
		return "FAILED"
	default:
		return "STOPPED"
	}
}

type RunConfig struct {
	Name         string            `json:"name"`
	MainClass    string            `json:"mainClass"`
	Profiles     []string          `json:"profiles"`
	JVMArguments []string          `json:"jvmArguments"`
	Environment  map[string]string `json:"environment"`
}

type Runner interface {
	Run(ctx context.Context, config RunConfig) error
	Stop(ctx context.Context) error
	State() RunState
	Close(ctx context.Context) error
}

type processRunner struct {
	projectPath string
	executable  string
	baseArgs    []string
	output      func(string)
	stateChange func(RunState)
	gracePeriod time.Duration

	mu       sync.Mutex
	state    RunState
	cmd      *exec.Cmd
	started  chan struct{}
	done     chan struct{}
	stopping bool
}

func NewRunner(projectPath string, output func(string), stateChange func(RunState)) (Runner, error) {
	executable, err := build.ResolveMavenCommand(projectPath)
	if err != nil {
		return nil, err
	}
	return newProcessRunner(projectPath, executable, []string{"-B", "-Dstyle.color=never", "spring-boot:run"}, output, stateChange), nil
}

func newProcessRunner(projectPath, executable string, args []string, output func(string), stateChange func(RunState)) *processRunner {
	if output == nil {
		output = func(string) {}
	}
	if stateChange == nil {
		stateChange = func(RunState) {}
	}
	return &processRunner{
		projectPath: projectPath,
		executable:  executable,
		baseArgs:    append([]string(nil), args...),
		output:      output,
		stateChange: stateChange,
		gracePeriod: StopGracePeriod,
	}
}

func (r *processRunner) Run(ctx context.Context, config RunConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	config.normalize()
	if err := config.Validate(); err != nil {
		return err
	}
	args := append(append([]string(nil), r.baseArgs...), runArguments(config)...)
	cmd := exec.Command(r.executable, args...)
	cmd.Dir = r.projectPath
	cmd.Env = runEnvironment(config.Environment)
	writer := &outputWriter{writeLine: r.output}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := build.PrepareCommand(cmd, r.executable, args); err != nil {
		return err
	}
	build.NewProcessGroup(cmd)

	r.mu.Lock()
	if r.state == Starting || r.state == Running || r.state == Stopping {
		r.mu.Unlock()
		return ErrAlreadyRunning
	}
	done := make(chan struct{})
	started := make(chan struct{})
	r.cmd = cmd
	r.started = started
	r.done = done
	r.stopping = false
	r.state = Starting
	r.mu.Unlock()
	r.notify(Starting)
	r.output(fmt.Sprintf("Starting %s (%s)", config.Name, config.MainClass))
	devtools := hasDevtools(r.projectPath)
	if devtools {
		r.output("Spring Boot DevTools detected; hot reload is enabled.")
	}

	stopCancel := context.AfterFunc(ctx, func() { _ = r.stopInstance(context.Background(), done) })
	defer stopCancel()
	startErr := cmd.Start()
	if startErr == nil {
		startErr = build.AssignProcessGroup(cmd)
	}
	close(started)
	if startErr != nil {
		stopCancel()
		_ = build.TerminateProcessTree(cmd, true)
		if cmd.Process != nil {
			_ = cmd.Wait()
		}
		build.ReleaseProcessGroup(cmd)
		writer.Flush()
		r.finish(done, Failed)
		return fmt.Errorf("start Spring Boot application: %w", startErr)
	}
	r.mu.Lock()
	running := r.done == done && r.state == Starting
	if running {
		r.state = Running
	}
	r.mu.Unlock()
	if running {
		r.notify(Running)
	}

	watchCtx, cancelWatch := context.WithCancel(ctx)
	var hotReloadDone chan struct{}
	if devtools {
		hotReloadDone = watchClasses(watchCtx, filepath.Join(r.projectPath, "target", "classes"), r.output)
	}
	err := cmd.Wait()
	build.ReleaseProcessGroup(cmd)
	writer.Flush()
	cancelWatch()
	if hotReloadDone != nil {
		<-hotReloadDone
	}
	r.mu.Lock()
	stopping := r.stopping || ctx.Err() != nil
	r.mu.Unlock()
	state := Stopped
	if !stopping && err != nil {
		state = Failed
	}
	r.finish(done, state)
	if stopping {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Spring Boot application exited: %w", err)
	}
	return nil
}

func runArguments(config RunConfig) []string {
	args := []string{"-Dspring-boot.run.main-class=" + config.MainClass}
	if len(config.Profiles) > 0 {
		args = append(args, "-Dspring-boot.run.profiles="+strings.Join(config.Profiles, ","))
	}
	if len(config.JVMArguments) > 0 {
		args = append(args, "-Dspring-boot.run.jvmArguments="+strings.Join(config.JVMArguments, " "))
	}
	return args
}

func runEnvironment(overrides map[string]string) []string {
	environment := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			environment[key] = value
		}
	}
	for key, value := range overrides {
		environment[key] = value
	}
	keys := make([]string, 0, len(environment))
	for key := range environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+environment[key])
	}
	return result
}

func (r *processRunner) Stop(ctx context.Context) error {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done == nil {
		return nil
	}
	return r.stopInstance(ctx, done)
}

func (r *processRunner) stopInstance(ctx context.Context, done chan struct{}) error {
	r.mu.Lock()
	if r.done != done || (r.state != Starting && r.state != Running && r.state != Stopping) {
		r.mu.Unlock()
		return nil
	}
	cmd := r.cmd
	started := r.started
	owner := !r.stopping
	if owner {
		r.stopping = true
		r.state = Stopping
	}
	r.mu.Unlock()
	if !owner {
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.notify(Stopping)
	select {
	case <-started:
	case <-done:
		return nil
	}
	if err := ctx.Err(); err != nil {
		_ = build.TerminateProcessTree(cmd, true)
		return err
	}
	termErr := build.TerminateProcessTree(cmd, false)
	timer := time.NewTimer(r.gracePeriod)
	defer timer.Stop()
	select {
	case <-done:
		return termErr
	case <-ctx.Done():
		_ = build.TerminateProcessTree(cmd, true)
		return errors.Join(termErr, ctx.Err())
	case <-timer.C:
	}
	killErr := build.TerminateProcessTree(cmd, true)
	select {
	case <-done:
		return errors.Join(termErr, killErr)
	case <-ctx.Done():
		return errors.Join(termErr, killErr, ctx.Err())
	}
}

func (r *processRunner) State() RunState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *processRunner) Close(ctx context.Context) error {
	return r.Stop(ctx)
}

func (r *processRunner) finish(done chan struct{}, state RunState) {
	r.mu.Lock()
	if r.done == done {
		r.state = state
		r.cmd = nil
		r.started = nil
		r.done = nil
		r.stopping = false
		close(done)
	}
	r.mu.Unlock()
	r.notify(state)
}

func (r *processRunner) notify(state RunState) {
	r.stateChange(state)
}

func hasDevtools(projectPath string) bool {
	content, err := os.ReadFile(filepath.Join(projectPath, "pom.xml"))
	return err == nil && bytes.Contains(content, []byte("spring-boot-devtools"))
}

func watchClasses(ctx context.Context, classesPath string, output func(string)) chan struct{} {
	watcher, err := fsnotify.NewWatcher()
	done := make(chan struct{})
	if err != nil {
		output("DevTools hot reload watcher failed: " + err.Error())
		close(done)
		return done
	}
	go func() {
		defer close(done)
		defer watcher.Close()
		retry := time.NewTicker(time.Second)
		defer retry.Stop()
		var debounce *time.Timer
		var debounceC <-chan time.Time
		watching := false
		add := func() {
			if err := watcher.Add(classesPath); err == nil {
				watching = true
				retry.Stop()
			}
		}
		add()
		for {
			select {
			case <-ctx.Done():
				return
			case <-retry.C:
				if !watching {
					add()
				}
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
					continue
				}
				if debounce == nil {
					debounce = time.NewTimer(300 * time.Millisecond)
				} else {
					if !debounce.Stop() {
						select {
						case <-debounce.C:
						default:
						}
					}
					debounce.Reset(300 * time.Millisecond)
				}
				debounceC = debounce.C
			case <-debounceC:
				output("target/classes changed; Spring Boot DevTools will restart the application.")
				debounceC = nil
			case err, ok := <-watcher.Errors:
				if ok {
					output("DevTools hot reload watcher: " + err.Error())
				}
			}
		}
	}()
	return done
}

type outputWriter struct {
	mu        sync.Mutex
	pending   []byte
	writeLine func(string)
}

func (w *outputWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	w.pending = append(w.pending, data...)
	var lines []string
	for {
		index := bytes.IndexByte(w.pending, '\n')
		if index < 0 {
			break
		}
		lines = append(lines, strings.TrimSuffix(string(w.pending[:index]), "\r"))
		w.pending = w.pending[index+1:]
	}
	if len(w.pending) > maxOutputLine {
		lines = append(lines, "[output line exceeded 1 MiB and was truncated]")
		w.pending = nil
	}
	w.mu.Unlock()
	for _, line := range lines {
		w.writeLine(line)
	}
	return len(data), nil
}

func (w *outputWriter) Flush() {
	w.mu.Lock()
	line := strings.TrimSpace(string(w.pending))
	w.pending = nil
	w.mu.Unlock()
	if line != "" {
		w.writeLine(line)
	}
}

var _ Runner = (*processRunner)(nil)
var _ io.Writer = (*outputWriter)(nil)
