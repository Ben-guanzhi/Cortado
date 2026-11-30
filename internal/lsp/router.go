package lsp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

var ErrNoRoute = errors.New("no language server for file")

type RouteConfig struct {
	Extensions []string
	Client     Client
	Command    CommandConfig
	Initialize protocol.InitializeParams
}

type route struct {
	extensions map[string]struct{}
	client     Client
	command    CommandConfig
	initialize protocol.InitializeParams
}

type Router struct {
	mu     sync.RWMutex
	routes []route
}

func NewRouter(configs ...RouteConfig) (*Router, error) {
	router := &Router{}
	extensions := make(map[string]struct{})
	for _, config := range configs {
		if config.Client == nil {
			return nil, errors.New("language server route requires a client")
		}
		if len(config.Extensions) == 0 {
			return nil, errors.New("language server route requires file extensions")
		}
		entry := route{
			extensions: make(map[string]struct{}, len(config.Extensions)),
			client:     config.Client,
			command:    config.Command,
			initialize: config.Initialize,
		}
		for _, extension := range config.Extensions {
			extension = strings.ToLower(strings.TrimSpace(extension))
			if !strings.HasPrefix(extension, ".") {
				extension = "." + extension
			}
			if extension == "." {
				return nil, errors.New("language server route has an empty extension")
			}
			if _, exists := extensions[extension]; exists {
				return nil, fmt.Errorf("duplicate language server route for %s", extension)
			}
			extensions[extension] = struct{}{}
			entry.extensions[extension] = struct{}{}
		}
		router.routes = append(router.routes, entry)
	}
	return router, nil
}

func InitializeParamsForRoot(root string) (protocol.InitializeParams, error) {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return protocol.InitializeParams{}, err
	}
	rootURI := protocol.DocumentURI(uri.File(absoluteRoot))
	return protocol.InitializeParams{
		RootURI: rootURI,
		ClientInfo: &protocol.ClientInfo{
			Name:    "GoIDE",
			Version: "dev",
		},
		Capabilities: protocol.ClientCapabilities{
			Workspace: &protocol.WorkspaceClientCapabilities{
				DidChangeConfiguration: &protocol.DidChangeConfigurationWorkspaceClientCapabilities{},
				WorkspaceFolders:       true,
				Configuration:          true,
				Symbol:                 &protocol.WorkspaceSymbolClientCapabilities{},
			},
			Window: &protocol.WindowClientCapabilities{WorkDoneProgress: true},
			TextDocument: &protocol.TextDocumentClientCapabilities{
				Synchronization: &protocol.TextDocumentSyncClientCapabilities{
					DynamicRegistration: false,
					WillSave:            false,
					WillSaveWaitUntil:   false,
					DidSave:             true,
				},
				Completion:         &protocol.CompletionTextDocumentClientCapabilities{},
				Definition:         &protocol.DefinitionTextDocumentClientCapabilities{},
				PublishDiagnostics: &protocol.PublishDiagnosticsClientCapabilities{VersionSupport: true},
			},
		},
		WorkspaceFolders: []protocol.WorkspaceFolder{{
			URI:  string(rootURI),
			Name: filepath.Base(absoluteRoot),
		}},
	}, nil
}

func (r *Router) Start(ctx context.Context) error {
	started := make([]Client, 0, len(r.routes))
	for _, entry := range r.routes {
		if err := entry.client.Start(ctx, entry.command); err != nil {
			return errors.Join(err, closeClients(ctx, started))
		}
		started = append(started, entry.client)
		if err := entry.client.Initialize(ctx, entry.initialize); err != nil {
			return errors.Join(err, closeClients(ctx, started))
		}
	}
	return nil
}

func (r *Router) DidOpen(ctx context.Context, document Document) error {
	client, err := r.ClientFor(document.URI)
	if err != nil {
		return err
	}
	return client.DidOpen(ctx, document)
}

func (r *Router) DidChange(ctx context.Context, params protocol.DidChangeTextDocumentParams) error {
	client, err := r.ClientFor(params.TextDocument.URI)
	if err != nil {
		return err
	}
	return client.DidChange(ctx, params)
}

func (r *Router) DidChangeContent(ctx context.Context, uri protocol.DocumentURI, version int32, changes []ContentChange) error {
	client, err := r.ClientFor(uri)
	if err != nil {
		return err
	}
	return client.DidChangeContent(ctx, uri, version, changes)
}

func (r *Router) DidChangeConfiguration(ctx context.Context, params protocol.DidChangeConfigurationParams) error {
	var result error
	for _, entry := range r.routes {
		result = errors.Join(result, entry.client.DidChangeConfiguration(ctx, params))
	}
	return result
}

func (r *Router) DidClose(ctx context.Context, uri protocol.DocumentURI) error {
	client, err := r.ClientFor(uri)
	if err != nil {
		return err
	}
	return client.DidClose(ctx, uri)
}

func (r *Router) Completion(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
	client, err := r.ClientFor(uri)
	if err != nil {
		return protocol.CompletionList{}, err
	}
	return client.Completion(ctx, uri, position)
}

func (r *Router) Definition(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
	client, err := r.ClientFor(uri)
	if err != nil {
		return nil, err
	}
	return client.Definition(ctx, uri, position)
}

func (r *Router) Diagnostics(uri protocol.DocumentURI) []protocol.Diagnostic {
	client, err := r.ClientFor(uri)
	if err != nil {
		return nil
	}
	return client.Diagnostics(uri)
}

func (r *Router) ClientFor(documentURI protocol.DocumentURI) (Client, error) {
	parsed, err := url.Parse(string(documentURI))
	if err != nil || parsed.Scheme != "file" {
		return nil, fmt.Errorf("%w: %s", ErrNoRoute, documentURI)
	}
	extension := strings.ToLower(filepath.Ext(parsed.Path))
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, entry := range r.routes {
		if _, ok := entry.extensions[extension]; ok {
			return entry.client, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrNoRoute, documentURI)
}

func (r *Router) Shutdown(ctx context.Context) error {
	var result error
	for _, entry := range r.routes {
		result = errors.Join(result, entry.client.Shutdown(ctx))
	}
	return result
}

func (r *Router) Close(ctx context.Context) error {
	return closeClients(ctx, r.clients())
}

func (r *Router) clients() []Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clients := make([]Client, 0, len(r.routes))
	for _, entry := range r.routes {
		clients = append(clients, entry.client)
	}
	return clients
}

func closeClients(ctx context.Context, clients []Client) error {
	var result error
	for _, client := range clients {
		result = errors.Join(result, client.Close(ctx))
	}
	return result
}
