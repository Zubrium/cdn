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
	"lint_core_boundary_test.go": "19bde83d2cc817c584919a1f3a107ba514119227dae311dd4584e8e606b01ec4",
	"presentation_check.go":      "fdbb810d8229bb4277f4ca5d15136b02cbf4d1b85b0d4abac3bdc6e7b5f50d20",
	"profile_check.go":           "9d7bbbc00390b299916e6949df00ee100b0e2a023a568dc3c6130e1760c75ea3",
	"runtime_check.go":           "46a557dbdbd6b6d8411f487f86bd7291efca65a4c2485e51804889a896a81080",
	"strict_boundary_check.go":   "9091bd2b94e7445a79cf7cb73c32f3767f99539c7db0de0362ea7f03d8f45c9f",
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
