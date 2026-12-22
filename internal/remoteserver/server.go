// Package remoteserver wires the gide-server endpoint (docs/spec/
// remote-protocol.md v0.1): file handlers behind the path sandbox, git
// handlers over the internal/git Service, and LSP handlers that keep the
// language server (JDT-LS) on the server side with transparent request
// forwarding.
package remoteserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
	"go.lsp.dev/protocol"

	"gide/internal/event"
	"gide/internal/git"
	"gide/internal/lsp"
	"gide/internal/remoteproto"
)

// skippedListDirs are pruned from remote.file.list output: build output and
// VCS internals never belong to a project's file surface.
var skippedListDirs = map[string]bool{
	".git": true, ".hg": true, "node_modules": true, "target": true,
	"build": true, "out": true, "dist": true, ".gradle": true,
	".idea": true, ".vscode": true, "vendor": true, "bin": true, "obj": true,
}

// maxListEntries bounds one listing so a pathological tree cannot produce an
// unbounded protocol message.
const maxListEntries = 100000

// lspActivationTimeout bounds server-side JDT-LS activation: the client
// polls activation state, so a slow server surfaces as a state, not a hang.
const lspActivationTimeout = 5 * time.Minute

// errNotJava marks projects without Java content; the language server is
// simply never started for them (on-demand mounting, P1-1).
var errNotJava = errors.New("project is not a Java project")

// Server bundles the handler state for one gide-server process: the project
// root, the shared output writer for server-originated notifications, the git
// Service, and the lazily activated language server.
type Server struct {
	root  string
	out   io.Writer
	proto *remoteproto.Server

	gitService git.Service

	lspMu    sync.Mutex
	lsp      lsp.JDTLSClient
	lspState lsp.ActivationState
	lspErr   error
	lspSet   bool // activation attempted (success, failure, or not-Java)

	bus     *event.Bus
	busWG   sync.WaitGroup
	busDone chan struct{}
}

// New builds the gide-server endpoint for root. out is the protocol writer
// used for server-originated notifications (git.progress, lsp.diagnostics).
func New(root string, out io.Writer) (*Server, error) {
	root = filepath.Clean(root)
	if stat, err := os.Stat(root); err != nil || !stat.IsDir() {
		return nil, fmt.Errorf("project root %q is not a directory", root)
	}
	s := &Server{root: root, out: out}
	s.gitService = git.NewService(s.handleGitProgress)
	s.bus = event.New(16)
	s.busDone = make(chan struct{})
	s.busWG.Add(1)
	go func() {
		defer s.busWG.Done()
		s.forwardBusEvents(context.Background())
	}()
	s.proto = &remoteproto.Server{
		Root:     root,
		Handlers: s.handlers(),
	}
	return s, nil
}

// Serve drives the protocol loop on the given stdio streams.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	return s.proto.Serve(ctx, in, out)
}

// Close stops the bus forwarders and the language server.
func (s *Server) Close(ctx context.Context) error {
	close(s.busDone)
	s.busWG.Wait()
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.bus.Close(closeCtx); err != nil {
		return err
	}
	s.lspMu.Lock()
	client := s.lsp
	s.lspMu.Unlock()
	if client != nil {
		return client.Close(ctx)
	}
	return nil
}

// handleGitProgress forwards git Service progress onto the event bus, from
// where forwardBusEvents pushes it as a remote.git.progress notification.
func (s *Server) handleGitProgress(progress git.OperationProgress) {
	if s.bus == nil {
		return
	}
	_ = s.bus.Publish(context.Background(), event.Event{Type: event.GitOperationProgress, Payload: progress})
}

// forwardBusEvents consumes git progress and diagnostics events and pushes
// them onto the protocol as notifications (spec §3).
func (s *Server) forwardBusEvents(ctx context.Context) {
	subscription, err := s.bus.Subscribe(ctx, event.GitOperationProgress, event.DiagnosticsUpdated)
	if err != nil {
		return
	}
	defer subscription.Unsubscribe()
	for {
		select {
		case <-s.busDone:
			return
		case <-ctx.Done():
			return
		case notification, ok := <-subscription.Events:
			if !ok {
				return
			}
			switch payload := notification.Payload.(type) {
			case git.OperationProgress:
				params, err := json.Marshal(map[string]string{
					"operation": payload.Operation,
					"message":   payload.Message,
				})
				if err == nil {
					_ = s.proto.NotifyNow(s.out, remoteproto.NotificationGitProgress, params)
				}
			case lsp.DiagnosticsUpdate:
				params, err := json.Marshal(map[string]any{
					"uri":         string(payload.URI),
					"diagnostics": payload.Diagnostics,
				})
				if err == nil {
					_ = s.proto.NotifyNow(s.out, remoteproto.NotificationLSPDiagnostics, params)
				}
			}
		}
	}
}

// handlers builds the v0.1 whitelist (spec §5). Unknown methods are rejected
// by Dispatch with -32601; the whitelist is the evolution mechanism.
func (s *Server) handlers() map[string]remoteproto.Handler {
	return map[string]remoteproto.Handler{
		remoteproto.MethodFileRead:          s.handleFileRead,
		remoteproto.MethodFileWrite:         s.handleFileWrite,
		remoteproto.MethodFileList:          s.handleFileList,
		remoteproto.MethodFileStat:          s.handleFileStat,
		remoteproto.MethodLSPRequest:        s.handleLSPRequest,
		remoteproto.MethodLSPActivate:       s.handleLSPActivate,
		remoteproto.MethodLSPOpen:           s.handleLSPOpen,
		remoteproto.MethodLSPChange:         s.handleLSPChange,
		remoteproto.MethodLSPClose:          s.handleLSPClose,
		remoteproto.MethodGitStatus:         s.handleGitStatus,
		remoteproto.MethodGitStage:          s.handleGitStage,
		remoteproto.MethodGitCommit:         s.handleGitCommit,
		remoteproto.MethodGitBranches:       s.handleGitBranches,
		remoteproto.MethodGitCheckout:       s.handleGitCheckout,
		remoteproto.MethodGitLog:            s.handleGitLog,
		remoteproto.MethodGitStashes:        s.handleGitStashes,
		remoteproto.MethodGitStash:          s.handleGitStash,
		remoteproto.MethodGitStashApply:     s.handleGitStashApply,
		remoteproto.MethodGitStashPop:       s.handleGitStashPop,
		remoteproto.MethodGitStashDrop:      s.handleGitStashDrop,
		remoteproto.MethodGitWorktrees:      s.handleGitWorktrees,
		remoteproto.MethodGitAddWorktree:    s.handleGitAddWorktree,
		remoteproto.MethodGitRemoveWorktree: s.handleGitRemoveWorktree,
	}
}

// ---------- file (spec §5) ----------

func (s *Server) handleFileRead(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "bad file.read params: %v", err)
	}
	target, err := remoteproto.ResolvePath(s.root, p.Path)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.ErrPathEscape, "%v", err)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.ErrNotFound, "read %s: %v", p.Path, err)
	}
	result, err := json.Marshal(map[string]string{"content": base64.StdEncoding.EncodeToString(content)})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleFileWrite(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "bad file.write params: %v", err)
	}
	target, err := remoteproto.ResolvePath(s.root, p.Path)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.ErrPathEscape, "%v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(p.Content)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "content is not valid base64: %v", err)
	}
	if err := os.WriteFile(target, decoded, 0o644); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInternalError, "write %s: %v", p.Path, err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleFileList(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "bad file.list params: %v", err)
	}
	target, err := remoteproto.ResolvePath(s.root, p.Path)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.ErrPathEscape, "%v", err)
	}
	entries := make([]map[string]any, 0, 64)
	walkErr := filepath.WalkDir(target, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if len(entries) >= maxListEntries {
			return filepath.SkipAll
		}
		if entry.IsDir() {
			if path != target && skippedListDirs[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		relative, relErr := filepath.Rel(s.root, path)
		if relErr != nil {
			relative = path
		}
		entries = append(entries, map[string]any{
			"path": filepath.ToSlash(relative),
			"dir":  false,
			"size": info.Size(),
			"mode": info.Mode().String(),
		})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, filepath.SkipAll) {
		return nil, remoteproto.NewError(remoteproto.CodeInternalError, "list %s: %v", p.Path, walkErr)
	}
	_ = p.Recursive // v0.1 always walks recursively (bounded by maxListEntries)
	result, err := json.Marshal(map[string]any{"entries": entries})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// handleFileStat reports file metadata for one path (protocol v0.1 minor
// addition): existence is reported explicitly so callers can distinguish
// "missing" from "missing permission".
func (s *Server) handleFileStat(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "bad file.stat params: %v", err)
	}
	target, err := remoteproto.ResolvePath(s.root, p.Path)
	if err != nil {
		return nil, remoteproto.NewError(remoteproto.ErrPathEscape, "%v", err)
	}
	info, statErr := os.Stat(target)
	result := map[string]any{"exists": statErr == nil, "dir": false, "size": int64(0)}
	if statErr == nil {
		result["dir"] = info.IsDir()
		result["size"] = info.Size()
	}
	return json.Marshal(result)
}

// ---------- lsp (spec §5) ----------

func (s *Server) handleLSPActivate(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	state, lspErr, java := s.lspActivation(ctx)
	response := map[string]any{"java": java, "state": stateString(state)}
	if lspErr != nil {
		response["error"] = lspErr.Error()
	}
	result, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// lspActivation lazily starts and activates the language server on first
// use (on-demand mounting, P1-1: only Java projects ever spawn JDT-LS).
// Concurrent callers share one activation.
func (s *Server) lspActivation(ctx context.Context) (lsp.ActivationState, error, bool) {
	s.lspMu.Lock()
	defer s.lspMu.Unlock()
	if s.lspSet {
		return s.lspState, s.lspErr, s.lsp != nil
	}
	s.lspSet = true
	javaProject, err := lsp.IsJavaProject(ctx, s.root)
	if err != nil {
		s.lspState = lsp.Failed
		s.lspErr = fmt.Errorf("detect Java project: %v", err)
		return s.lspState, s.lspErr, false
	}
	if !javaProject {
		s.lspErr = errNotJava
		return lsp.NotChecked, nil, false
	}
	s.lspState = lsp.CheckingJava
	client, clientErr := lsp.NewJDTLSClient(languageServerConfig(s.root), lsp.WithEventBus(s.bus))
	if clientErr != nil {
		s.lspState = lsp.Failed
		s.lspErr = clientErr
		return s.lspState, clientErr, true
	}
	activateCtx, cancel := context.WithTimeout(ctx, lspActivationTimeout)
	defer cancel()
	if activateErr := client.Activate(activateCtx); activateErr != nil {
		s.lspState = client.ActivationState()
		if s.lspState == lsp.NotChecked {
			s.lspState = lsp.Failed
		}
		s.lspErr = activateErr
		return s.lspState, activateErr, true
	}
	s.lsp = client
	s.lspState = client.ActivationState()
	if s.lspState == lsp.NotChecked {
		s.lspState = lsp.Failed
	}
	s.lspErr = client.ActivationError()
	return s.lspState, s.lspErr, true
}

func (s *Server) handleLSPRequest(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "bad lsp.request params: %v", err)
	}
	state, lspErr, java := s.lspActivation(ctx)
	if !java {
		return nil, remoteproto.NewError(remoteproto.ErrNotFound, "%v", errNotJava)
	}
	if lspErr != nil || state != lsp.Ready {
		return nil, remoteproto.NewError(remoteproto.CodeInternalError,
			"language server is not ready (state %s): %v", stateString(state), lspErr)
	}
	s.lspMu.Lock()
	client := s.lsp
	s.lspMu.Unlock()
	switch p.Method {
	case "textDocument/completion":
		var typed protocol.CompletionParams
		if err := json.Unmarshal(p.Params, &typed); err != nil {
			return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
		}
		list, err := client.Completion(ctx, typed.TextDocument.URI, typed.Position)
		if err != nil {
			return nil, err
		}
		result, mErr := json.Marshal(list)
		if mErr != nil {
			return nil, mErr
		}
		return result, nil
	case "textDocument/definition":
		var typed protocol.DefinitionParams
		if err := json.Unmarshal(p.Params, &typed); err != nil {
			return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
		}
		locations, err := client.Definition(ctx, typed.TextDocument.URI, typed.Position)
		if err != nil {
			return nil, err
		}
		result, mErr := json.Marshal(locations)
		if mErr != nil {
			return nil, mErr
		}
		return result, nil
	case "workspace/symbol":
		var typed protocol.WorkspaceSymbolParams
		if err := json.Unmarshal(p.Params, &typed); err != nil {
			return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
		}
		symbols, err := client.WorkspaceSymbols(ctx, typed.Query)
		if err != nil {
			return nil, err
		}
		result, mErr := json.Marshal(symbols)
		if mErr != nil {
			return nil, mErr
		}
		return result, nil
	default:
		return client.Request(ctx, p.Method, p.Params)
	}
}

func (s *Server) handleLSPOpen(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		URI      string `json:"uri"`
		Language string `json:"languageId"`
		Version  int32  `json:"version"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	client, err := s.requireReady(ctx)
	if err != nil {
		return nil, err
	}
	if err := client.DidOpen(ctx, lsp.Document{
		URI: protocol.DocumentURI(p.URI), LanguageID: p.Language, Version: p.Version, Text: p.Text,
	}); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleLSPChange(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		URI     string               `json:"uri"`
		Version int32                `json:"version"`
		Changes []protocolTextChange `json:"changes"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	client, err := s.requireReady(ctx)
	if err != nil {
		return nil, err
	}
	changes := make([]lsp.ContentChange, 0, len(p.Changes))
	for _, change := range p.Changes {
		contentChange := lsp.ContentChange{Text: change.Text}
		if change.Range != nil {
			contentChange.Range = change.Range
		}
		if change.RangeLength != nil {
			contentChange.RangeLength = *change.RangeLength
		}
		changes = append(changes, contentChange)
	}
	if err := client.DidChangeContent(ctx, protocol.DocumentURI(p.URI), p.Version, changes); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleLSPClose(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	client, err := s.requireReady(ctx)
	if err != nil {
		return nil, err
	}
	if err := client.DidClose(ctx, protocol.DocumentURI(p.URI)); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// requireReady ensures the language server is activated and ready; document
// sync on a non-Java project or before activation is a protocol misuse.
func (s *Server) requireReady(ctx context.Context) (lsp.JDTLSClient, error) {
	state, lspErr, java := s.lspActivation(ctx)
	if !java {
		return nil, remoteproto.NewError(remoteproto.ErrNotFound, "%v", errNotJava)
	}
	if lspErr != nil || state != lsp.Ready {
		return nil, remoteproto.NewError(remoteproto.CodeInternalError,
			"language server is not ready (state %s): %v", stateString(state), lspErr)
	}
	s.lspMu.Lock()
	client := s.lsp
	s.lspMu.Unlock()
	if client == nil {
		return nil, remoteproto.NewError(remoteproto.CodeInternalError, "language server is not running")
	}
	return client, nil
}

// protocolTextChange mirrors lsp.ContentChange on the wire.
type protocolTextChange struct {
	Range       *protocol.Range `json:"range,omitempty"`
	RangeLength *uint32         `json:"rangeLength,omitempty"`
	Text        string          `json:"text"`
}

// languageServerConfig mirrors the desktop client: env-driven JDT-LS
// resolution, workspace = server project root. Java stays on the server
// machine (spec §1: JDT-LS runs server-side, zero client Java).
func languageServerConfig(projectPath string) lsp.JDTLSConfig {
	javaPath := os.Getenv("JAVA_HOME")
	if javaPath != "" {
		javaPath = filepath.Join(javaPath, "bin", "java")
		if runtime.GOOS == "windows" {
			javaPath += ".exe"
		}
	} else {
		javaPath = "java"
	}
	config := lsp.JDTLSConfig{
		JavaPath:       javaPath,
		Workspace:      projectPath,
		SpringBootVSIX: os.Getenv("GIDE_SPRING_BOOT_VSIX"),
		SpringBootJar:  os.Getenv("GIDE_SPRING_BOOT_JAR"),
	}
	if home := os.Getenv("GIDE_JDTLS_HOME"); home != "" {
		config.JDTLSHome = home
	} else {
		config.Runtime = lsp.RuntimeResolver{}
	}
	return config
}

// ---------- git (spec §5) ----------

func (s *Server) handleGitStatus(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	status, err := s.gitService.Status(ctx, s.root)
	if err != nil {
		return nil, remoteGitError("status", err)
	}
	files := make([]map[string]string, 0, len(status.Files))
	for _, change := range status.Files {
		files = append(files, map[string]string{"path": change.Path, "kind": changeKindString(change.Kind)})
	}
	result, err := json.Marshal(map[string]any{
		"branch": status.Branch, "ahead": status.Ahead, "behind": status.Behind, "files": files,
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitStage(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	if err := s.gitService.Stage(ctx, s.root, p.Paths...); err != nil {
		return nil, remoteGitError("stage", err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleGitCommit(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Message string `json:"message"`
		Author  *struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"author"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	options := git.CommitOptions{Message: p.Message}
	if p.Author != nil {
		options.Author = object.Signature{Name: p.Author.Name, Email: p.Author.Email}
	}
	hash, err := s.gitService.Commit(ctx, s.root, options)
	if err != nil {
		return nil, remoteGitError("commit", err)
	}
	result, err := json.Marshal(map[string]string{"hash": hash.String()})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitBranches(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	branches, err := s.gitService.Branches(context.Background(), s.root, true)
	if err != nil {
		return nil, remoteGitError("branches", err)
	}
	list := make([]map[string]any, 0, len(branches))
	for _, branch := range branches {
		list = append(list, map[string]any{
			"name": branch.Name, "remote": branch.Remote, "current": branch.Current,
		})
	}
	result, err := json.Marshal(map[string]any{"branches": list})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitCheckout(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Branch string `json:"branch"`
		Create bool   `json:"create"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	if err := s.gitService.Checkout(ctx, s.root, p.Branch, p.Create); err != nil {
		return nil, remoteGitError("checkout", err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleGitLog(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(params, &p)
	commits, err := s.gitService.Log(ctx, s.root, p.Limit)
	if err != nil {
		return nil, remoteGitError("log", err)
	}
	list := make([]map[string]any, 0, len(commits))
	for _, commit := range commits {
		list = append(list, map[string]any{
			"hash":    commit.Hash.String(),
			"author":  commit.Author,
			"message": commit.Message,
			"time":    commit.Time.Format(time.RFC3339),
		})
	}
	result, err := json.Marshal(map[string]any{"commits": list})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitStashes(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	stashes, err := s.gitService.Stashes(context.Background(), s.root)
	if err != nil {
		return nil, remoteGitError("stashes", err)
	}
	list := make([]map[string]any, 0, len(stashes))
	for _, stash := range stashes {
		list = append(list, map[string]any{
			"index": stash.Index, "hash": stash.Hash,
			"message": stash.Message, "time": stash.Time.Format(time.RFC3339),
		})
	}
	result, err := json.Marshal(map[string]any{"stashes": list})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitStash(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Paths     []string `json:"paths"`
		Untracked bool     `json:"untracked"`
		Message   string   `json:"message"`
		Author    *struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"author"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	if len(p.Paths) > 0 {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams,
			"stash by paths is not supported in protocol v0.1")
	}
	options := git.StashOptions{Message: p.Message, IncludeUntracked: p.Untracked}
	if p.Author != nil {
		options.Author = object.Signature{Name: p.Author.Name, Email: p.Author.Email}
	}
	hash, err := s.gitService.Stash(ctx, s.root, options)
	if err != nil {
		return nil, remoteGitError("stash", err)
	}
	result, err := json.Marshal(map[string]string{"hash": hash.String()})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitStashApply(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	index, err := stashIndex(params)
	if err != nil {
		return nil, err
	}
	if err := s.gitService.StashApply(ctx, s.root, index); err != nil {
		return nil, remoteGitError("stash apply", err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleGitStashPop(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	index, err := stashIndex(params)
	if err != nil {
		return nil, err
	}
	if err := s.gitService.StashPop(ctx, s.root, index); err != nil {
		return nil, remoteGitError("stash pop", err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleGitStashDrop(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	index, err := stashIndex(params)
	if err != nil {
		return nil, err
	}
	if err := s.gitService.StashDrop(ctx, s.root, index); err != nil {
		return nil, remoteGitError("stash drop", err)
	}
	return json.RawMessage(`{}`), nil
}

func (s *Server) handleGitWorktrees(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	worktrees, err := s.gitService.Worktrees(context.Background(), s.root)
	if err != nil {
		return nil, remoteGitError("worktrees", err)
	}
	list := make([]map[string]any, 0, len(worktrees))
	for _, worktree := range worktrees {
		list = append(list, map[string]any{
			"name": worktree.Name, "path": worktree.Path,
			"branch": worktree.Branch, "detached": worktree.Detached,
		})
	}
	result, err := json.Marshal(map[string]any{"worktrees": list})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitAddWorktree(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
		Create bool   `json:"create"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	worktreePath := filepath.Clean(p.Path)
	if worktreePath == "" || worktreePath == "." {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "worktree path is required")
	}
	if !filepath.IsAbs(worktreePath) {
		// Protocol paths are project-root relative (spec §7.1 convention);
		// a relative checkout path resolves against the project root.
		worktreePath = filepath.Join(s.root, worktreePath)
	}
	rootResolved := resolveExistingRoot(s.root)
	if worktreePath == rootResolved {
		// Checking out INTO the project root would clobber the server's
		// own working tree; git refuses equivalent misuse locally.
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams,
			"worktree path must not be the project root")
	}
	worktree, err := s.gitService.AddWorktree(ctx, s.root, worktreePath, git.WorktreeAddOptions{
		Branch: p.Branch, CreateBranch: p.Create,
	})
	if err != nil {
		return nil, remoteGitError("add worktree", err)
	}
	result, err := json.Marshal(map[string]any{
		"name": worktree.Name, "path": worktree.Path,
		"branch": worktree.Branch, "detached": worktree.Detached,
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) handleGitRemoveWorktree(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var p struct {
		NameOrPath string `json:"nameOrPath"`
		Force      bool   `json:"force"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	if strings.TrimSpace(p.NameOrPath) == "" {
		return nil, remoteproto.NewError(remoteproto.CodeInvalidParams, "worktree nameOrPath is required")
	}
	if err := s.gitService.RemoveWorktree(ctx, s.root, p.NameOrPath, p.Force); err != nil {
		return nil, remoteGitError("remove worktree", err)
	}
	return json.RawMessage(`{}`), nil
}

// resolveExistingRoot resolves root's symlinks when it exists, mirroring
// remoteproto.ResolvePath's root handling so the self-clobber check
// compares against the real project location.
func resolveExistingRoot(root string) string {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(root)
}

// remoteGitError maps a git Service failure onto a protocol error. Git
// failures are server-side facts reported as internal errors (spec §6: no
// shell is ever involved).
func remoteGitError(operation string, err error) error {
	return remoteproto.NewError(remoteproto.CodeInternalError, "git %s: %v", operation, err)
}

func stashIndex(params json.RawMessage) (int, error) {
	var p struct {
		Index int `json:"index"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return 0, remoteproto.NewError(remoteproto.CodeInvalidParams, "%v", err)
	}
	return p.Index, nil
}

// ---------- shared shapes ----------

func changeKindString(kind git.ChangeKind) string {
	switch kind {
	case git.Staged:
		return "staged"
	case git.Untracked:
		return "untracked"
	case git.Deleted:
		return "deleted"
	case git.Conflict:
		return "conflict"
	default:
		return "modified"
	}
}

func stateString(state lsp.ActivationState) string {
	switch state {
	case lsp.CheckingJava:
		return "checking-java"
	case lsp.Starting:
		return "starting"
	case lsp.Importing:
		return "importing"
	case lsp.ActivatingSpring:
		return "activating-spring"
	case lsp.Ready:
		return "ready"
	case lsp.Failed:
		return "failed"
	default:
		return "not-checked"
	}
}
