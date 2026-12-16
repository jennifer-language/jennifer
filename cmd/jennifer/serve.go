// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
)

// printServeUsage is the serve line of the development usage text.
func printServeUsage(w io.Writer) {
	fmt.Fprintln(w, "  jennifer serve <file>    run a web app (--watch reloads on change)")
}

// flagValue reads the value of flag at args[*i], written `flag=VALUE` or as
// the next argument (advancing *i past it). ok is false when the value is
// missing or empty: an empty directory is a mistake, not the default.
func flagValue(args []string, i *int, flag string) (string, bool) {
	if v, found := strings.CutPrefix(args[*i], flag+"="); found {
		return v, v != ""
	}
	if *i+1 >= len(args) {
		return "", false
	}
	*i++
	return args[*i], args[*i] != ""
}

// runServe implements `jennifer serve <file.j> [--watch] [-I dir] [--sysmoddir dir] [--vendor dir]`:
// the Hugo-style convenience for running a `web` (or any `httpd`) app. Without
// --watch it runs the app in-process, the same as `jennifer run`. With --watch
// it runs the app in a child process and restarts it whenever the entry file
// changes - a fast edit / reload loop for development.
func runServe(args []string) int {
	file, watch, passthrough, err := parseServeArgs(args)
	if errors.Is(err, errHelp) {
		fmt.Fprintln(stdout, serveUsageLine)
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "Run a program as `run` does. --watch runs it in a child process and restarts")
		fmt.Fprintln(stdout, "it when the file changes. Flags may come before or after the file; the program")
		fmt.Fprintln(stdout, "takes no arguments.")
		return exitChecked("serve", 0)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer serve: %v\n", err)
		fmt.Fprintln(os.Stderr, serveUsageLine)
		return 2
	}

	if !watch {
		sm, serr := setupSysmoddir(passthrough.sysmoddir)
		if serr != nil {
			fmt.Fprintf(os.Stderr, "jennifer serve: %v\n", serr)
			return 2
		}
		searchDirs := append([]string{sm.Dir}, passthrough.includes...)
		oslib.SetUserArgs([]string{file})
		// Print the banner only after a clean parse, so it never precedes a
		// syntax error.
		return runFileHook(file, searchDirs, passthrough.vendor, func() {
			fmt.Fprintf(os.Stderr, "jennifer serve: running %s (pass --watch to reload on change)\n", file)
		})
	}
	return watchAndServe(file, passthrough)
}

// serveFlags holds the interpreter flags a server run forwards to a child.
type serveFlags struct {
	sysmoddir string
	includes  []string
	vendor    string
}

// serveUsageLine is serve's usage, for its help and its usage errors.
const serveUsageLine = "usage: jennifer serve <file.j> [--watch] [--sysmoddir DIR] [-I DIR]... [--vendor DIR]"

// parseServeArgs pulls the entry file, the --watch toggle, and the passthrough
// interpreter flags out of `server`'s arguments.
func parseServeArgs(args []string) (string, bool, serveFlags, error) {
	var file string
	var watch bool
	var f serveFlags
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case isHelpFlag(a):
			return "", false, f, errHelp
		case a == "--watch":
			watch = true
		case a == "--vendor", strings.HasPrefix(a, "--vendor="):
			v, ok := flagValue(args, &i, "--vendor")
			if !ok {
				return "", false, f, fmt.Errorf("--vendor needs a directory")
			}
			f.vendor = v
		case a == "--sysmoddir", strings.HasPrefix(a, "--sysmoddir="):
			v, ok := flagValue(args, &i, "--sysmoddir")
			if !ok {
				return "", false, f, fmt.Errorf("--sysmoddir needs a directory")
			}
			f.sysmoddir = v
		case a == "-I", strings.HasPrefix(a, "-I="):
			// `-I DIR` and `-I=DIR`, as `run` and `lint` take them.
			v, ok := flagValue(args, &i, "-I")
			if !ok {
				return "", false, f, fmt.Errorf("-I needs a directory")
			}
			f.includes = append(f.includes, v)
		case strings.HasPrefix(a, "-"):
			return "", false, f, fmt.Errorf("unknown flag %q", a)
		default:
			if file != "" {
				return "", false, f, fmt.Errorf("expected a single source file, got %q and %q", file, a)
			}
			file = a
		}
	}
	if file == "" {
		return "", false, f, fmt.Errorf("no source file given")
	}
	// A `.j` extension is required, except for a `#!`-shebang executable script
	// (see sourceExtensionOK) - so `#!/usr/bin/env -S jennifer serve` works from a
	// bare command name too. The file is read (serve needs it to exist regardless).
	srcBytes, rerr := readSource(file)
	if rerr != nil {
		return "", false, f, rerr
	}
	if !sourceExtensionOK(file, string(srcBytes)) {
		return "", false, f, fmt.Errorf("source file %q must have a .j extension or a `#!` shebang line", file)
	}
	return file, watch, f, nil
}

// childRunArgs builds the `run` argument list for a reloaded child process.
func childRunArgs(file string, f serveFlags) []string {
	out := []string{"run"}
	if f.sysmoddir != "" {
		out = append(out, "--sysmoddir", f.sysmoddir)
	}
	for _, inc := range f.includes {
		out = append(out, "-I", inc)
	}
	if f.vendor != "" {
		out = append(out, "--vendor", f.vendor)
	}
	return append(out, file)
}

// stopGrace is how long a stopped app has to shut down after SIGTERM.
const stopGrace = 5 * time.Second

// stopChild ends the app gracefully: SIGTERM, so it runs its `term` handler
// and deferred cleanup, then SIGKILL if it is still running after stopGrace.
// done closes when the child has exited.
func stopChild(cmd *exec.Cmd, done <-chan struct{}) {
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill() // no SIGTERM on this platform
	}
	select {
	case <-done:
	case <-time.After(stopGrace):
		_ = cmd.Process.Kill()
		<-done
	}
}

// fileModTime returns the entry file's modification time in nanoseconds, or 0
// if it cannot be stat'd (e.g. mid-save).
func fileModTime(file string) int64 {
	info, err := os.Stat(file)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

// watchAndServe runs the app in a child process and restarts it on any change
// to the entry file. Ctrl-C stops the loop. Only the entry file is watched;
// changes to `include`d files or imported modules do not trigger a reload yet.
func watchAndServe(file string, f serveFlags) int {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	sigCh := make(chan os.Signal, 1)
	// A signal the watcher was started with ignored (a `&` job in a script,
	// nohup) stays ignored: Notify would otherwise turn it back on.
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		if !signal.Ignored(s) {
			signal.Notify(sigCh, s)
		}
	}

	for {
		cmd := exec.Command(self, childRunArgs(file, f)...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		setParentDeathSignal(cmd)
		fmt.Fprintf(os.Stderr, "jennifer serve: starting %s (watching for changes, Ctrl-C to stop)\n", file)
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "jennifer serve: cannot start: %v\n", err)
			return 1
		}
		lastMod := fileModTime(file)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()

		alive := true
		restart := false
		// doneCh is nil-ed once the child exits so the (now always-ready) closed
		// channel stops starving the mtime-poll timer in the select below.
		doneCh := done
	poll:
		for {
			select {
			case <-sigCh:
				if alive {
					stopChild(cmd, done)
				}
				fmt.Fprintln(os.Stderr, "\njennifer serve: stopped")
				return 0
			case <-doneCh:
				alive = false
				doneCh = nil
				fmt.Fprintln(os.Stderr, "jennifer serve: app exited; waiting for a change to reload...")
			case <-time.After(400 * time.Millisecond):
				if m := fileModTime(file); m != 0 && m != lastMod {
					fmt.Fprintln(os.Stderr, "jennifer serve: change detected, reloading")
					if alive {
						stopChild(cmd, done)
					}
					restart = true
					break poll
				}
			}
		}
		if !restart {
			return 0
		}
	}
}
