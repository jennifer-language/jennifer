# `heap` - priority queue

Enable with `use heap;`. A priority queue of elements of any type: `push`
adds one, `pop` removes the one with the smallest key, both O(log n). A key
function, as `lists.sortBy` takes, gives each element its key. Both binaries
include it.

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
heap.push($q, Job{priority: 3, name: "Clear drains"});
heap.push($q, Job{priority: 1, name: "Solve RC tasks"});
heap.push($q, Job{priority: 2, name: "Tax return"});
while (heap.size($q) > 0) {
    def j as Job init heap.pop($q);
    io.printf("%d %s\n", $j.priority, $j.name); # 1, 2, 3
}
```

## Surface

| Call | Returns | Notes |
| --- | --- | --- |
| `heap.new(keyFn)` | `heap.Heap` | An empty heap. `keyFn(x)` returns the key of element `x`: an `int`, `float`, `string` or `bool`. |
| `heap.newWith(keyFn, opts)` | `heap.Heap` | An empty heap with `heap.Options{order}`: `""` or `"min"` (the smallest key first, as `new`), `"max"` (the largest first). |
| `heap.push(h, x)` | `null` | Adds a copy of `x`. Calls `keyFn` once. |
| `heap.pop(h)` | the element | Removes and returns the element with the smallest key. |
| `heap.peek(h)` | the element | A copy of the element `pop` would return, left in the heap. |
| `heap.size(h)` | `int` | The number of elements. |

## Order

- **Smallest key first.** Keys compare as `lists.sortBy` compares them: `int`
  and `float` together and exactly, strings by byte, `false` before `true`.
  `heap.newWith(keyFn, heap.Options{order: "max"})` takes the largest key
  first, for any key kind.
- **Ties leave in push order,** in a max heap too. Two elements with equal keys come out in the
  order they went in, so a heap keyed by priority alone is also first in,
  first out within a priority.
- **One kind of key per heap.** The first push fixes it (a number, a string
  or a bool); a key of another kind is an error until the heap is empty
  again.
- **The key is computed once,** at `push`, and kept with the element. A key
  function that depends on something that changes later does not reorder
  what is already in the heap.

`pop` and `peek` return the element as pushed; bind it to a typed variable
(`def j as Job init heap.pop($q);`), which checks its type.

## A shared handle

A `heap.Heap` is a handle, as a `channel` is: a copy of the value, a value
passed to a function and a value passed to a spawned task all reach the same
heap, and `==` is true only for the same heap. A function that pushes does not
return the heap. Calls from several tasks are safe; each runs on its own.

The key function runs before the heap is locked. It may call `heap.size` or
`heap.peek` on the same heap, and a slow key function does not block the
other tasks' calls.

An uninitialised `def q as heap.Heap;` holds no heap: every call on it is an
error. Initialise it with `heap.new`.

## Errors and messages

### Errors

| Kind | Raised for |
| --- | --- |
| `"limit"` | `push` past `limits.MaxRangeElements` elements (16,777,216; 1,048,576 on `jennifer-tiny`) |
| `"runtime"` | an `order` other than `""`, `"min"`, `"max"`; `pop` / `peek` on an empty heap; a key that is not an `int`, `float`, `string` or `bool`, or of another kind than the heap's keys; a `heap.Heap` that `heap.new` did not make; a wrong argument |

An error the key function throws reaches the caller of `push` unchanged, and
nothing is pushed.

## See also

- [lists.md](lists.md) - `sortBy` / `sortWith` sort a whole list once.
- [channel.md](channel.md) - the other shared handle; a queue in arrival
  order.
- [cheatsheet.md](cheatsheet.md) - every builtin at a glance.
