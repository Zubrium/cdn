package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestPublication(t *testing.T) {
	t.Run("E2E-PUB-001", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-PUB-001", "specs/publication.spec.ts")
	})
}

func TestPlacementHydration(t *testing.T) {
	t.Run("WEB-030", func(t *testing.T) {
		runPlaywrightScenario(t, "WEB-030", "specs/publication.spec.ts")
	})
}

func TestAdminMediaPicker(t *testing.T) {
	t.Run("E2E-MEDIA-001", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-MEDIA-001", "specs/media-picker.spec.ts")
	})
}

func TestContentPublication(t *testing.T) {
	t.Run("CONTENT-005", func(t *testing.T) {
		runPlaywrightScenario(t, "CONTENT-005", "specs/content-publication.spec.ts")
	})
}

func TestContentPublicationShortKey(t *testing.T) {
	t.Run("CONTENT-006", func(t *testing.T) {
		runPlaywrightScenario(t, "CONTENT-006", "specs/content-short-idempotency.spec.ts")
	})
}

func TestAdminDesignSystem(t *testing.T) {
	for _, id := range []string{"E2E-DESIGN-001", "E2E-DESIGN-002"} {
		t.Run(id, func(t *testing.T) {
			runPlaywrightScenario(t, id, "specs/design-system.spec.ts")
		})
	}
}

func TestAdminDesignTokenRuntime(t *testing.T) {
	t.Run("DESIGN-008", func(t *testing.T) {
		runPlaywrightScenario(t, "DESIGN-008", "specs/design-system.spec.ts")
	})
}

func TestAdminUIPolicy(t *testing.T) {
	for _, id := range []string{
		"UI-POL-001", "UI-POL-002", "UI-POL-003", "UI-POL-004", "UI-POL-005", "UI-POL-006",
		"UI-POL-007", "UI-POL-008", "UI-POL-010", "UI-POL-011", "UI-POL-012", "UI-POL-013",
	} {
		t.Run(id, func(t *testing.T) {
			runPlaywrightScenario(t, id, "specs/admin-ui-policy.spec.ts")
		})
	}
}

func TestRouterFileDisposition(t *testing.T) {
	t.Run("E2E-ROUTER-006", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-ROUTER-006", "specs/router-disposition.spec.ts")
	})
}

func TestFormsFlow(t *testing.T) {
	t.Run("E2E-FORMS-001", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-FORMS-001", "specs/forms-flow.spec.ts")
	})
	t.Run("FORMS-005", func(t *testing.T) {
		runPlaywrightScenario(t, "FORMS-005", "specs/forms-flow.spec.ts")
	})
	t.Run("FORMS-LIVE-007", func(t *testing.T) {
		runPlaywrightScenario(t, "FORMS-LIVE-007", "specs/forms-flow.spec.ts")
	})
	t.Run("FORMS-LIVE-008", func(t *testing.T) {
		runPlaywrightScenario(t, "FORMS-LIVE-008", "specs/forms-flow.spec.ts")
	})
	t.Run("FORMS-LIVE-009", func(t *testing.T) {
		runPlaywrightScenario(t, "FORMS-LIVE-009", "specs/forms-flow.spec.ts")
	})
}

func TestLoaderRestart(t *testing.T) {
	t.Run("LOADER-005", func(t *testing.T) {
		requireDisposableTarget(t)
		command := exec.Command("node", "setup.mjs", "loader-resume")
		output, err := command.CombinedOutput()
		t.Logf("multipart and Forms restart acceptance:\n%s", output)
		if err != nil || !strings.Contains(string(output), "\nPASS LOADER-005\n") {
			t.Fatalf("Loader restart acceptance did not pass: %v", err)
		}
	})
}

func TestFormsRestartRecovery(t *testing.T) {
	t.Run("FORMS-LIVE-010", func(t *testing.T) {
		requireDisposableTarget(t)
		command := exec.Command("node", "setup.mjs", "forms-resume")
		output, err := command.CombinedOutput()
		t.Logf("Forms attachment and pending submission recovery:\n%s", output)
		if err != nil || strings.TrimSpace(string(output)) != "PASS FORMS-LIVE-010" {
			t.Fatalf("Forms restart recovery did not pass: %v", err)
		}
	})
}

func TestRouterUploadScope(t *testing.T) {
	t.Run("E2E-ROUTER-PATH-004", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-ROUTER-PATH-004", "specs/forms-flow.spec.ts")
	})
}

func TestRouterFormPublicationScope(t *testing.T) {
	t.Run("E2E-ROUTER-PATH-005", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-ROUTER-PATH-005", "specs/router-path-form-publication.spec.ts")
	})
}

func TestRouterAdminOriginProtection(t *testing.T) {
	t.Run("E2E-ROUTER-PATH-006", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-ROUTER-PATH-006", "specs/router-origin-policy.spec.ts")
	})
}

// Locale preference must be exercised while the publication routes still
// have their static targets; retirement removes those targets and is the last
// write scenario in this run.
func TestLocalePreference(t *testing.T) {
	t.Run("E2E-LOC-001", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-LOC-001", "specs/locale-preference.spec.ts")
	})
}

func TestRetirement(t *testing.T) {
	t.Run("E2E-RET-001", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-RET-001", "specs/retirement.spec.ts")
	})
}

func TestRouterRouteCleanup(t *testing.T) {
	t.Run("E2E-ROUTER-PATH-003", func(t *testing.T) {
		runPlaywrightScenario(t, "E2E-ROUTER-PATH-003", "specs/router-z-cleanup.spec.ts")
	})
}

func runPlaywrightScenario(t *testing.T, scenarioID, spec string) {
	t.Helper()
	requireDisposableTarget(t)
	command := exec.Command("node", "node_modules/@playwright/test/cli.js", "test",
		"--config=playwright.config.ts", "--grep="+scenarioID, "--workers=1", "--output=test-results/"+scenarioID, spec)
	command.Env = os.Environ()
	output, err := command.CombinedOutput()
	t.Logf("playwright %s output:\n%s", scenarioID, string(output))
	if err != nil {
		t.Fatalf("playwright %s failed: %v", scenarioID, err)
	}
	if !strings.Contains(string(output), "PASS "+scenarioID) {
		t.Fatalf("playwright %s did not report an exact PASS line", scenarioID)
	}
	if strings.Contains(string(output), "FAIL ") {
		t.Fatalf("playwright %s reported failure", scenarioID)
	}
}

func requireDisposableTarget(t *testing.T) {
	t.Helper()
	if os.Getenv("E2E_DISPOSABLE") != "1" {
		t.Skip("run tests/qa/run-website-router-e2e.sh for a verified disposable target")
	}
}
