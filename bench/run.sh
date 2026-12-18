#!/bin/sh
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# Run the benchmark under both binaries, from the repository root:
#
#   bench/run.sh                         # suite v5, 200 ms per run, 5 runs
#   bench/run.sh --suite v1              # a frozen suite
#   bench/run.sh --format json > r.json  # one JSON object per binary
#
# JENNIFER and JENNIFER_TINY name the binaries (default ./jennifer and
# ./jennifer-tiny); both must exist. Every argument goes to benchmark.j.
set -eu
cd "$(dirname "$0")/.."
for bin in "${JENNIFER:-./jennifer}" "${JENNIFER_TINY:-./jennifer-tiny}"; do
    if [ ! -x "$bin" ]; then
        echo "bench/run.sh: $bin is not an executable (make build)" >&2
        exit 2
    fi
    "$bin" run bench/benchmark.j "$@"
done
