package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/event"
	"gide/internal/git"
	"gide/internal/spring"
	"gide/internal/viewmodel"
)

func TestIDEInitializerWizardGeneratesInitializesGitAndReopensProject(t *testing.T) {
	root := t.TempDir()
	currentProject := filepath.Join(root, "current")
	if err := os.Mkdir(currentProject, 0o755); err != nil {
		t.Fatal(err)
	}
	generatedProject := filepath.Join(root, "demo")
	createCalled := make(chan struct{}, 1)
	initializer := &fakeUIInitializer{create: func(_ context.Context, request spring.ProjectRequest, parent string) (string, error) {
		createCalled <- struct{}{}
		if request.Artifact != "demo" || request.BuildTool != "maven" || parent != root {
			t.Errorf("generation request/path = %#v/%q", request, parent)
		}
		if err := os.MkdirAll(filepath.Join(generatedProject, "src", "main", "java"), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(generatedProject, "pom.xml"), []byte("<project/>"), 0o644); err != nil {
			return "", err
		}
		return generatedProject, nil
	}}
	bus := event.New(32)
	defer bus.Close(context.Background())
	projectEvents, err := bus.Subscribe(context.Background(), event.ProjectOpened)
	if err != nil {
		t.Fatal(err)
	}
	defer projectEvents.Unsubscribe()
	application, screen := simulationIDEApplication(t)
	ide := newIDE("current", bus, application,
		WithProjectInitializer(initializer, currentProject),
		WithGitService(git.NewService(nil), currentProject),
		WithGitPollInterval(time.Hour),
	)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModNone)
	waitForFrontTitle(t, ide, "New Spring Boot project — Step 1/4")
	clickWizardButton(t, ide, 1)
	waitForFrontTitle(t, ide, "New Spring Boot project — Step 2/4")
	clickWizardButton(t, ide, 1)
	waitForFrontTitle(t, ide, "New Spring Boot project — Step 3/4")
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		content := page.(*tview.Flex).GetItem(1).(*tview.Flex)
		dependencies := content.GetItem(1).(*tview.Table)
		dependencies.Select(1, 0)
		dependencies.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
		page.(*tview.Flex).GetItem(3).(*tview.Form).GetButton(1).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	waitForFrontTitle(t, ide, "New Spring Boot project — Step 4/4")
	clickWizardButton(t, ide, 2)
	select {
	case <-createCalled:
	case <-time.After(time.Second):
		t.Fatal("project generation was not started")
	}
	time.Sleep(20 * time.Millisecond)
	waitForFrontTitle(t, ide, "Project created")
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		page.(*tview.Flex).GetItem(1).(*tview.Form).GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("IDE did not close after opening the generated project")
	}
	select {
	case notification := <-projectEvents.Events:
		// The payload is the renderer-neutral contract type (ADR-0015 §1, P3).
		project, ok := notification.Payload.(viewmodel.Project)
		if !ok {
			t.Fatalf("opened project payload has type %T, want viewmodel.Project", notification.Payload)
		}
		if project.Root != generatedProject || project.Name != filepath.Base(generatedProject) {
			t.Fatalf("opened project = %#v", project)
		}
	case <-time.After(time.Second):
		t.Fatal("ProjectOpened event was not published")
	}
	if _, err := os.Stat(filepath.Join(generatedProject, ".git")); err != nil {
		t.Fatalf("Git repository was not initialized: %v", err)
	}
	if _, err := os.Stat(filepath.Join(generatedProject, "pom.xml")); err != nil {
		t.Fatal(err)
	}
}

func TestIDEInitializerMetadataFailureCanRetry(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	initializer := &fakeUIInitializer{failMetadata: true}
	ide := newIDE("current", bus, application, WithProjectInitializer(initializer, t.TempDir()))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	screen.InjectKey(tcell.KeyCtrlN, 0, tcell.ModNone)
	waitForState(t, ide, func() bool {
		_, page := ide.pages.GetFrontPage()
		frame, ok := page.(*tview.Flex)
		if !ok {
			return false
		}
		item := frame.GetItem(1)
		form, ok := item.(*tview.Form)
		if !ok || frame.GetItem(0).(*tview.TextView).GetText(false) == "" || form.GetButtonCount() != 2 {
			return false
		}
		form.GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
		return true
	})
	waitForFrontTitle(t, ide, "New Spring Boot project — Step 1/4")
	cancel()
	if err := receiveResult(t, result); err != nil && err != context.Canceled {
		t.Fatal(err)
	}
	if initializer.metadataCalls != 2 {
		t.Fatalf("metadata calls = %d, want 2", initializer.metadataCalls)
	}
}

func waitForFrontTitle(t *testing.T, ide *IDE, title string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		matched := false
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := ide.terminal.queueUpdate(ctx, func() {
			_, page := ide.pages.GetFrontPage()
			frame, ok := page.(*tview.Flex)
			if !ok {
				return
			}
			if frame.GetTitle() == title {
				matched = true
				return
			}
			items := frame.GetItemCount()
			if items == 0 {
				return
			}
			if form, ok := frame.GetItem(items - 1).(*tview.Form); ok && form.GetTitle() == title {
				matched = true
			}
		})
		cancel()
		if err == nil && matched {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for front page title %q", title)
}

func clickWizardButton(t *testing.T, ide *IDE, index int) {
	t.Helper()
	if err := ide.terminal.queueUpdate(context.Background(), func() {
		_, page := ide.pages.GetFrontPage()
		page.(*tview.Flex).GetItem(3).(*tview.Form).GetButton(index).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
}

type fakeUIInitializer struct {
	metadataCalls int
	failMetadata  bool
	create        func(context.Context, spring.ProjectRequest, string) (string, error)
}

func (f *fakeUIInitializer) Metadata(context.Context) (spring.InitializerMetadata, error) {
	f.metadataCalls++
	metadata := spring.InitializerMetadata{
		BootVersion: spring.MetadataSelection{Default: "3.5.0", Values: []spring.MetadataOption{{ID: "3.5.0", Name: "3.5.0"}}},
		JavaVersion: spring.MetadataSelection{Default: "17", Values: []spring.MetadataOption{{ID: "17", Name: "17"}}},
		Type:        spring.MetadataSelection{Default: "maven-project", Values: []spring.MetadataOption{{ID: "maven-project", Name: "Maven"}}},
		Packaging:   spring.MetadataSelection{Default: "jar", Values: []spring.MetadataOption{{ID: "jar", Name: "Jar"}}},
	}
	if f.failMetadata && f.metadataCalls == 1 {
		return spring.InitializerMetadata{}, os.ErrDeadlineExceeded
	}
	metadata.DependencyGroups.Values = []spring.DependencyGroup{{Name: "Web", Values: []spring.MetadataOption{{ID: "web", Name: "Spring Web"}}}}
	return metadata, nil
}

func (f *fakeUIInitializer) CreateProject(ctx context.Context, request spring.ProjectRequest, target string) (string, error) {
	return f.create(ctx, request, target)
}
