#!/usr/bin/env python3
"""Validate scenario ledgers and report their coverage/execution counts."""

from __future__ import annotations

import argparse
from functools import lru_cache
import os
import subprocess
import json
import re
import sys
from collections.abc import Iterable
from pathlib import Path
from typing import Any

LEVELS = frozenset({"unit", "contract", "integration", "e2e"})
COVERAGE_STATUSES = frozenset({"covered", "blocked", "gap"})
EXECUTION_STATUSES = frozenset({"not_run", "pass", "fail", "blocked"})
REQUIRED_FIELDS = frozenset(
    {
        "id",
        "source",
        "level",
        "preconditions",
        "input",
        "action",
        "expected_result",
        "expected_state",
        "test_file",
        "test_symbol",
        "coverage_status",
        "execution_status",
        "blocker",
    }
)
ID_PATTERN = re.compile(r"^[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)*-[0-9]{3}$")
SYMBOL_PATTERN = re.compile(
    r"^(Test[A-Za-z0-9_]+)(?:/((?:[A-Za-z0-9_-]+/)*[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)*-[0-9]{3}))?$"
)
SCRIPT_SYMBOL_PATTERN = re.compile(r"^Script/([A-Z][A-Z0-9]*(?:-[A-Z0-9]+)*-[0-9]{3})$")


@lru_cache(maxsize=1)
def core_module_directory(root: Path) -> Path:
    env = {**os.environ, "GOWORK": "off", "GO111MODULE": "on"}
    try:
        result = subprocess.run(
            ["go", "mod", "download", "-json", "github.com/Zubrium/core/v3"],
            cwd=root / "main", env=env, check=True, capture_output=True, text=True,
        )
        return Path(json.loads(result.stdout)["Dir"])
    except (OSError, subprocess.CalledProcessError, KeyError, ValueError) as error:
        raise LedgerError("cannot resolve the pinned Core module") from error


def resolve_test_file(root: Path, relative: Path) -> Path:
    if relative.parts and relative.parts[0] == "core-module":
        return core_module_directory(root).joinpath(*relative.parts[1:])
    return root / relative


class LedgerError(ValueError):
    """A ledger violates its stable scenario contract."""


def project_root() -> Path:
    return Path(__file__).resolve().parents[2]


def read_scenarios(path: Path) -> list[dict[str, Any]]:
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except OSError as error:
        raise LedgerError(f"cannot read ledger {path}: {error}") from error
    except json.JSONDecodeError as error:
        raise LedgerError(f"invalid JSON in {path}: {error}") from error

    if isinstance(payload, list):
        scenarios = payload
    elif isinstance(payload, dict) and isinstance(payload.get("scenarios"), list):
        scenarios = payload["scenarios"]
    else:
        raise LedgerError("ledger must be an array or an object containing a scenarios array")

    if not scenarios:
        raise LedgerError("ledger must contain at least one scenario")
    if not all(isinstance(scenario, dict) for scenario in scenarios):
        raise LedgerError("every scenario must be a JSON object")
    return scenarios


def require_nonempty_string(record: dict[str, Any], field: str, scenario_id: str) -> str:
    value = record.get(field)
    if not isinstance(value, str) or not value.strip():
        raise LedgerError(f"{scenario_id}: {field} must be a non-empty string")
    return value


def source_has_symbol_and_id(
    source: str, symbol: str, scenario_id: str, *, require_exact_subtest: bool = False
) -> bool:
    match = SYMBOL_PATTERN.fullmatch(symbol)
    if match is None:
        return False
    function_name, symbol_path = match.groups()
    function = re.compile(rf"(?m)^func\s+{re.escape(function_name)}\s*\(")
    function_match = function.search(source)
    if function_match is None:
        return False
    if require_exact_subtest:
        if symbol_path is None:
            opening = next_go_code_character(source, function_match.end(), "{")
            if opening is None:
                return False
            body = go_function_body(source, opening)
            return body is not None and re.search(
                rf"(?m)^\s*//\s*acceptance-scenario:\s*{re.escape(scenario_id)}\s*$", body
            ) is not None
        labels = tuple(symbol_path.split("/"))
        return source_has_exact_subtest(source, function_match.end(), labels)
    expected_id = symbol_path.split("/")[-1] if symbol_path else scenario_id
    return re.search(rf"[\"'`]({re.escape(expected_id)})[\"'`]", source) is not None


def source_has_exact_subtest(source: str, function_header_end: int, scenario_path: tuple[str, ...]) -> bool:
    opening = next_go_code_character(source, function_header_end, "{")
    if opening is None:
        return False
    testing_parameters = go_testing_t_parameter_names(source[function_header_end:opening])
    if not testing_parameters:
        return False
    body = go_function_body(source, opening)
    if body is None:
        return False
    return go_body_has_subtest_path(go_tokens(body), testing_parameters, scenario_path)


def go_body_has_exact_subtest(
    tokens: list[tuple[str, str]], testing_parameters: set[str], scenario_id: str
) -> bool:
    return go_body_has_subtest_path(tokens, testing_parameters, (scenario_id,))


def go_body_has_subtest_path(
    tokens: list[tuple[str, str]], testing_parameters: set[str], scenario_path: tuple[str, ...]
) -> bool:
    if not scenario_path:
        return False
    shadowed_scopes: list[set[str]] = [set()]
    control_ends: list[int] = []
    index = 0
    while index < len(tokens):
        token = tokens[index]
        if token == ("identifier", "func"):
            index = skip_go_function_literal(tokens, index)
            continue
        if token[0] == "identifier" and token[1] in {"if", "for", "switch"}:
            end = go_control_statement_end(tokens, index)
            if end is not None:
                shadowed_scopes.append(set())
                control_ends.append(end)
        if token == ("punctuation", "{"):
            shadowed_scopes.append(set())
            index += 1
            continue
        if token == ("punctuation", "}"):
            if len(shadowed_scopes) > 1:
                shadowed_scopes.pop()
            while control_ends and control_ends[-1] == index:
                control_ends.pop()
                shadowed_scopes.pop()
            index += 1
            continue
        if token == ("identifier", "var"):
            shadowed_scopes[-1].update(go_var_declaration_names(tokens, index))
        if token == ("punctuation", ":") and index + 1 < len(tokens) and tokens[index + 1] == (
            "punctuation",
            "=",
        ):
            names = go_short_declaration_names(tokens, index)
            if len(shadowed_scopes) > 1:
                shadowed_scopes[-1].update(names)
            else:
                shadowed_scopes[-1].update(names - testing_parameters)
        if (
            token[0] == "identifier"
            and token[1] in testing_parameters
            and not any(token[1] in scope for scope in shadowed_scopes)
            and index + 4 < len(tokens)
            and tokens[index + 1] == ("punctuation", ".")
            and tokens[index + 2] == ("identifier", "Run")
            and tokens[index + 3] == ("punctuation", "(")
            and tokens[index + 4] == ("string", scenario_path[0])
        ):
            if len(scenario_path) == 1:
                return True
            callback = go_run_callback_literal(tokens, index + 5)
            if callback is not None:
                parameters, body = callback
                callback_receivers = go_testing_t_parameter_names_from_tokens(parameters)
                if callback_receivers and go_body_has_subtest_path(body, callback_receivers, scenario_path[1:]):
                    return True
        index += 1
    return False


def go_run_callback_literal(
    tokens: list[tuple[str, str]], start: int
) -> tuple[list[tuple[str, str]], list[tuple[str, str]]] | None:
    """Return a Run call's inline callback parameters and body, if present."""
    index = start
    depth = 1
    while index < len(tokens) and depth:
        token = tokens[index]
        if token == ("punctuation", ")"):
            depth -= 1
        elif token == ("punctuation", "("):
            depth += 1
        elif token == ("identifier", "func") and depth == 1:
            opening_parameters = index + 1
            if opening_parameters >= len(tokens) or tokens[opening_parameters] != ("punctuation", "("):
                return None
            parameter_depth = 1
            closing_parameters = opening_parameters + 1
            while closing_parameters < len(tokens) and parameter_depth:
                current = tokens[closing_parameters]
                if current == ("punctuation", "("):
                    parameter_depth += 1
                elif current == ("punctuation", ")"):
                    parameter_depth -= 1
                closing_parameters += 1
            if parameter_depth:
                return None
            opening_body = closing_parameters
            while opening_body < len(tokens) and tokens[opening_body] != ("punctuation", "{"):
                opening_body += 1
            if opening_body >= len(tokens):
                return None
            end_body = go_matching_brace_end(tokens, opening_body)
            if end_body > len(tokens):
                return None
            return tokens[opening_parameters + 1 : closing_parameters - 1], tokens[opening_body + 1 : end_body - 1]
        index += 1
    return None


def go_testing_t_parameter_names_from_tokens(tokens: list[tuple[str, str]]) -> set[str]:
    """Find named `*testing.T` parameters in an inline Go function signature."""
    names: set[str] = set()
    for index in range(len(tokens) - 4):
        if (
            tokens[index][0] == "identifier"
            and tokens[index + 1] == ("punctuation", "*")
            and tokens[index + 2] == ("identifier", "testing")
            and tokens[index + 3] == ("punctuation", ".")
            and tokens[index + 4] == ("identifier", "T")
        ):
            names.add(tokens[index][1])
    return names


def go_control_statement_end(tokens: list[tuple[str, str]], start: int) -> int | None:
    """Locate the final body brace, including an if statement's else arms."""
    index = go_control_body_open(tokens, start + 1)
    if index is None:
        return None
    depth = 0
    while index < len(tokens):
        if tokens[index] == ("punctuation", "{"):
            depth += 1
        elif tokens[index] == ("punctuation", "}"):
            depth -= 1
            if depth == 0:
                if tokens[start] == ("identifier", "if") and index + 1 < len(tokens) and tokens[index + 1] == ("identifier", "else"):
                    index += 2
                    if index < len(tokens) and tokens[index] == ("identifier", "if"):
                        index += 1
                    next_body = go_control_body_open(tokens, index)
                    if next_body is None:
                        return None
                    index = next_body
                    continue
                return index
        index += 1
    return None


def go_control_body_open(tokens: list[tuple[str, str]], start: int) -> int | None:
    """Find a control body without treating header function/composite literals as bodies."""
    index = start
    parentheses = brackets = 0
    segment_start = start
    while index < len(tokens):
        token = tokens[index]
        if token == ("identifier", "func"):
            index = skip_go_function_literal(tokens, index)
            continue
        if token == ("punctuation", "("):
            parentheses += 1
        elif token == ("punctuation", ")"):
            parentheses -= 1
        elif token == ("punctuation", "["):
            brackets += 1
        elif token == ("punctuation", "]"):
            brackets -= 1
        elif token == ("punctuation", ";") and not parentheses and not brackets:
            segment_start = index + 1
        elif token == ("punctuation", "{") and not parentheses and not brackets:
            if go_header_composite_literal(tokens, segment_start, index):
                index = go_matching_brace_end(tokens, index)
                continue
            return index
        index += 1
    return None


def go_matching_brace_end(tokens: list[tuple[str, str]], opening: int) -> int:
    depth = 0
    for index in range(opening, len(tokens)):
        if tokens[index] == ("punctuation", "{"):
            depth += 1
        elif tokens[index] == ("punctuation", "}"):
            depth -= 1
            if depth == 0:
                return index + 1
    return len(tokens)


def go_header_composite_literal(tokens: list[tuple[str, str]], start: int, opening: int) -> bool:
    """Recognize type literals, not an indexed condition followed by its body."""
    prefix = tokens[start:opening]
    if tokens[opening - 1][0] == "identifier" or tokens[opening - 1] == ("punctuation", "]"):
        if any(token == ("identifier", "map") for token in prefix) and any(
            token == ("punctuation", "]") for token in prefix
        ):
            return True
    if tokens[opening - 1] == ("punctuation", "]") and any(
        prefix[index : index + 2] == [("punctuation", "["), ("punctuation", "]")]
        for index in range(len(prefix) - 1)
    ):
        return True
    # A named type in an init expression is ambiguous with a condition name.
    # Require both the declaration and the separating semicolon after its literal.
    if tokens[opening - 1][0] == "identifier" and any(
        prefix[index : index + 2] == [("punctuation", ":"), ("punctuation", "=")]
        for index in range(len(prefix) - 1)
    ):
        end = go_matching_brace_end(tokens, opening)
        if ("identifier", "range") in prefix:
            return end < len(tokens) and tokens[end] == ("punctuation", "{")
        return end < len(tokens) and tokens[end] == ("punctuation", ";")
    return False


def go_var_declaration_names(tokens: list[tuple[str, str]], index: int) -> set[str]:
    if index + 1 >= len(tokens):
        return set()
    if tokens[index + 1] == ("punctuation", "("):
        return go_parenthesized_var_declaration_names(tokens, index + 1)
    return go_declaration_name_list(tokens, index + 1)


def go_parenthesized_var_declaration_names(tokens: list[tuple[str, str]], opening: int) -> set[str]:
    names: set[str] = set()
    index = opening + 1
    start_of_spec = True
    depth = 1
    while index < len(tokens) and depth:
        token = tokens[index]
        if token == ("punctuation", "("):
            depth += 1
        elif token == ("punctuation", ")"):
            depth -= 1
            start_of_spec = depth == 1
        elif depth == 1 and start_of_spec and token[0] == "identifier":
            names.update(go_declaration_name_list(tokens, index))
            start_of_spec = False
        elif depth == 1 and token == ("punctuation", ";"):
            start_of_spec = True
        index += 1
    return names


def go_declaration_name_list(tokens: list[tuple[str, str]], index: int) -> set[str]:
    names: set[str] = set()
    while index < len(tokens) and tokens[index][0] == "identifier":
        names.add(tokens[index][1])
        if index + 1 >= len(tokens) or tokens[index + 1] != ("punctuation", ","):
            break
        index += 2
    return names


def go_short_declaration_names(tokens: list[tuple[str, str]], colon: int) -> set[str]:
    names: list[str] = []
    index = colon - 1
    expect_name = True
    while index >= 0:
        token = tokens[index]
        if expect_name:
            if token[0] != "identifier":
                return set()
            names.append(token[1])
            expect_name = False
        elif token == ("punctuation", ","):
            expect_name = True
        else:
            break
        index -= 1
    return set(names) if names and not expect_name else set()


def skip_go_function_literal(tokens: list[tuple[str, str]], index: int) -> int:
    while index < len(tokens) and tokens[index] != ("punctuation", "{"):
        index += 1
    if index == len(tokens):
        return index
    depth = 0
    while index < len(tokens):
        if tokens[index] == ("punctuation", "{"):
            depth += 1
        elif tokens[index] == ("punctuation", "}"):
            depth -= 1
            if depth == 0:
                return index + 1
        index += 1
    return index


def go_testing_t_parameter_names(function_header: str) -> set[str]:
    tokens = go_tokens(function_header)
    names: set[str] = set()
    for index in range(1, len(tokens) - 3):
        if (
            tokens[index - 1][0] == "identifier"
            and tokens[index] == ("punctuation", "*")
            and tokens[index + 1] == ("identifier", "testing")
            and tokens[index + 2] == ("punctuation", ".")
            and tokens[index + 3] == ("identifier", "T")
        ):
            names.add(tokens[index - 1][1])
    return names


def go_function_body(source: str, opening: int) -> str | None:
    depth = 0
    index = opening
    while index < len(source):
        character = source[index]
        if character in {'"', "'", "`"}:
            index = consume_go_string(source, index)
            continue
        if source.startswith("//", index):
            newline = source.find("\n", index + 2)
            index = len(source) if newline == -1 else newline + 1
            continue
        if source.startswith("/*", index):
            closing_comment = source.find("*/", index + 2)
            if closing_comment == -1:
                return None
            index = closing_comment + 2
            continue
        if character == "{":
            depth += 1
        elif character == "}":
            depth -= 1
            if depth == 0:
                return source[opening + 1 : index]
        index += 1
    return None


def next_go_code_character(source: str, index: int, expected: str) -> int | None:
    while index < len(source):
        if source[index] in {'"', "'", "`"}:
            index = consume_go_string(source, index)
            continue
        if source.startswith("//", index):
            newline = source.find("\n", index + 2)
            index = len(source) if newline == -1 else newline + 1
            continue
        if source.startswith("/*", index):
            closing_comment = source.find("*/", index + 2)
            if closing_comment == -1:
                return None
            index = closing_comment + 2
            continue
        if source[index] == expected:
            return index
        index += 1
    return None


def consume_go_string(source: str, start: int) -> int:
    quote = source[start]
    index = start + 1
    if quote == "`":
        closing = source.find("`", index)
        return len(source) if closing == -1 else closing + 1
    while index < len(source):
        if source[index] == "\\":
            index += 2
            continue
        if source[index] == quote:
            return index + 1
        index += 1
    return len(source)


def go_tokens(source: str) -> list[tuple[str, str]]:
    tokens: list[tuple[str, str]] = []
    index = 0
    while index < len(source):
        character = source[index]
        if character.isspace():
            index += 1
            continue
        if source.startswith("//", index):
            newline = source.find("\n", index + 2)
            index = len(source) if newline == -1 else newline + 1
            continue
        if source.startswith("/*", index):
            closing_comment = source.find("*/", index + 2)
            if closing_comment == -1:
                return tokens
            index = closing_comment + 2
            continue
        if character in {'"', "'", "`"}:
            end = consume_go_string(source, index)
            if end > len(source) or end == len(source) and source[-1:] != character:
                return tokens
            tokens.append(("string", source[index + 1 : end - 1]))
            index = end
            continue
        if character.isalpha() or character == "_":
            end = index + 1
            while end < len(source) and (source[end].isalnum() or source[end] == "_"):
                end += 1
            tokens.append(("identifier", source[index:end]))
            index = end
            continue
        tokens.append(("punctuation", character))
        index += 1
    return tokens


def validate_scenarios(scenarios: Iterable[dict[str, Any]], root: Path) -> None:
    seen_ids: set[str] = set()
    for index, scenario in enumerate(scenarios, start=1):
        scenario_id = scenario.get("id")
        display_id = scenario_id if isinstance(scenario_id, str) else f"record {index}"
        missing = sorted(REQUIRED_FIELDS.difference(scenario))
        if missing:
            raise LedgerError(f"{display_id}: missing required fields: {', '.join(missing)}")
        if not isinstance(scenario_id, str) or not ID_PATTERN.fullmatch(scenario_id):
            raise LedgerError(f"{display_id}: id must match {ID_PATTERN.pattern}")
        if scenario_id in seen_ids:
            raise LedgerError(f"{scenario_id}: duplicate scenario id")
        seen_ids.add(scenario_id)

        for field in ("source", "input", "action", "expected_result", "expected_state"):
            require_nonempty_string(scenario, field, scenario_id)

        preconditions = scenario["preconditions"]
        if not isinstance(preconditions, list) or not preconditions or not all(
            isinstance(item, str) and item.strip() for item in preconditions
        ):
            raise LedgerError(f"{scenario_id}: preconditions must be a non-empty array of non-empty strings")

        level = scenario["level"]
        if level not in LEVELS:
            raise LedgerError(f"{scenario_id}: unsupported level {level!r}")
        coverage_status = scenario["coverage_status"]
        if coverage_status not in COVERAGE_STATUSES:
            raise LedgerError(f"{scenario_id}: unsupported coverage_status {coverage_status!r}")
        execution_status = scenario["execution_status"]
        if execution_status not in EXECUTION_STATUSES:
            raise LedgerError(f"{scenario_id}: unsupported execution_status {execution_status!r}")

        blocker = scenario["blocker"]
        is_blocked = coverage_status == "blocked" or execution_status == "blocked"
        if is_blocked and (not isinstance(blocker, str) or not blocker.strip()):
            raise LedgerError(f"{scenario_id}: blocked scenario requires an exact non-empty blocker")
        if not is_blocked and blocker is not None:
            raise LedgerError(f"{scenario_id}: non-blocked scenario must use blocker: null")
        test_file = scenario["test_file"]
        test_symbol = scenario["test_symbol"]
        if test_file is None and test_symbol is None:
            if coverage_status != "blocked" or execution_status != "blocked":
                raise LedgerError(f"{scenario_id}: test mapping is allowed only for blocked scenarios")
            continue
        if not isinstance(test_file, str) or not test_file.strip() or not isinstance(test_symbol, str) or not test_symbol.strip():
            raise LedgerError(f"{scenario_id}: test_file and test_symbol must both be null or strings")

        script_match = SCRIPT_SYMBOL_PATTERN.fullmatch(test_symbol)
        if script_match is not None:
            mapped_scenario_id = script_match.group(1)
            if mapped_scenario_id != scenario_id:
                raise LedgerError(f"{scenario_id}: script mapping must name its exact scenario ID")
            relative_test_file = Path(test_file)
            if relative_test_file.is_absolute() or ".." in relative_test_file.parts:
                raise LedgerError(f"{scenario_id}: test_file must be a repository-relative path")
            if relative_test_file.suffix != ".sh":
                raise LedgerError(f"{scenario_id}: script mapping requires a .sh test_file")
            test_path = resolve_test_file(root, relative_test_file)
            if not test_path.is_file():
                raise LedgerError(f"{scenario_id}: test_file does not exist: {relative_test_file}")
            try:
                source = test_path.read_text(encoding="utf-8")
            except OSError as error:
                raise LedgerError(f"{scenario_id}: cannot read {relative_test_file}: {error}") from error
            annotation = re.compile(rf"(?m)^# acceptance-scenario: {re.escape(scenario_id)}$")
            pass_marker = re.compile(rf"{re.escape(scenario_id)}\s+PASS:")
            if annotation.search(source) is None or pass_marker.search(source) is None:
                raise LedgerError(f"{scenario_id}: script must declare the scenario and exact scenario PASS marker")
            continue

        if coverage_status == "covered" and test_symbol.startswith("TestWebsiteScenarioLedger/"):
            raise LedgerError(f"{scenario_id}: ledger validator is not a substantive covered test")

        symbol_match = SYMBOL_PATTERN.fullmatch(test_symbol)
        symbol_path = symbol_match.group(2) if symbol_match is not None else None
        if symbol_path is not None and symbol_path.split("/")[-1] != scenario_id:
            raise LedgerError(f"{scenario_id}: test_symbol must name its exact {scenario_id} subtest")

        relative_test_file = Path(test_file)
        if relative_test_file.is_absolute() or ".." in relative_test_file.parts:
            raise LedgerError(f"{scenario_id}: test_file must be a repository-relative path")
        test_path = resolve_test_file(root, relative_test_file)
        if not test_path.is_file():
            raise LedgerError(f"{scenario_id}: test_file does not exist: {relative_test_file}")
        try:
            source = test_path.read_text(encoding="utf-8")
        except OSError as error:
            raise LedgerError(f"{scenario_id}: cannot read {relative_test_file}: {error}") from error
        if not source_has_symbol_and_id(
            source,
            test_symbol,
            scenario_id,
            require_exact_subtest=coverage_status == "covered",
        ):
            raise LedgerError(
                f"{scenario_id}: {relative_test_file} does not contain test symbol/ID {test_symbol!r}"
            )


def print_report(scenarios: list[dict[str, Any]]) -> None:
    denominator = len(scenarios)
    covered = sum(scenario["coverage_status"] == "covered" for scenario in scenarios)
    gaps = sum(scenario["coverage_status"] == "gap" for scenario in scenarios)
    blockers = sum(scenario["coverage_status"] == "blocked" for scenario in scenarios)
    passed = sum(scenario["execution_status"] == "pass" for scenario in scenarios)
    failed = sum(scenario["execution_status"] == "fail" for scenario in scenarios)
    not_run = sum(scenario["execution_status"] == "not_run" for scenario in scenarios)
    execution_blocked = sum(scenario["execution_status"] == "blocked" for scenario in scenarios)
    coverage_percent = (covered / denominator * 100) if denominator else 0.0

    print(f"denominator: {denominator}")
    print(f"covered: {covered}")
    print(f"coverage_percent: {coverage_percent:.2f}")
    print(f"gaps: {gaps}")
    print(f"blockers: {blockers}")
    print(f"execution_pass: {passed}")
    print(f"execution_fail: {failed}")
    print(f"execution_not_run: {not_run}")
    print(f"execution_blocked: {execution_blocked}")


def selected_symbols(scenarios: list[dict[str, Any]], level: str) -> list[str]:
    symbols: set[str] = set()
    for scenario in scenarios:
        if scenario["level"] != level or scenario["coverage_status"] != "covered":
            continue
        match = SYMBOL_PATTERN.fullmatch(scenario["test_symbol"])
        if match is not None:  # Script scenarios run through their dedicated acceptance runner.
            symbols.add(match.group(1))
    return sorted(symbols)


def selected_test_targets(scenarios: list[dict[str, Any]], level: str) -> list[str]:
    targets: set[str] = set()
    for scenario in scenarios:
        if scenario["level"] != level or scenario["coverage_status"] != "covered":
            continue
        if SCRIPT_SYMBOL_PATTERN.fullmatch(scenario["test_symbol"]) is not None:
            continue
        targets.add(f"{scenario['test_file']}|{scenario['test_symbol']}")
    return sorted(targets)


def grouped_test_targets(scenarios: list[dict[str, Any]], level: str) -> list[tuple[str, str, tuple[str, ...]]]:
    groups: dict[tuple[str, str], set[str]] = {}
    for target in selected_test_targets(scenarios, level):
        test_file, symbol = target.split("|", 1)
        top_level = symbol.split("/", 1)[0]
        groups.setdefault((test_file, top_level), set()).add(symbol)
    return [
        (test_file, top_level, tuple(sorted(symbols)))
        for (test_file, top_level), symbols in sorted(groups.items())
    ]


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--test-symbols",
        choices=sorted(LEVELS),
        metavar="LEVEL",
        help="print unique top-level Go test symbols for covered scenarios at the selected level after validation",
    )
    parser.add_argument(
        "--test-targets",
        choices=sorted(LEVELS),
        metavar="LEVEL",
        help="print repository-relative test file and exact symbol pairs for covered scenarios at the selected level",
    )
    parser.add_argument(
        "--test-groups",
        choices=sorted(LEVELS),
        metavar="LEVEL",
        help="print each top-level Go test once with all exact covered scenario symbols at the selected level",
    )
    parser.add_argument("ledger", type=Path, help="path to a scenario ledger JSON file")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    try:
        scenarios = read_scenarios(args.ledger)
        validate_scenarios(scenarios, project_root())
    except LedgerError as error:
        print(f"scenario-ledger: error: {error}", file=sys.stderr)
        return 1

    if args.test_symbols:
        print("\n".join(selected_symbols(scenarios, args.test_symbols)))
    elif args.test_targets:
        print("\n".join(selected_test_targets(scenarios, args.test_targets)))
    elif args.test_groups:
        for test_file, top_level, symbols in grouped_test_targets(scenarios, args.test_groups):
            print(f"{test_file}|{top_level}|{','.join(symbols)}")
    else:
        print_report(scenarios)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
