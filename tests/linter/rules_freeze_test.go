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
	"lint_core_boundary.go":      "7c0c262630acfaaae45fe061204332687549d29b900144f7a8dd5759326da439",
	"lint_core_boundary_test.go": "236274382ecb76dfb78e86c436a733677487e1b69e8cf0d400f2b2d5f0f11a84",
	"presentation_check.go":      "2602ac8db4cc6d55049e2add3dac125650bf4b9bfcd29ce02fa07900890b5bd6",
	"profile_check.go":           "72517319360c0fb6cd2d0b2bf03f96605ed9164e360df6b385defe4965ff1844",
	"runtime_check.go":           "46a557dbdbd6b6d8411f487f86bd7291efca65a4c2485e51804889a896a81080",
	"strict_boundary_check.go":   "87666cf88d4287f93f27c64d0851f4938b395d56e3392eff565ac7605a1deed0",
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
