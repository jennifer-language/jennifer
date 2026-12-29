# `maps` - map manipulation

Enable with `use maps;`; every function is called as `maps.NAME(...)`.
No function mutates its input; `keys`, `values`, `delete`, `without`,
`merge` and `intersect` return a new list or map:

```jennifer
use io;
use maps;

def scores as map of string to int init {"alice": 90, "bob": 80};
def names as list of string init maps.keys($scores);   # ["alice", "bob"]
def values as list of int init maps.values($scores);   # [90, 80]
def shrunk as map of string to int init maps.delete($scores, "bob");
def none as map of string to int init maps.without($scores, ["alice", "bob"]);
def withDave as map of string to int init maps.merge($scores, {"dave": 75});
```

## Functions

| Call                    | Returns                | Notes                                                                       |
| ----------------------- | ---------------------- | --------------------------------------------------------------------------- |
| `maps.keys(m)`          | `list of <key type>`   | The map's keys, in insertion order.                                         |
| `maps.values(m)`        | `list of <value type>` | The map's values, in insertion order.                                       |
| `maps.has(m, key)`      | bool                   | Key membership test. The non-erroring companion to `$m[key]`.               |
| `maps.get(m, key, fallback)` | `<value type>`   | A copy of the value under `key`, else of `fallback`, which must be a `<value type>`. |
| `maps.delete(m, key)`   | map                    | New map without `key`. A missing key is an error (see below).               |
| `maps.without(m, keys)` | map                    | New map without every key in the list `keys`, one copy. Missing key errors. |
| `maps.merge(a, b)`      | map                    | New map: `a`'s entries with `b`'s layered on top (`b` wins on collision). `b`'s keys and values must match the types `a` was declared with. |
| `maps.intersect(a, b)`  | map                    | New map of `a`'s entries whose key is also in `b`, with `a`'s values, in `a`'s order. |

A key of another type than the map's is an error in `has`, `get`, `delete` and
`without`, as in `$m[key]` (an `int` never finds a `float` key), and so are two
maps of different key types in `intersect`. A map with no recorded key type (a
`json` decode result) takes any key.

### `maps.has`

Check before an indexed read to avoid the missing-key runtime error:

```jennifer
def m as map of string to int init {"a": 1};
if (maps.has($m, "a")) {
    io.printf("%d\n", $m["a"]);   # cannot fail: the key is there
}
```

The list counterpart is [`lists.contains`](lists.md), which checks
values rather than keys; the different names keep that distinction
visible at the call site.

### `maps.get`

The value under a key that may be missing, in one expression; `$m[key]` on
a missing key still throws:

```jennifer
def counts as map of string to int init {};
for (def w in ["a", "b", "a"]) {
    $counts[$w] = maps.get($counts, $w, 0) + 1;   # {"a": 2, "b": 1}
}
```

The fallback is required and must be of the map's value type, whether or
not the key is present: `maps.get($counts, "a", "none")` is a runtime error
and a lint warning (L110). A map with no recorded value type (a `json`
decode result) takes any fallback. A list or map result is a copy, so
changing it reaches neither the map nor the fallback's variable.

### `maps.delete` is strict

Deleting a key that isn't in the map raises a positioned runtime
error, matching the read-side rule that `$m[missing]` is an error.
For "delete if present", guard with `maps.has`:

```jennifer
if (maps.has($m, "stale")) {
    $m = maps.delete($m, "stale");
}
```

A silent no-op would let a misspelt key go unnoticed. `maps.without` is
strict the same way: every key in the list must be present; a key listed
twice is removed once.

### `maps.merge` ordering

`merge(a, b)` returns `a`'s entries in `a`'s insertion order, with
`b`'s values overwriting where keys collide. New keys from `b` are
appended in `b`'s insertion order. So merging
`{"x": 1, "y": 2}` with `{"y": 99, "z": 3}` yields
`{"x": 1, "y": 99, "z": 3}`, as Python's `{**a, **b}` does.

### Sets

A `map of K to bool` is a set: lookups are O(1), the keys keep their
insertion order, and it is copied like any value. The operations:

| Set operation | Call |
| --- | --- |
| member | `maps.has($s, x)` |
| add / remove | `$s[x] = true;` / `$s = maps.delete($s, x);` |
| union | `maps.merge(a, b)` |
| intersection | `maps.intersect(a, b)` |
| difference (in `a`, not in `b`) | `maps.without(a, maps.keys(maps.intersect(a, b)))` |
| elements | `maps.keys($s)` |
| from a list | `lists.unique(xs)` for the elements in order; for a set, `$s[x] = true;` per element |

`maps.without` refuses a key the map does not hold, so a difference takes
the keys of the intersection, not all of `b`'s.

```jennifer
use io;
use maps;

def a as map of string to bool init {"apple": true, "fig": true, "pear": true};
def b as map of string to bool init {"fig": true, "kiwi": true, "pear": true};
def both as map of string to bool init maps.intersect($a, $b); # fig, pear
def onlyA as map of string to bool init maps.without($a, maps.keys($both)); # apple
io.printf("%v %v\n", maps.keys($both), maps.keys($onlyA));
```

### Value semantics

The library never modifies its inputs: `maps.delete`, `maps.without`,
`maps.merge` and `maps.intersect` return a new, independent map and leave the sources intact.
Each copies the whole map, except `$m = maps.delete($m, k)`, which removes
the entry from `$m` itself
([in-place updates](../user-guide/performance.md#in-place-updates)).
To delete many keys, `maps.without($m, $keys)` is one pass.

See also: [lists.md](lists.md), [index.md](index.md). `len(m)` is a
language built-in (no import needed).
