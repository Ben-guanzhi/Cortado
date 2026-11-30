package lsp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"

	"go.lsp.dev/jsonrpc2"
)

type Transport interface {
	jsonrpc2.Conn
}

type Process interface {
	Transport() Transport
	Wait() error
	Kill() error
}

type ProcessStarter func(context.Context, CommandConfig) (Process, error)

type processTransport struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	conn    Transport
}

func startProcess(ctx context.Context, config CommandConfig, logger *slog.Logger) (Process, error) {
	if config.Command == "" {
		return nil, errors.New("language server command is empty")
	}
	command := exec.CommandContext(ctx, config.Command, config.Args...)
	command.Dir = config.Dir
	if len(config.Environment) > 0 {
		command.Env = append(os.Environ(), config.Environment...)
	}
	command.Stderr = stderrLogger{logger: logger}
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := command.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	stream := &stdioStream{Reader: stdout, Writer: stdin, stdin: stdin, stdout: stdout}
	return &processTransport{
		command: command,
		stdin:   stdin,
		stdout:  stdout,
		conn:    jsonrpc2.NewConn(&contextStream{Stream: jsonrpc2.NewStream(stream), closer: stream}),
	}, nil
}

func (p *processTransport) Transport() Transport {
	return p.conn
}

func (p *processTransport) Wait() error {
	return p.command.Wait()
}

func (p *processTransport) Kill() error {
	err := p.command.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

type contextStream struct {
	jsonrpc2.Stream
	closer io.Closer
}

func (s *contextStream) Write(ctx context.Context, message jsonrpc2.Message) (int64, error) {
	type writeResult struct {
		n   int64
		err error
	}
	result := make(chan writeResult, 1)
	go func() {
		n, err := s.Stream.Write(ctx, message)
		result <- writeResult{n: n, err: err}
	}()
	select {
	case written := <-result:
		return written.n, written.err
	case <-ctx.Done():
		_ = s.closer.Close()
		<-result
		return 0, ctx.Err()
	}
}

type stdioStream struct {
	io.Reader
	io.Writer
	stdin  io.WriteCloser
	stdout io.ReadCloser
	once   sync.Once
	err    error
}

func (s *stdioStream) Close() error {
	s.once.Do(func() {
		s.err = errors.Join(s.stdin.Close(), s.stdout.Close())
	})
	return s.err
}

type stderrLogger struct {
	logger *slog.Logger
}

func (w stderrLogger) Write(data []byte) (int, error) {
	if message := strings.TrimSpace(string(data)); message != "" {
		w.logger.Error("language server stderr", "message", message)
	}
	return len(data), nil
}
