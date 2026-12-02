// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("fs", "fs")
	add("fs", `
readString(string) string
owned readSecretBytes(string) bytes
readSecretString(string) string
appendString(string, string) null
appendBytes(string, bytes) null
writeNew(string, string|bytes) null
exists(string) bool
isFile(string) bool
isDir(string) bool
owned stat(string) fs.Stat
realpath(string) string
symlink(string, string) null
mkfifo(string, int?) null
readlink(string) string
chmod(string, int) null
chown(string, int, int) null
mkdir(string) null
mkdirAll(string) null
remove(string) null
removeAll(string) null
rename(string, string) null
syncDir(string) null
owned list(string) list of string
owned walk(string) list of fs.Stat
owned listBytes(string) list of bytes
owned walkBytes(string) list of fs.StatBytes
makeTempFile(string?, string?, string?) string
makeTempDir(string?, string?) string
open(string, string) fs.File
close(fs.File|fs.Watcher) null
readLine(fs.File) string
readChars(fs.File, int) string
# whole-file form (path) or partial read (fs.File, n)
owned readBytes(string) bytes
owned readBytes(fs.File, int) bytes
writeString(string|fs.File, string) null
writeBytes(string|fs.File, bytes) null
sync(fs.File) null
eof(fs.File) bool
seek(fs.File, int) null
tell(fs.File) int
watch(string) fs.Watcher
watchWith(string, fs.WatchOptions) fs.Watcher
next(fs.Watcher) fs.Event
hasEvent(fs.Watcher) bool
`)
}
