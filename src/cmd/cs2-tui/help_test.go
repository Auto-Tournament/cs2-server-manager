package main

import (
	"strings"
	"testing"
)

func TestWantsHelp(t *testing.T) {
	for line, want := range map[string]bool{
		"instance update-game -h":        true,
		"instance stop all --help":       true,
		"instance exec 9 -h":             true,
		"reinstall 2 --help":             true,
		"update-game -h":                 true,
		"cleanup-all --user x -help":     true,
		"-h":                             true,
		"instance update-game":           false,
		"stop 2 --force":                 false,
		"instance exec 9 ls -h":          false,
		"instance exec 9 -- df -h":       false,
		"instances exec 9 -- cmd --help": false,
		"":                               false,
	} {
		if got := wantsHelp(strings.Fields(line)); got != want {
			t.Errorf("wantsHelp(%q) = %v, want %v", line, got, want)
		}
	}
}
