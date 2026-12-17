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
	"lint_core_boundary.go":      "57e7c1b225f78d31cf6dfc237e19885170414470d24848c98f3a5b9e2b15428a",
	"lint_core_boundary_test.go": "5b4a7ffa0c6951760b49a539d2eec63a1bc4d2d827b8ccebe47ba8be71c90416",
	"presentation_check.go":      "ca0176e8ddbd3ab12f1b599154e52c6a2f18c8bdde9a4613c1098d26801b9176",
	"profile_check.go":           "c0c0ef81bdc7c15e22096e9f4851e18d3235755ed22dc518948d37c7ab656f39",
	"runtime_check.go":           "46a557dbdbd6b6d8411f487f86bd7291efca65a4c2485e51804889a896a81080",
	"strict_boundary_check.go":   "3012eaad4568a0c25b9fef2c00947c652e84eb557c800d39e86277d6529270c3",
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
