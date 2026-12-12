# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# Bash completion for the Jennifer interpreter CLI. Packaging installs
# this at /usr/share/bash-completion/completions/jennifer (and symlinks
# jennifer-tiny and jennifer-tiny-dev to it). For a local checkout, source
# it from your shell:
#
#   source packaging/completions/jennifer.bash
#
# It completes the subcommands the binary has (jennifer-tiny: run, repl,
# version, help; jennifer-tiny-dev: all but lsp and serve), each subcommand's flags
# and their values (formats, lint check IDs, directories for the module
# flags, files for --out / --commands), .j files for the source argument,
# and any file for a program's own arguments after it.

_jennifer() {
    local cur prev words cword
    if declare -F _init_completion >/dev/null 2>&1; then
        # -n = keeps `--format=value` a single word so we can split it.
        _init_completion -n = 2>/dev/null || return
    else
        cur="${COMP_WORDS[COMP_CWORD]}"
        prev="${COMP_WORDS[COMP_CWORD-1]}"
        cword=$COMP_CWORD
        words=("${COMP_WORDS[@]}")
    fi

    local subcommands
    case "${words[0]##*/}" in
    jennifer-tiny) subcommands="run repl version help" ;;
    jennifer-tiny-dev) subcommands="run repl tokens ast fmt lint fix doc profile debug test version help" ;;
    *) subcommands="run repl tokens ast fmt lint fix lsp doc profile debug test serve version help" ;;
    esac

    # Find the subcommand: the first non-flag word after the program name.
    local sub="" subi=0 i
    for (( i = 1; i < cword; i++ )); do
        case "${words[i]}" in
        -*) ;;
        *)
            sub="${words[i]}"
            subi=$i
            break
            ;;
        esac
    done

    # No subcommand yet: complete the subcommand list.
    if [[ -z "$sub" ]]; then
        if [[ "$cur" == -* ]]; then
            COMPREPLY=( $(compgen -W "-h --help -v --version" -- "$cur") )
        else
            COMPREPLY=( $(compgen -W "$subcommands" -- "$cur") )
        fi
        return
    fi

    # Per subcommand: the flags to offer, and those that take their value
    # as the next word (`--out FILE`; the `--flag=` ones take it after `=`).
    local flags="" valflags=""
    case "$sub" in
    run)
        flags="--sysmoddir --vendor --env -I"
        valflags="--sysmoddir --vendor --env -I"
        ;;
    fmt) flags="-w --write -l --check --list" ;;
    lint)
        flags="--checks= --format= --sysmoddir --vendor -I -h --help"
        valflags="--checks --format --sysmoddir --vendor -I"
        ;;
    fix)
        flags="--diff -d -w --write --sysmoddir --vendor -I -h --help"
        valflags="--sysmoddir --vendor -I"
        ;;
    lsp)
        flags="--stdio --sysmoddir --vendor -I -h --help"
        valflags="--sysmoddir --vendor -I"
        ;;
    doc) flags="--json" ;;
    profile)
        flags="--sample --rate --allocs --format= --out --by= --top --focus --sysmoddir --vendor -I -h --help"
        valflags="--rate --out --by --format --top --focus --sysmoddir --vendor -I"
        ;;
    debug)
        flags="--dap --commands --sysmoddir --vendor -I -h --help"
        valflags="--commands --sysmoddir --vendor -I"
        ;;
    test)
        flags="--filter= --format= --isolated --timeout= --allow-empty --coverage --coverage= --profile -h --help"
        valflags="--filter --format --timeout"
        ;;
    serve)
        flags="--watch --sysmoddir -I"
        valflags="--sysmoddir -I"
        ;;
    version) flags="-v --verbose" ;;
    esac

    # Has the source file been given? Skip flag values: `--out FILE` and
    # the split `--flag = value` form (when `=` breaks words).
    local nfiles=0 w
    for (( i = subi + 1; i < cword; i++ )); do
        w="${words[i]}"
        if [[ "$w" == "=" ]]; then
            (( i++ ))
            continue
        fi
        if [[ "$w" == -?* ]]; then
            [[ " $valflags " == *" $w "* && "${words[i+1]}" != "=" ]] && (( i++ ))
            continue
        fi
        (( nfiles++ ))
    done

    # After the file, run / profile / debug pass every word to the program.
    case "$sub" in
    run | profile | debug)
        if (( nfiles > 0 )); then
            _jennifer_any_files "$cur"
            return
        fi
        ;;
    esac

    # Value completion for --flag=value (works whether or not `=` is a word
    # break: match the joined `--flag=value` form, and fall back to
    # prev == "=" for the split form).
    local flagword="$cur"
    [[ "$prev" == "=" ]] && flagword="${words[cword-2]}=$cur"
    if [[ "$flagword" == -?*=* ]]; then
        local flag="${flagword%%=*}" val="${flagword#*=}"
        case "$sub:$flag" in
        lint:--format) COMPREPLY=( $(compgen -W "human json github" -- "$val") ) ;;
        profile:--format) COMPREPLY=( $(compgen -W "table pprof trace" -- "$val") ) ;;
        test:--format) COMPREPLY=( $(compgen -W "text tap junit" -- "$val") ) ;;
        profile:--by) COMPREPLY=( $(compgen -W "statement function" -- "$val") ) ;;
        test:--coverage) COMPREPLY=( $(compgen -W "text json" -- "$val") ) ;;
        lint:--checks)
            # Comma-separated IDs, optionally negated with `!`; complete
            # the segment after the last comma. A comma does not break
            # words, so each reply carries the IDs before it.
            local seg="${val##*,}" pre=""
            [[ "$val" == *,* ]] && pre="${val%,*},"
            [[ "$seg" == "!"* ]] && pre="$pre!" && seg="${seg#!}"
            COMPREPLY=( $(compgen -P "$pre" -W "$(_jennifer_lint_ids "${words[0]}")" -- "$seg") )
            ;;
        *:--sysmoddir | *:--vendor | *:-I) _jennifer_dirs "$val" ;;
        *:--out | *:--commands) _jennifer_any_files "$val" ;;
        esac
        return
    fi

    # Value completion for a flag that takes the next word.
    if [[ " $valflags " == *" $prev "* ]]; then
        case "$prev" in
        --sysmoddir | --vendor | -I) _jennifer_dirs "$cur" ;;
        --out | --commands) _jennifer_any_files "$cur" ;;
        --by) COMPREPLY=( $(compgen -W "statement function" -- "$cur") ) ;;
        --format)
            case "$sub" in
            lint) COMPREPLY=( $(compgen -W "human json github" -- "$cur") ) ;;
            profile) COMPREPLY=( $(compgen -W "table pprof trace" -- "$cur") ) ;;
            test) COMPREPLY=( $(compgen -W "text tap junit" -- "$cur") ) ;;
            esac
            ;;
        --checks)
            local pre="" seg="$cur"
            [[ "$cur" == *,* ]] && pre="${cur%,*}," && seg="${cur##*,}"
            [[ "$seg" == "!"* ]] && pre="$pre!" && seg="${seg#!}"
            COMPREPLY=( $(compgen -P "$pre" -W "$(_jennifer_lint_ids "${words[0]}")" -- "$seg") )
            ;;
        esac
        return
    fi

    if [[ "$cur" == -* && -n "$flags" ]]; then
        COMPREPLY=( $(compgen -W "$flags" -- "$cur") )
        [[ "${COMPREPLY[0]}" == *= ]] && compopt -o nospace 2>/dev/null
        return
    fi

    case "$sub" in
    tokens | ast | test)
        (( nfiles == 0 )) && _jennifer_files "$cur"
        ;;
    run | profile | debug | fmt | lint)
        _jennifer_files "$cur"
        ;;
    serve)
        (( nfiles == 0 )) && _jennifer_files "$cur"
        ;;
    fix)
        # A path is a .j or .md file or a directory.
        _jennifer_any_files "$cur"
        ;;
    esac
}

# The lint check IDs `--checks` takes, from the binary's own catalog
# (`lint --help`); the always-on L0nn source errors cannot be selected.
# Falls back to the 0.29.0 list when the binary cannot be asked.
_jennifer_lint_ids() {
    local bin="$1" ids=""
    [[ "$bin" == "~/"* ]] && bin="$HOME/${bin#"~/"}"
    if command -v "$bin" >/dev/null 2>&1; then
        ids=$("$bin" lint --help 2>/dev/null | awk '$1 ~ /^L[1-9][0-9][0-9]$/ { printf "%s ", $1 }')
    fi
    if [[ -z "$ids" ]]; then
        ids="L101 L102 L103 L104 L105 L106 L107 L108 L109 L110 L111 L112 L113 L114 L115 L116 L117 L118 L119 L120 L201 L202 L203 L204 L205 L301 L302 L303"
    fi
    printf '%s\n' "$ids"
}

# Complete .j source files (and directories to descend into). `-` for
# stdin is offered implicitly by the CLI, not the completion.
#
# `-o filenames` lets readline do the slash / space handling: it appends `/`
# to a completed directory and withholds the trailing space, so you can keep
# descending (`src/modules/` -> `src/modules/core/`), while a finished `.j`
# file still gets the usual trailing space. Appending `/` by hand (`-S /`)
# instead left the word "finished", so bash added a space and stopped the dig.
_jennifer_files() {
    local cur="$1"
    local IFS=$'\n'
    COMPREPLY=( $(compgen -f -X '!*.j' -- "$cur") $(compgen -d -- "$cur") )
    compopt -o filenames 2>/dev/null
}

# Complete any file (a program's own arguments, --out, --commands).
_jennifer_any_files() {
    local cur="$1"
    local IFS=$'\n'
    COMPREPLY=( $(compgen -f -- "$cur") )
    compopt -o filenames 2>/dev/null
}

# Complete directories (for --sysmoddir / --vendor / -I values).
_jennifer_dirs() {
    local cur="$1"
    local IFS=$'\n'
    COMPREPLY=( $(compgen -d -- "$cur") )
    compopt -o filenames 2>/dev/null
}

complete -F _jennifer jennifer
complete -F _jennifer jennifer-tiny
complete -F _jennifer jennifer-tiny-dev
