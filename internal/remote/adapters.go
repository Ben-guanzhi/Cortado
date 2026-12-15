package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"go.lsp.dev/protocol"

	"gide/internal/git"
	"gide/internal/lsp"
	"gide/internal/remoteproto"
	"gide/internal/ui"
	editorui "gide/internal/ui/editor"
)

// ErrUnsupported reports a git.Service method the protocol v0.1 whitelist
// does not cover yet (push/pull). Panels degrade with a notice instead of a
// protocol error (spec §5: v0.1 covers status/stage/commit/history/stash/
// worktree).
var ErrUnsupported = errors.New("operation not supported by the remote protocol yet")

// NewGitService adapts the client to git.Service: every call is one
// protocol round trip; progress notifications are forwarded to progress.
func NewGitService(client *Client, progress func(git.OperationProgress)) git.Service {
	if progress != nil {
		client.OnNotification(remoteproto.NotificationGitProgress, func(message remoteproto.Message) {
			var p struct {
				Operation string `json:"operation"`
				Message   string `json:"message"`
			}
			if err := json.Unmarshal(message.Params, &p); err != nil {
				return
			}
			progress(git.OperationProgress{Operation: p.Operation, Message: p.Message})
		})
	}
	return &gitService{client: client}
}

type gitService struct {
	client *Client
}

func (s *gitService) Init(context.Context, string) error { return nil }

func (s *gitService) Status(ctx context.Context, _ string) (git.RepositoryStatus, error) {
	var result struct {
		Branch string `json:"branch"`
		Ahead  int    `json:"ahead"`
		Behind int    `json:"behind"`
		Files  []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"files"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.status", nil, &result, "status"); err != nil {
		return git.RepositoryStatus{}, err
	}
	status := git.RepositoryStatus{Branch: result.Branch, Ahead: result.Ahead, Behind: result.Behind}
	for _, file := range result.Files {
		status.Files = append(status.Files, git.FileChange{Path: file.Path, Kind: changeKind(file.Kind)})
	}
	return status, nil
}

func (s *gitService) Stage(ctx context.Context, _ string, paths ...string) error {
	return s.client.CallErr(ctx, "remote.git.stage", map[string]any{"paths": paths})
}

func (s *gitService) Commit(ctx context.Context, _ string, options git.CommitOptions) (plumbing.Hash, error) {
	params := map[string]any{"message": options.Message}
	if options.Author.Name != "" || options.Author.Email != "" {
		params["author"] = map[string]string{"name": options.Author.Name, "email": options.Author.Email}
	}
	var result struct {
		Hash string `json:"hash"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.commit", params, &result, "commit"); err != nil {
		return plumbing.ZeroHash, err
	}
	return plumbing.NewHash(result.Hash), nil
}

func (s *gitService) Push(context.Context, string, string) error { return ErrUnsupported }
func (s *gitService) Pull(context.Context, string, string) error { return ErrUnsupported }

func (s *gitService) Checkout(ctx context.Context, _ string, branch string, create bool) error {
	return s.client.CallErr(ctx, "remote.git.checkout", map[string]any{"branch": branch, "create": create})
}

func (s *gitService) Branches(ctx context.Context, _ string, includeRemote bool) ([]git.BranchInfo, error) {
	var result struct {
		Branches []struct {
			Name    string `json:"name"`
			Remote  string `json:"remote"`
			Current bool   `json:"current"`
		} `json:"branches"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.branches", map[string]bool{"remote": includeRemote}, &result, "branches"); err != nil {
		return nil, err
	}
	branches := make([]git.BranchInfo, 0, len(result.Branches))
	for _, branch := range result.Branches {
		branches = append(branches, git.BranchInfo{Name: branch.Name, Remote: branch.Remote, Current: branch.Current})
	}
	return branches, nil
}

func (s *gitService) Log(ctx context.Context, _ string, limit int) ([]git.CommitInfo, error) {
	var result struct {
		Commits []struct {
			Hash    string `json:"hash"`
			Author  string `json:"author"`
			Message string `json:"message"`
			Time    string `json:"time"`
		} `json:"commits"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.log", map[string]int{"limit": limit}, &result, "log"); err != nil {
		return nil, err
	}
	commits := make([]git.CommitInfo, 0, len(result.Commits))
	for _, commit := range result.Commits {
		when, err := time.Parse(time.RFC3339, commit.Time)
		if err != nil {
			return nil, fmt.Errorf("decode commit time %q: %w", commit.Time, err)
		}
		commits = append(commits, git.CommitInfo{Hash: plumbing.NewHash(commit.Hash), Author: commit.Author, Message: commit.Message, Time: when})
	}
	return commits, nil
}

func (s *gitService) Stashes(ctx context.Context, _ string) ([]git.StashInfo, error) {
	var result struct {
		Stashes []struct {
			Index   int    `json:"index"`
			Hash    string `json:"hash"`
			Message string `json:"message"`
			Time    string `json:"time"`
		} `json:"stashes"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.stashes", nil, &result, "stashes"); err != nil {
		return nil, err
	}
	stashes := make([]git.StashInfo, 0, len(result.Stashes))
	for _, stash := range result.Stashes {
		when, err := time.Parse(time.RFC3339, stash.Time)
		if err != nil {
			return nil, fmt.Errorf("decode stash time %q: %w", stash.Time, err)
		}
		stashes = append(stashes, git.StashInfo{Index: stash.Index, Hash: stash.Hash, Message: stash.Message, Time: when})
	}
	return stashes, nil
}

func (s *gitService) Stash(ctx context.Context, _ string, opts git.StashOptions) (plumbing.Hash, error) {
	params := map[string]any{"untracked": opts.IncludeUntracked, "message": opts.Message}
	var result struct {
		Hash string `json:"hash"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.stash", params, &result, "stash"); err != nil {
		return plumbing.ZeroHash, err
	}
	return plumbing.NewHash(result.Hash), nil
}

func (s *gitService) StashApply(ctx context.Context, _ string, index int) error {
	return s.client.CallErr(ctx, "remote.git.stashApply", map[string]int{"index": index})
}

func (s *gitService) StashPop(ctx context.Context, _ string, index int) error {
	return s.client.CallErr(ctx, "remote.git.stashPop", map[string]int{"index": index})
}

func (s *gitService) StashDrop(ctx context.Context, _ string, index int) error {
	return s.client.CallErr(ctx, "remote.git.stashDrop", map[string]int{"index": index})
}

func (s *gitService) Worktrees(ctx context.Context, _ string) ([]git.WorktreeInfo, error) {
	var result struct {
		Worktrees []struct {
			Name     string `json:"name"`
			Path     string `json:"path"`
			Branch   string `json:"branch"`
			Detached bool   `json:"detached"`
		} `json:"worktrees"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.worktrees", nil, &result, "worktrees"); err != nil {
		return nil, err
	}
	worktrees := make([]git.WorktreeInfo, 0, len(result.Worktrees))
	for _, worktree := range result.Worktrees {
		worktrees = append(worktrees, git.WorktreeInfo{
			Name: worktree.Name, Path: worktree.Path, Branch: worktree.Branch, Detached: worktree.Detached,
		})
	}
	return worktrees, nil
}

func (s *gitService) AddWorktree(ctx context.Context, _ string, path string, opts git.WorktreeAddOptions) (git.WorktreeInfo, error) {
	params := map[string]any{"path": path, "branch": opts.Branch, "create": opts.CreateBranch}
	var result struct {
		Name     string `json:"name"`
		Path     string `json:"path"`
		Branch   string `json:"branch"`
		Detached bool   `json:"detached"`
	}
	if err := s.client.CallJSON(ctx, "remote.git.addWorktree", params, &result, "add worktree"); err != nil {
		return git.WorktreeInfo{}, err
	}
	return git.WorktreeInfo{Name: result.Name, Path: result.Path, Branch: result.Branch, Detached: result.Detached}, nil
}

func (s *gitService) RemoveWorktree(ctx context.Context, _ string, nameOrPath string, force bool) error {
	return s.client.CallErr(ctx, "remote.git.removeWorktree", map[string]any{"nameOrPath": nameOrPath, "force": force})
}

// NewLanguageServer adapts the client to ui.LanguageServer: every LSP method
// is one remote.lsp.* round trip; JDT-LS runs server-side (spec §1).
func NewLanguageServer(client *Client) ui.LanguageServer {
	server := &languageServer{client: client}
	client.OnNotification(remoteproto.NotificationLSPDiagnostics, func(message remoteproto.Message) {
		var p struct {
			URI         string                `json:"uri"`
			Diagnostics []protocol.Diagnostic `json:"diagnostics"`
		}
		if err := json.Unmarshal(message.Params, &p); err != nil {
			return
		}
		server.mu.Lock()
		server.diagnostics[protocol.DocumentURI(p.URI)] = p.Diagnostics
		server.mu.Unlock()
	})
	return server
}

type languageServer struct {
	client *Client

	mu            sync.Mutex
	state         lsp.ActivationState
	activationErr error
	diagnostics   map[protocol.DocumentURI][]protocol.Diagnostic
}

func (s *languageServer) Activate(ctx context.Context) error {
	var result struct {
		Java  bool   `json:"java"`
		State string `json:"state"`
		Error string `json:"error"`
	}
	if err := s.client.CallJSON(ctx, remoteproto.MethodLSPActivate, nil, &result, "activate"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = parseState(result.State)
	if result.Error != "" {
		s.activationErr = errors.New(result.Error)
		if s.state == lsp.NotChecked {
			s.state = lsp.Failed
		}
		return s.activationErr
	}
	if !result.Java {
		s.activationErr = nil
		return nil
	}
	return s.activationErr
}

func (s *languageServer) ActivationState() lsp.ActivationState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *languageServer) ActivationError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activationErr
}

func (s *languageServer) DidOpen(ctx context.Context, document lsp.Document) error {
	return s.client.CallErr(ctx, "remote.lsp.open", map[string]any{
		"uri":        string(document.URI),
		"languageId": document.LanguageID,
		"version":    document.Version,
		"text":       document.Text,
	})
}

func (s *languageServer) DidChangeContent(ctx context.Context, uri protocol.DocumentURI, version int32, changes []lsp.ContentChange) error {
	wire := make([]map[string]any, 0, len(changes))
	for _, change := range changes {
		entry := map[string]any{"text": change.Text}
		if change.Range != nil {
			entry["range"] = change.Range
			if change.RangeLength > 0 {
				entry["rangeLength"] = change.RangeLength
			}
		}
		wire = append(wire, entry)
	}
	return s.client.CallErr(ctx, "remote.lsp.change", map[string]any{
		"uri":     string(uri),
		"version": version,
		"changes": wire,
	})
}

func (s *languageServer) DidClose(ctx context.Context, uri protocol.DocumentURI) error {
	return s.client.CallErr(ctx, "remote.lsp.close", map[string]string{"uri": string(uri)})
}

func (s *languageServer) Completion(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
	params := map[string]any{
		"textDocument": map[string]string{"uri": string(uri)},
		"position":     position,
	}
	raw, err := s.client.CallRaw(ctx, remoteproto.MethodLSPRequest, map[string]any{
		"method": "textDocument/completion",
		"params": params,
	})
	if err != nil {
		return protocol.CompletionList{}, err
	}
	return lsp.DecodeCompletion(raw)
}

func (s *languageServer) Definition(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
	params := map[string]any{
		"textDocument": map[string]string{"uri": string(uri)},
		"position":     position,
	}
	raw, err := s.client.CallRaw(ctx, remoteproto.MethodLSPRequest, map[string]any{
		"method": "textDocument/definition",
		"params": params,
	})
	if err != nil {
		return nil, err
	}
	return lsp.DecodeDefinition(raw)
}

func (s *languageServer) WorkspaceSymbols(ctx context.Context, query string) ([]protocol.SymbolInformation, error) {
	raw, err := s.client.CallRaw(ctx, remoteproto.MethodLSPRequest, map[string]any{
		"method": "workspace/symbol",
		"params": map[string]string{"query": query},
	})
	if err != nil {
		return nil, err
	}
	var symbols []protocol.SymbolInformation
	if err := json.Unmarshal(raw, &symbols); err != nil {
		return nil, err
	}
	return symbols, nil
}

func (s *languageServer) Diagnostics(uri protocol.DocumentURI) []protocol.Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.diagnostics[uri]
}

func (s *languageServer) Close(context.Context) error { return nil }

// NewFileAccess adapts the client to editor file I/O (remote.file.*).
func NewFileAccess(client *Client) editorui.FileAccess {
	return &fileAccess{client: client}
}

type fileAccess struct {
	client *Client
}

func (f *fileAccess) Read(ctx context.Context, path string) ([]byte, error) {
	raw, err := f.client.CallRaw(ctx, remoteproto.MethodFileRead, map[string]string{"path": path})
	if err != nil {
		return nil, err
	}
	var result struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(result.Content)
}

func (f *fileAccess) Write(ctx context.Context, path string, content []byte) error {
	return f.client.CallErr(ctx, remoteproto.MethodFileWrite, map[string]string{
		"path":    path,
		"content": base64.StdEncoding.EncodeToString(content),
	})
}

func (f *fileAccess) Stat(ctx context.Context, path string) (editorui.FileInfo, error) {
	raw, err := f.client.CallRaw(ctx, remoteproto.MethodFileStat, map[string]string{"path": path})
	if err != nil {
		return editorui.FileInfo{}, err
	}
	var result struct {
		Exists *bool `json:"exists"`
		Dir    bool  `json:"dir"`
		Size   int64 `json:"size"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return editorui.FileInfo{}, err
	}
	info := editorui.FileInfo{Exists: result.Exists != nil && *result.Exists, IsDir: result.Dir, Size: result.Size}
	return info, nil
}

// NewFileLister adapts the client to ui.FileSource (Search Everywhere on a
// remote project walks the server-side tree via remote.file.list).
func NewFileLister(client *Client) ui.FileSource {
	return &fileLister{client: client}
}

type fileLister struct {
	client *Client
}

func (f *fileLister) List(ctx context.Context) ([]string, error) {
	raw, err := f.client.CallRaw(ctx, remoteproto.MethodFileList, map[string]string{"path": f.client.Root()})
	if err != nil {
		return nil, err
	}
	var result struct {
		Entries []struct {
			Path string `json:"path"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	files := make([]string, 0, len(result.Entries))
	for _, entry := range result.Entries {
		files = append(files, entry.Path)
	}
	return files, nil
}

// ---------- helpers ----------

func changeKind(kind string) git.ChangeKind {
	switch kind {
	case "staged":
		return git.Staged
	case "untracked":
		return git.Untracked
	case "deleted":
		return git.Deleted
	case "conflict":
		return git.Conflict
	default:
		return git.Modified
	}
}

func parseState(value string) lsp.ActivationState {
	switch value {
	case "checking-java":
		return lsp.CheckingJava
	case "starting":
		return lsp.Starting
	case "importing":
		return lsp.Importing
	case "activating-spring":
		return lsp.ActivatingSpring
	case "ready":
		return lsp.Ready
	case "failed":
		return lsp.Failed
	default:
		return lsp.NotChecked
	}
}

// CallJSON performs one request and decodes the result into target.
func (c *Client) CallJSON(ctx context.Context, method string, params any, target any, label string) error {
	raw, err := c.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("decode %s response: %w", label, err)
	}
	return nil
}

// CallErr performs one request that must return an empty result.
func (c *Client) CallErr(ctx context.Context, method string, params any) error {
	_, err := c.Call(ctx, method, params)
	return err
}

// CallRaw performs one request and returns the raw result body.
func (c *Client) CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.Call(ctx, method, params)
}
