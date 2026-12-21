// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("os", "os")
	add("os", "-- note: `run spawn` and signals need the default binary; a spawned child's stdin is the null device unless `SpawnOptions.stdin` or `input` (bytes) set it. `getEnv` and `ARGS` throw on non-UTF-8 (`getEnvBytes argsBytes`); flags: the `args` module.")
	add("os", `
getEnv(string) string -- Returns the value of the environment variable, or "" when it is unset; a value that is not UTF-8 throws.
owned getEnvBytes(string) bytes -- Returns the raw value of the environment variable as bytes, empty when it is unset.
owned argsBytes() list of bytes -- Returns the command-line arguments of os.ARGS as raw bytes.
setEnv(string, string) null -- Sets the environment variable for this process and the children it later spawns.
unsetEnv(string) null -- Removes the environment variable from this process and later children; a no-op when it is not set.
hasEnv(string) bool -- Reports whether the environment variable is set, even to "".
listEnv(string?) list of string -- Returns the names of the set environment variables, sorted, only those starting with the prefix when one is given.
owned run(list of string, string|bytes?) os.Result -- Runs the command to completion with the optional stdin, blocking, and returns its UTF-8 output and exit code.
owned runBytes(list of string, string|bytes?) os.BytesResult -- Runs the command like os.run, returning stdout and stderr as unchecked bytes.
spawn(list of string, os.SpawnOptions?) os.Process -- Starts the command without blocking; the options set stdin or input, route the output (captured by default) and set directory, environment and group.
spawnWith(list of string, os.SpawnOptions) os.Process -- Deprecated alias of os.spawn with the options (removed in 0.32.0).
owned wait(os.Process) os.Result -- Blocks until the process exits and returns its captured UTF-8 output and exit code.
owned waitBytes(os.Process) os.BytesResult -- Blocks until the process exits and returns its captured output as bytes and its exit code.
owned waitTimeout(os.Process, int) os.Result -- Waits like os.wait for at most the milliseconds, throwing kind "timeout" and leaving the process running.
owned waitBytesTimeout(os.Process, int) os.BytesResult -- Waits like os.waitBytes for at most the milliseconds, throwing kind "timeout" on expiry.
poll(os.Process) bool -- Reports without blocking whether the process has exited.
kill(os.Process) null -- Sends SIGTERM to the process alone, not to its process group.
signal(os.Process, string) null -- Sends the named signal ("term", "kill", "int", "hup", ...) to the process, or its whole group if spawned with one.
release(os.Process) bool -- Drops a finished process handle and its captured output; returns whether the handle existed.
isTerminal(string) bool -- Reports whether the stream "stdin", "stdout" or "stderr" is an interactive terminal.
cwd() string -- Returns the absolute path of the current working directory.
homeDir() string -- Returns the current user's home directory; throws if it cannot be resolved.
tempDir() string -- Returns the directory for temporary files ($TMPDIR, else /tmp on Unix) without creating it.
catchSignal(string) null -- Starts trapping the named Unix signal so os.gotSignal can report it.
gotSignal(string) bool -- Reports whether the named signal has arrived since the last call, clearing the flag.
`)
}
