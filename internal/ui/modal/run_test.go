package modal

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/spring"
)

func TestRunConfigEditorSavesFieldsAndEnvironment(t *testing.T) {
	var saved spring.RunConfig
	primitive, err := RunConfigEditor(context.Background(), "Edit", spring.RunConfig{}, func(config spring.RunConfig) error {
		saved = config
		return nil
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	content := frame.GetItem(0).(*tview.Flex)
	fields := content.GetItem(0).(*tview.Flex)
	fields.GetItem(0).(*tview.InputField).SetText("Local")
	fields.GetItem(1).(*tview.InputField).SetText("com.example.App")
	content.GetItem(1).(*tview.InputField).SetText("dev, local")
	content.GetItem(2).(*tview.InputField).SetText("-Xmx512m -Dexample=true")
	content.GetItem(3).(*tview.TextArea).SetText("SERVER_PORT=8080\nFEATURE_ENABLED=true", false)
	frame.GetItem(1).(*tview.Form).GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if saved.Name != "Local" || saved.MainClass != "com.example.App" || len(saved.Profiles) != 2 || len(saved.JVMArguments) != 2 || saved.Environment["SERVER_PORT"] != "8080" {
		t.Fatalf("saved config = %#v", saved)
	}
}

func TestRunConfigEditorValidationCanBeCorrected(t *testing.T) {
	calls := 0
	primitive, err := RunConfigEditor(context.Background(), "Edit", spring.RunConfig{}, func(spring.RunConfig) error {
		calls++
		return errors.New("storage unavailable")
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	content := frame.GetItem(0).(*tview.Flex)
	fields := content.GetItem(0).(*tview.Flex)
	fields.GetItem(0).(*tview.InputField).SetText("Local")
	fields.GetItem(1).(*tview.InputField).SetText("com.example.App")
	content.GetItem(3).(*tview.TextArea).SetText("INVALID", false)
	button := frame.GetItem(1).(*tview.Form).GetButton(0).InputHandler()
	key := tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone)
	button(key, nil)
	if calls != 0 || !strings.Contains(content.GetItem(4).(*tview.TextView).GetText(false), "KEY=VALUE") {
		t.Fatal("invalid environment was submitted")
	}
	content.GetItem(3).(*tview.TextArea).SetText("VALID=value", false)
	button(key, nil)
	if calls != 1 || !strings.Contains(content.GetItem(4).(*tview.TextView).GetText(false), "storage unavailable") {
		t.Fatalf("save calls = %d, error = %q", calls, content.GetItem(4).(*tview.TextView).GetText(false))
	}
}

func TestRunConfigEditorEscapeCancelsOnce(t *testing.T) {
	calls := 0
	primitive, err := RunConfigEditor(context.Background(), "Edit", spring.RunConfig{}, func(spring.RunConfig) error { return nil }, func() { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	handler := primitive.InputHandler()
	escape := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
	handler(escape, nil)
	handler(escape, nil)
	if calls != 1 {
		t.Fatalf("cancel calls = %d", calls)
	}
}

func TestMainClassChoiceHandlesSingleAndMultipleClasses(t *testing.T) {
	classes := []spring.MainClass{{Name: "App", QualifiedName: "com.example.App"}, {Name: "Admin", QualifiedName: "com.example.Admin"}}
	var selected string
	primitive, err := MainClassChoice(context.Background(), classes, func(class spring.MainClass) { selected = class.QualifiedName })
	if err != nil {
		t.Fatal(err)
	}
	form := primitive.(*tview.Flex).GetItem(1).(*tview.Form)
	form.GetButton(1).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if selected != "com.example.Admin" {
		t.Fatalf("selected = %q", selected)
	}
	selected = ""
	if _, err := MainClassChoice(context.Background(), classes[:1], func(class spring.MainClass) { selected = class.QualifiedName }); err != nil {
		t.Fatal(err)
	}
	if selected != "com.example.App" {
		t.Fatalf("single selection = %q", selected)
	}
}
