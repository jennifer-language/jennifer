// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("fs", "fs")
	add("fs", "-- note: Whole-file reads over 256 MiB (tiny 32 MiB) throw: use a `File`. `writeNew` fails if the file exists (a lock).")
	add("fs", `
readString(string) string -- Reads the whole file at the path as UTF-8 text; invalid UTF-8 or a file over 256 MiB throws.
owned readSecretBytes(string) bytes -- Reads the whole file at the path as bytes, refusing it if group or others have access or another user owns it.
readSecretString(string) string -- Reads a secret file with the checks of fs.readSecretBytes and returns it as UTF-8 text.
appendString(string, string) null -- Appends the string to the file at the path, creating the file if missing.
appendBytes(string, bytes) null -- Appends the bytes to the file at the path, creating the file if missing.
writeNew(string, string|bytes) null -- Creates the file at the path with the content, throwing if the path already exists (O_EXCL).
exists(string) bool -- Reports whether the path resolves; permission errors still throw.
isFile(string) bool -- Reports whether the path exists and is a regular file; false when missing.
isDir(string) bool -- Reports whether the path exists and is a directory; false when missing.
owned stat(string) fs.Stat -- Returns the fs.Stat metadata of the path; a missing path throws.
realpath(string) string -- Returns the absolute, symlink-resolved canonical form of the path; a missing path throws.
symlink(string, string) null -- Creates a symlink at the second path pointing to the target given first; an existing link path throws.
mkfifo(string, int?) null -- Creates a named pipe at the path with mode 0o600 or the given mode less the umask; Unix only.
readlink(string) string -- Returns the stored target text of the symlink at the path, unresolved; a non-symlink throws.
chmod(string, int) null -- Sets the permission bits of the path to the mode (0 to 0o7777, including setuid, setgid and sticky).
chown(string, int, int) null -- Sets the owner and group ids of the path; -1 leaves that id unchanged.
mkdir(string) null -- Creates the directory at the path; a missing parent throws.
mkdirAll(string) null -- Creates the directory at the path together with every missing parent, like mkdir -p.
remove(string) null -- Removes one file or empty directory; a non-empty directory throws.
removeAll(string) null -- Removes the path and everything below it recursively.
rename(string, string) null -- Renames the first path to the second on the same filesystem, atomically replacing an existing file.
syncDir(string) null -- Flushes the directory's entries to storage with fsync so creates, renames and removals in it survive a crash.
owned list(string) list of string -- Returns the sorted entry names of the directory, non-recursively.
owned walk(string) list of fs.Stat -- Returns fs.Stat for the path and everything below it, depth-first and sorted, not following symlinks below the root.
owned listBytes(string) list of bytes -- Returns the sorted entry names of the directory as bytes, for names that are not valid UTF-8.
owned walkBytes(string) list of fs.StatBytes -- Walks the tree like fs.walk, returning each path as bytes in an fs.StatBytes.
makeTempFile(string?, string?, string?) string -- Creates an empty uniquely named file in the directory (default the temp dir) with the prefix and suffix; returns its path.
makeTempDir(string?, string?) string -- Creates a uniquely named directory in the directory (default the temp dir) with the prefix; returns its path.
open(string, string) fs.File -- Opens the file at the path in mode "read", "write" (create and truncate) or "append" and returns a handle.
close(fs.File|fs.Watcher) null -- Closes a file handle or stops a watcher; closing twice does nothing.
readLine(fs.File) string -- Reads one line from the handle without its line ending; throws at end of file, so check fs.eof first.
readChars(fs.File, int) string -- Reads up to the count of runes from the handle as UTF-8; returns fewer at end of file.
# whole-file form (path) or partial read (fs.File, n)
owned readBytes(string) bytes -- Reads the whole file at the path as bytes (at most 256 MiB), or up to a count of bytes from a handle.
owned readBytes(fs.File, int) bytes -- Reads up to the count of bytes from the handle; returns fewer at end of file.
writeString(string|fs.File, string) null -- Writes the string to a handle, or overwrites the file at a path, creating it if missing.
writeBytes(string|fs.File, bytes) null -- Writes the bytes to a handle, or overwrites the file at a path, creating it if missing.
sync(fs.File) null -- Flushes the handle's written data to the storage device with fsync; the handle stays open.
eof(fs.File) bool -- Reports whether the next read on the handle would hit end of file.
seek(fs.File, int) null -- Moves the handle to the byte offset from the start of the file; append handles and unseekable files throw.
tell(fs.File) int -- Returns the handle's current position in bytes from the start of the file.
watch(string, fs.WatchOptions?) fs.Watcher -- Starts polling the file, or the directory recursively, for changes every intervalMs of the options (at least 20; about 300 ms by default).
watchWith(string, fs.WatchOptions) fs.Watcher -- Deprecated alias of fs.watch with the options (removed in 0.32.0).
next(fs.Watcher) fs.Event -- Blocks until the watcher sees the next change and returns it; throws kind "closed" once the watcher is closed.
hasEvent(fs.Watcher) bool -- Reports without blocking whether the watcher has an event queued.
`)
}
