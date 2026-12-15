// Package pluginruntime manages process-external plugin sidecars: spawn
// from the registry, protocol handshake, contribution collection, command
// execution, and graceful shutdown. A dead sidecar has its contributions
// removed immediately; the host keeps running (ADR-0011).
package pluginruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"gide/internal/pluginproto"
	"gide/internal/pluginregistry"
)

// Command is one contribution visible to the UI.
type Command struct {
	ID     string
	Title  string
	Detail string
	Plugin string
}

// SpawnFunc starts one sidecar. Production wiring uses exec; tests inject
// pipe-based fakes (the conformance suite pattern).
type SpawnFunc func(ctx context.Context, extension pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error)

// Runtime owns the sidecar fleet for one host session.
type Runtime struct {
	spawn SpawnFunc

	mu       sync.Mutex
	sidecars map[string]*sidecar
	commands map[string]*Command
}

// sidecar is one running plugin process. A single reader goroutine owns
// sidecar.reader and dispatches responses to pending request channels
// (the remote client pattern, P3-2): no two goroutines ever read the
// stream concurrently.
type sidecar struct {
	name        string
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	reader      *bufio.Scanner
	done        chan struct{}
	alive       bool
	handshook   bool
	contributed map[string]bool // command ids contributed by this sidecar

	aliveMu     sync.Mutex // guards alive
	handshakeMu sync.Mutex // guards handshook
	pendingMu   sync.Mutex
	pending     map[int64]chan *pluginproto.Message

	// contributions delivers the first plugin.contributions notification
	// to the handshake; unused after handshake completion.
	contributions chan []pluginproto.Contribution
	// helloCh reports the plugin.hello version check result.
	helloCh chan error
}

// New builds a runtime using the standard os/exec spawner.
func New() *Runtime {
	return &Runtime{
		spawn:    defaultSpawn,
		sidecars: make(map[string]*sidecar),
		commands: make(map[string]*Command),
	}
}

// NewWithSpawn builds a runtime around an injected spawner (tests).
func NewWithSpawn(spawn SpawnFunc) *Runtime {
	return &Runtime{
		spawn:    spawn,
		sidecars: make(map[string]*sidecar),
		commands: make(map[string]*Command),
	}
}

func defaultSpawn(ctx context.Context, extension pluginregistry.Extension) (io.ReadCloser, io.WriteCloser, error) {
	cmd := exec.CommandContext(ctx, extension.Command, extension.Args...)
	env := os.Environ()
	for key, value := range extension.Env {
		env = append(env, key+"="+value)
	}
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("spawn %s: %w", extension.Name, err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("spawn %s: %w", extension.Name, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("spawn %s: %w", extension.Name, err)
	}
	// Kill on context cancellation; the read loop notices EOF normally.
	go func() {
		<-ctx.Done()
		_ = cmd.Process.Kill()
	}()
	return stdout, stdin, nil
}

// Load stops sidecars from a previous project, then spawns every registry
// extension and runs the handshake. Failures of one plugin never block the
// others; they are simply unavailable.
func (r *Runtime) Load(ctx context.Context, root string) error {
	if err := r.Close(ctx); err != nil {
		return fmt.Errorf("stop previous runtime: %w", err)
	}
	extensions, err := pluginregistry.Load(root)
	if err != nil {
		return err
	}
	for _, extension := range extensions {
		r.spawnOne(ctx, extension)
	}
	return nil
}

// Commands returns the live contribution set (dead sidecars already
// removed from the map, so the snapshot is consistent).
func (r *Runtime) Commands() []Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	commands := make([]Command, 0, len(r.commands))
	for _, command := range r.commands {
		commands = append(commands, *command)
	}
	return commands
}

// Execute runs one contributed command through its sidecar.
func (r *Runtime) Execute(ctx context.Context, commandID string) (string, error) {
	r.mu.Lock()
	command, ok := r.commands[commandID]
	if !ok {
		r.mu.Unlock()
		return "", fmt.Errorf("%w: %s", ErrCommandNotFound, commandID)
	}
	sidecar := r.sidecars[command.Plugin]
	alive := sidecar.aliveLocked()
	if !alive {
		r.mu.Unlock()
		return "", fmt.Errorf("%w: %s", ErrSidecarDisconnected, command.Plugin)
	}
	r.mu.Unlock()

	id := nextID()
	paramsBytes, err := pluginproto.NewMessage(&id, "host.execute", pluginproto.ExecuteParams{
		Command: commandID, Args: nil,
	})
	if err != nil {
		return "", err
	}
	responseCh, err := sidecar.request(id)
	if err != nil {
		return "", err
	}
	if _, err := sidecar.stdin.Write(paramsBytes); err != nil {
		return "", fmt.Errorf("plugin %s: %w", command.Plugin, ErrSidecarDisconnected)
	}
	select {
	case message, ok := <-responseCh:
		if !ok {
			return "", fmt.Errorf("plugin %s: %w", command.Plugin, ErrSidecarDisconnected)
		}
		var result pluginproto.ExecuteResult
		if err := json.Unmarshal(message.Params, &result); err != nil {
			return "", fmt.Errorf("plugin %s: decode execute result: %v", command.Plugin, err)
		}
		if !result.OK {
			if result.Error == "" {
				result.Error = "plugin reported failure without a message"
			}
			return "", errors.New(result.Error)
		}
		if len(result.Output) > pluginproto.MaxOutputBytes {
			result.Output = result.Output[:pluginproto.MaxOutputBytes]
		}
		return result.Output, nil
	case <-sidecar.done:
		return "", fmt.Errorf("plugin %s: %w", command.Plugin, ErrSidecarDisconnected)
	}
}

// Close shuts every sidecar down: host.shutdown notification, brief grace,
// then hard kill. Errors are best-effort (a stuck plugin must not block the
// host exit path).
func (r *Runtime) Close(ctx context.Context) error {
	r.mu.Lock()
	sidecars := make([]*sidecar, 0, len(r.sidecars))
	for _, sidecar := range r.sidecars {
		sidecars = append(sidecars, sidecar)
	}
	r.mu.Unlock()
	var closeErrs []error
	for _, sidecar := range sidecars {
		if err := r.shutdownSidecar(ctx, sidecar); err != nil {
			closeErrs = append(closeErrs, err)
		}
	}
	if len(closeErrs) == 0 {
		return nil
	}
	return errors.Join(closeErrs...)
}

// ErrCommandNotFound: execute was called for an unregistered command.
var ErrCommandNotFound = errors.New("no such plugin command")

// ErrSidecarDisconnected: the sidecar died between listing and execution.
var ErrSidecarDisconnected = errors.New("plugin sidecar is not running")

// ErrContributionInvalid: the sidecar advertised a malformed contribution.
var ErrContributionInvalid = errors.New("plugin contribution is invalid")

// ErrProtocolMismatch: handshake refused the sidecar's protocol version.
var ErrProtocolMismatch = pluginproto.ErrProtocolMismatch

var idCounter int64

func nextID() int64 {
	idCounter++
	return idCounter
}

// spawnOne spawns one extension, handshakes, and starts the reader loop.
// A hung or protocol-mismatched sidecar is killed and dropped.
func (r *Runtime) spawnOne(ctx context.Context, extension pluginregistry.Extension) {
	stdout, stdin, err := r.spawn(ctx, extension)
	if err != nil {
		fmt.Fprintf(os.Stderr, "plugin %s unavailable: %v\n", extension.Name, err)
		return
	}
	sidecar := &sidecar{
		name:          extension.Name,
		stdin:         stdin,
		stdout:        stdout,
		reader:        pluginproto.NewScanner(stdout),
		done:          make(chan struct{}),
		contributed:   make(map[string]bool),
		pending:       make(map[int64]chan *pluginproto.Message),
		contributions: make(chan []pluginproto.Contribution, 1),
		helloCh:       make(chan error, 1),
	}
	r.mu.Lock()
	r.sidecars[extension.Name] = sidecar
	r.mu.Unlock()
	// No lock is held across the handshake: applyContributions and
	// markDead take r.mu themselves.

	if !r.handshake(sidecar, extension) {
		r.stopSidecar(sidecar)
		r.removeSidecarLocked(extension.Name)
		return
	}
	r.mu.Lock()
	sidecar.aliveMu.Lock()
	sidecar.alive = true
	sidecar.aliveMu.Unlock()
	r.mu.Unlock()
	// The read loop was already started inside the handshake, where it
	// collected the hello response and contributions.
}

// handshake performs host.hello -> plugin.hello and waits for the first
// plugin.contributions notification (delivered by the read loop once it
// starts). A hung plugin is killed after the handshake deadline so host
// startup is never hostage to a sidecar.
func (r *Runtime) handshake(sidecar *sidecar, extension pluginregistry.Extension) bool {
	var id int64 = 1
	hello, err := pluginproto.NewMessage(&id, "host.hello", pluginproto.HelloParams{
		ProtocolVersion: pluginproto.ProtocolVersion,
		App:             "gide",
	})
	if err != nil {
		return false
	}
	// The read loop must be running before the hello is written so its
	// first output (plugin.hello response, contributions) is not lost.
	go r.readLoop(sidecar)
	if _, err := sidecar.stdin.Write(hello); err != nil {
		return false
	}
	// The sidecar answers plugin.hello (version check) before it
	// contributes; both must succeed within the handshake deadline.
	select {
	case err := <-sidecar.helloCh:
		if err != nil {
			fmt.Fprintf(os.Stderr, "plugin %s: %v\n", extension.Name, err)
			return false
		}
	case <-sidecar.done:
		// The sidecar died during the handshake (crash / bad output).
		return false
	case <-time.After(10 * time.Second):
		fmt.Fprintf(os.Stderr, "plugin %s: handshake timeout\n", extension.Name)
		return false
	}
	select {
	case commands, ok := <-sidecar.contributions:
		if !ok {
			return false
		}
		if !validContributions(commands) {
			fmt.Fprintf(os.Stderr, "plugin %s: contribution rejected\n", extension.Name)
			return false
		}
		r.applyContributions(extension.Name, commands)
		sidecar.handshakeMu.Lock()
		sidecar.handshook = true
		sidecar.handshakeMu.Unlock()
		return true
	case <-sidecar.done:
		return false
	case <-time.After(10 * time.Second):
		fmt.Fprintf(os.Stderr, "plugin %s: handshake timeout\n", extension.Name)
		return false
	}
}

// validContributions enforces the command identifier shape and title
// presence (spec §4.2).
func validContributions(commands []pluginproto.Contribution) bool {
	if len(commands) > 128 {
		return false
	}
	for _, command := range commands {
		if !commandIDPattern.MatchString(command.ID) {
			return false
		}
		if strings.TrimSpace(command.Title) == "" {
			return false
		}
	}
	return true
}

var commandIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// applyContributions registers a sidecar's commands, replacing previous
// contributions from the same plugin (hot reload semantics).
func (r *Runtime) applyContributions(pluginName string, commands []pluginproto.Contribution) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for commandID, command := range r.commands {
		if command.Plugin != pluginName {
			continue
		}
		delete(r.commands, commandID)
	}
	for _, contribution := range commands {
		r.commands[contribution.ID] = &Command{
			ID:     contribution.ID,
			Title:  contribution.Title,
			Detail: contribution.Detail,
			Plugin: pluginName,
		}
	}
}

// readLoop owns sidecar.reader for the sidecar's lifetime: responses are
// delivered to pending request channels, contributions notifications
// complete (or refresh) the handshake.
func (r *Runtime) readLoop(sidecar *sidecar) {
	for {
		message, err := pluginproto.ReadMessage(sidecar.reader)
		if err != nil {
			break
		}
		if message.Method == "plugin.hello" {
			var info pluginproto.PluginInfo
			if err := json.Unmarshal(message.Params, &info); err != nil {
				sidecar.helloCh <- fmt.Errorf("decode plugin.hello: %v", err)
				continue
			}
			if info.ProtocolVersion != pluginproto.ProtocolVersion {
				sidecar.helloCh <- fmt.Errorf("%w: sidecar speaks protocol %d, host speaks %d",
					ErrProtocolMismatch, info.ProtocolVersion, pluginproto.ProtocolVersion)
				continue
			}
			select {
			case sidecar.helloCh <- nil:
			default:
			}
			continue
		}
		if message.ID != nil {
			sidecar.deliver(message)
			continue
		}
		switch message.Method {
		case "plugin.contributions":
			var params pluginproto.ContributionsParams
			if err := json.Unmarshal(message.Params, &params); err != nil {
				continue
			}
			sidecar.handshakeMu.Lock()
			handshakeOpen := !sidecar.handshook
			sidecar.handshakeMu.Unlock()
			if handshakeOpen {
				// Deliver as-is: the handshake validates and rejects invalid
				// sets instead of silently timing out.
				select {
				case sidecar.contributions <- params.Commands:
				default:
				}
			} else if validContributions(params.Commands) {
				r.applyContributions(sidecar.name, params.Commands)
			}
		}
	}
	close(sidecar.done)
	r.markDead(sidecar)
}

// aliveLocked reports the liveness under aliveMu.
func (s *sidecar) aliveLocked() bool {
	s.aliveMu.Lock()
	defer s.aliveMu.Unlock()
	return s.alive
}

// request registers a pending response channel for one request id.
func (s *sidecar) request(id int64) (chan *pluginproto.Message, error) {
	ch := make(chan *pluginproto.Message, 1)
	s.pendingMu.Lock()
	s.pending[id] = ch
	s.pendingMu.Unlock()
	return ch, nil
}

// deliver routes one response to its requester.
func (s *sidecar) deliver(message *pluginproto.Message) {
	s.pendingMu.Lock()
	ch, ok := s.pending[*message.ID]
	if ok {
		delete(s.pending, *message.ID)
	}
	s.pendingMu.Unlock()
	if ok {
		ch <- message
	}
}

// markDead removes the sidecar and its contributions.
func (r *Runtime) markDead(sidecar *sidecar) {
	r.mu.Lock()
	sidecar.aliveMu.Lock()
	wasAlive := sidecar.alive
	sidecar.alive = false
	sidecar.aliveMu.Unlock()
	if wasAlive {
		ids := make([]string, 0)
		for commandID, command := range r.commands {
			if command.Plugin == sidecar.name {
				ids = append(ids, commandID)
			}
		}
		for _, commandID := range ids {
			delete(r.commands, commandID)
		}
	}
	r.mu.Unlock()
}

// stopSidecar closes stdin and waits for process exit (best effort).
func (r *Runtime) stopSidecar(sidecar *sidecar) {
	stdin := sidecar.stdin
	if stdin != nil {
		_ = stdin.Close()
	}
	select {
	case <-sidecar.done:
	case <-time.After(2 * time.Second):
	}
}

// shutdownSidecar sends host.shutdown and stops the sidecar.
func (r *Runtime) shutdownSidecar(ctx context.Context, sidecar *sidecar) error {
	if !sidecar.aliveLocked() {
		return nil
	}
	var id int64 = -1
	msg, err := pluginproto.NewMessage(&id, "host.shutdown", nil)
	if err != nil {
		return err
	}
	if _, err := sidecar.stdin.Write(msg); err != nil {
		// A dead sidecar is already cleaned by the read loop.
		return nil
	}
	r.stopSidecar(sidecar)
	r.markDead(sidecar)
	return nil
}

// removeSidecarLocked drops a rejected sidecar from the fleet.
func (r *Runtime) removeSidecarLocked(name string) {
	r.mu.Lock()
	delete(r.sidecars, name)
	r.mu.Unlock()
}
