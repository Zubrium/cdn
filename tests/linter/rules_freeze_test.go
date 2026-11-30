package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// frozenLinterRules is the SHA-256 manifest of the linter rules after the
// final green architecture sweep. These rules are frozen: relaxations or new
// rules require an explicit decision and a deliberate manifest update.
var frozenLinterRules = map[string]string{
	"lint_core_boundary.go":      "984a8eedbef60cc60c0d96edf839f91c7dd14daa36bbabee8ce74ac516b30bbc",
	"lint_core_boundary_test.go": "497b6e8f1669c185b6665f8a2ef2a0ffc2754a0f98a85b08a77248c23bbb6102",
	"presentation_check.go":      "257b9615752e09242b4b3997361ff286ec3a6e6a14f8d55506ef9ce2146d7cf1",
	"profile_check.go":           "ee9ffa3d91cf0176d190f2d77d5423d1f7355e5800bd4a980d5b01b3ff15a2df",
	"runtime_check.go":           "46a557dbdbd6b6d8411f487f86bd7291efca65a4c2485e51804889a896a81080",
	"strict_boundary_check.go":   "649e8fefa7db6d377f3b1c0597ae41765b1d2529f14b656763df1068316fbdb4",
}

func TestLinterRulesAreFrozenAfterFinalSweep(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "tests", "linter")
	for name, want := range frozenLinterRules {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			t.Fatalf("read frozen rule %s: %v", name, err)
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("linter rule %s digest = %s, want %s", name, got, want)
		}
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".go" || entry.Name() == "rules_freeze_test.go" {
			continue
		}
		if _, frozen := frozenLinterRules[entry.Name()]; !frozen {
			t.Errorf("new linter rule file %s is not covered by the freeze guard", entry.Name())
		}
	}
}
