package event

import "fmt"

// Event type names are part of the core contract (ADR-0012 §4): a GUI adapter
// subscribes by name, so a rename is a breaking change. The numeric values stay
// internal; String() is the stable spelling.
func (t EventType) String() string {
	switch t {
	case ProjectOpened:
		return "ProjectOpened"
	case FileSaved:
		return "FileSaved"
	case GitStatusChanged:
		return "GitStatusChanged"
	case GitOperationProgress:
		return "GitOperationProgress"
	case DiagnosticsUpdated:
		return "DiagnosticsUpdated"
	case BuildOutput:
		return "BuildOutput"
	case BuildStateChanged:
		return "BuildStateChanged"
	case LSPStateChanged:
		return "LSPStateChanged"
	case RunStateChanged:
		return "RunStateChanged"
	case RunOutput:
		return "RunOutput"
	case ThemeChanged:
		return "ThemeChanged"
	case ActionRequested:
		return "ActionRequested"
	default:
		return fmt.Sprintf("EventType(%d)", uint16(t))
	}
}

// EventTypes returns the published vocabulary in declaration order.
func EventTypes() []EventType {
	return []EventType{
		ProjectOpened, FileSaved, GitStatusChanged, GitOperationProgress,
		DiagnosticsUpdated, BuildOutput, BuildStateChanged, LSPStateChanged,
		RunStateChanged, RunOutput, ThemeChanged, ActionRequested,
	}
}
