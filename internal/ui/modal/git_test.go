package modal

import (
	"context"
	"errors"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestCommitRequiresMessageAndSelection(t *testing.T) {
	ctx := context.Background()
	var result CommitSelection
	var resultErr error
	calls := 0
	primitive, err := Commit(ctx, []string{"App.java"}, nil, func(selection CommitSelection, err error) {
		result, resultErr = selection, err
		calls++
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	message := frame.GetItem(1).(*tview.InputField)
	form := frame.GetItem(3).(*tview.Form)
	form.GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if calls != 0 {
		t.Fatalf("empty message submitted %d times", calls)
	}
	message.SetText("implement feature")
	files := frame.GetItem(0).(*tview.Flex).GetItem(0).(*tview.List)
	files.SetCurrentItem(0)
	files.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	form.GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if calls != 0 {
		t.Fatalf("empty selection submitted %d times", calls)
	}
	files.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	form.GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if resultErr != nil || len(result.Paths) != 1 || result.Paths[0] != "App.java" {
		t.Fatalf("selection result = %#v, %v", result, resultErr)
	}
}

func TestCommitReusesRecentMessageAndCancelsOnce(t *testing.T) {
	ctx := context.Background()
	calls := 0
	primitive, err := Commit(ctx, []string{"App.java"}, []string{"first", "second"}, func(CommitSelection, error) { calls++ })
	if err != nil {
		t.Fatal(err)
	}
	frame := primitive.(*tview.Flex)
	left := frame.GetItem(0).(*tview.Flex)
	recent := left.GetItem(1).(*tview.List)
	recent.SetCurrentItem(1)
	recent.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if got := frame.GetItem(1).(*tview.InputField).GetText(); got != "second" {
		t.Fatalf("reused message = %q", got)
	}
	frame.GetItem(3).(*tview.Form).GetButton(1).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	frame.GetItem(3).(*tview.Form).GetButton(1).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if calls != 1 {
		t.Fatalf("callback calls = %d", calls)
	}
}

func TestCommitRejectsNoChangesAndBranchesRequireChoices(t *testing.T) {
	if _, err := Commit(context.Background(), nil, nil, func(CommitSelection, error) {}); err == nil {
		t.Fatal("commit without changes was accepted")
	}
	if _, err := Branches(context.Background(), "master", nil, func(BranchChoice, error) {}); err == nil {
		t.Fatal("empty branch list was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Branches(ctx, "master", []BranchChoice{{Name: "master"}}, func(BranchChoice, error) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled branches error = %v", err)
	}
}
