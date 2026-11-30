package modal

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestSelectionAcceptsAndCancelsOnce(t *testing.T) {
	selected := -1
	primitive, err := Selection(context.Background(), "Choose", []string{"first", "second"}, nil, func(index int) { selected = index })
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	list := frame.GetItem(1).(*tview.Flex).GetItem(1).(*tview.List)
	list.SetCurrentItem(1)
	handler := list.InputHandler()
	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if selected != 1 {
		t.Fatalf("selected index = %d", selected)
	}

	selected = -1
	primitive, err = Selection(context.Background(), "Choose", []string{"first"}, nil, func(index int) { selected = index })
	if err != nil {
		t.Fatal(err)
	}
	handler = primitive.(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.List).InputHandler()
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	if selected != -1 {
		t.Fatalf("cancelled selection = %d", selected)
	}
}

func TestSelectionRejectsEmptyCandidates(t *testing.T) {
	if _, err := Selection(context.Background(), "Choose", nil, nil, nil); err == nil {
		t.Fatal("empty selection was accepted")
	}
}

func TestErrorModalClosesOnceAndEscapesDetails(t *testing.T) {
	calls := 0
	primitive, err := Error(context.Background(), "Startup failed", errors.New("bad [red] path"), func() { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	if got := frame.GetItem(0).(*tview.TextView).GetText(false); got != tview.Escape("bad [red] path") {
		t.Fatalf("details = %q", got)
	}
	handler := primitive.InputHandler()
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	if calls != 1 {
		t.Fatalf("callback calls = %d", calls)
	}
}

func TestConfirmEscapeCancelsOnce(t *testing.T) {
	calls := 0
	primitive, err := Confirm(context.Background(), "Delete", "Delete file?", "Delete", func(bool) {
		calls++
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := primitive.InputHandler()
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	handler(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	if calls != 1 {
		t.Fatalf("callback calls = %d, want 1", calls)
	}
}

func TestInputValidationAndSubmission(t *testing.T) {
	calls := 0
	primitive, err := Input(context.Background(), "Commit", "Message", "", func(value string) error {
		if strings.TrimSpace(value) == "" {
			return errors.New("message is required")
		}
		return nil
	}, func(string, error) { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	content := frame.GetItem(0).(*tview.Flex)
	input := content.GetItem(0).(*tview.InputField)
	errorText := content.GetItem(1).(*tview.TextView)
	setFocus := func(tview.Primitive) {}
	input.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), setFocus)
	if calls != 0 {
		t.Fatal("invalid input should not submit")
	}
	if got := errorText.GetText(false); !strings.Contains(got, "message is required") {
		t.Fatalf("validation error = %q", got)
	}
	input.SetText("initial commit")
	input.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), setFocus)
	if calls != 1 {
		t.Fatalf("callback calls = %d, want 1", calls)
	}
}

func TestInputEscapeCancels(t *testing.T) {
	var result string
	var resultErr error
	primitive, err := Input(context.Background(), "Input", "Value", "initial", nil, func(value string, err error) {
		result, resultErr = value, err
	})
	if err != nil {
		t.Fatal(err)
	}
	primitive.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	if result != "" || !errors.Is(resultErr, context.Canceled) {
		t.Fatalf("result = %q, %v", result, resultErr)
	}
}

func TestModalHandlesCancellationAfterOpening(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	confirmed := true
	primitive, err := Confirm(ctx, "Title", "Message", "OK", func(value bool) { confirmed = value })
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	primitive.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if confirmed {
		t.Fatal("canceled confirmation should not succeed")
	}

	inputCtx, cancelInput := context.WithCancel(context.Background())
	var inputErr error
	input, err := Input(inputCtx, "Input", "Value", "", nil, func(_ string, err error) { inputErr = err })
	if err != nil {
		t.Fatal(err)
	}
	cancelInput()
	input.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if !errors.Is(inputErr, context.Canceled) {
		t.Fatalf("input cancellation error = %v", inputErr)
	}
}

func TestModalRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Confirm(ctx, "Title", "Message", "OK", func(bool) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Confirm() error = %v", err)
	}
	if _, err := Input(ctx, "Title", "Label", "", nil, func(string, error) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Input() error = %v", err)
	}
}

func TestPresenterRestoresPageAndFocus(t *testing.T) {
	application := tview.NewApplication()
	pages := tview.NewPages()
	main := tview.NewTextView().SetText("main")
	pages.AddPage("main", main, true, true)
	application.SetRoot(pages, true).SetFocus(main)
	presenter := NewPresenter(application, pages)
	primitive, err := Confirm(context.Background(), "Title", "Message", "OK", func(bool) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := presenter.Show(context.Background(), primitive); err != nil {
		t.Fatal(err)
	}
	if name, _ := pages.GetFrontPage(); name != pageName {
		t.Fatalf("front page = %q, want modal", name)
	}
	if application.GetFocus() == main {
		t.Fatal("focus did not move to the modal")
	}
	if err := presenter.Show(context.Background(), primitive); err == nil {
		t.Fatal("Show() should reject a second modal")
	}
	presenter.Close()
	if name, _ := pages.GetFrontPage(); name != "main" {
		t.Fatalf("front page after close = %q, want main", name)
	}
	if application.GetFocus() != main {
		t.Fatal("focus was not restored")
	}
	if pages.HasPage(pageName) {
		t.Fatal("modal page was not removed")
	}
	presenter.Close()
}
