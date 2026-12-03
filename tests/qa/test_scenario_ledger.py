#!/usr/bin/env python3
"""Regression tests for exact Go acceptance-subtest validation."""

from __future__ import annotations

import importlib.util
import tempfile
from pathlib import Path
import unittest


MODULE_PATH = Path(__file__).with_name("scenario-ledger.py")
SPEC = importlib.util.spec_from_file_location("scenario_ledger", MODULE_PATH)
assert SPEC is not None and SPEC.loader is not None
SCENARIO_LEDGER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(SCENARIO_LEDGER)


class ExactSubtestReceiverTests(unittest.TestCase):
    def assert_exact_subtest(self, source: str, expected: bool) -> None:
        self.assertEqual(
            SCENARIO_LEDGER.source_has_symbol_and_id(
                source,
                "TestScenario/WEB-001",
                "WEB-001",
                require_exact_subtest=True,
            ),
            expected,
        )

    def test_accepts_named_testing_t_receiver(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { t.Run("WEB-001", func(t *testing.T) {}) }\n',
            True,
        )

    def test_accepts_exact_nested_disposable_subtest_path(self) -> None:
        source = '''func TestScenario(t *testing.T) {
	t.Run("WEB-021", func(t *testing.T) {
		t.Run("WEB-033", func(t *testing.T) {})
	})
}
'''
        self.assertTrue(
            SCENARIO_LEDGER.source_has_symbol_and_id(
                source,
                "TestScenario/WEB-021/WEB-033",
                "WEB-033",
                require_exact_subtest=True,
            )
        )

    def test_nested_scenario_requires_the_declared_parent_path(self) -> None:
        source = '''func TestScenario(t *testing.T) {
	t.Run("OTHER", func(t *testing.T) {
		t.Run("WEB-033", func(t *testing.T) {})
	})
}
'''
        self.assertFalse(
            SCENARIO_LEDGER.source_has_symbol_and_id(
                source,
                "TestScenario/WEB-021/WEB-033",
                "WEB-033",
                require_exact_subtest=True,
            )
        )

    def test_accepts_same_scope_short_declaration_reuse(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { t, ok := t, true; _ = ok; t.Run("WEB-001", func(t *testing.T) {}) }\n',
            True,
        )

    def test_rejects_control_statement_short_declaration_shadowing(self) -> None:
        for control in (
            'if t, ok := fake, true; ok { t.Run("WEB-001", func(t *testing.T) {}) }',
            'for t, ok := fake, true; ok; ok = false { t.Run("WEB-001", func(t *testing.T) {}) }',
            'switch t, ok := fake, true; ok { default: t.Run("WEB-001", func(t *testing.T) {}) }',
        ):
            with self.subTest(control=control.split()[0]):
                self.assert_exact_subtest(f'func TestScenario(t *testing.T) {{ {control} }}\n', False)

    def test_rejects_shadow_after_function_literal_in_control_header(self) -> None:
        for control in (
            'if t, ok := fake, func() bool { return true }(); ok { t.Run("WEB-001", func(t *testing.T) {}) }',
            'for t, ok := fake, func() bool { return true }(); ok; ok = false { t.Run("WEB-001", func(t *testing.T) {}) }',
            'switch t, ok := fake, func() bool { return true }(); ok { default: t.Run("WEB-001", func(t *testing.T) {}) }',
        ):
            with self.subTest(control=control.split()[0]):
                self.assert_exact_subtest(f'func TestScenario(t *testing.T) {{ {control} }}\n', False)

    def test_rejects_shadow_after_composite_literal_in_control_header(self) -> None:
        for control in (
            'if t, ok := fake, map[bool]bool{true: true}[true]; ok { t.Run("WEB-001", func(t *testing.T) {}) }',
            'for t, ok := fake, map[bool]bool{true: true}[true]; ok; ok = false { t.Run("WEB-001", func(t *testing.T) {}) }',
            'switch t, ok := fake, map[bool]bool{true: true}[true]; ok { default: t.Run("WEB-001", func(t *testing.T) {}) }',
        ):
            with self.subTest(control=control.split()[0]):
                self.assert_exact_subtest(f'func TestScenario(t *testing.T) {{ {control} }}\n', False)

    def test_range_map_literal_body_preserves_shadowing(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { for t := range map[fakeTestT]bool{fake: true} { t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { for t := range map[fakeTestT]bool{fake: true} { _ = t }; t.Run("WEB-001", func(t *testing.T) {}) }\n',
            True,
        )

    def test_literal_header_shadow_ends_after_control_statement(self) -> None:
        for expression in ('func() bool { return true }()', 'map[bool]bool{true: true}[true]'):
            with self.subTest(expression=expression):
                self.assert_exact_subtest(
                    f'func TestScenario(t *testing.T) {{ if t, ok := fake, {expression}; ok {{ _ = t }}; t.Run("WEB-001", func(t *testing.T) {{}}) }}\n',
                    True,
                )

    def test_named_composite_literal_header_and_range_body(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { if t, ok := fake, Flag{enabled: true}; ok.enabled { t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { for t := range values { t.Run("WEB-001", func(t *testing.T) {}) }; _ = t }\n',
            False,
        )
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { for t := range values { _ = t }; t.Run("WEB-001", func(t *testing.T) {}) }\n',
            True,
        )

    def test_control_statement_shadow_does_not_escape_scope(self) -> None:
        for control in (
            'if t, ok := fake, true; ok { _ = t }',
            'for t, ok := fake, true; ok; ok = false { _ = t }',
            'switch t, ok := fake, true; ok { default: _ = t }',
        ):
            with self.subTest(control=control.split()[0]):
                self.assert_exact_subtest(
                    f'func TestScenario(t *testing.T) {{ {control}; t.Run("WEB-001", func(t *testing.T) {{}}) }}\n',
                    True,
                )

    def test_control_statement_without_receiver_declaration_keeps_parameter(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { if ok := true; ok { t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            True,
        )

    def test_rejects_control_statement_shadow_in_else(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { if t, ok := fake, true; ok { _ = t } else { t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )

    def test_rejects_control_statement_shadow_in_else_if(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { if t, ok := fake, true; ok { _ = t } else if ok { t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )

    def test_rejects_fake_receiver(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { fake.Run("WEB-001", func(t *testing.T) {}) }\n',
            False,
        )

    def test_rejects_parenthesized_var_shadowing(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { { var (t fakeTestT); t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )

    def test_rejects_multi_name_short_declaration_shadowing(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { { t, ok := fake, true; _ = ok; t.Run("WEB-001", func(t *testing.T) {}) } }\n',
            False,
        )

    def test_rejects_subtest_in_nested_function_literal(self) -> None:
        self.assert_exact_subtest(
            'func TestScenario(t *testing.T) { invoke(func() { t.Run("WEB-001", func(t *testing.T) {}) }) }\n',
            False,
        )


class TopLevelScenarioMappingTests(unittest.TestCase):
    def test_validator_accepts_top_level_test_with_scenario_annotation(self) -> None:
        source = '''func TestCoordinatorStoreOutage(t *testing.T) {
	// acceptance-scenario: CC-014
	if got := storeCall(); got == nil { t.Fatal("outage was not propagated") }
}
'''
        record = {
            "id": "CC-014",
            "source": "coordinator spec",
            "level": "unit",
            "preconditions": ["Core test overlay is installed"],
            "input": "store outage",
            "action": "call WorkflowClient.Start",
            "expected_result": "the store error is returned",
            "expected_state": "no success result is fabricated",
            "test_file": "coordinator_test.go",
            "test_symbol": "TestCoordinatorStoreOutage",
            "coverage_status": "covered",
            "execution_status": "not_run",
            "blocker": None,
        }
        with tempfile.TemporaryDirectory() as temporary_directory:
            root = Path(temporary_directory)
            (root / "coordinator_test.go").write_text(source, encoding="utf-8")
            SCENARIO_LEDGER.validate_scenarios([record], root)

    def test_accepts_explicit_scenario_annotation_on_top_level_test(self) -> None:
        source = '''func TestCoordinatorStoreOutage(t *testing.T) {
	// acceptance-scenario: CC-014
	if got := storeCall(); got == nil { t.Fatal("outage was not propagated") }
}
'''
        self.assertTrue(
            SCENARIO_LEDGER.source_has_symbol_and_id(
                source,
                "TestCoordinatorStoreOutage",
                "CC-014",
                require_exact_subtest=True,
            )
        )

    def test_rejects_top_level_test_without_matching_scenario_annotation(self) -> None:
        source = '''func TestCoordinatorStoreOutage(t *testing.T) {
	// acceptance-scenario: CC-013
	if got := storeCall(); got == nil { t.Fatal("outage was not propagated") }
}
'''
        self.assertFalse(
            SCENARIO_LEDGER.source_has_symbol_and_id(
                source,
                "TestCoordinatorStoreOutage",
                "CC-014",
                require_exact_subtest=True,
            )
        )


class ScenarioIdentifierTests(unittest.TestCase):
    def test_accepts_hyphenated_e2e_scenario_ids(self) -> None:
        for scenario_id in ("E2E-PUB-001", "E2E-LOC-001", "E2E-RETIRE-001", "E2E-WEB-001", "WEB-012", "CORE-001"):
            with self.subTest(scenario_id=scenario_id):
                self.assertIsNotNone(SCENARIO_LEDGER.ID_PATTERN.fullmatch(scenario_id))

    def test_accepts_hyphenated_e2e_test_symbols(self) -> None:
        match = SCENARIO_LEDGER.SYMBOL_PATTERN.fullmatch("TestPublication/E2E-PUB-001")
        self.assertIsNotNone(match)
        if match is not None:
            self.assertEqual(match.group(1), "TestPublication")
            self.assertEqual(match.group(2), "E2E-PUB-001")


class UnimplementedBlockedScenarioTests(unittest.TestCase):
    def scenario(self, **overrides: object) -> dict[str, object]:
        value: dict[str, object] = {
            "id": "WEB-030",
            "source": "spec/website",
            "level": "integration",
            "preconditions": ["Production feature runtime is configured."],
            "input": "A real feature ZIP.",
            "action": "Build and hydrate a page.",
            "expected_result": "Hydratable feature markup is delivered.",
            "expected_state": "No partial artifact is active.",
            "test_file": None,
            "test_symbol": None,
            "coverage_status": "blocked",
            "execution_status": "blocked",
            "blocker": "Production runtime is not wired.",
        }
        value.update(overrides)
        return value

    def test_unimplemented_blocker_can_remain_in_ledger_without_fake_test(self) -> None:
        SCENARIO_LEDGER.validate_scenarios([self.scenario()], Path("."))

    def test_unmapped_scenario_must_be_blocked(self) -> None:
        with self.assertRaisesRegex(SCENARIO_LEDGER.LedgerError, "test mapping is allowed only for blocked"):
            SCENARIO_LEDGER.validate_scenarios(
                [self.scenario(coverage_status="covered", execution_status="pass", blocker=None)], Path(".")
            )

    def test_test_file_and_symbol_must_be_both_present_or_absent(self) -> None:
        with self.assertRaisesRegex(SCENARIO_LEDGER.LedgerError, "test_file and test_symbol must both be null or strings"):
            SCENARIO_LEDGER.validate_scenarios(
                [self.scenario(test_file="tests/example_test.go")], Path(".")
            )


class TestTargetSelectionTests(unittest.TestCase):
    def test_targets_pair_test_file_with_exact_symbol(self) -> None:
        scenarios = [
            {
                "level": "integration",
                "coverage_status": "covered",
                "test_file": "tests/go/main/cmd/zubrium/example_test.go",
                "test_symbol": "TestExample/WEB-018",
            },
            {
                "level": "integration",
                "coverage_status": "blocked",
                "test_file": "tests/go/engines/website/example_test.go",
                "test_symbol": "TestBlocked/WEB-012",
            },
        ]
        self.assertEqual(
            SCENARIO_LEDGER.selected_test_targets(scenarios, "integration"),
            ["tests/go/main/cmd/zubrium/example_test.go|TestExample/WEB-018"],
        )

    def test_grouped_targets_run_each_test_once_and_keep_all_exact_symbols(self) -> None:
        scenarios = [
            {
                "level": "integration",
                "coverage_status": "covered",
                "test_file": "tests/go/main/cmd/zubrium/prerender_test.go",
                "test_symbol": "TestPrerender/WEB-020",
            },
            {
                "level": "integration",
                "coverage_status": "covered",
                "test_file": "tests/go/main/cmd/zubrium/prerender_test.go",
                "test_symbol": "TestPrerender/WEB-020/WEB-031",
            },
            {
                "level": "integration",
                "coverage_status": "covered",
                "test_file": "tests/go/main/cmd/zubrium/prerender_test.go",
                "test_symbol": "TestPrerender/WEB-020/WEB-032",
            },
            {
                "level": "integration",
                "coverage_status": "covered",
                "test_file": "tests/go/main/cmd/zubrium/publication_test.go",
                "test_symbol": "TestPublication/WEB-021/WEB-033",
            },
        ]

        self.assertEqual(
            SCENARIO_LEDGER.grouped_test_targets(scenarios, "integration"),
            [
                (
                    "tests/go/main/cmd/zubrium/prerender_test.go",
                    "TestPrerender",
                    ("TestPrerender/WEB-020", "TestPrerender/WEB-020/WEB-031", "TestPrerender/WEB-020/WEB-032"),
                ),
                (
                    "tests/go/main/cmd/zubrium/publication_test.go",
                    "TestPublication",
                    ("TestPublication/WEB-021/WEB-033",),
                ),
            ],
        )

    def test_web030_browser_acceptance_is_not_selected_as_go_integration(self) -> None:
        scenarios = SCENARIO_LEDGER.read_scenarios(Path(__file__).with_name("website-scenarios.json"))
        browser_scenario = next(scenario for scenario in scenarios if scenario["id"] == "WEB-030")

        self.assertEqual(browser_scenario["level"], "e2e")
        target = "tests/e2e/e2e_shim_test.go|TestPlacementHydration/WEB-030"
        self.assertNotIn(target, SCENARIO_LEDGER.selected_test_targets(scenarios, "integration"))
        self.assertIn(target, SCENARIO_LEDGER.selected_test_targets(scenarios, "e2e"))


class ScriptScenarioMappingTests(unittest.TestCase):
    def scenario(self, **overrides):
        value = {
            "id": "WEB-038",
            "source": "Website build recovery specification",
            "level": "integration",
            "preconditions": ["A disposable full-profile system is available"],
            "input": "A queued build without a Coordinator receipt",
            "action": "Run the production restart acceptance script",
            "expected_result": "One durable workflow is recovered and the build reaches ready",
            "expected_state": "The same workflow survives a second process restart",
            "test_file": "run-website-build-recovery-e2e.sh",
            "test_symbol": "Script/WEB-038",
            "coverage_status": "covered",
            "execution_status": "pass",
            "blocker": None,
        }
        value.update(overrides)
        return value

    def test_accepts_exact_shell_acceptance_mapping_without_go_target(self) -> None:
        source = "#!/usr/bin/env bash\n# acceptance-scenario: WEB-038\nprintf 'WEB-038 PASS: recovered\\n'\n"
        with tempfile.TemporaryDirectory() as temporary_directory:
            root = Path(temporary_directory)
            (root / "run-website-build-recovery-e2e.sh").write_text(source, encoding="utf-8")
            scenario = self.scenario()

            SCENARIO_LEDGER.validate_scenarios([scenario], root)

            self.assertEqual(SCENARIO_LEDGER.selected_test_targets([scenario], "integration"), [])

    def test_rejects_shell_mapping_without_the_scenario_pass_contract(self) -> None:
        source = "#!/usr/bin/env bash\n# acceptance-scenario: WEB-038\nprintf 'done\\n'\n"
        with tempfile.TemporaryDirectory() as temporary_directory:
            root = Path(temporary_directory)
            (root / "run-website-build-recovery-e2e.sh").write_text(source, encoding="utf-8")

            with self.assertRaisesRegex(SCENARIO_LEDGER.LedgerError, "exact scenario PASS marker"):
                SCENARIO_LEDGER.validate_scenarios([self.scenario()], root)


if __name__ == "__main__":
    unittest.main()
