#!/bin/sh
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# Run the benchmark under both binaries, from the repository root:
#
#   bench/run.sh                         # suite v5, 200 ms per run, 5 runs
#   bench/run.sh --suite v1              # a frozen suite, v1 to v4
#   bench/run.sh --format json > r.json  # one JSON object per binary
#
# v5 is bench/v5.j, the frozen suites are bench/benchmark.j. A --suite comes
# first; every other argument goes to the program. JENNIFER and JENNIFER_TINY
# name the binaries (default ./jennifer and ./jennifer-tiny); both must exist.
set -eu
cd "$(dirname "$0")/.."
program=bench/v5.j
if [ "${1:-}" = --suite ]; then
    if [ "${2:-}" = v5 ]; then
        shift 2
    else
        program=bench/benchmark.j
    fi
fi
for bin in "${JENNIFER:-./jennifer}" "${JENNIFER_TINY:-./jennifer-tiny}"; do
    if [ ! -x "$bin" ]; then
        echo "bench/run.sh: $bin is not an executable (make build)" >&2
        exit 2
    fi
    "$bin" run "$program" "$@"
done
