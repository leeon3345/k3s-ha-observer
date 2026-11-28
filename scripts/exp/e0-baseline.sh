#!/usr/bin/env bash
# E0 baseline: traffic only, no fault, 30 minutes (HOLD_E0). Every incident the
# Hub opens meanwhile is a false positive and is counted as such: this is the
# evidence for the false-positive rate.
#
#   scripts/exp/e0-baseline.sh [--dry-run] [--hold SECONDS] [--shots]
#
# Nothing is injected, so there is nothing to recover. See lib.sh for the flow,
# the result folder and the options.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e0-baseline
EXP_DIR_NAME=E0   # folder under docs/experiments/
EXP_TITLE="E0 baseline: traffic only, no fault"
EXP_VARIANTS="idle:1"
EXP_HOLD=$HOLD_E0
EXP_NO_INJECT=1

exp_variant_setup() {
	EXP_EXPECT=none
	EXP_PRIMARY_KINDS=""
	EXP_PRIMARY_TARGETS=""
	EXP_NOTE="no fault; every incident opened in the window is a false positive"
}

exp_prepare() { :; }
exp_inject() { :; }
exp_recover() { :; }

exp_main "$@"
