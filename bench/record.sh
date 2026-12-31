#!/usr/bin/env bash
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# Record a full benchmark run in one Markdown file: the suites v1 to v5 under
# both interpreters, each in a process of its own under GNU time, with the
# versions of the interpreters, Go and TinyGo and the state of the machine.
#
#   bench/record.sh              # writes benchmark-VERSION-DATE.md here, which
#                                # .gitignore covers
#   bench/record.sh -o FILE      # writes FILE
#
# Measures the installed `jennifer` and `jennifer-tiny`; JENNIFER and
# JENNIFER_TINY name others, GNU_TIME a GNU time that is not on PATH. The
# benchmark programs and the modules they import come from this checkout; for
# release figures check out the tag of the release. Takes about a minute.
#
# Exit status: 0 all runs passed, 1 a run failed (the file says which),
# 2 usage or something missing.
set -uo pipefail

die() {
    echo "bench/record.sh: $*" >&2
    exit 2
}

out=
while [ $# -gt 0 ]; do
    case "$1" in
        -o)
            [ $# -ge 2 ] && [ -n "$2" ] || die "-o needs a file name"
            out=$2
            shift 2
            ;;
        -h | --help)
            sed -n '5,21s/^# \{0,1\}//p' "$0"
            exit 0
            ;;
        *) die "unknown argument $1 (only -o FILE)" ;;
    esac
done

bench=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd) || exit 2
go_bin=$(type -P "${JENNIFER:-jennifer}") || die "${JENNIFER:-jennifer} not found"
tiny_bin=$(type -P "${JENNIFER_TINY:-jennifer-tiny}") || die "${JENNIFER_TINY:-jennifer-tiny} not found"
time_bin=$(type -P "${GNU_TIME:-time}") || die "GNU time not found (package \"time\")"
# TIME is GNU time's variable for its output format.
unset TIME
case "$("$time_bin" -v true 2>&1)" in
    *"Maximum resident set size"*) ;;
    *) die "$time_bin is not GNU time" ;;
esac

version=$("$go_bin" version) || die "$go_bin version failed"
[ -n "$out" ] || out="benchmark-${version//[^A-Za-z0-9.+-]/_}-$(date +%Y%m%d-%H%M%S).md"
# noclobber: never write over an earlier record.
(set -C && : >"$out") 2>/dev/null || die "cannot create $out (does it exist?)"

work=$(mktemp -d) || exit 2
trap 'rm -rf "$work"' EXIT

# first_line COMMAND...: what it prints, or that it is not installed.
first_line() {
    if type -P "$1" >/dev/null; then
        "$@" 2>&1 | head -n 1
    else
        echo "not installed"
    fi
}

file_line() {
    if [ -r "$1" ]; then head -n 1 "$1"; else echo "unknown"; fi
}

checkout() {
    if git -C "$bench" rev-parse --git-dir >/dev/null 2>&1; then
        git -C "$bench" describe --tags --always --dirty
    else
        echo "unknown (not a git checkout)"
    fi
}

cpu=$(sed -n 's/^model name[[:space:]]*: //p' /proc/cpuinfo 2>/dev/null | head -n 1)

{
    echo "# Jennifer benchmark, $version"
    echo
    echo "| | |"
    echo "| --- | --- |"
    echo "| date | $(date -u +%Y-%m-%dT%H:%M:%SZ) |"
    echo "| cpu | ${cpu:-unknown} |"
    echo "| kernel | $(uname -srm) |"
    echo "| cpu governor | $(file_line /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor) |"
    echo "| load before | $(file_line /proc/loadavg) |"
    echo "| installed go | $(first_line go version) |"
    echo "| installed tinygo | $(first_line tinygo version) |"
    echo "| benchmark checkout | $(checkout) |"
    echo
    echo "The toolchains the interpreters were built with are below; the installed ones"
    echo "count only for a local build."
    for bin in "$go_bin" "$tiny_bin"; do
        echo
        echo "## Interpreter $bin"
        echo
        echo '```'
        "$bin" version -v 2>&1
        echo '```'
    done
} >>"$out"

failed=0
# record BINARY SUITE PROGRAM [ARG...]
record() {
    local bin=$1 suite=$2 status=0
    shift 2
    echo "$(basename "$bin") $suite ..." >&2
    "$time_bin" -v -o "$work/time" "$bin" run "$@" >"$work/out" 2>&1 || status=$?
    {
        echo
        echo "## $(basename "$bin"), suite $suite"
        echo
        if [ "$status" -ne 0 ]; then
            echo "**FAILED**, exit status $status"
            echo
        fi
        echo '```'
        cat "$work/out"
        echo '```'
        echo
        echo '```'
        cat "$work/time"
        echo '```'
    } >>"$out"
    if [ "$status" -ne 0 ]; then
        echo "  failed, exit status $status" >&2
        failed=1
    fi
}

for bin in "$go_bin" "$tiny_bin"; do
    for suite in v1 v2 v3 v4; do
        record "$bin" "$suite" "$bench/benchmark.j" --suite "$suite"
    done
    record "$bin" v5 "$bench/v5.j"
done

printf '\nLoad after: %s\n' "$(file_line /proc/loadavg)" >>"$out"
echo "$out"
exit "$failed"
