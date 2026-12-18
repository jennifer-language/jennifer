// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runKvProgram writes src to a file in a temp dir and runs it, with {DIR}
// in src replaced by that directory.
func runKvProgram(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "kvupdate.j")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(src, "{DIR}", dir)), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runFile(path, nil, ""); code != 0 {
		t.Fatalf("program exited %d", code)
	}
	return dir
}

// kv.update (M32.22): tasks that each add a record and list it in an index
// keep the two consistent, on an in-memory and on an openFile store, where
// the file holds the whole update after each step.
func TestKvUpdateConsistentAcrossTasks(t *testing.T) {
	runKvProgram(t, `use kv;
use maps;
use strings;
use task;
use testing;
use convert;
use fs;

func fill(s as kv.Store) {
    def workers as list of task of null;
    for (def w in 0..8) {
        $workers[] = spawn {
            for (def i in 0..25) {
                def id as string init convert.toString($w * 100 + $i);
                kv.update($s, ["index", "rec:" + $id], func(cur as map of string to string) as kv.Update {
                    def index as string init "";
                    if (maps.has($cur, "index")) {
                        $index = $cur["index"] + ",";
                    }
                    return kv.Update{set: {"index": $index + $id, "rec:" + $id: "r" + $id}};
                });
            }
            return;
        };
    }
    task.waitAll($workers);
    def ids as list of string init strings.split(kv.get($s, "index"), ",");
    testing.assertEqual(len($ids), 200);
    for (def id in $ids) {
        testing.assertEqual(kv.get($s, "rec:" + $id), "r" + $id);
    }
    testing.assertEqual(len(kv.keys($s, "rec:")), 200);
}

fill(kv.open());
def path as string init "{DIR}/store.kv";
def f as kv.Store init kv.openFile($path);
fill($f);
# One line per key in the file: the index and the 200 records.
testing.assertEqual(len(strings.split(strings.trimRight(fs.readString($path)), "\n")), 201);
`)
}

// A call from another task waits for the update instead of being refused:
// the update's function sleeps while a second task sets the key, and the
// second write lands after the update.
func TestKvUpdateOtherTaskWaits(t *testing.T) {
	runKvProgram(t, `use kv;
use task;
use time;
use testing;
def s as kv.Store init kv.open();
def started as kv.Store init kv.open();
def updater as task of null init spawn {
    kv.update($s, ["k"], func(cur as map of string to string) as kv.Update {
        kv.set($started, "yes", "1", 0);
        time.sleep(time.fromMilliseconds(200));
        return kv.Update{set: {"k": "update"}};
    });
    return;
};
while (not kv.has($started, "yes")) {
    time.sleep(time.fromMilliseconds(5));
}
kv.set($s, "k", "after", 0);
task.wait($updater);
testing.assertEqual(kv.get($s, "k"), "after");
`)
}

// What fn sees and may return: a stored "" is present and an absent key is
// not; the returned map holds the values after the update; ttl applies to the
// keys set; a call on the held store from inside fn, a nested update, a key
// outside the named ones, a key both set and deleted, and a throw from fn each
// write nothing.
func TestKvUpdateSemantics(t *testing.T) {
	runKvProgram(t, `use kv;
use maps;
use testing;
def s as kv.Store init kv.open();
kv.set($s, "empty", "", 0);
kv.set($s, "old", "1", 0);
def got as map of string to string init kv.update($s, ["empty", "absent", "old", "new"], func(cur as map of string to string) as kv.Update {
    testing.assertTrue(maps.has($cur, "empty"));
    testing.assertFalse(maps.has($cur, "absent"));
    return kv.Update{set: {"new": "n"}, delete: ["old"], ttl: 3600};
});
testing.assertEqual($got, {"empty": "", "new": "n"});
testing.assertFalse(kv.has($s, "old"));

func reenter() {
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        kv.set($s, "new", "x", 0);
        return kv.Update{};
    });
}
func closeInside() {
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        kv.close($s);
        return kv.Update{};
    });
}
func nested() {
    def t as kv.Store init kv.open();
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        kv.update($t, ["x"], func(c as map of string to string) as kv.Update {
            return kv.Update{};
        });
        return kv.Update{};
    });
}
func outside() {
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        return kv.Update{set: {"new": "y", "other": "1"}};
    });
}
func both() {
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        return kv.Update{set: {"new": "y"}, delete: ["new"]};
    });
}
func throws() {
    kv.update($s, ["new"], func(cur as map of string to string) as kv.Update {
        throw Error{kind: "app", message: "no", file: "", line: 0, col: 0};
    });
}
func noKeys() {
    kv.update($s, [], func(cur as map of string to string) as kv.Update {
        return kv.Update{};
    });
}
func twice() {
    kv.update($s, ["new", "new"], func(cur as map of string to string) as kv.Update {
        return kv.Update{};
    });
}
testing.assertThrows("reenter", "runtime");
testing.assertThrows("closeInside", "runtime");
testing.assertThrows("nested", "runtime");
testing.assertThrows("outside", "runtime");
testing.assertThrows("both", "runtime");
testing.assertThrows("throws", "app");
testing.assertThrows("noKeys", "runtime");
testing.assertThrows("twice", "runtime");
testing.assertEqual(kv.get($s, "new"), "n");
testing.assertFalse(kv.has($s, "other"));
# The store is still usable after a refused update.
kv.set($s, "new", "z", 0);
testing.assertEqual(kv.get($s, "new"), "z");
`)
}

// A refused flush writes nothing: memory keeps every key as it was, as
// kv.set does after a failed write.
func TestKvUpdateFailedFlushWritesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	dir := t.TempDir()
	store := filepath.Join(dir, "ro")
	if err := os.Mkdir(store, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store, 0o755) })
	path := filepath.Join(dir, "flush.j")
	src := `use kv;
use fs;
use testing;
def s as kv.Store init kv.openFile("` + store + `/store.kv");
kv.set($s, "a", "1", 0);
kv.set($s, "b", "2", 0);
fs.chmod("` + store + `", 365);
func update() {
    kv.update($s, ["a", "b", "c"], func(cur as map of string to string) as kv.Update {
        return kv.Update{set: {"a": "10", "c": "30"}, delete: ["b"]};
    });
}
testing.assertThrows("update", "runtime");
testing.assertEqual(kv.get($s, "a"), "1");
testing.assertEqual(kv.get($s, "b"), "2");
testing.assertFalse(kv.has($s, "c"));
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runFile(path, nil, ""); code != 0 {
		t.Fatalf("program exited %d", code)
	}
}
