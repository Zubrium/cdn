#!/usr/bin/env sh
# Run the pinned Core module’s own verification suite.
# Credentials and DSNs are read from QA_ENV_FILE and are
# never printed or stored by this script.
set -eu

if [ "$#" -ne 1 ]; then
	printf '%s\n' "usage: QA_ENV_FILE=/path/to/private/env $0 run" >&2
	exit 64
fi
if [ "$1" != "run" ]; then
	printf '%s\n' "unknown command: $1" >&2
	exit 64
fi
: "${QA_ENV_FILE:?set QA_ENV_FILE to a private environment file}"

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
set -a
. "$QA_ENV_FILE"
set +a
if [ "${CORE_QA_S3_MOCK:-0}" = "1" ]; then
	# MinIO does not implement GetPublicAccessBlock. In this explicit mode Core's
	# S3 acceptance uses its isolated protocol mock; MinIO data-plane coverage is
	# exercised by the Website/Router E2E stack through the boundary proxy.
	unset TEST_CORE_S3_ENDPOINT TEST_CORE_S3_BUCKET TEST_CORE_S3_ACCESS_KEY TEST_CORE_S3_SECRET_KEY
	unset TEST_CORE_PLATFORM_S3_ENDPOINT TEST_CORE_PLATFORM_S3_BUCKET
	unset TEST_CORE_PLATFORM_S3_ACCESS_KEY TEST_CORE_PLATFORM_S3_SECRET_KEY
fi

for suite in unit lint e2e vet build; do
	"$script_dir/run-core-module-test.sh" "$suite"
done
