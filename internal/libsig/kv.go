// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("kv", "kv")
	add("kv", "-- note: A `Store` is a handle shared by copies, tasks and modules: the shared mutable state a module cannot hold.")
	add("kv", `
open() kv.Store -- Returns a fresh, empty in-memory key-value store.
openFile(string) kv.Store -- Opens a store persisted to the file, loaded on open and rewritten after every mutation.
set(kv.Store, string, string, int) null -- Stores the value under the key, expiring after the TTL in seconds (0 never expires).
add(kv.Store, string, string, int) bool -- Stores the value with a TTL only if the key is absent, and reports whether it stored.
get(kv.Store, string) string -- Returns the value of the key, or "" when it is absent or expired.
has(kv.Store, string) bool -- Reports whether the key is present and unexpired.
keys(kv.Store, string?) list of string -- Returns the unexpired keys sorted, only those starting with the prefix when one is given.
delete(kv.Store, string) bool -- Removes the key and reports whether it existed.
touch(kv.Store, string, int) bool -- Resets the expiry of the key to the TTL in seconds and reports whether it existed.
incr(kv.Store, string, int) int -- Adds the signed delta to the numeric value of the key and returns the new value; an absent key starts at 0.
# value: any opaque library value (json.Value, toml.Value, ...)
setValue(kv.Store, string, any, int) null -- Stores an opaque library value, shared rather than copied, under the key with a TTL; in-memory stores only.
getValue(kv.Store, string) any -- Returns the shared value setValue stored under the key; an absent or expired key is an error.
update(kv.Store, list of string, func) map of string to string -- Reads the named keys and writes the kv.Update the function returns in one step under the store's lock; returns their values after.
close(kv.Store) null -- Drops the store handle; the store goes when its last handle is closed, and a second close does nothing.
`)
}
