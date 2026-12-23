// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

// Unix process groups and signals for spawned children: os.SpawnOptions.group
// starts the child as the leader of a new process group (setpgid), and
// os.signal sends any of its signal names to the child or to that group. The
// TinyGo build has no os/exec (and its syscall has no Setpgid), so it uses
// procgroup_other.go; os.spawn and os.signal refuse before reaching it.
package oslib

import (
	"errors"
	"fmt"
	stdos "os"
	"os/exec"
	"syscall"
)

// setProcessGroup makes the child the leader of a new process group whose id
// is the child's pid.
func setProcessGroup(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return nil
}

// sendSignal maps an os.signal name to its signal.
func sendSignal(name string) (syscall.Signal, error) {
	switch name {
	case "term":
		return syscall.SIGTERM, nil
	case "kill":
		return syscall.SIGKILL, nil
	case "int":
		return syscall.SIGINT, nil
	case "hup":
		return syscall.SIGHUP, nil
	case "quit":
		return syscall.SIGQUIT, nil
	case "usr1":
		return syscall.SIGUSR1, nil
	case "usr2":
		return syscall.SIGUSR2, nil
	}
	return 0, fmt.Errorf("unknown signal %q", name)
}

// resumes reports whether name is followed by SIGCONT: a stopped process
// (SIGTSTP, SIGTTIN, SIGTTOU) only acts on these once it runs again, and
// SIGKILL needs no help. The usr signals are left alone, so a child that is
// stopped on purpose is not woken by a reload request.
func resumes(name string) bool {
	switch name {
	case "term", "int", "hup", "quit":
		return true
	}
	return false
}

// continueChild resumes a possibly stopped child after os.kill's SIGTERM.
func continueChild(p *stdos.Process) error {
	if err := p.Signal(syscall.SIGCONT); err != nil && !errors.Is(err, stdos.ErrProcessDone) {
		return err
	}
	return nil
}

// signalChild sends name to the child alone, then SIGCONT for the signals in
// resumes. os.Process.Signal does not signal a reaped pid (it reports
// os.ErrProcessDone), so a recycled pid is safe.
func signalChild(p *stdos.Process, name string) error {
	sig, err := sendSignal(name)
	if err != nil {
		return err
	}
	if err := p.Signal(sig); err != nil {
		return err
	}
	if resumes(name) {
		return continueChild(p)
	}
	return nil
}

// signalGroup sends name to every member of the process group pgid, then
// SIGCONT for the signals in resumes. ESRCH (no member left) is no error: the
// group has already gone.
func signalGroup(pgid int, name string) error {
	sig, err := sendSignal(name)
	if err != nil {
		return err
	}
	if pgid <= 0 {
		return fmt.Errorf("invalid process group %d", pgid)
	}
	if err := syscall.Kill(-pgid, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	if resumes(name) {
		if err := syscall.Kill(-pgid, syscall.SIGCONT); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	return nil
}
