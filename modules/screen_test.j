# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# screen_test.j - white-box tests for screen.j. Run with:
#
#     jennifer test modules/screen_test.j
#
# The overlay splices screen.j in front of this file, so the tests reach its
# private helpers (csiParam, tildeKey, finalKey, styledCell) by bare
# identifier as well as its exported surface. Only the pure output-only layer
# and the pure decodeKey are tested here; the term-backed event loop (nextKey /
# begin / end / size) needs a real TTY and is exercised by the demo.
use testing;
use channel;
use task;

func testNewScreenDimsAndBlank() {
    def buf as Buffer init buffer(6, 4);
    testing.assertEqual($buf.rows, 4);
    testing.assertEqual($buf.cols, 6);
    testing.assertEqual(len($buf.cells), 24);
    testing.assertEqual($buf.cells[0], " ");
    testing.assertEqual(get($buf, 5, 3), " ");
}

func zeroRows() {
    buffer(5, 0);
}
func negativeCols() {
    buffer(-1, 5);
}
func testNewScreenRejectsNonPositive() {
    testing.assertThrows("zeroRows", "value");
    testing.assertThrows("negativeCols", "value");
}

func testSetGet() {
    def buf as Buffer init set(buffer(3, 2), 1, 1, "X");
    testing.assertEqual(get($buf, 1, 1), "X");
    testing.assertEqual(get($buf, 0, 0), " ");
}

func testSetClipsOutOfRange() {
    def buf as Buffer init buffer(2, 2);
    # Out-of-range writes are no-ops, not errors.
    testing.assertEqual(get(set($buf, 5, 5, "Z"), 0, 0), " ");
    testing.assertEqual(get(set($buf, -1, 0, "Z"), 0, 0), " ");
    # Out-of-range read returns "".
    testing.assertEqual(get($buf, 9, 9), "");
}

func testSetDoesNotMutateInput() {
    def buf as Buffer init buffer(3, 1);
    def other as Buffer init set($buf, 0, 0, "A");
    testing.assertEqual(get($buf, 0, 0), " "); # original untouched
    testing.assertEqual(get($other, 0, 0), "A");
}

func testTextWritesRunes() {
    def buf as Buffer init text(buffer(5, 1), 1, 0, "hi");
    testing.assertEqual(get($buf, 0, 0), " ");
    testing.assertEqual(get($buf, 1, 0), "h");
    testing.assertEqual(get($buf, 2, 0), "i");
}

# SECURITY: a control rune (ESC / C0 / DEL) written via text() is stored as a
# space, so untrusted text cannot smuggle a terminal escape (window title, OSC 52
# clipboard) through render. Printable bytes of the payload survive as harmless
# literal cells once their ESC prefix is gone.
func testControlRunesNeutralized() {
    def s as string init "a\u001b]\u0007b";
    def buf as Buffer init text(buffer(5, 1), 0, 0, $s);
    testing.assertEqual(get($buf, 0, 0), "a");
    testing.assertEqual(get($buf, 1, 0), " "); # ESC -> space
    testing.assertEqual(get($buf, 2, 0), "]"); # printable, kept
    testing.assertEqual(get($buf, 3, 0), " "); # BEL -> space
    testing.assertEqual(get($buf, 4, 0), "b");
    # No raw ESC-] OSC introducer reaches the rendered output from the content
    # (render's own cursor moves are CSI = ESC-[, never ESC-]).
    testing.assertTrue(not strings.contains(render($buf), "\u001b]"));
    # The edges of the range: NUL and US (31) and DEL (127) go, space (32) and
    # `~` (126) stay, and a multi-byte rune is untouched.
    def edges as string init "\u0000\u001f ~\u007fé♥";
    def wide as Buffer init text(buffer(7, 1), 0, 0, $edges);
    testing.assertEqual($wide.cells, [" ", " ", " ", "~", " ", "é", "♥"]);
    # C1 controls go too: U+009B is a CSI on its own in an xterm, U+0080 and
    # U+009F are the range's ends; U+00A0 (no-break space) is printable and stays.
    def c1 as string init "\u0080\u009b2J\u009f\u00a0";
    def high as Buffer init text(buffer(6, 1), 0, 0, $c1);
    testing.assertEqual($high.cells, [" ", " ", "2", "J", " ", "\u00a0"]);
    testing.assertTrue(not strings.contains(render($high), "\u009b"));
}

func testTextClipsAtRowEnd() {
    # "hello" from col 3 of a 5-wide row keeps only "he".
    def buf as Buffer init text(buffer(5, 1), 3, 0, "hello");
    testing.assertEqual(get($buf, 3, 0), "h");
    testing.assertEqual(get($buf, 4, 0), "e");
    testing.assertEqual(len($buf.cells), 5); # nothing wrapped/appended
}

func testTextOffScreenRowIsNoop() {
    def buf as Buffer init text(buffer(5, 1), 0, 9, "hi");
    testing.assertEqual(get($buf, 0, 0), " ");
}

func testTextColorWrapsEachCell() {
    def buf as Buffer init textColor(buffer(3, 1), 0, 0, "ab", "red");
    # Each cell is one visible column wrapped in SGR 31 ... 0.
    testing.assertEqual(get($buf, 0, 0), "\u001b[31ma\u001b[0m");
    testing.assertEqual(get($buf, 1, 0), "\u001b[31mb\u001b[0m");
}

func unknownColor() {
    textColor(buffer(3, 1), 0, 0, "x", "mauve");
}
func testTextColorRejectsUnknownColor() {
    testing.assertThrows("unknownColor", "value");
}

func testFill() {
    def buf as Buffer init fill(buffer(3, 3), 0, 0, 2, 2, "#");
    testing.assertEqual(get($buf, 0, 0), "#");
    testing.assertEqual(get($buf, 1, 1), "#");
    testing.assertEqual(get($buf, 2, 2), " "); # outside the rect
}

func testHlineVline() {
    def h as Buffer init hline(buffer(4, 2), 1, 0, 2, "-");
    testing.assertEqual(get($h, 1, 0), "-");
    testing.assertEqual(get($h, 2, 0), "-");
    testing.assertEqual(get($h, 3, 0), " ");
    def v as Buffer init vline(buffer(2, 3), 0, 0, 2, "|");
    testing.assertEqual(get($v, 0, 0), "|");
    testing.assertEqual(get($v, 0, 1), "|");
    testing.assertEqual(get($v, 0, 2), " ");
}

func testBoxBorderAndInterior() {
    def buf as Buffer init box(buffer(4, 3), 0, 0, 4, 3);
    testing.assertEqual(get($buf, 0, 0), "┌");
    testing.assertEqual(get($buf, 3, 0), "┐");
    testing.assertEqual(get($buf, 0, 2), "└");
    testing.assertEqual(get($buf, 3, 2), "┘");
    testing.assertEqual(get($buf, 1, 0), "─"); # top edge
    testing.assertEqual(get($buf, 0, 1), "│"); # left edge
    testing.assertEqual(get($buf, 1, 1), " "); # interior untouched
}

func testBoxTooSmallIsNoop() {
    def buf as Buffer init box(buffer(2, 2), 0, 0, 1, 1);
    testing.assertEqual(get($buf, 0, 0), " ");
}

func testClearBuffer() {
    def buf as Buffer init clearBuffer(text(buffer(3, 1), 0, 0, "abc"));
    testing.assertEqual(get($buf, 0, 0), " ");
    testing.assertEqual(get($buf, 2, 0), " ");
}

func testControlSequences() {
    testing.assertEqual(clear(), "\u001b[2J\u001b[H");
    testing.assertEqual(clearLine(), "\u001b[2K");
    testing.assertEqual(home(), "\u001b[H");
    testing.assertEqual(hideCursor(), "\u001b[?25l");
    testing.assertEqual(showCursor(), "\u001b[?25h");
    testing.assertEqual(enterAlt(), "\u001b[?1049h");
    testing.assertEqual(exitAlt(), "\u001b[?1049l");
}

func testMoveToIsOneBasedFromZeroBasedInput() {
    # moveTo(x, y) -> CSI (y+1) ; (x+1) H
    testing.assertEqual(moveTo(0, 0), "\u001b[1;1H");
    testing.assertEqual(moveTo(2, 3), "\u001b[4;3H");
}

func testCursorMoves() {
    testing.assertEqual(up(2), "\u001b[2A");
    testing.assertEqual(down(3), "\u001b[3B");
    testing.assertEqual(right(4), "\u001b[4C");
    testing.assertEqual(left(5), "\u001b[5D");
}

func testRenderPositionsAndPaints() {
    def buf as Buffer init text(buffer(3, 1), 0, 0, "ab");
    # Row 0 starts with a move to (0,0) then the three cells.
    testing.assertEqual(render($buf), moveTo(0, 0) + "a" + "b" + " ");
}

func testDiffEmptyWhenIdentical() {
    def buf as Buffer init text(buffer(3, 2), 0, 0, "hi");
    testing.assertEqual(diff($buf, $buf), "");
}

func testDiffSingleCell() {
    def before as Buffer init buffer(5, 1);
    def after as Buffer init set($before, 2, 0, "X");
    # One changed cell -> one move + the cell.
    testing.assertEqual(diff($before, $after), moveTo(2, 0) + "X");
}

func testDiffGroupsAContiguousRun() {
    def before as Buffer init buffer(5, 1);
    def after as Buffer init text($before, 1, 0, "abc");
    # Cells 1..3 changed contiguously -> a single move, then the run.
    testing.assertEqual(diff($before, $after), moveTo(1, 0) + "a" + "b" + "c");
}

func testDiffTwoSeparateRuns() {
    def before as Buffer init buffer(5, 1);
    def after as Buffer init set(set($before, 0, 0, "A"), 4, 0, "B");
    # Two non-adjacent changes -> two moves.
    testing.assertEqual(diff($before, $after), moveTo(0, 0) + "A" + moveTo(4, 0) + "B");
}

# A run never wraps: a change that ends one row and one that starts the next
# are two moves, and a run touching the last cell of the buffer ends cleanly.
func testDiffRunsStopAtRowEnd() {
    def before as Buffer init buffer(3, 3);
    def after as Buffer init set(set(set($before, 2, 0, "A"), 0, 1, "B"), 2, 2, "C");
    testing.assertEqual(
        diff($before, $after),
        moveTo(2, 0) + "A" + moveTo(0, 1) + "B" + moveTo(2, 2) + "C");
    def full as Buffer init fill($before, 0, 0, 3, 3, "x");
    testing.assertEqual(
        diff($before, $full),
        moveTo(0, 0) + "xxx" + moveTo(0, 1) + "xxx" + moveTo(0, 2) + "xxx");
}

# A size change clears first, so a shrunk frame leaves nothing of the old one
# outside it.
func testDiffClearsAndRendersOnSizeChange() {
    def small as Buffer init buffer(2, 1);
    def big as Buffer init buffer(2, 2);
    testing.assertEqual(diff($small, $big), clear() + render($big));
    testing.assertEqual(diff($big, $small), clear() + render($small));
}

# setMany / textMany apply a batch for one buffer copy, with the same result as
# the per-call functions they batch.
func testSetManyMatchesSet() {
    def b as Buffer init buffer(3, 2);
    def one as Buffer init set(set(set($b, 0, 0, "a"), 2, 1, "b"), 9, 9, "z");
    def many as Buffer init setMany(
        $b,
        [Plot{x: 0, y: 0, cell: "a"}, Plot{x: 2, y: 1, cell: "b"}, Plot{x: 9, y: 9, cell: "z"}]);
    testing.assertEqual($many, $one);
}

func testTextManyMatchesText() {
    def b as Buffer init buffer(4, 2);
    def one as Buffer init textColor(text($b, 1, 0, "hey!"), 0, 1, "ok", "red");
    def many as Buffer init textMany(
        $b,
        [Span{x: 1, y: 0, text: "hey!", color: ""}, Span{x: 0, y: 1, text: "ok", color: "red"}]);
    testing.assertEqual($many, $one);
    testing.assertEqual(get($many, 3, 0), "y"); # clipped at the row edge
}

func testTextManyRejectsUnknownColour() {
    testing.assertThrows("textManyBadColour", "value");
}

func textManyBadColour() {
    textMany(buffer(1, 1), [Span{x: 0, y: 0, text: "x", color: "mauve"}]);
}

# ---- decodeKey (pure) ----

func testDecodePrintableChar() {
    def k as Key init decodeKey([65]);
    testing.assertEqual($k.name, "char");
    testing.assertEqual($k.char, "A");
    def space as Key init decodeKey([32]);
    testing.assertEqual($space.name, "char");
    testing.assertEqual($space.char, " ");
}

func testDecodeControlBytes() {
    testing.assertEqual(decodeKey([13]).name, "enter");
    testing.assertEqual(decodeKey([10]).name, "enter");
    testing.assertEqual(decodeKey([9]).name, "tab");
    testing.assertEqual(decodeKey([27]).name, "escape");
    testing.assertEqual(decodeKey([127]).name, "backspace");
    testing.assertEqual(decodeKey([8]).name, "backspace");
    testing.assertEqual(decodeKey([0]).name, "ctrl-space");
}

func testDecodeCtrlLetters() {
    testing.assertEqual(decodeKey([1]).name, "ctrl-a");
    testing.assertEqual(decodeKey([3]).name, "ctrl-c");
    testing.assertEqual(decodeKey([26]).name, "ctrl-z");
}

func testDecodeArrows() {
    testing.assertEqual(decodeKey([27, 91, 65]).name, "up");
    testing.assertEqual(decodeKey([27, 91, 66]).name, "down");
    testing.assertEqual(decodeKey([27, 91, 67]).name, "right");
    testing.assertEqual(decodeKey([27, 91, 68]).name, "left");
}

func testDecodeHomeEndBothForms() {
    testing.assertEqual(decodeKey([27, 91, 72]).name, "home");
    testing.assertEqual(decodeKey([27, 91, 70]).name, "end");
    testing.assertEqual(decodeKey([27, 79, 72]).name, "home"); # SS3 form
    testing.assertEqual(decodeKey([27, 79, 70]).name, "end");
}

func testDecodeNavTildeKeys() {
    testing.assertEqual(decodeKey([27, 91, 49, 126]).name, "home");
    testing.assertEqual(decodeKey([27, 91, 50, 126]).name, "insert");
    testing.assertEqual(decodeKey([27, 91, 51, 126]).name, "delete");
    testing.assertEqual(decodeKey([27, 91, 52, 126]).name, "end");
    testing.assertEqual(decodeKey([27, 91, 53, 126]).name, "pageup");
    testing.assertEqual(decodeKey([27, 91, 54, 126]).name, "pagedown");
}

func testDecodeFunctionKeys() {
    testing.assertEqual(decodeKey([27, 79, 80]).name, "f1");
    testing.assertEqual(decodeKey([27, 79, 83]).name, "f4");
    testing.assertEqual(decodeKey([27, 91, 49, 53, 126]).name, "f5");
    testing.assertEqual(decodeKey([27, 91, 50, 52, 126]).name, "f12");
}

func testDecodeAltAndEdges() {
    def alt as Key init decodeKey([27, 120]);
    testing.assertEqual($alt.name, "alt-x");
    testing.assertEqual($alt.char, "x");
    testing.assertEqual(decodeKey([]).name, "eof");
    testing.assertEqual(decodeKey([200]).name, "unknown");
    testing.assertEqual(decodeKey([27, 91, 122]).name, "unknown"); # unknown final
}

# An ESC merged with a following CONTROL key (the no-timeout blocking-read merge)
# recovers the second key rather than collapsing to "unknown", so a quit always
# works: ESC+Ctrl-C -> ctrl-c, ESC+ESC -> escape, ESC+Enter -> enter. ESC followed
# by a printable byte stays alt-<char> (the real terminal meaning of that pair).
func testDecodeEscMergedControlRecovers() {
    testing.assertEqual(decodeKey([27, 3]).name, "ctrl-c");
    testing.assertEqual(decodeKey([27, 27]).name, "escape");
    testing.assertEqual(decodeKey([27, 13]).name, "enter");
    testing.assertEqual(decodeKey([27, 127]).name, "backspace");
    testing.assertEqual(decodeKey([27, 113]).name, "alt-q"); # printable: unchanged
}

# ---- private helpers ----

func testCsiParam() {
    testing.assertEqual(csiParam([27, 91, 51, 126]), 3);
    testing.assertEqual(csiParam([27, 91, 50, 52, 126]), 24);
    testing.assertEqual(csiParam([27, 91, 65]), -1); # no digits
    # A modifier parameter after `;` is not part of the key code.
    testing.assertEqual(csiParam([27, 91, 50, 59, 51, 126]), 2);
    testing.assertEqual(csiParam([27, 91, 49, 53, 59, 53, 126]), 15);
}

# A modified key (ESC[<code>;<modifier>~) decodes by its key code: the
# modifier is ignored, never joined onto the code as another key.
func testDecodeModifiedTildeKeys() {
    testing.assertEqual(decodeKey([27, 91, 50, 59, 51, 126]).name, "insert"); # Alt+Insert
    testing.assertEqual(decodeKey([27, 91, 49, 59, 53, 126]).name, "home"); # Ctrl+Home
    testing.assertEqual(decodeKey([27, 91, 51, 59, 50, 126]).name, "delete"); # Shift+Delete
    testing.assertEqual(decodeKey([27, 91, 49, 53, 59, 53, 126]).name, "f5"); # Ctrl+F5
    testing.assertEqual(decodeKey([27, 91, 49, 59, 53, 65]).name, "up"); # Ctrl+Up
}

func testTildeAndFinalHelpers() {
    testing.assertEqual(tildeKey(3), "delete");
    testing.assertEqual(tildeKey(99), "unknown");
    testing.assertEqual(finalKey(65), "up");
    testing.assertEqual(finalKey(48), "unknown");
}

# The async input layer (startInput / hasKey / pollKey / waitKey) drives a
# free-running loop. The background reader needs a real terminal, so it is not
# exercised here; the poll logic is tested against a hand-fed channel of Key
# wrapped in an Input, which is exactly what the reader feeds.
func testAsyncInputPoll() {
    def ch as channel of Key init channel.make(8);
    channel.send($ch, Key{name: "up", char: ""});
    channel.send($ch, Key{name: "char", char: "a"});
    def h as Input init Input{keys: $ch};
    # hasKey / pollKey drain in order, non-blocking.
    testing.assertTrue(hasKey($h));
    testing.assertEqual(pollKey($h).name, "up");
    # waitKey returns the buffered key (does not block when one is ready).
    def k as Key init waitKey($h);
    testing.assertEqual($k.name, "char");
    testing.assertEqual($k.char, "a");
    # Drained: hasKey is false and pollKey returns the "none" sentinel.
    testing.assertFalse(hasKey($h));
    testing.assertEqual(pollKey($h).name, "none");
}

# Multi-byte UTF-8 keys assemble into a single "char" key; malformed or lone
# lead bytes stay total ("unknown"), never a throw.
func testDecodeKeyUtf8() {
    def o as Key init decodeKey([195, 182]); # o-umlaut, 2-byte
    testing.assertEqual($o.name, "char");
    testing.assertEqual($o.char, "ö");
    testing.assertEqual(len($o.char), 1);
    testing.assertEqual(decodeKey([194, 167]).char, "§"); # section sign, 2-byte
    testing.assertEqual(len(decodeKey([240, 159, 152, 128]).char), 1); # emoji, 4-byte
    testing.assertEqual(decodeKey([195]).name, "unknown"); # lone lead byte
    testing.assertEqual(decodeKey([195, 40]).name, "unknown"); # bad continuation
}

# A huge fill clips to the buffer before looping, and a control character in a
# glyph cannot reach the terminal through set / setMany / fill.
func testFillClipsAndGlyphsFiltered() {
    def b as Buffer init buffer(3, 2);
    $b = fill($b, -5, -5, 1000000000, 1000000000, "#");
    testing.assertEqual(render($b), moveTo(0, 0) + "###" + moveTo(0, 1) + "###");
    $b = set($b, 0, 0, ESC);
    $b = fill($b, 1, 1, 1, 1, "\u009b");
    $b = setMany($b, [Plot{x: 2, y: 0, cell: "\u0007"}]);
    testing.assertEqual(render($b), moveTo(0, 0) + " # " + moveTo(0, 1) + "# #");
}

# A cell is one grapheme: an empty or multi-character cell would shift the rest
# of its row on screen, so set / setMany / fill refuse it, even when clipped.
func setEmptyCell() {
    set(buffer(3, 1), 0, 0, "");
}
func setTwoChars() {
    set(buffer(3, 1), 0, 0, "ab");
}
func setClippedTwoChars() {
    set(buffer(3, 1), 9, 9, "ab");
}
func setManyEscapeSequence() {
    setMany(buffer(3, 1), [Plot{x: 0, y: 0, cell: "x"}, Plot{x: 2, y: 0, cell: CSI + "2J"}]);
}
func fillOsc() {
    fill(buffer(3, 2), 1, 1, 1, 1, ESC + "]52;c;x\u0007");
}
func hlineEmpty() {
    hline(buffer(3, 2), 0, 0, 3, "");
}
func testCellMustBeOneGrapheme() {
    testing.assertThrows("setEmptyCell", "value");
    testing.assertThrows("setTwoChars", "value");
    testing.assertThrows("setClippedTwoChars", "value");
    testing.assertThrows("setManyEscapeSequence", "value");
    testing.assertThrows("fillOsc", "value");
    testing.assertThrows("hlineEmpty", "value");
    # One grapheme of several runes (a letter plus a combining accent) is one cell.
    def b as Buffer init set(buffer(3, 1), 0, 0, "e\u0301");
    testing.assertEqual(get($b, 0, 0), "e\u0301");
    $b = fill($b, 1, 0, 2, 1, "\u2500");
    testing.assertEqual(render($b), moveTo(0, 0) + "e\u0301\u2500\u2500");
}

# A grid above the cell cap is a reached limit, not a bad value.
func hugeScreen() {
    buffer(10, 70000);
}
func tooManyCells() {
    buffer(5000, 5000);
}
func testNewScreenCapIsLimit() {
    testing.assertThrows("hugeScreen", "limit");
    testing.assertThrows("tooManyCells", "limit");
}

# A rectangle entirely outside the buffer, or empty, leaves it unchanged
# (the clipped loop bounds would otherwise make a reversed range).
func testFillOutsideTheBufferIsANoOp() {
    def b as Buffer init buffer(3, 2);
    def before as string init render($b);
    for (def r in [
        [3, 0, 5, 1],
        [0, 2, 1, 4],
        [45, 7, 10, 2],
        [-9, 0, 4, 1],
        [1, 1, 0, 1],
        [1, 1, 2, -3]
    ]) {
        $b = fill($b, $r[0], $r[1], $r[2], $r[3], "#");
    }
    testing.assertEqual(render($b), $before);
}

# After "eof" the reader closes its channel and waitKey returns "eof" on every
# later call (never just once, which would leave the next waitKey blocked
# forever); hasKey / pollKey report no key, so a drain loop still ends.
func testWaitKeyKeepsReturningEof() {
    def keys as channel of Key init channel.make(4);
    def feeder as task of null init spawn {
        feedKey($keys, Key{name: "char", char: "a"});
        feedKey($keys, Key{name: "eof", char: ""});
    };
    task.wait($feeder);
    def input as Input init Input{keys: $keys};
    testing.assertEqual(waitKey($input).char, "a");
    for (def i in 0..10) {
        testing.assertEqual(waitKey($input).name, "eof");
    }
    testing.assertFalse(hasKey($input));
    testing.assertEqual(pollKey($input).name, "none");
}

# The Linux console sends F1 to F5 as ESC [ [ A to E, which are not arrows; rxvt
# sends Home, End and F1 to F4 as numbers of its own.
func testDecodeConsoleAndRxvtKeys() {
    testing.assertEqual(decodeKey([27, 91, 91, 65]).name, "f1");
    testing.assertEqual(decodeKey([27, 91, 91, 68]).name, "f4");
    testing.assertEqual(decodeKey([27, 91, 91, 69]).name, "f5");
    testing.assertEqual(decodeKey([27, 91, 91, 70]).name, "unknown");
    testing.assertEqual(decodeKey([27, 91, 55, 126]).name, "home");
    testing.assertEqual(decodeKey([27, 91, 56, 126]).name, "end");
    testing.assertEqual(decodeKey([27, 91, 49, 49, 126]).name, "f1");
    testing.assertEqual(decodeKey([27, 91, 49, 52, 126]).name, "f4");
}

# decodeKey is total: neither a huge parameter nor a value that is no byte throws.
func testDecodeIsTotal() {
    def seq as list of int init [27, 91];
    for (def i in 0..30) {
        $seq[] = 57;
    }
    $seq[] = 126;
    testing.assertEqual(decodeKey($seq).name, "unknown");
    testing.assertEqual(decodeKey([195, 300]).name, "unknown");
    testing.assertEqual(decodeKey([27, 195, -4]).name, "unknown");
}

func testDecodeAltBracketAndUtf8() {
    testing.assertEqual(decodeKey([27, 91]).name, "alt-[");
    testing.assertEqual(decodeKey([27, 79]).name, "alt-O");
    def k as Key init decodeKey([27, 195, 169]);
    testing.assertEqual($k.name, "alt-\u00e9");
    testing.assertEqual($k.char, "\u00e9");
}

# keyFrom reads one key from a queue of bytes. An empty queue is a wait that ran
# out for a timed read; an untimed read there would block, so it fails the test.
func keyFrom(q as channel of int) {
    return readKey(func(waitMs as int) as int {
        if (channel.size($q) > 0) {
            return channel.recv($q);
        }
        if ($waitMs < 0) {
            throw Error{kind: "blocked", message: "an untimed read would block"};
        }
        return NO_BYTE_YET;
    });
}

# No key waits for the one after it: only the first byte is read without a
# timeout, and nothing after the key is consumed.
func testReadKeyTailsAreTimed() {
    def q as channel of int init channel.make(16);
    for (def c in [
        ["alt-[", [27, 91]],
        ["alt-O", [27, 79]],
        ["escape", [27]],
        ["alt-\u00e9", [27, 195, 169]],
        ["char", [195, 169]],
        ["unknown", [195]],
        ["up", [27, 91, 65]],
        ["f1", [27, 91, 91, 65]]
    ]) {
        for (def b in $c[1]) {
            channel.send($q, $b);
        }
        testing.assertEqual(keyFrom($q).name, $c[0]);
        testing.assertEqual(channel.size($q), 0);
    }
    for (def b in [27, 91, 65, 113]) {
        channel.send($q, $b);
    }
    testing.assertEqual(keyFrom($q).name, "up");
    testing.assertEqual(keyFrom($q).char, "q");
}

func failingRead() {
    throw Error{kind: "io", message: "read error"};
}

# A read error ends the input: waitKey returns "eof" instead of blocking.
func testReadErrorEndsTheInput() {
    def keys as channel of Key init channel.make(4);
    feedKeys($keys, failingRead);
    def input as Input init Input{keys: $keys};
    testing.assertEqual(pollKey($input).name, "eof");
    testing.assertEqual(waitKey($input).name, "eof");
}

func upNegative() {
    up(-1);
}
func leftNegative() {
    left(-3);
}
func moveToNegative() {
    moveTo(-5, 0);
}
# A terminal reads a count of 0 as 1, so a move by 0 is no sequence.
func testCursorMovesZeroAndNegative() {
    testing.assertEqual(up(0) + down(0) + left(0) + right(0), "");
    testing.assertThrows("upNegative", "value");
    testing.assertThrows("leftNegative", "value");
    testing.assertThrows("moveToNegative", "value");
}

# A size near the largest int is clipped like any other.
func testHugeRectanglesAreClipped() {
    def b as Buffer init fill(buffer(4, 1), 1, 0, math.MAX_INT, math.MAX_INT, "x");
    testing.assertEqual(strings.join($b.cells, ""), " xxx");
    $b = box(buffer(3, 3), 1, 1, math.MAX_INT, math.MAX_INT);
    testing.assertEqual(strings.join($b.cells, ""), "    \u250c\u2500 \u2502 ");
    $b = box(buffer(2, 1), math.MAX_INT, math.MAX_INT, 4, 4);
    testing.assertEqual(strings.join($b.cells, ""), "  ");
}

func testBufferTakesColsFirst() {
    testing.assertEqual(buffer(5, 2).rows, 2);
    testing.assertEqual(buffer(5, 2).cols, 5);
}

func hugeBuffer(rows as int) {
    buffer(4096, $rows);
}
func hugeBufferMessage() as string {
    try {
        hugeBuffer(1025);
    } catch (e) {
        return $e.message;
    }
    return "";
}

# The refusal comes from the module, at the size it documents.
func testBufferLimit() {
    testing.assertThrowsArgs("hugeBuffer", [1025], "limit");
    testing.assertEqual(hugeBufferMessage(), "screen.buffer: dimensions too large");
}

# An encoded C1 control is no character: U+009B alone starts a sequence.
func testC1ControlIsNoCharacter() {
    testing.assertEqual(decodeKey([194, 155]), Key{name: "unknown", char: ""});
    testing.assertEqual(decodeKey([27, 194, 155]), Key{name: "unknown", char: ""});
    testing.assertEqual(decodeKey([194, 160]).name, "char");
}

# A sequence that never ends is cut off; what follows is read as its own keys.
func testEndlessSequenceIsBounded() {
    def q as channel of int init channel.make(200);
    channel.send($q, 27);
    channel.send($q, 91);
    for (def i in 0..MAX_SEQUENCE + 1) {
        channel.send($q, 49);
    }
    testing.assertEqual(keyFrom($q).name, "unknown");
    testing.assertEqual(keyFrom($q), Key{name: "char", char: "1"});
}
