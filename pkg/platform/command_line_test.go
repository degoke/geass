/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package platform

import (
	"reflect"
	"testing"
)

func TestSplitCommandLineKeepsQuotedSpaces(t *testing.T) {
	cases := map[string][]string{
		`--port 8080`:                 {"--port", "8080"},
		`  --name "hello world"  -v `: {"--name", "hello world", "-v"},
		`--msg 'it''s' a\ b`:          {"--msg", "its", "a b"},
		`sh -c 'echo $HOME; ls *'`:    {"sh", "-c", "echo $HOME; ls *"},
		`--empty ""`:                  {"--empty", ""},
		`say "a \"quoted\" word"`:     {"say", `a "quoted" word`},
		"":                            nil,
	}
	for line, want := range cases {
		got, err := SplitCommandLine(line)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %q, want %q", line, got, want)
		}
	}
	for _, bad := range []string{`--name "open`, `--name 'open`, `trailing\`} {
		if _, err := SplitCommandLine(bad); err == nil {
			t.Fatalf("%q: want an error", bad)
		}
	}
}

func TestJoinCommandLineReadsBackAsTheSameWords(t *testing.T) {
	for _, words := range [][]string{
		{"--port", "8080"},
		{"--name", "hello world"},
		{"it's", `a "b"`, `c\d`, ""},
		{"sh", "-c", "echo $HOME; ls *"},
	} {
		got, err := SplitCommandLine(JoinCommandLine(words))
		if err != nil || !reflect.DeepEqual(got, words) {
			t.Fatalf("%q: joined %q, read back %q (%v)", words, JoinCommandLine(words), got, err)
		}
	}
	if got := JoinCommandLine([]string{"--port", "8080"}); got != "--port 8080" {
		t.Fatalf("plain words are not quoted: %q", got)
	}
}
