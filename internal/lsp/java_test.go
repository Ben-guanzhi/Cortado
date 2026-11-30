package lsp

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type javaRunnerFunc func(context.Context, string, ...string) ([]byte, []byte, error)

func (f javaRunnerFunc) Run(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
	return f(ctx, path, args...)
}

func TestCheckJavaVersionsAndOutputSources(t *testing.T) {
	for _, test := range []struct {
		name    string
		stdout  string
		stderr  string
		version string
	}{
		{name: "stdlibout", stdout: "openjdk version \"21.0.4\" 2024-07-16\n", version: "21"},
		{name: "stderr", stderr: "java version \"25.0.1\" 2025-01-21 LTS\n", version: "25"},
		{name: "openjdk without version word", stdout: "openjdk 21-ea 2023-09-19\n", version: "21"},
		{name: "newer major", stderr: "openjdk version \"26.0.1\"\n", version: "26"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var gotPath string
			var gotArgs []string
			info, err := CheckJava(context.Background(), "/custom/java", javaRunnerFunc(func(_ context.Context, path string, args ...string) ([]byte, []byte, error) {
				gotPath = path
				gotArgs = append([]string(nil), args...)
				return []byte(test.stdout), []byte(test.stderr), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if info.Path != "/custom/java" || info.Version != test.version {
				t.Fatalf("JavaInfo = %#v", info)
			}
			if gotPath != "/custom/java" || len(gotArgs) != 1 || gotArgs[0] != "-version" {
				t.Fatalf("runner call = %q %#v", gotPath, gotArgs)
			}
		})
	}
}

func TestCheckJavaRejectsOldAndInvalidVersions(t *testing.T) {
	for _, output := range []string{
		"java version \"16.0.2\"\n",
		"openjdk version \"17.0.12\"\n",
		"openjdk version \"1.8.0_402\"\n",
		"Java(TM) SE Runtime Environment\nunknown build\n",
	} {
		_, err := CheckJava(context.Background(), "java", javaRunnerFunc(func(context.Context, string, ...string) ([]byte, []byte, error) {
			return nil, []byte(output), nil
		}))
		if err == nil {
			t.Fatalf("CheckJava accepted %q", output)
		}
		if !strings.Contains(err.Error(), "16") && !strings.Contains(err.Error(), "17") && !strings.Contains(err.Error(), "1.8") && !strings.Contains(err.Error(), "cannot parse") {
			t.Fatalf("error does not describe version failure: %v", err)
		}
	}
}

func TestCheckJavaFailureIncludesBothOutputs(t *testing.T) {
	failure := errors.New("exec failed")
	_, err := CheckJava(context.Background(), "broken-java", javaRunnerFunc(func(context.Context, string, ...string) ([]byte, []byte, error) {
		return []byte("standard output"), []byte("standard error"), failure
	}))
	if !errors.Is(err, failure) {
		t.Fatalf("error = %v", err)
	}
	for _, wanted := range []string{"broken-java", "standard output", "standard error"} {
		if !strings.Contains(err.Error(), wanted) {
			t.Fatalf("error %q does not contain %q", err, wanted)
		}
	}
}

func TestCheckJavaHonorsCancellationAndDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	_, err := CheckJava(ctx, "java", javaRunnerFunc(func(context.Context, string, ...string) ([]byte, []byte, error) {
		called = true
		return nil, nil, nil
	}))
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("CheckJava cancellation = %v, called=%v", err, called)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = CheckJava(ctx, "slow-java", javaRunnerFunc(func(ctx context.Context, _ string, _ ...string) ([]byte, []byte, error) {
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CheckJava deadline = %v", err)
	}
}

func TestNewJavaRunnerCapturesStdoutAndStderr(t *testing.T) {
	t.Setenv("GO_WANT_JAVA_RUNNER_HELPER", "1")
	runner := NewJavaRunner()
	stdout, stderr, err := runner.Run(context.Background(), os.Args[0], "-test.run=^TestJavaRunnerHelperProcess$")
	if err != nil {
		t.Fatal(err)
	}
	if string(stdout) != "java stdout\n" || string(stderr) != "java stderr\n" {
		t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestJavaRunnerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_JAVA_RUNNER_HELPER") != "1" {
		return
	}
	_, _ = os.Stdout.WriteString("java stdout\n")
	_, _ = os.Stderr.WriteString("java stderr\n")
	os.Exit(0)
}
