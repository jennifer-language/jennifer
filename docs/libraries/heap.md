# `heap` - priority queue

Enable with `use heap;`. A priority queue of elements of any type, as a
value: `push` returns the heap with one more element, `peek` reads the one
with the smallest key and `pop` returns the heap without it; `push` and
`pop` are O(log n). A key function, as `lists.sortBy` takes, gives each
element its key. Both binaries include it.

```jennifer
use io;
use heap;

def struct Job {
    priority as int,
    name as string
};

func priorityOf(j as Job) as int {
    return $j.priority;
}

def q as heap.Heap init heap.new(priorityOf);
$q = heap.push($q, Job{priority: 3, name: "Clear drains"});
$q = heap.push($q, Job{priority: 1, name: "Solve RC tasks"});
$q = heap.push($q, Job{priority: 2, name: "Tax return"});
while (heap.size($q) > 0) {
    def j as Job init heap.peek($q);
    io.printf("%d %s\n", $j.priority, $j.name); # 1, 2, 3
    $q = heap.pop($q);
}
```

## Surface

| Call | Returns | Notes |
| --- | --- | --- |
| `heap.new(keyFn, opts?)` | `heap.Heap` | An empty heap. `keyFn(x)` returns the key of element `x`: an `int`, `float`, `string` or `bool`. `opts` is a `heap.Options{order}`: `"min"` (the smallest key first, the default) or `"max"` (the largest first); `""` is refused. `newWith(keyFn, opts)` is a deprecated alias, removed in 0.32.0. |
| `heap.push(h, x)` | `heap.Heap` | `h` with a copy of `x` added. Calls `keyFn` once. |
| `heap.peek(h)` | the element | A copy of the element with the smallest key (the largest with `"max"`). |
| `heap.pop(h)` | `heap.Heap` | `h` without the element `peek` returns. |
| `heap.size(h)` | `int` | The number of elements. |

## Order

- **Smallest key first.** Keys compare as `lists.sortBy` compares them: `int`
  and `float` together and exactly, strings by byte, `false` before `true`.
  `heap.new(keyFn, heap.Options{order: "max"})` takes the largest key
  first, for any key kind.
- **Ties leave in push order,** in a max heap too. Two elements with equal
  keys come out in the order they went in, so a heap keyed by priority alone
  is also first in, first out within a priority.
- **One kind of key per heap.** The first push fixes it (a number, a string
  or a bool); a key of another kind is an error until the heap is empty
  again.
- **The key is computed once,** at `push`, and kept with the element. A key
  function that depends on something that changes later does not reorder
  what is already in the heap.

`peek` returns the element as pushed; bind it to a typed variable
(`def j as Job init heap.peek($q);`), which checks its type.

## A value

A `heap.Heap` is a value, like a list: `push` and `pop` return a new heap
and leave the one they were given as it was. A function that adds to a heap
returns it (`$q = addJobs($q, $jobs);`), a copy is independent, a spawned
task works on its own copy, and a `def const` heap never changes. `==`
compares contents: two heaps are equal when they have the same order and key
function and hand out equal elements in the same order.

A heap counts as one nesting level, like a list: a `push` of an element (a
heap included) that would nest the result deeper than 1000 levels (64 in the
TinyGo build) throws kind `"limit"`.

The heap is persistent: a new heap shares every part it did not change with
the old one, so `push` and `pop` cost O(log n), and an assignment, a call or
a copy into a task copies nothing. Under `task.setAllocBudget`, a push counts
its new entry, the copied element and the nodes it rebuilt; a pop the
rebuilt nodes.

An uninitialised `def q as heap.Heap;` has no key function: every call on it
is an error. Initialise it with `heap.new`.

## Errors and messages

### Errors

| Kind | Raised for |
| --- | --- |
| `"limit"` | `push` past `limits.MaxRangeElements` elements (16,777,216; 1,048,576 on `jennifer-tiny`) |
| `"runtime"` | an `order` other than `"min"` or `"max"` (`""` too); `peek` / `pop` on an empty heap; a key that is not an `int`, `float`, `string` or `bool`, or of another kind than the heap's keys; a `heap.Heap` that `heap.new` did not make; a wrong argument |

An error the key function throws reaches the caller of `push` unchanged, and
the heap is as it was.

## See also

- [lists.md](lists.md) - `sortBy` / `sortWith` sort a whole list once.
- [channel.md](channel.md) - a queue in arrival order between tasks.
- [cheatsheet.md](cheatsheet.md) - every builtin at a glance.
