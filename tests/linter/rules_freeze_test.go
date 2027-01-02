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
	"lint_core_boundary.go":      "d50c98bd0a72b2e93582b50a27d5851133e0c0d74ddbfb97b226a6f82e22a45d",
	"lint_core_boundary_test.go": "5fbd42d504f50a3e454d8972e962f1463deb2d1ec23838fe5841b70905a27eef",
	"presentation_check.go":      "fdbb810d8229bb4277f4ca5d15136b02cbf4d1b85b0d4abac3bdc6e7b5f50d20",
	"profile_check.go":           "01fff79d197e3b447748525a243bb08a3df8133894a77f233329d281061843e4",
	"runtime_check.go":           "46a557dbdbd6b6d8411f487f86bd7291efca65a4c2485e51804889a896a81080",
	"strict_boundary_check.go":   "565d06bc952d7e70016a5abac8421ff18adee3de33442fb14d4d4076925508ab",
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
