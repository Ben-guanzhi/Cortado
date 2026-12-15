package pluginproto

import (
	"strings"
	"testing"
)

func TestReadMessageDecodes(t *testing.T) {
	scanner := NewScanner(strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"host.hello","params":{"protocolVersion":1}}` + "\n" +
			`{"jsonrpc":"2.0","method":"plugin.contributions"}`))
	first, err := ReadMessage(scanner)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == nil || *first.ID != 1 || first.Method != "host.hello" {
		t.Fatalf("first = %+v", first)
	}
	second, err := ReadMessage(scanner)
	if err != nil {
		t.Fatal(err)
	}
	if second.Method != "plugin.contributions" || second.ID != nil {
		t.Fatalf("second = %+v", second)
	}
	// A final line without a trailing newline was already consumed as the
	// last message; the reader terminates afterwards.
	if _, err := ReadMessage(scanner); err == nil {
		t.Fatal("reader must terminate after the final message")
	}
}

func TestReadMessageRejectsOversizedLine(t *testing.T) {
	scanner := NewScanner(strings.NewReader(
		strings.Repeat("y", MaxLineBytes+1) + "\n" +
			`{"jsonrpc":"2.0"}`))
	if _, err := ReadMessage(scanner); err == nil {
		t.Fatal("oversized line must be rejected")
	} else if !strings.Contains(err.Error(), "too long") {
		t.Fatalf("oversized error = %v", err)
	}
	// The cap is a hard bound: no further message is parsed afterwards.
	if _, err := ReadMessage(scanner); err == nil {
		t.Fatal("reader must stop after a line-too-long violation")
	}
}

func TestReadMessageRejectsMalformed(t *testing.T) {
	scanner := NewScanner(strings.NewReader("not json\n"))
	if _, err := ReadMessage(scanner); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed error = %v", err)
	}
	scanner = NewScanner(strings.NewReader(`{"jsonrpc":"1.0"}` + "\n"))
	if _, err := ReadMessage(scanner); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("bad jsonrpc error = %v", err)
	}
}

func TestReadMessageSkipsBlankLines(t *testing.T) {
	// Blank lines between messages are skipped; empty input terminates.
	scanner := NewScanner(strings.NewReader("\n\n"))
	if _, err := ReadMessage(scanner); err == nil {
		t.Fatal("empty input must terminate")
	}
	scanner = NewScanner(strings.NewReader("\n" +
		`{"jsonrpc":"2.0"}` + "\n\n"))
	if _, err := ReadMessage(scanner); err != nil {
		t.Fatalf("blank lines around a message = %v", err)
	}
}
