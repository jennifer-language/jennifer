# `screen` - terminal user interfaces

Import with `import "screen.j" as screen;`. An *explicit* terminal UI - a cell
buffer you draw into and paint to the terminal, plus a key-event decoder and
event loop - not a GUI framework. Two layers:

- **Output-only** (no host capability, runs on both binaries): ANSI control
  strings, a `Buffer` of character cells, and a `render` / `diff` update loop
  for live dashboards, progress bars, and self-updating tables. Pure strings.
- **Interactive** (needs the [`term`](../libraries/term.md) library, so the
  default `jennifer`): decode a raw byte stream into named `Key` events and read
  them in a loop over raw mode - menus, forms, key navigation. On
  `jennifer-tiny` these raise the `term` friendly-error stub.

Coordinates are **0-based**, origin at the top-left `(0, 0)`; `x` is the column,
`y` the row. Drawing that runs past an edge is clipped, never an error.

```jennifer
use io;
import "screen.j" as screen;

def buf as screen.Buffer init screen.buffer(20, 3);
def out as screen.Buffer init screen.text(screen.box($buf, 0, 0, 20, 3), 2, 1, "hello");
io.printf("%s%s", screen.clear(), screen.render($out));       # draw it
```

Runnable: [`examples/modules/screen_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/screen_demo.j).

## The cell buffer

`screen.Buffer { rows as int, cols as int, cells as list of string }` is a
row-major grid; each cell is a one-column string (optionally wrapped in an SGR
colour). It is value-semantic like any struct, so every drawing call returns a
**fresh** buffer - assign it back (`$buf = screen.text($buf, ...);`).

| Call                                   | Returns          | Notes                                                                     |
| -------------------------------------- | ---------------- | ------------------------------------------------------------------------- |
| `screen.buffer(cols, rows)`            | `screen.Buffer`  | A blank buffer, every cell a space. Non-positive dimensions throw kind `"value"`; either over 65535 or more than 4194304 cells throw kind `"limit"`. |
| `screen.set(buf, x, y, cell)`          | `screen.Buffer`  | Set one cell (one column). Out-of-range is a no-op (clipped).             |
| `screen.get(buf, x, y)`                | `string`         | The cell contents, or `""` out of range.                                  |
| `screen.text(buf, x, y, s)`            | `screen.Buffer`  | Write `s` one rune per cell from `(x, y)`, clipped at the row's edge.     |
| `screen.textColor(buf, x, y, s, color)`| `screen.Buffer`  | Same, in a named foreground colour. Unknown colour errors.                |
| `screen.setMany(buf, plots)`           | `screen.Buffer`  | Apply a `list of screen.Plot{x, y, cell}` in order, for one buffer copy.  |
| `screen.textMany(buf, spans)`          | `screen.Buffer`  | Write a `list of screen.Span{x, y, text, color}` (`color` `""` = none), for one buffer copy. Unknown colour errors. |
| `screen.fill(buf, x, y, w, h, ch)`     | `screen.Buffer`  | Fill a `w`-by-`h` rectangle with the glyph `ch`.                          |
| `screen.hline(buf, x, y, n, ch)`       | `screen.Buffer`  | A horizontal run of `n` cells of `ch`.                                    |
| `screen.vline(buf, x, y, n, ch)`       | `screen.Buffer`  | A vertical run of `n` cells of `ch`.                                      |
| `screen.box(buf, x, y, w, h)`          | `screen.Buffer`  | A single-line box border (Unicode box-drawing), interior untouched.       |
| `screen.clearBuffer(buf)`              | `screen.Buffer`  | Reset every cell to a space (keeps the dimensions).                       |

A cell given to `set`, `setMany`, `fill`, `hline` or `vline` must be exactly
one grapheme (a control character counts as a space): an empty or
multi-character cell would shift the rest of its row on screen, so it throws
kind `"value"`, even when the write is clipped.

Colour names for `textColor`: `black`, `red`, `green`, `yellow`, `blue`,
`magenta`, `cyan`, `white`, `gray` / `grey`. Each coloured cell carries its own
SGR reset, so it still occupies exactly one column and the diff stays correct.

**Draw in a function, as `$buf = screen.set($buf, ...);`.** Each drawing call
returns the updated buffer (value semantics). In that shape inside a function -
the variable both passed and assigned, a local or parameter, not inside a `try` -
the old buffer is dead after the call, so the interpreter hands it over without a
copy and the call updates the grid in place, whatever its size. Anywhere else -
top-level code (its variables are globals), inside a `try`, or keeping the old
buffer as well (`def next as screen.Buffer init screen.set($buf, ...)`) - the call
copies the whole grid: a single-cell `set` on a 110x244 terminal then costs about
as much as copying its 26,840 cells. There, collect the frame's cells in a
`list of screen.Plot` (or its text runs in a `list of screen.Span`) and apply them
with one `setMany` / `textMany`: one copy per frame, however many cells.

A cell is one terminal column. A wide glyph (CJK, most emoji) takes two columns
on screen, and an East-Asian-ambiguous one (such as `♥`) takes two on some
CJK-locale terminals, shifting the rest of its row out of step with the buffer
and `diff`; keep cell text to single-width characters.

Every drawing call writes a C0 or C1 control character or DEL as a space, so
text or a glyph from untrusted input cannot smuggle an escape sequence (cursor
moves, OSC 52 clipboard writes, a one-character C1 CSI) through `render`. Rectangles (`fill`, `hline`,
`vline`, `box`) are clipped to the buffer before drawing, so their cost is
bounded by the buffer size.

## Painting: `render` and `diff`

| Call                    | Returns  | Notes                                                                                       |
| ----------------------- | -------- | ------------------------------------------------------------------------------------------- |
| `screen.render(buf)`    | `string` | The escape string that paints the whole buffer. Print it with `io.printf`.                  |
| `screen.diff(old, new)` | `string` | The **minimal** escape string that turns `old` into `new` - only changed cells, in row runs. When the sizes differ (a resized terminal) it clears the screen and does a full `render(new)`, so nothing of the old frame is left outside the new one. |

The update loop keeps the previously-shown buffer and diffs the next one against
it, so only the cells that changed are repositioned and rewritten - no flicker,
no full repaint. Finding the changes is cheap: `diff` skips every unchanged cell
in one native `lists.mismatch` scan, so an unchanged frame or a frame with a few
changed cells costs a millisecond or two even on a 110x244 terminal; only the
changed runs are walked cell by cell:

```jennifer
use io;
use convert;
import "screen.j" as screen;

# frame draws tick i of the animation into a fresh buffer
func frame(i as int) {
    return screen.text(screen.buffer(20, 3), 0, 1, "tick " + convert.toString($i));
}

def prev as screen.Buffer init frame(0);
io.printf("%s%s", screen.clear(), screen.render($prev));
for (def i as int init 1; $i <= 100; $i = $i + 1) {
    def next as screen.Buffer init frame($i);
    io.printf("%s", screen.diff($prev, $next));       # only the deltas
    $prev = $next;
}
```

## ANSI control sequences

Each returns the escape string; the caller prints it. All pure, so they work on
both binaries.

| Call                    | Effect                                             |
| ----------------------- | -------------------------------------------------- |
| `screen.clear()`        | Clear the whole screen and home the cursor.        |
| `screen.clearLine()`    | Clear the current line.                             |
| `screen.moveTo(x, y)`   | Move the cursor to `(x, y)` (0-based). A negative position throws kind `"value"`. |
| `screen.up(n)` / `down(n)` / `left(n)` / `right(n)` | Move the cursor `n` cells: `""` for 0; a negative count throws kind `"value"`. |
| `screen.home()`         | Move the cursor to the top-left.                   |
| `screen.hideCursor()` / `showCursor()` | Hide / show the text cursor.        |
| `screen.enterAlt()` / `exitAlt()` | Switch to / from the alternate screen buffer (so the app does not scroll the shell's scrollback). |

## Interactive input (needs `term`)

The key decoder is a pure function so it is testable without a terminal; the
event loop reads through the [`term`](../libraries/term.md) library.

| Call                    | Returns       | Notes                                                                     |
| ----------------------- | ------------- | ------------------------------------------------------------------------- |
| `screen.decodeKey(seq)` | `screen.Key`  | Decode one raw byte sequence (`list of int`) into a key. Pure and total.  |
| `screen.nextKey()`      | `screen.Key`  | Read and decode the next key from the terminal (blocking).                |
| `screen.begin()`        | `term.State`  | Enter raw mode + alternate screen, hide the cursor, clear. Pair with `end`. |
| `screen.end(state)`     | `null`        | Show the cursor, leave the alternate screen, restore the terminal.        |
| `screen.size()`         | `term.Size`   | The terminal dimensions (`{rows, cols}`), a passthrough to `term.size`.   |
| `screen.startInput()`   | `screen.Input`| Start a background reader that drains decoded keys into a buffered channel (for a free-running loop). |
| `screen.hasKey(input)`  | `bool`        | Whether a decoded key is waiting (non-blocking).                          |
| `screen.pollKey(input)` | `screen.Key`  | The next key if one is waiting, else a `"none"` sentinel (non-blocking).  |
| `screen.waitKey(input)` | `screen.Key`  | Block until the next decoded key (the buffered equivalent of `nextKey`).  |

`screen.Key { name as string, char as string }`. `name` is symbolic: a printable
key is `"char"` (the character in `char`); the rest are named - `"up"` / `"down"`
/ `"left"` / `"right"`, `"enter"` / `"tab"` / `"escape"` / `"backspace"` /
`"delete"` / `"insert"`, `"home"` / `"end"` / `"pageup"` / `"pagedown"`,
`"f1"`..`"f12"`, `"ctrl-a"`..`"ctrl-z"` (except the bytes that are `"backspace"`,
`"tab"` and `"enter"`), `"ctrl-space"`, `"alt-<c>"` (with `<c>` also in `char`),
`"eof"` at end of input, and `"unknown"`. A modified key (`ESC[1;5A` for
Ctrl+Up, `ESC[3;2~` for Shift+Delete) decodes by its key code; the modifier is
ignored.

```jennifer
use term;
import "screen.j" as screen;

def state as term.State init screen.begin();
defer screen.end($state);                 # restored on every exit path
repeat {
    def key as screen.Key init screen.nextKey();
    if ($key.name == "ctrl-c" or $key.name == "eof" or $key.name == "char" and $key.char == "q") {
        break;
    }
    # ... redraw based on $key ...
} until (false);
```

A lone **Escape** press arrives as `"escape"`: after an `ESC` byte, `nextKey`
waits up to 50 ms (`term.readByteTimeout`) for each further byte of an escape
sequence, which a terminal sends in one burst, and reports a bare Escape when
nothing follows (`alt-[` or `alt-O` when only that byte does). A key pressed within that window still merges with it (`ESC` then `q`
is `alt-q`, the way terminals encode Alt). A multi-byte UTF-8
character (an accented letter, a symbol, an emoji) is read whole and decodes to a
single `"char"` key with the full rune in `char`; malformed or truncated bytes
decode to `"unknown"` (never a throw), and so does an encoded C1 control
(U+0080 to U+009F), so `char` is always printable.

### Free-running loops (non-blocking input)

`nextKey` blocks, which stalls a loop that must keep ticking without a keypress -
a game, a live dashboard, anything also watching a clock or a socket. `startInput`
runs the reader in a background task that drains decoded keys into a buffered
channel, so the loop polls (`hasKey` / `pollKey`) and keeps rendering:

```jennifer
use term;
use time;
import "screen.j" as screen;

def state as term.State init screen.begin();
defer screen.end($state);
def input as screen.Input init screen.startInput();
def quit as bool init false;
repeat {
    while (screen.hasKey($input)) {              # drain all input this tick
        def key as screen.Key init screen.pollKey($input);
        if ($key.name == "eof" or $key.name == "char" and $key.char == "q") {
            $quit = true;
        }
        # ... handle $key ...
    }
    # ... advance the world, screen.render(...) ...
    time.sleep(time.fromMilliseconds(16));
} until ($quit);
```

The background reader blocks in `term.readByte` and **cannot be interrupted
mid-read** (neither `task.cancel` nor closing the channel reaches a syscall read),
so it runs until end of input or program exit, when the OS reaps it. At end of
input, or on a read error, it queues one `"eof"` key and closes the channel: `waitKey` then returns
`"eof"` on every call, and `hasKey` / `pollKey` report no key; `startInput`
discards the task so the program exits cleanly instead of hanging on it. One
reader owns stdin - do not also call `nextKey` while it runs. A loop that must
stop reading mid-program (to return to line input) can skip `startInput` and
poll with `term.readByteTimeout(0)` itself.

## Layering and platforms

The output-only layer is pure Jennifer over ANSI strings and runs on either
binary. The interactive layer's `nextKey` / `begin` / `end` / `size` call
`term`, which is real on the default `jennifer` and a friendly-error stub on
`jennifer-tiny`. Colour output should still gate on a real terminal: check
`os.isTerminal("stdout")` (and `NO_COLOR`, as [`ansi`](ansi.md#when-styling-is-emitted)
does) before entering full-screen mode.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A terminal game in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/terminal-game/) | frames drawn as a cell buffer, only changes sent |

## API reference

Every exported function, struct and constant of `screen`, with its signature, generated
from the module's doc comments: [the `screen` API reference](../api/screen.md).
