// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("os", "os")
	add("os", `
getEnv(string) string
owned getEnvBytes(string) bytes
owned argsBytes() list of bytes
setEnv(string, string) null
unsetEnv(string) null
hasEnv(string) bool
owned run(list of string, string|bytes?) os.Result
owned runBytes(list of string, string|bytes?) os.BytesResult
spawn(list of string) os.Process
spawnWith(list of string, os.SpawnOptions) os.Process
owned wait(os.Process) os.Result
owned waitBytes(os.Process) os.BytesResult
owned waitTimeout(os.Process, int) os.Result
owned waitBytesTimeout(os.Process, int) os.BytesResult
poll(os.Process) bool
kill(os.Process) null
signal(os.Process, string) null
release(os.Process) bool
isTerminal(string) bool
cwd() string
homeDir() string
tempDir() string
catchSignal(string) null
gotSignal(string) bool
`)
}
