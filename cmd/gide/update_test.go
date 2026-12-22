package main

import (
	"strings"
	"testing"
)

func TestConfirmAcceptsOnlyAffirmative(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{"Y\n", true},
		{"yes\n", true},
		{"YES\n", true},
		{"yes \n", true},
		{"n\n", false},
		{"\n", false},
		{"", false}, // EOF without input
		{"perhaps\n", false},
	}
	for _, testCase := range cases {
		if got := confirm(strings.NewReader(testCase.input)); got != testCase.want {
			t.Fatalf("confirm(%q) = %v, want %v", testCase.input, got, testCase.want)
		}
	}
}
