#!/usr/bin/env python3
"""Regression tests for the unified test runner's reporting contract."""

from __future__ import annotations

import argparse
import importlib.util
import json
import tempfile
from types import SimpleNamespace
from pathlib import Path
import unittest
from unittest.mock import patch


MODULE_PATH = Path(__file__).with_name("run-test-suite.py")
SPEC = importlib.util.spec_from_file_location("run_test_suite", MODULE_PATH)
assert SPEC is not None and SPEC.loader is not None
RUNNER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RUNNER)


def scenario(scenario_id: str, level: str, coverage: str, execution: str) -> dict[str, object]:
    return {
        "id": scenario_id,
        "level": level,
        "coverage_status": coverage,
        "execution_status": execution,
        "test_symbol": f"TestScenario/{scenario_id}",
        "blocker": "requires disposable resource" if execution == "blocked" else None,
        "source": "unit test fixture",
    }


class GateSelectionTests(unittest.TestCase):
    def test_opt_in_gates_are_absent_by_default(self) -> None:
        config = {
            "gates": [
                {"id": "ledger", "command": ["true"]},
                {"id": "frontend-build", "command": ["pnpm", "build"], "requires_opt_in": "with-build"},
                {"id": "website-integration", "command": ["tests/qa/run-website-red.sh", "integration"]},
            ],
            "go_checks": [],
        }
        args = argparse.Namespace(with_build=False, integration=False, only=[], skip=[])
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["ledger"])

    def test_core_integration_gate_is_also_opt_in(self) -> None:
        config = {
            "gates": [
                {"id": "ledger", "command": ["true"]},
                {"id": "core-integration", "command": ["tests/qa/run-core-red.sh", "integration"]},
            ],
            "go_checks": [],
        }
        args = argparse.Namespace(with_build=False, integration=False, only=[], skip=[])
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            self.assertEqual([gate["id"] for gate in RUNNER.build_gate_list(config, args)], ["ledger"])
        args.integration = True
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            self.assertEqual(
                [gate["id"] for gate in RUNNER.build_gate_list(config, args)],
                ["ledger", "core-integration"],
            )

    def test_core_cache_integration_gate_is_opt_in_and_requires_disposable_database(self) -> None:
        config = json.loads(Path(__file__).with_name("gates.json").read_text(encoding="utf-8"))
        args = argparse.Namespace(
            with_build=False, integration=True, only=["core-cache-integration"], skip=[]
        )
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["core-cache-integration"])
        self.assertEqual(
            gates[0]["requires_env"], ["TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL"]
        )

    def test_coordinator_lifecycle_gate_requires_each_fresh_scenario_database(self) -> None:
        config = json.loads(Path(__file__).with_name("gates.json").read_text(encoding="utf-8"))
        args = argparse.Namespace(
            with_build=False, integration=True, only=["coordinator-lifecycle-integration"], skip=[]
        )
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["coordinator-lifecycle-integration"])
        self.assertEqual(
            gates[0]["requires_env"],
            [
                "TEST_COORDINATOR_WORKFLOW_DATABASE_URL",
                "TEST_COORDINATOR_EXHAUSTED_DATABASE_URL",
                "TEST_COORDINATOR_RESTART_DATABASE_URL",
                "TEST_COORDINATOR_RESTART_PENDING_DATABASE_URL",
                "TEST_COORDINATOR_DELAYED_DATABASE_URL",
                "TEST_COORDINATOR_RETENTION_DATABASE_URL",
                "TEST_COORDINATOR_DEPENDENCY_WAIT_DATABASE_URL",
                "TEST_COORDINATOR_DEPENDENCY_DATABASE_URL",
                "TEST_COORDINATOR_DATABASE_URL",
                "TEST_COORDINATOR_CLASS_CLAIM_DATABASE_URL",
                "TEST_COORDINATOR_CANCEL_DATABASE_URL",
                "TEST_COORDINATOR_JOIN_DATABASE_URL",
                "TEST_COORDINATOR_ISOLATED_POOLS_DATABASE_URL",
                "TEST_COORDINATOR_LIFECYCLE_DATABASE_URL",
            ],
        )

    def test_router_cas_integration_gate_is_opt_in_and_requires_disposable_resources(self) -> None:
        config = json.loads(Path(__file__).with_name("gates.json").read_text(encoding="utf-8"))
        args = argparse.Namespace(
            with_build=False, integration=False, only=["router-cas-integration"], skip=[]
        )
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            self.assertEqual(RUNNER.build_gate_list(config, args), [])
        args.integration = True
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["router-cas-integration"])
        self.assertEqual(
            gates[0]["requires_env"],
            [
                "WEBSITE_TEST_DISPOSABLE",
                "WEBSITE_TEST_RUN_ID",
                "WEBSITE_TEST_POSTGRES_DSN",
                "WEBSITE_TEST_POSTGRES_MIGRATION_DSN",
                "WEBSITE_TEST_S3_BUCKET",
                "WEBSITE_TEST_S3_ENDPOINT",
                "WEBSITE_TEST_S3_ACCESS_KEY",
                "WEBSITE_TEST_S3_SECRET_KEY",
                "TMPDIR",
            ],
        )

    def test_obs_integration_gate_is_opt_in_and_requires_live_stack(self) -> None:
        config = json.loads(Path(__file__).with_name("gates.json").read_text(encoding="utf-8"))
        args = argparse.Namespace(
            with_build=False, integration=False, only=["obs-integration"], skip=[]
        )
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            self.assertEqual(RUNNER.build_gate_list(config, args), [])
        args.integration = True
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["obs-integration"])
        self.assertEqual(
            gates[0]["requires_env"],
            [
                "OBS_TEST_OTEL_ENDPOINT",
                "OBS_TEST_OTEL_FAILURE_ENDPOINT",
                "OBS_TEST_OQ_SEARCH_URL",
                "OBS_TEST_OQ_AUTH",
            ],
        )

    def test_only_and_skip_prefixes_are_exact_filters(self) -> None:
        config = {
            "gates": [
                {"id": "website-unit", "command": ["true"]},
                {"id": "website-contract", "command": ["true"]},
            ],
            "go_checks": [],
        }
        args = argparse.Namespace(
            with_build=False, integration=False, only=["website-u"], skip=["website-contract"]
        )
        with patch.object(RUNNER, "workspace_modules", return_value=[]):
            gates = RUNNER.build_gate_list(config, args)
        self.assertEqual([gate["id"] for gate in gates], ["website-unit"])


class WorkspaceModuleDiscoveryTests(unittest.TestCase):
    def test_normalizes_go_module_paths_before_relativizing_them(self) -> None:
        result = SimpleNamespace(returncode=0, stdout="/tmp/project/core|example/core\n", stderr="")
        with patch.object(RUNNER, "ROOT", Path("/private/tmp/project")), patch(
            "subprocess.run", return_value=result
        ):
            modules = RUNNER.workspace_modules()
        self.assertEqual(modules[0]["dir"], "core")


class LedgerAggregationTests(unittest.TestCase):
    def test_all_declared_ledgers_are_aggregated(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            first = Path(tmp) / "website.json"
            second = Path(tmp) / "core.json"
            first.write_text(json.dumps({"scenarios": [scenario("WEB-001", "unit", "covered", "pass")]}))
            second.write_text(json.dumps({"scenarios": [scenario("CORE-001", "integration", "covered", "pass")]}))
            with patch.object(RUNNER, "LEDGER_PATHS", (first, second)):
                records = RUNNER.read_scenarios()
        self.assertEqual([record["id"] for record in records], ["WEB-001", "CORE-001"])


class ScenarioReportTests(unittest.TestCase):
    def test_historical_pass_and_blocked_remain_in_full_denominator(self) -> None:
        scenarios = [
            scenario("WEB-001", "unit", "covered", "pass"),
            scenario("WEB-002", "integration", "blocked", "blocked"),
            scenario("WEB-003", "contract", "covered", "pass"),
        ]
        with patch.object(RUNNER, "observed_scenario_statuses", return_value={"TestScenario/WEB-003": "pass"}):
            records, counts = RUNNER.scenario_report(scenarios, [])
        self.assertEqual([item["status"] for item in records], ["not_run", "blocked", "pass"])
        self.assertEqual(counts["denominator"], 3)
        self.assertEqual(counts["pass"], 1)
        self.assertEqual(counts["readiness_percent"], 33.33)

    def test_unrelated_test_with_same_id_cannot_prove_execution(self) -> None:
        scenarios = [scenario("WEB-004", "unit", "covered", "pass")]
        with patch.object(RUNNER, "observed_scenario_statuses", return_value={"TestOther/WEB-004": "pass"}):
            records, _ = RUNNER.scenario_report(scenarios, [])
        self.assertEqual(records[0]["status"], "not_run")

    def test_top_level_test_result_proves_an_annotated_scenario(self) -> None:
        record = scenario("CC-014", "unit", "covered", "not_run")
        record["test_symbol"] = "TestCoordinatorStoreOutage"
        log = "    --- PASS: TestCoordinatorStoreOutage (0.01s)\n"
        gate = {"id": "coordinator-unit", "status": "pass", "log": "test-logs/coordinator-unit.log"}
        with patch("pathlib.Path.is_file", return_value=True), patch("pathlib.Path.read_text", return_value=log):
            records, counts = RUNNER.scenario_report([record], [gate])
        self.assertEqual(records[0]["status"], "pass")
        self.assertEqual(counts["pass"], 1)

    def test_individual_results_from_failed_gate_are_preserved(self) -> None:
        log = (
            "    --- PASS: TestScenario/WEB-020 (0.00s)\n"
            "    --- FAIL: TestScenario/WEB-021 (0.00s)\n"
            "    --- SKIP: TestScenario/WEB-022 (0.00s)\n"
        )
        gate = {"id": "website-integration", "status": "fail", "log": "test-logs/website-integration.log"}
        scenarios = [scenario(f"WEB-0{index}", "integration", "covered", "pass") for index in (20, 21, 22)]
        with patch("pathlib.Path.is_file", return_value=True), patch("pathlib.Path.read_text", return_value=log):
            records, counts = RUNNER.scenario_report(scenarios, [gate])
        self.assertEqual([item["status"] for item in records], ["pass", "fail", "blocked"])
        self.assertEqual(counts["pass"], 1)
        self.assertEqual(counts["fail"], 1)

    def test_nested_acceptance_scenario_result_is_observed(self) -> None:
        log = "        --- PASS: TestWebsitePrerenderAcceptance/WEB-020/WEB-031 (3.29s)\n"
        gate = {"id": "website-integration", "status": "pass", "log": "test-logs/website-integration.log"}
        record = scenario("WEB-031", "integration", "covered", "not_run")
        record["test_symbol"] = "TestWebsitePrerenderAcceptance/WEB-020/WEB-031"
        with patch("pathlib.Path.is_file", return_value=True), patch("pathlib.Path.read_text", return_value=log):
            records, counts = RUNNER.scenario_report([record], [gate])
        self.assertEqual(records[0]["status"], "pass")
        self.assertEqual(counts["pass"], 1)

    def test_any_failure_takes_precedence_over_a_duplicate_pass(self) -> None:
        log = (
            "    --- FAIL: TestScenario/WEB-021 (0.00s)\n"
            "    --- PASS: TestScenario/WEB-021 (0.00s)\n"
        )
        gate = {"id": "website-integration", "status": "fail", "log": "test-logs/website-integration.log"}
        with patch("pathlib.Path.is_file", return_value=True), patch("pathlib.Path.read_text", return_value=log):
            observed = RUNNER.observed_scenario_statuses([gate])
        self.assertEqual(observed, {"TestScenario/WEB-021": "fail"})


if __name__ == "__main__":
    unittest.main()
