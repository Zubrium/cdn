#!/usr/bin/env sh
# Run the Coordinator scenario subset with verbose assertion-level Go results.
set -eu

usage() {
	printf '%s\n' "usage: $0 {unit|lifecycle}" >&2
}

if [ "$#" -ne 1 ] || { [ "$1" != "unit" ] && [ "$1" != "lifecycle" ]; }; then
	usage
	exit 64
fi

mode=$1
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
if [ -z "${WEBSITE_CORE_QA_DIR:-}" ]; then
	exec python3 "$root/tests/qa/with-core-workspace.py" -- "$0" "$@"
fi
ledger="$script_dir/core-coordinator-scenarios.json"
checker="$script_dir/scenario-ledger.py"
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/coordinator-acceptance.XXXXXX") || exit $?
trap 'rm -rf "$work_dir"' EXIT HUP INT TERM
overlay="$work_dir/overlay.json"

python3 "$checker" "$ledger" >/dev/null
python3 "$root/tests/go-overlay.py" > "$overlay"

if [ "$mode" = "unit" ]; then
	main_log="$work_dir/main-unit.log"
	core_log="$work_dir/core-unit.log"
	if ! (cd "$root/main" && go test -count=1 -v ./internal/bus) > "$main_log" 2>&1; then
		cat "$main_log" >&2
		exit 1
	fi
	if ! grep -q -- '--- PASS: TestTaskOperationsDispatchThroughAllowlistedBus (' "$main_log"; then
		cat "$main_log" >&2
		printf '%s\n' "static allowlist test produced no PASS result; refusing a zero-test success" >&2
		exit 1
	fi
	if ! (cd "$WEBSITE_CORE_QA_DIR" && go test -count=1 -v -overlay="$overlay" ./application/coordination) > "$core_log" 2>&1; then
		cat "$core_log" >&2
		exit 1
	fi
	for symbol in \
		TestComposeRejectsInvalidDependencyOrderBeforeSideEffects \
		TestTaskExecutorRejectsUnregisteredDynamicChildBeforePersistence \
		TestTaskExecutorNeverInvokesClaimedJoinTask \
		TestWorkflowStartCannotBeSpoofedByPayloadOrCallerMetadata \
		TestRetryDelayIsBoundedAndDeterministic \
		TestWorkflowControlScopesListDetailAndRetry \
		TestWorkflowClientPropagatesStoreOutagesForGetCancelAndStart \
		TestServiceStartFailureIsRetryableAndDoesNotLeakLease \
		TestTaskExecutorFailsClosedWhenDurableStoreIsUnavailable; do
		if ! grep -q -- "--- PASS: $symbol (" "$core_log"; then
			cat "$core_log" >&2
			printf '%s\n' "$symbol produced no PASS result; refusing a zero-test success" >&2
			exit 1
		fi
	done
	cat "$main_log"
	cat "$core_log"
	exit 0
fi

for name in \
	TEST_COORDINATOR_WORKFLOW_DATABASE_URL \
	TEST_COORDINATOR_EXHAUSTED_DATABASE_URL \
	TEST_COORDINATOR_RESTART_DATABASE_URL \
	TEST_COORDINATOR_RESTART_PENDING_DATABASE_URL \
	TEST_COORDINATOR_DELAYED_DATABASE_URL \
	TEST_COORDINATOR_RETENTION_DATABASE_URL \
	TEST_COORDINATOR_DEPENDENCY_WAIT_DATABASE_URL \
	TEST_COORDINATOR_DEPENDENCY_DATABASE_URL \
	TEST_COORDINATOR_DATABASE_URL \
	TEST_COORDINATOR_CLASS_CLAIM_DATABASE_URL \
	TEST_COORDINATOR_CANCEL_DATABASE_URL \
	TEST_COORDINATOR_JOIN_DATABASE_URL \
	TEST_COORDINATOR_ISOLATED_POOLS_DATABASE_URL \
	TEST_COORDINATOR_LIFECYCLE_DATABASE_URL; do
	eval "value=\${$name-}"
	[ -n "$value" ] || { printf '%s\n' "missing fresh disposable Coordinator input: $name" >&2; exit 1; }
done

coordinator_pattern='^(TestDisposableCoordinatorFencesConfigurationEpoch|TestDisposableWorkflowIdempotencyIsScopedAndPayloadBound|TestDisposableTaskClaimsAreScopedToAllowedComponents|TestDisposableWorkflowCancellationRejectsLateFencedCompletion|TestDisposableWorkflowJoinWaitsForEveryDependency|TestDisposableDelayedWorkflowTaskWaitsUntilAvailableAt|TestDisposableCompletedWorkflowResultSurvivesInstanceRestart|TestDisposableRunningTaskResumesAfterInstanceRestart|TestDisposableWorkflowRetentionPrunesExpiredResults|TestDisposableCrossWorkflowDependencyIsRejectedAtomically|TestDisposableTaskWaitsForItsExplicitDependency|TestDisposableExpiredTaskAtMaxAttemptsFailsWorkflow|TestDisposableIsolatedWorkerPoolsRunIndependently|TestDisposableCoordinatorLifecycleSuite)$'
(cd "$WEBSITE_CORE_QA_DIR" && go test -count=1 -v -overlay="$overlay" \
	-run "$coordinator_pattern" ./infrastructure/postgres)
