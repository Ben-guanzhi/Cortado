package modal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gide/internal/spring"
)

func TestInitializerWizardCollectsMetadataAndGenerates(t *testing.T) {
	target := t.TempDir()
	generated := make(chan spring.ProjectRequest, 1)
	opened := make(chan string, 1)
	wizard, err := newInitializerWizard(context.Background(), wizardMetadata(), target, InitializerCallbacks{
		Generate: func(_ context.Context, request spring.ProjectRequest, destination string) (string, error) {
			if destination != target {
				t.Errorf("destination = %q, want %q", destination, target)
			}
			generated <- request
			return filepath.Join(destination, request.Artifact), nil
		},
		Open:  func(path string) { opened <- path },
		Close: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	wizard.group.SetText("com.acme")
	wizard.artifact.SetText("orders")
	wizard.name.SetText("Orders Service")
	wizard.packageName.SetText("com.acme.orders")
	wizard.java.SetCurrentOption(1)
	wizard.build.SetCurrentOption(1)
	wizard.packaging.SetCurrentOption(1)
	wizard.boot.SetCurrentOption(1)
	wizard.next()
	if wizard.step != 1 {
		t.Fatalf("step = %d", wizard.step)
	}
	wizard.next()
	if wizard.dependencies.GetRowCount() != 7 {
		t.Fatalf("featured dependency rows = %d, want 7", wizard.dependencies.GetRowCount())
	}
	wizard.search.SetText("mail")
	if wizard.dependencies.GetRowCount() != 2 {
		t.Fatalf("search rows = %d, want 2", wizard.dependencies.GetRowCount())
	}
	wizard.toggleDependency(0)
	wizard.search.SetText("")
	wizard.toggleDependency(0)
	wizard.next()
	wizard.updatePreview()
	if !strings.Contains(wizard.preview.GetText(false), "Dependencies: mail, web") {
		t.Fatalf("preview = %q", wizard.preview.GetText(false))
	}
	wizard.generate()
	select {
	case request := <-generated:
		if request.Group != "com.acme" || request.Artifact != "orders" || request.JavaVersion != "21" || request.BootVersion != "3.5.1" || request.BuildTool != "gradle" || request.Packaging != "war" {
			t.Fatalf("request = %#v", request)
		}
		if len(request.Dependencies) != 2 || request.Dependencies[0] != "mail" || request.Dependencies[1] != "web" {
			t.Fatalf("dependencies = %#v", request.Dependencies)
		}
	case <-time.After(time.Second):
		t.Fatal("generation was not called")
	}
	select {
	case path := <-opened:
		if path != filepath.Join(target, "orders") {
			t.Fatalf("opened path = %q", path)
		}
	case <-time.After(time.Second):
		t.Fatal("generated project was not opened")
	}
}

func TestInitializerWizardBlocksNonemptyTargetAndRetriesGeneration(t *testing.T) {
	target := t.TempDir()
	destination := filepath.Join(target, "demo")
	if err := os.Mkdir(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	opened := make(chan string, 1)
	updated := make(chan struct{}, 2)
	wizard, err := newInitializerWizard(context.Background(), wizardMetadata(), target, InitializerCallbacks{
		Generate: func(context.Context, spring.ProjectRequest, string) (string, error) {
			if calls.Add(1) == 1 {
				return "", errors.New("network unavailable")
			}
			return destination, nil
		},
		Open: func(path string) { opened <- path }, Close: func() {},
		Update: func(update func()) error { update(); updated <- struct{}{}; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	wizard.step = 3
	wizard.generate()
	if calls.Load() != 0 || !strings.Contains(wizard.status.GetText(false), "not empty") {
		t.Fatalf("nonempty target calls/status = %d/%q", calls.Load(), wizard.status.GetText(false))
	}
	wizard.target.SetText(t.TempDir())
	wizard.generate()
	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("failed generation was not reported")
	}
	wizard.generate()
	select {
	case <-opened:
	case <-time.After(time.Second):
		t.Fatal("successful retry did not open the project")
	}
	if calls.Load() != 2 {
		t.Fatalf("generation calls = %d, want 2", calls.Load())
	}
}

func TestInitializerWizardCancelDuringGeneration(t *testing.T) {
	started := make(chan struct{})
	finished := make(chan struct{})
	updated := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wizard, err := newInitializerWizard(ctx, wizardMetadata(), t.TempDir(), InitializerCallbacks{
		Generate: func(ctx context.Context, _ spring.ProjectRequest, _ string) (string, error) {
			close(started)
			<-ctx.Done()
			close(finished)
			return "", ctx.Err()
		},
		Open: func(string) { t.Error("canceled project was opened") }, Close: func() {},
		Update: func(update func()) error { update(); close(updated); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	wizard.step = 3
	wizard.generate()
	<-started
	wizard.close()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("generation context was not canceled")
	}
	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("generation completion was not delivered")
	}
}

func TestInitializerWizardValidatesBeforeAdvancing(t *testing.T) {
	wizard, err := newInitializerWizard(context.Background(), wizardMetadata(), t.TempDir(), InitializerCallbacks{
		Generate: func(context.Context, spring.ProjectRequest, string) (string, error) { return "", nil },
		Open:     func(string) {}, Close: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	wizard.artifact.SetText("../bad")
	wizard.next()
	if wizard.step != 0 || !strings.Contains(wizard.status.GetText(false), "artifact") {
		t.Fatalf("step/status = %d/%q", wizard.step, wizard.status.GetText(false))
	}
}

func wizardMetadata() spring.InitializerMetadata {
	metadata := spring.InitializerMetadata{
		BootVersion: spring.MetadataSelection{Default: "3.5.0", Values: []spring.MetadataOption{{ID: "3.5.0", Name: "3.5.0"}, {ID: "3.5.1", Name: "3.5.1"}}},
		JavaVersion: spring.MetadataSelection{Default: "17", Values: []spring.MetadataOption{{ID: "17", Name: "17"}, {ID: "21", Name: "21"}}},
		Type:        spring.MetadataSelection{Default: "maven-project", Values: []spring.MetadataOption{{ID: "maven-project", Name: "Maven"}}},
		Packaging:   spring.MetadataSelection{Default: "jar", Values: []spring.MetadataOption{{ID: "jar", Name: "Jar"}, {ID: "war", Name: "War"}}},
	}
	metadata.DependencyGroups.Values = []spring.DependencyGroup{{Name: "Featured", Values: []spring.MetadataOption{
		{ID: "web", Name: "Web"}, {ID: "actuator", Name: "Actuator"}, {ID: "data-jpa", Name: "JPA"},
		{ID: "security", Name: "Security"}, {ID: "data-redis", Name: "Redis"}, {ID: "test", Name: "Test"},
		{ID: "mail", Name: "Mail"},
	}}}
	return metadata
}
