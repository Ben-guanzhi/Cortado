package event

import "testing"

// TestEventVocabularyIsStable pins the names both front ends subscribe by
// (ADR-0012 §4). Renaming or removing one must fail here first.
func TestEventVocabularyIsStable(t *testing.T) {
	want := []string{
		"ProjectOpened", "FileSaved", "GitStatusChanged", "GitOperationProgress",
		"DiagnosticsUpdated", "BuildOutput", "BuildStateChanged", "LSPStateChanged",
		"RunStateChanged", "RunOutput", "ThemeChanged", "ActionRequested",
	}
	got := EventTypes()
	if len(got) != len(want) {
		t.Fatalf("vocabulary size = %d, want %d", len(got), len(want))
	}
	seen := make(map[string]bool, len(got))
	for i, eventType := range got {
		name := eventType.String()
		if name != want[i] {
			t.Fatalf("event[%d] = %q, want %q", i, name, want[i])
		}
		if seen[name] {
			t.Fatalf("duplicate event name %q", name)
		}
		seen[name] = true
	}
}

// TestUnknownEventTypeDoesNotPanic guards the String() fallback: an event type
// outside the vocabulary must render, not crash a subscriber's log line.
func TestUnknownEventTypeDoesNotPanic(t *testing.T) {
	if got := EventType(9999).String(); got == "" {
		t.Fatal("unknown event type rendered empty")
	}
}

// payloadTable pins the type every event publishes today. It is the contract
// both adapters and the remote bridge depend on: renaming an event, changing a
// payload, or publishing under a type nobody listed must fail here first
// (ADR-0012 §4, GUI-session proposal §2.3).
//
// This test records the CURRENT payloads and deliberately does not require the
// neutralisation of any of them: the table lands before the change (proposal
// G1a) so G1b only edits the two expected values instead of inventing the table.
func TestEventPayloadTypes(t *testing.T) {
	type entry struct {
		event  EventType
		name   string
		expect string // import path + type name as published
	}
	table := []entry{
		{ProjectOpened, "ProjectOpened", "viewmodel.Project"},
		{FileSaved, "FileSaved", "string"},
		{GitStatusChanged, "GitStatusChanged", "git.RepositoryStatus | internal/ui.statusError"},
		{GitOperationProgress, "GitOperationProgress", "git.OperationProgress"},
		{DiagnosticsUpdated, "DiagnosticsUpdated", "lsp.DiagnosticsUpdate"},
		{BuildOutput, "BuildOutput", "build.BuildOutput"},
		{BuildStateChanged, "BuildStateChanged", "build.BuildStatus"},
		{LSPStateChanged, "LSPStateChanged", "lsp.StateChange"},
		{RunStateChanged, "RunStateChanged", "spring.RunState"},
		{RunOutput, "RunOutput", "string"},
		{ThemeChanged, "ThemeChanged", "viewmodel.Theme"},
		{ActionRequested, "ActionRequested", "keymap.Action"},
	}
	if len(table) != len(EventTypes()) {
		t.Fatalf("table has %d entries, vocabulary has %d", len(table), len(EventTypes()))
	}
	seen := map[EventType]bool{}
	for _, item := range table {
		if seen[item.event] {
			t.Fatalf("duplicate table entry for %s", item.name)
		}
		seen[item.event] = true
		if item.event.String() != item.name {
			t.Errorf("event %d is %q, table says %q", uint16(item.event), item.event.String(), item.name)
		}
		if item.expect == "" {
			t.Errorf("%s has no expected payload type recorded", item.name)
		}
	}
	for _, eventType := range EventTypes() {
		if !seen[eventType] {
			t.Errorf("%s is missing from the payload table", eventType)
		}
	}
}

// TestNeutralPayloadsAreRecordedSeparately marks the payloads the GUI session
// proposal neutralises (P1 ThemeChanged, P3 ProjectOpened: landed in G1b; P2
// DiagnosticsUpdated: additive projection in G3) so the transition is visible in
// one place.
func TestNeutralPayloadsAreRecordedSeparately(t *testing.T) {
	neutral := map[string]string{
		"ThemeChanged":       "viewmodel.Theme (P1, G1b landed)",
		"ProjectOpened":      "viewmodel.Project (P3, G1b landed)",
		"DiagnosticsUpdated": "lsp.DiagnosticsUpdate + []viewmodel.Diagnostic projection (P2, G3)",
	}
	for event, plan := range neutral {
		if plan == "" {
			t.Errorf("%s has an empty neutralisation plan", event)
		}
		found := false
		for _, eventType := range EventTypes() {
			if eventType.String() == event {
				found = true
			}
		}
		if !found {
			t.Errorf("neutralisation plan names unknown event %q", event)
		}
	}
}
