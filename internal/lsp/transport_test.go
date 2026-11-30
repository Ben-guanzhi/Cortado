package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

func TestClientWithRealSubprocessAndStderrLogging(t *testing.T) {
	var stderr bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&stderr, nil))
	client := NewClient(WithLogger(logger))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	config := CommandConfig{
		Command:     os.Args[0],
		Args:        []string{"-test.run=^TestLSPHelperProcess$"},
		Environment: []string{"GO_WANT_LSP_HELPER=1"},
	}
	if err := client.Start(ctx, config); err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(ctx, protocol.InitializeParams{RootURI: "file:///workspace"}); err != nil {
		t.Fatal(err)
	}
	completion, err := client.Completion(ctx, "file:///Demo.java", protocol.Position{})
	if err != nil {
		t.Fatal(err)
	}
	if len(completion.Items) != 1 || completion.Items[0].Label != "subprocessCompletion" {
		t.Fatalf("completion = %#v", completion)
	}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "helper stderr") {
		t.Fatalf("stderr log = %q", stderr.String())
	}
	if state := client.State(); state != Stopped {
		t.Fatalf("state = %v, want stopped", state)
	}
}

func TestContextStreamCancelsBlockedWrite(t *testing.T) {
	reader, writer := io.Pipe()
	stdio := &pipeReadWriteCloser{reader: reader, writer: writer}
	conn := jsonrpc2.NewConn(&contextStream{Stream: jsonrpc2.NewStream(stdio), closer: stdio})
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := conn.Notify(ctx, "test/blocked", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked notify error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("blocked write waited %v", elapsed)
	}
}

type pipeReadWriteCloser struct {
	reader *io.PipeReader
	writer *io.PipeWriter
}

func (s *pipeReadWriteCloser) Read(buffer []byte) (int, error) {
	return s.reader.Read(buffer)
}

func (s *pipeReadWriteCloser) Write(buffer []byte) (int, error) {
	return s.writer.Write(buffer)
}

func (s *pipeReadWriteCloser) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}

func TestLSPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_LSP_HELPER") != "1" {
		return
	}
	stream := &helperStdio{stdin: os.Stdin, stdout: os.Stdout}
	conn := jsonrpc2.NewConn(jsonrpc2.NewStream(stream))
	conn.Go(context.Background(), func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		switch request.Method() {
		case protocol.MethodInitialize:
			return reply(ctx, protocol.InitializeResult{}, nil)
		case protocol.MethodInitialized:
			_, _ = os.Stderr.WriteString("helper stderr\n")
			return reply(ctx, nil, nil)
		case protocol.MethodTextDocumentCompletion:
			return reply(ctx, protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "subprocessCompletion"}}}, nil)
		case protocol.MethodShutdown:
			return reply(ctx, nil, nil)
		case protocol.MethodExit:
			err := reply(ctx, nil, nil)
			_ = conn.Close()
			return err
		default:
			var params interface{}
			if len(request.Params()) > 0 {
				if err := json.Unmarshal(request.Params(), &params); err != nil {
					return reply(ctx, nil, err)
				}
			}
			return reply(ctx, nil, nil)
		}
	})
	<-conn.Done()
	os.Exit(0)
}

type helperStdio struct {
	stdin  *os.File
	stdout *os.File
}

func (s *helperStdio) Read(buffer []byte) (int, error) {
	return s.stdin.Read(buffer)
}

func (s *helperStdio) Write(buffer []byte) (int, error) {
	return s.stdout.Write(buffer)
}

func (s *helperStdio) Close() error {
	return errors.Join(s.stdin.Close(), s.stdout.Close())
}
