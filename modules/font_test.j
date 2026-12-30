# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# font_test.j - white-box tests for font.j. Run with:
#
#     jennifer test modules/font_test.j
#
# Parses a tiny, committed TrueType fixture (embedded here as base64 so the test
# is self-contained; regenerate the .ttf with scripts/gen-font-fixture.py). The
# fixture has a straight-line glyph (A), a quadratic-curve glyph (B), and a
# composite glyph (C = A shifted +200), with known metrics and outlines.
use testing;
use encoding;

# The TrueType fixture, base64-encoded (from scripts/gen-font-fixture.py): a
# straight-line glyph (A), a quadratic-curve glyph (B), a composite glyph (C),
# OS/2 v2 metrics (cap-height 700, x-height 500), and a kern table (A/B, A/C).
def const FIXTURE as string init "AAEAAAALAIAAAwAwT1MvMkdkQxAAAAE4AAAAYGNtYXAADACWAAABqAAAADRnbHl" +
    "m830+jQAAAegAAABGaGVhZC9UHlgAAAC8AAAANmhoZWEFwAJdAAAA9AAAACRobXR4CcQBGAAAAZgAAAAQa2V" +
    "ybv/y//AAAAIwAAAAHmxvY2EALwAaAAAB3AAAAAptYXhwAAgACwAAARgAAAAgbmFtZUAEQAgAAAJQAAAAaXB" +
    "vc3QAUAAlAAACvAAAACoAAQAAAAEAAMWqXcpfDzz1AAED6AAAAADmj+1eAAAAAOaP7V4AZAAAArwCvAAAAAM" +
    "AAgAAAAAAAAABAAADIP84AFoCvABQAGQB9AABAAAAAAAAAAAAAAAAAAAABAABAAAABAAFAAEAAwABAAIAAAA" +
    "AAAAAAAAAAAAAAQABAAICcQGQAAUABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAA" +
    "AAAAAAAAAAD8/Pz8AAABBAEMDDP8kAGQAAAAAAAAAAAAAAAAB9AK8AAAAIAAAAlgAAAJYAGQCWABQArwAZAA" +
    "AAAIAAAADAAAAFAADAAEAAAAUAAQAIAAAAAQABAABAAAAQ///AAAAQf///8AAAQAAAAAAAAAAAAwAGgAjAAA" +
    "AAQBkAAAB9AK8AAIAADMhA2QBkMgCvAAAAQBkAAABwgJYAAQAADMRIBEQZAFeAlj+1P7U//8BLAAAArwCvAA" +
    "HAAEAyAAAAAAAAAABAAAAGgABAAIADAABAAAAAQAC/84AAQAD/+IAAAAAAAQANgABAAAAAAABAAoAAAABAAA" +
    "AAAACAAcACgADAAEECQABABQAEQADAAEECQACAA4AJUplbkZpeHR1cmVSZWd1bGFyAEoAZQBuAEYAaQB4AHQ" +
    "AdQByAGUAUgBlAGcAdQBsAGEAcgAAAAACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAkACUAJgAA";

# The OpenType/CFF fixture: the same A / B glyphs as PostScript (Type2) outlines.
def const FIXTURE_CFF as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAc09TLzJHZEL2AAABAAAAAGB" +
    "jbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApwAAAAIbWF4cAA" +
    "DUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+gAAAAA5o/" +
    "tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAAAAAAEAAFA" +
    "AAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA/Pz8/AAA" +
    "AQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQADAAEECQA" +
    "BABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEYAUgBlAGc" +
    "AdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAADAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcwPi/cHEtA" +
    "RAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMBAQQRKPjsDvjs7xb4JAb7XPlQBQ747O8W+OwH9/KL+8D7Kvsq+1yL+yo" +
    "fDgACWAAAAGQAZA==";

func loadFixture() {
    return parse(encoding.fromText("base64", FIXTURE));
}

func loadCff() {
    return parse(encoding.fromText("base64", FIXTURE_CFF));
}

# A hand-crafted hostile CFF whose glyph A calls a global subroutine that calls
# itself forever - it must be rejected (a bounded, catchable error), not hang.
def const FIXTURE_EVIL as string init "T1RUTwAJAIAAAwAQQ0ZGIOlJdlUAAAIMAAAANU9TLzJBOEHdAAABAAAAAG" +
    "BjbWFwAAwAlAAAAbgAAAA0aGVhZCw2JtgAAACcAAAANmhoZWEDIf86AAAA1AAAACRobXR4AlgAAAAAAkQAAAAGbWF4cA" +
    "ACUAAAAAD4AAAABm5hbWVgRFF7AAABYAAAAFdwb3N0AAMAAAAAAewAAAAgAAEAAAABAABtzOCLXw889QADA+gAAAAA5o" +
    "/y/AAAAADmj/L8AAAAAAAAAAAAAAADAAIAAAAAAAAAAQAAAyD/OAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAF" +
    "AAAAIAAAADAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA/Pz8/AA" +
    "AAQQBBAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAAAAAAAAQANgABAAAAAAABAAQAAAABAAAAAAACAAcABAADAAEECQ" +
    "ABAAgACwADAAEECQACAA4AE0V2aWxSZWd1bGFyAEUAdgBpAGwAUgBlAGcAdQBsAGEAcgAAAAACAAAAAwAAABQAAwABAA" +
    "AAFAAEACAAAAAEAAQAAQAAAEH//wAAAEH////AAAEAAAAAAAMAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABAA" +
    "QBAAEBAQVFdmlsAAEBAQitD4vAErARAAAAAQEBAyAdAAAiAAIBAQYL+OyLFg6LixUgHQAAAAJYAAAAAAAA";

# A TrueType font whose composite glyph 'C0' (mapped to 'A') expands 16^4 = 65536
# components nested only 4 deep - a fan-out bomb the depth cap does not catch,
# rejected by the cumulative component budget (from scripts, via fontTools).
def const FIXTURE_COMPBOMB as string init "AAEAAAAKAIAAAwAgT1MvMkE4QXkAAAEoAAAAYGNtYXAADQCUAAABmA" +
    "AAADRnbHlmoHCdDAAAAdwAAAI+aGVhZF8WQOAAAACsAAAANmhoZWEDIf86AAAA5AAAACRobXR4AfQAAAAAAY" +
    "gAAAAObG9jYQG/ASoAAAHMAAAADm1heHAABwACAAABCAAAACBuYW1ln79C7wAABBwAAABjcG9zdNr84+EAAA" +
    "SAAAAAPwABAAAAAQAAINAHn18PPPUAAwPoAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAwACAAAAAAAAAA" +
    "EAAAMg/zgAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAEAAAAGAAAAAAAAAAAAAgAAAAAAAAAAAAAAAA" +
    "AAAAAAAwH0AZAABQAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAPz" +
    "8/PwAAAEEAQQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAgAAAB9AAAAAAAAAAAAAAAAAAAAAAAAgAAAAMAAA" +
    "AUAAMAAQAAABQABAAgAAAABAAEAAEAAABB//8AAABB////wQABAAAAAAAAAAAACwBQAJUA2gEfAAAAAQAAAA" +
    "AAZABkAAMAADEzNSNkZGQA//8AAAAAAGQAZAAqAAMAAEAAACoAAwAAQAAAKgADAABAAAAqAAMAAEAAACoAAw" +
    "AAQAAAKgADAABAAAAqAAMAAEAAACoAAwAAQAAAKgADAABAAAAqAAMAAEAAACoAAwAAQAAAKgADAABAAAAqAA" +
    "MAAEAAACoAAwAAQAAAKgADAABAAAAKAAMAAEAA//8AAAAAAGQAZAAqAAQAAEAAACoABAAAQAAAKgAEAABAAA" +
    "AqAAQAAEAAACoABAAAQAAAKgAEAABAAAAqAAQAAEAAACoABAAAQAAAKgAEAABAAAAqAAQAAEAAACoABAAAQA" +
    "AAKgAEAABAAAAqAAQAAEAAACoABAAAQAAAKgAEAABAAAAKAAQAAEAA//8AAAAAAGQAZAAqAAUAAEAAACoABQ" +
    "AAQAAAKgAFAABAAAAqAAUAAEAAACoABQAAQAAAKgAFAABAAAAqAAUAAEAAACoABQAAQAAAKgAFAABAAAAqAA" +
    "UAAEAAACoABQAAQAAAKgAFAABAAAAqAAUAAEAAACoABQAAQAAAKgAFAABAAAAKAAUAAEAA//8AAAAAAGQAZA" +
    "AqAAEAAEAAACoAAQAAQAAAKgABAABAAAAqAAEAAEAAACoAAQAAQAAAKgABAABAAAAqAAEAAEAAACoAAQAAQA" +
    "AAKgABAABAAAAqAAEAAEAAACoAAQAAQAAAKgABAABAAAAqAAEAAEAAACoAAQAAQAAAKgABAABAAAAKAAEAAE" +
    "AAAAAAAAAEADYAAQAAAAAAAQAIAAAAAQAAAAAAAgAHAAgAAwABBAkAAQAQAA8AAwABBAkAAgAOAB9Db21wQm" +
    "9tYlJlZ3VsYXIAQwBvAG0AcABCAG8AbQBiAFIAZQBnAHUAbABhAHIAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAABgAAAQIBAwEEAQUBBgRiYXNlAkMwAkMxAkMyAkMzAA==";

# A CFF font whose glyph (codepoint 66) charstring pushes 58 operands with no
# consuming operator - it overflows the 48-entry Type2 operand stack and is
# rejected (from scripts: byte-surgery on the CFF fixture's CharStrings INDEX).
def const FIXTURE_CFFBOMB as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAl09TLzJHZEL2AAABAAA" +
    "AAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAAsAAAAAIbWF" +
    "4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+gAAAA" +
    "A5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAAAAAAE" +
    "AAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA/Pz8" +
    "/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQADAAE" +
    "ECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEYAUgB" +
    "lAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAADAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcwPi/c" +
    "HEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMBAQQRTPjsDvjs7xb4JAb7XPlQBQ6Li4uLi4uLi4uLi4uLi4uLi4u" +
    "Li4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLi4uLDgACWAAAAGQAZA==";

func testHeaderAndName() {
    def f as Font init loadFixture();
    testing.assertEqual(unitsPerEm($f), 1000);
    testing.assertEqual(name($f), "JenFixture");
    testing.assertEqual($f.numGlyphs, 4);
    testing.assertEqual($f.cmapFmt, 4); # BMP cmap
}

func testAdvances() {
    def f as Font init loadFixture();
    testing.assertEqual(advance($f, 65), 600); # A
    testing.assertEqual(advance($f, 66), 600); # B
    testing.assertEqual(advance($f, 67), 700); # C
    # A codepoint the font lacks maps to glyph 0 (.notdef, advance 600).
    testing.assertEqual(advance($f, 90), 600);
}

# The batch accessors (glyphIds / advances) must return exactly what the
# per-glyph glyphId / advanceGid return - they exist only to avoid copying the
# whole font once per character (they index the font bytes in a single pass).
func testBatchAccessorsMatchPerChar() {
    def f as Font init loadFixture();
    def cps as list of int init [65, 66, 67, 90]; # A, B, C, and an absent codepoint
    def gids as list of int init glyphIds($f, $cps);
    def advs as list of int init advances($f, $gids);
    def i as int init 0;
    while ($i < len($cps)) {
        testing.assertEqual($gids[$i], glyphId($f, $cps[$i]));
        testing.assertEqual($advs[$i], advanceGid($f, $gids[$i]));
        $i = $i + 1;
    }
    testing.assertEqual($gids[3], 0); # absent codepoint -> .notdef
}

# glyphIds looks each distinct codepoint up once per call and reuses the
# result: a repeated codepoint, interleaved with others and absent ones, must
# give the same glyph id every time, in the format-4 fixture and in a format-12
# subtable (U+1F600 -> 42).
func testGlyphIdsRepeatedCodepoints() {
    def f as Font init loadFixture();
    def cps as list of int init [65, 66, 65, 90, 65, 66, 90, 67, 65];
    def gids as list of int init glyphIds($f, $cps);
    testing.assertEqual(len($gids), len($cps));
    for (def i in 0..len($cps)) {
        testing.assertEqual($gids[$i], glyphId($f, $cps[$i]));
    }
    def sub as bytes init binary.join([
        binary.fromUint("be", 12, 2),
        binary.fromUint("be", 0, 2),
        binary.fromUint("be", 0, 4),
        binary.fromUint("be", 0, 4),
        binary.fromUint("be", 1, 4),
        binary.fromUint("be", 0x1F600, 4),
        binary.fromUint("be", 0x1F600, 4),
        binary.fromUint("be", 42, 4)
    ]);
    testing.assertEqual(
        cmapBatch($sub, 12, 0, 100, [0x1F600, 0x1F601, 0x1F600, 65, 0x1F600, 0x1F601]),
        [42, 0, 42, 0, 42, 0]);
}

# data returns the font file bytes exactly as parsed (pdf embeds them as the
# FontFile2 font program).
func testDataIsParsedBytes() {
    def raw as bytes init encoding.fromText("base64", FIXTURE);
    testing.assertEqual(data(parse($raw)), $raw);
}

func testSimpleGlyphPath() {
    # A is a triangle of three on-curve points, straight lines.
    testing.assertEqual(glyphPath(loadFixture(), 65), "M 100 0 L 500 0 L 300 700 L 100 0 Z");
}

func testQuadraticGlyphPath() {
    # B has two quadratic curves -> two Q commands.
    testing.assertEqual(
        glyphPath(loadFixture(), 66),
        "M 100 0 L 100 600 Q 450 600 450 300 Q 450 0 100 0 Z");
}

func testCompositeGlyphPath() {
    # C is glyph A translated +200 in x.
    testing.assertEqual(glyphPath(loadFixture(), 67), "M 300 0 L 700 0 L 500 700 L 300 0 Z");
}

func testGlyphContours() {
    def g as Font init loadFixture();
    def gl as Glyph init glyph($g, 65);
    testing.assertEqual($gl.advance, 600);
    testing.assertEqual($gl.xMin, 100);
    testing.assertEqual($gl.xMax, 500);
    testing.assertEqual($gl.yMax, 700);
    testing.assertEqual(len($gl.contours), 1);
    testing.assertEqual(len($gl.contours[0].points), 3);
    testing.assertTrue($gl.contours[0].points[0].onCurve);
    testing.assertEqual($gl.contours[0].points[1].x, 500);
}

func testEmptyGlyphHasNoContours() {
    # .notdef (glyph 0) in this fixture is empty.
    def gl as Glyph init glyphById(loadFixture(), 0, 0);
    testing.assertEqual(len($gl.contours), 0);
}

# ---- byte readers (private) ----

func testByteReaders() {
    def b as bytes;
    $b[] = 0x12;
    $b[] = 0x34;
    $b[] = 0x56;
    $b[] = 0x78;
    testing.assertEqual(ushort($b, 0), 4660); # 0x1234
    testing.assertEqual(ulong($b, 0), 305419896); # 0x12345678
    def s as bytes;
    $s[] = 0xFF;
    $s[] = 0xFE; # 0xFFFE -> -2 signed
    testing.assertEqual(sshort($s, 0), -2);
    testing.assertEqual(ubyte($s, 0), 255);
}

# ---- cmap format 12 (private, via a synthetic subtable) ----

func testCoverageLookupFmtTwelve() {
    # A minimal format-12 subtable mapping U+1F600 -> glyph 42.
    def sub as bytes;
    $sub[] = 0;
    $sub[] = 12; # format 12
    $sub[] = 0;
    $sub[] = 0; # reserved
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0; # length (unused)
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0; # language
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 1; # nGroups = 1
    $sub[] = 0;
    $sub[] = 1;
    $sub[] = 0xF6;
    $sub[] = 0; # startChar 0x1F600
    $sub[] = 0;
    $sub[] = 1;
    $sub[] = 0xF6;
    $sub[] = 0; # endChar   0x1F600
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 0;
    $sub[] = 42; # startGID 42
    testing.assertEqual(coverageLookup($sub, 0, 128512), 42); # 0x1F600
    testing.assertEqual(coverageLookup($sub, 0, 128513), 0); # out of range
}

# ---- error handling ----

func testRejectsTooShort() {
    testing.assertThrows("parseTiny", "font");
}
func parseTiny() {
    def b as bytes;
    $b[] = 1;
    $b[] = 2;
    parse($b);
}

# An OTTO (CFF) container is now recognised, but a bare header with no tables is
# still rejected for the missing required tables.
func testRejectsMalformedCff() {
    testing.assertThrows("parseOtto", "font");
}
func parseOtto() {
    def b as bytes;
    # "OTTO" then padding (no table directory)
    $b[] = 0x4F;
    $b[] = 0x54;
    $b[] = 0x54;
    $b[] = 0x4F;
    for (def i as int init 0; $i < 12; $i = $i + 1) {
        $b[] = 0;
    }
    parse($b);
}

# ---- OS/2 + hhea metrics ----

func testVerticalMetrics() {
    def f as Font init loadFixture();
    testing.assertEqual(ascender($f), 780); # OS/2 sTypoAscender
    testing.assertEqual(descender($f), -220); # OS/2 sTypoDescender
    testing.assertEqual(lineGap($f), 100); # OS/2 sTypoLineGap
    testing.assertEqual(capHeight($f), 700); # OS/2 sCapHeight (v2)
    testing.assertEqual(xHeight($f), 500); # OS/2 sxHeight (v2)
}

# ---- kern table ----

func testKerning() {
    def f as Font init loadFixture();
    testing.assertEqual(kern($f, 65, 66), -50); # A/B pair
    testing.assertEqual(kern($f, 65, 67), -30); # A/C pair
    testing.assertEqual(kern($f, 66, 65), 0); # B/A: no entry
    testing.assertEqual(kern($f, 65, 90), 0); # Z absent from the font
}

func testKernAbsentTable() {
    # the CFF fixture has no kern table, so every pair is 0.
    testing.assertEqual(kern(loadCff(), 65, 66), 0);
}

# ---- CFF / OTTO outlines ----

func testCffParsesAndMetrics() {
    def f as Font init loadCff();
    testing.assertEqual(name($f), "JenFixtureCFF");
    testing.assertTrue($f.cff != 0); # CFF-backed
    testing.assertEqual(unitsPerEm($f), 1000);
    testing.assertEqual(advance($f, 65), 600); # from hmtx, shared with glyf
    testing.assertEqual(capHeight($f), 700);
}

# CFF glyph A (straight lines) and B (two cubic curves) render to native SVG
# paths, pinned exactly (cross-checked against fontTools at IoU 1.0).
func testCffGlyphPathLines() {
    testing.assertEqual(glyphPath(loadCff(), 65), "M 100 0 L 500 0 L 300 700 Z");
}

func testCffGlyphPathCurves() {
    testing.assertEqual(
        glyphPath(loadCff(), 66),
        "M 100 0 L 100 600 C 450 600 450 300 450 150 C 450 0 250 0 100 0 Z");
}

func testCffGlyphStruct() {
    # glyph() returns the quadratic-approximated struct; A is all straight lines,
    # so it round-trips to on-curve points with the exact bounding box.
    def g as Glyph init glyph(loadCff(), 65);
    testing.assertEqual($g.advance, 600);
    testing.assertEqual($g.xMin, 100);
    testing.assertEqual($g.xMax, 500);
    testing.assertEqual($g.yMax, 700);
    testing.assertEqual(len($g.contours), 1);
}

func testCffSubrBias() {
    testing.assertEqual(subrBias(0), 107);
    testing.assertEqual(subrBias(1240), 1131);
    testing.assertEqual(subrBias(33900), 32768);
}

# A codepoint the CFF font lacks maps to glyph 0 (.notdef, empty here) -> "".
func testCffMissingGlyph() {
    testing.assertEqual(glyphPath(loadCff(), 0x4E00), ""); # a CJK char absent from the fixture
}

# A charstring with runaway subroutine recursion is rejected, not hung: the
# nesting cap is kind "limit", passed through glyphPath's malformed-font wrapper.
func testCffRecursionGuardThrows() {
    testing.assertThrows("outlineEvil", "limit");
}
func outlineEvil() {
    def f as Font init parse(encoding.fromText("base64", FIXTURE_EVIL));
    glyphPath($f, 65);
}

# A composite glyph whose components expand exponentially (16^4 = 65536 here,
# nested only 4 deep so the depth cap is not what stops it) is rejected by the
# cumulative component budget - a fast catchable error, not a hang.
func testCompositeBudgetThrows() {
    testing.assertThrows("outlineCompBomb", "limit");
}
func outlineCompBomb() {
    def f as Font init parse(encoding.fromText("base64", FIXTURE_COMPBOMB));
    glyphPath($f, 65); # 'A' -> the bomb root glyph
}

# A CFF charstring that pushes far more operands than the Type2 stack allows is
# rejected by the operand-stack cap, not left to grow without bound.
func testCffOperandStackThrows() {
    testing.assertThrows("outlineCffBomb", "font");
}
func outlineCffBomb() {
    def f as Font init parse(encoding.fromText("base64", FIXTURE_CFFBOMB));
    glyphPath($f, 66); # the operand-bomb glyph
}

# ROBUSTNESS: a corrupt font (here a valid sfnt version but a bogus table count
# that makes the directory loop index past the end) fails with the module's own
# kind "font", not the raw kind "runtime" of a bytes-index / invalid-UTF-8 fault
# deep in a reader, so a caller dispatching on e.kind catches it.
func parseCorruptFont() {
    def b as bytes;
    def bytes0 as list of int init [
        0x00,
        0x01,
        0x00,
        0x00,
        0xFF,
        0xFF,
        0x00,
        0x00,
        0x00,
        0x00,
        0x00,
        0x00
    ];
    for (def x in $bytes0) {
        $b[] = $x;
    }
    return parse($b);
}
func testCorruptFontKindFont() {
    testing.assertThrows("parseCorruptFont", "font");
}

# ---- header validation (unitsPerEm, numHMetrics, cmap glyph ids) ----

# fixtureTable returns the offset of the fixture's table `name`.
func fixtureTable(b as bytes, name as string) {
    for (def i in 0..ushort($b, 4)) {
        def rec as int init 12 + $i * 16;
        if (tag($b, $rec) == $name) {
            return ulong($b, $rec + 8);
        }
    }
    throw Error{kind: "test", message: "no table " + $name};
}

# patchedFixture returns the TrueType fixture with the big-endian ushort at
# `off` into table `name` set to `v`.
func patchedFixture(name as string, off as int, v as int) {
    def b as bytes init encoding.fromText("base64", FIXTURE);
    def o as int init fixtureTable($b, $name) + $off;
    $b[$o] = $v >> 8;
    $b[$o + 1] = $v & 255;
    return $b;
}

# unitsPerEm 0 would divide by zero in every scaled metric (a pdf font's
# widths); the spec range is 16..16384.
func parseUpemZero() {
    parse(patchedFixture("head", 18, 0));
}
func parseUpemHuge() {
    parse(patchedFixture("head", 18, 16385));
}
func testRejectsUnitsPerEmOutOfRange() {
    testing.assertThrows("parseUpemZero", "font");
    testing.assertThrows("parseUpemHuge", "font");
    testing.assertEqual(unitsPerEm(parse(patchedFixture("head", 18, 16))), 16);
}

# numHMetrics 0 is refused: every advance would be read from the table before
# hmtx.
func parseNoHMetrics() {
    parse(patchedFixture("hhea", 34, 0));
}
# More long metrics than glyphs: hmtx is read past its glyphs.
func parseTooManyHMetrics() {
    parse(patchedFixture("hhea", 34, 5));
}
func testRejectsNumHMetricsOutOfRange() {
    testing.assertThrows("parseNoHMetrics", "font");
    testing.assertThrows("parseTooManyHMetrics", "font");
    # fewer long metrics than glyphs is valid: the rest repeat the last advance
    def f as Font init parse(patchedFixture("hhea", 34, 2));
    testing.assertEqual(advanceGid($f, 3), advanceGid($f, 1));
}

# A cmap glyph id past numGlyphs is not returned: its outline and advance would
# be read from unrelated bytes. With numGlyphs 3 the fixture's 'C' (gid 3)
# is out of range, while 'A' and 'B' still map.
func shortFixture() {
    def b as bytes init patchedFixture("maxp", 4, 3);
    def o as int init fixtureTable($b, "hhea") + 34;
    $b[$o] = 0;
    $b[$o + 1] = 3;
    return parse($b);
}
func glyphIdPastNumGlyphs() {
    glyphId(shortFixture(), 67);
}
func glyphIdsPastNumGlyphs() {
    glyphIds(shortFixture(), [65, 67]);
}
func advancePastNumGlyphs() {
    advance(shortFixture(), 67);
}
func glyphPastNumGlyphs() {
    glyph(shortFixture(), 67);
}
func testCmapGlyphPastNumGlyphsThrows() {
    testing.assertThrows("glyphIdPastNumGlyphs", "font");
    testing.assertThrows("glyphIdsPastNumGlyphs", "font");
    testing.assertThrows("advancePastNumGlyphs", "font");
    testing.assertThrows("glyphPastNumGlyphs", "font");
    testing.assertEqual(glyphIds(shortFixture(), [65, 66, 90]), [1, 2, 0]);
}

# ---- error kinds a reader's catch passes on ----

func rewrapRuntime() {
    malformed(Error{kind: "runtime", message: "bytes index 9 out of bounds"}, "font.x");
}
func rewrapCancelled() {
    malformed(Error{kind: "cancelled", message: "task cancelled"}, "font.x");
}
func rewrapTimeout() {
    malformed(Error{kind: "timeout", message: "t"}, "font.x");
}
func rewrapClosed() {
    malformed(Error{kind: "closed", message: "c"}, "font.x");
}
func rewrapValue() {
    malformed(Error{kind: "value", message: "v"}, "font.x");
}
func rewrapLimit() {
    malformed(Error{kind: "limit", message: "l"}, "font.x");
}
# A cancelled task surfaces as kind "cancelled", not "font": every generic kind
# passes through the readers' catches.
func testRewrapPassesGenericKinds() {
    testing.assertThrows("rewrapRuntime", "font");
    testing.assertThrows("rewrapCancelled", "cancelled");
    testing.assertThrows("rewrapTimeout", "timeout");
    testing.assertThrows("rewrapClosed", "closed");
    testing.assertThrows("rewrapValue", "value");
    testing.assertThrows("rewrapLimit", "limit");
}

# ---- strict decoding (crafted fonts from scripts-style byte builders) ----

# a 65,535-point simple glyph (B) and a composite (gid 2) referencing it 16 times: 1M points from
# 996 bytes.
def const FIXTURE_POINT_BOMB as string init "AAEAAAAHAAAAAAAAY21hcAAAAAAAAAB8AAAANGdseWYAAAAAAAAA" +
    "sAAAApxoZWFkAAAAAAAAA0wAAAA2aGhlYQAAAAAAAAOEAAAAJGhtdHgAAAAAAAADqAAAAAxsb2NhAAAAAAAAA7QAAAAQ" +
    "bWF4cAAAAAAAAAPEAAAAIAAAAAEAAwABAAAADAAEACgAAAAGAAAAAAAAAEEAQv//AAAAQQBC////wP/AAAEAAAAAAAAA" +
    "AQAAAAAAAAAA//4AADn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/" +
    "Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85" +
    "/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/" +
    "Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85" +
    "/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/" +
    "Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85" +
    "/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/" +
    "Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn/Of85/zn+AAD//wAAAAAAAAAAACMAAQAAAAAAIwABAAAA" +
    "AAAjAAEAAAAAACMAAQAAAAAAIwABAAAAAAAjAAEAAAAAACMAAQAAAAAAIwABAAAAAAAjAAEAAAAAACMAAQAAAAAAIwAB" +
    "AAAAAAAjAAEAAAAAACMAAQAAAAAAIwABAAAAAAAjAAEAAAAAAAMAAQAAAAAAAAABAAAAAQAAAAAAAF8PPPUAAAPoAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAACAAEAAAAAAAEAAAMg/zgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAD" +
    "AfQAAAH0AAAB9AAAAAAAAAAAAAAAAAIQAAACnAAAUAAAAwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";

# glyph B: 0 0 rmoveto, then flex1 with dx 0 and dy 5 summed over d1..d5, so it ends vertically.
def const FIXTURE_FLEX1 as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAcU9TLzJHZEL2AAABAAAAA" +
    "GBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApwAAAAIbWF4c" +
    "AADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+gAAAAA5" +
    "o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAAAAAAEAA" +
    "FAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA/Pz8/A" +
    "AAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQADAAEEC" +
    "QABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEYAUgBlA" +
    "GcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAADAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcwPi/cHE" +
    "tARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMCAAEABAARACL47A747O8W+CQG+1z5UAUOi4sVi5CLi4uLi4uLi5UMJ" +
    "Q4AAAACWAAAAGQAZA==";

# glyph B: a 100-unit square twice, the second placed by matching its point 0 to point 2 of the
# first.
def const FIXTURE_POINT_MATCH as string init "AAEAAAAHAAAAAAAAY21hcAAAAAAAAAB8AAAANGdseWYAAAAAAAA" +
    "AsAAAADRoZWFkAAAAAAAAAOQAAAA2aGhlYQAAAAAAAAEcAAAAJGhtdHgAAAAAAAABQAAAAAxsb2NhAAAAAAAAAUwAAAA" +
    "QbWF4cAAAAAAAAAFcAAAAIAAAAAEAAwABAAAADAAEACgAAAAGAAAAAAAAAEEAQv//AAAAQQBC////wP/AAAEAAAAAAAA" +
    "AAQAAAAAAZABkAAMAADEzNSNkZGQAAAD//wAAAAAAAAAAACMAAQAAAAAAAQABAAIAAAAAAAEAAAABAAAAAAAAXw889QA" +
    "AA+gAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAIAAIAAQAAAAAAAQAAAyD/OAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAMB9AAAAfQAAAH0AAAAAAAAAAAAAAAAABgAAAA0AABQAAADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=";

# family "Caf\x8e" (Mac Roman) and "Cafe" (Windows UTF-16).
def const FIXTURE_MAC_NAME as string init "AAEAAAAIAAAAAAAAY21hcAAAAAAAAACMAAAALGdseWYAAAAAAAAAuA" +
    "AAABhoZWFkAAAAAAAAANAAAAA2aGhlYQAAAAAAAAEIAAAAJGhtdHgAAAAAAAABLAAAAAhsb2NhAAAAAAAAATQAAAAMbW" +
    "F4cAAAAAAAAAFAAAAAIG5hbWUAAAAAAAABYAAAACoAAAABAAMAAQAAAAwABAAgAAAABAAAAAAAAABB//8AAABB////wA" +
    "ABAAAAAAABAAAAAABkAGQAAwAAMTM1I2RkZAAAAAABAAAAAQAAAAAAAF8PPPUAAAPoAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAACAACAAEAAAAAAAEAAAMg/zgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAfQAAAH0AAAAAAAAAAAAAA" +
    "AAABgAAFAAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAIAHgABAAAAAAABAAQAAAADAAEECQABAAgABENhZo" +
    "4AQwBhAGYAZQAA";

# family "Ab" + U+1D400, a UTF-16 surrogate pair.
def const FIXTURE_SURROGATE_NAME as string init "AAEAAAAIAAAAAAAAY21hcAAAAAAAAACMAAAALGdseWYAAAAA" +
    "AAAAuAAAABhoZWFkAAAAAAAAANAAAAA2aGhlYQAAAAAAAAEIAAAAJGhtdHgAAAAAAAABLAAAAAhsb2NhAAAAAAAAATQA" +
    "AAAMbWF4cAAAAAAAAAFAAAAAIG5hbWUAAAAAAAABYAAAABoAAAABAAMAAQAAAAwABAAgAAAABAAAAAAAAABB//8AAABB" +
    "////wAABAAAAAAABAAAAAABkAGQAAwAAMTM1I2RkZAAAAAABAAAAAQAAAAAAAF8PPPUAAAPoAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAACAACAAEAAAAAAAEAAAMg/zgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAfQAAAH0AAAAAAAA" +
    "AAAAAAAAABgAAFAAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAEgADAAEECQABAAgAAABBAGLYNdwAAAA=";

# The TrueType fixture with glyph C's component set to glyph 4 of 4: its loca
# entry lies in the table's padding.
def const FIXTURE_COMPONENT_GID as string init "AAEAAAALAIAAAwAwT1MvMkdkQxAAAAE4AAAAYGNtYXAADACWA" +
    "AABqAAAADRnbHlm830+jQAAAegAAABGaGVhZC9UHlgAAAC8AAAANmhoZWEFwAJdAAAA9AAAACRobXR4CcQBGAAAAZgAA" +
    "AAQa2Vybv/y//AAAAIwAAAAHmxvY2EALwAaAAAB3AAAAAptYXhwAAgACwAAARgAAAAgbmFtZUAEQAgAAAJQAAAAaXBvc" +
    "3QAUAAlAAACvAAAACoAAQAAAAEAAMWqXcpfDzz1AAED6AAAAADmj+1eAAAAAOaP7V4AZAAAArwCvAAAAAMAAgAAAAAAA" +
    "AABAAADIP84AFoCvABQAGQB9AABAAAAAAAAAAAAAAAAAAAABAABAAAABAAFAAEAAwABAAIAAAAAAAAAAAAAAAAAAQABA" +
    "AICcQGQAAUABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAD8/Pz8AAABBAEMDD" +
    "P8kAGQAAAAAAAAAAAAAAAAB9AK8AAAAIAAAAlgAAAJYAGQCWABQArwAZAAAAAIAAAADAAAAFAADAAEAAAAUAAQAIAAAA" +
    "AQABAABAAAAQ///AAAAQf///8AAAQAAAAAAAAAAAAwAGgAjAAAAAQBkAAAB9AK8AAIAADMhA2QBkMgCvAAAAQBkAAABw" +
    "gJYAAQAADMRIBEQZAFeAlj+1P7U//8BLAAAArwCvAAHAAQAyAAAAAAAAAABAAAAGgABAAIADAABAAAAAQAC/84AAQAD/" +
    "+IAAAAAAAQANgABAAAAAAABAAoAAAABAAAAAAACAAcACgADAAEECQABABQAEQADAAEECQACAA4AJUplbkZpeHR1cmVSZ" +
    "Wd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAUgBlAGcAdQBsAGEAcgAAAAACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAQAAAAkACUAJgAA";

# cmap (0,3) format 4 first and (0,4) format 12 mapping U+1F600 to glyph 2.
def const FIXTURE_UNI12 as string init "AAEAAAAHAAAAAAAAY21hcAAAAAAAAAB8AAAAXGdseWYAAAAAAAAA2AAAA" +
    "DBoZWFkAAAAAAAAAQgAAAA2aGhlYQAAAAAAAAFAAAAAJGhtdHgAAAAAAAABZAAAAAxsb2NhAAAAAAAAAXAAAAAQbWF4c" +
    "AAAAAAAAAGAAAAAIAAAAAIAAAADAAAAFAAAAAQAAAA0AAQAIAAAAAQAAAAAAAAAQf//AAAAQf///8AAAQAAAAAADAAAA" +
    "AAAKAAAAAAAAAACAAAAQQAAAEEAAAABAAH2AAAB9gAAAAACAAEAAAAAAGQAZAADAAAxMzUjZGRkAAAAAAEAAAAAAGQAZ" +
    "AADAAAxMzUjZGRkAAAAAAEAAAABAAAAAAAAXw889QAAA+gAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAIAAIAAQAAA" +
    "AAAAQAAAyD/OAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAMB9AAAAfQAAAH0AAAAAAAAAAAAAAAAABgAAAAwAABQA" +
    "AADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=";

# only a format-6 cmap subtable.
def const FIXTURE_CMAP6 as string init "AAEAAAAHAAAAAAAAY21hcAAAAAAAAAB8AAAAGGdseWYAAAAAAAAAlAAAA" +
    "BhoZWFkAAAAAAAAAKwAAAA2aGhlYQAAAAAAAADkAAAAJGhtdHgAAAAAAAABCAAAAAhsb2NhAAAAAAAAARAAAAAMbWF4c" +
    "AAAAAAAAAEcAAAAIAAAAAEAAAADAAAADAAGAAwAAABBAAEAAQABAAAAAABkAGQAAwAAMTM1I2RkZAAAAAABAAAAAQAAA" +
    "AAAAF8PPPUAAAPoAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAACAAEAAAAAAAEAAAMg/zgAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAACAfQAAAH0AAAAAAAAAAAAAAAAABgAAFAAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==";

# only a format-14 variation subtable and a Mac format-0 one.
def const FIXTURE_CMAP14 as string init "AAEAAAAHAAAAAAAAY21hcAAAAAAAAAB8AAABJGdseWYAAAAAAAABoAAA" +
    "ABhoZWFkAAAAAAAAAbgAAAA2aGhlYQAAAAAAAAHwAAAAJGhtdHgAAAAAAAACFAAAAAhsb2NhAAAAAAAAAhwAAAAMbWF4" +
    "cAAAAAAAAAIoAAAAIAAAAAIAAAAFAAAAFAABAAAAAAAeAA4AAAAKAAAAAAAAAQYAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAZABkAAMAADEzNSNkZGQAAAAAAQAAAAEAAAAAAABfDzz1" +
    "AAAD6AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAgAAgABAAAAAAABAAADIP84AAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAgH0AAAB9AAAAAAAAAAAAAAAAAAYAABQAAACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=";

# kern: 65,535 subtables declared, one with length 0.
def const FIXTURE_KERN_LOOP as string init "AAEAAAAIAAAAAAAAY21hcAAAAAAAAACMAAAALGdseWYAAAAAAAAAu" +
    "AAAABhoZWFkAAAAAAAAANAAAAA2aGhlYQAAAAAAAAEIAAAAJGhtdHgAAAAAAAABLAAAAAhrZXJuAAAAAAAAATQAAAAYb" +
    "G9jYQAAAAAAAAFMAAAADG1heHAAAAAAAAABWAAAACAAAAABAAMAAQAAAAwABAAgAAAABAAAAAAAAABB//8AAABB////w" +
    "AABAAAAAAABAAAAAABkAGQAAwAAMTM1I2RkZAAAAAABAAAAAQAAAAAAAF8PPPUAAAPoAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAACAACAAEAAAAAAAEAAAMg/zgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAfQAAAH0AAAAAP//AAAAA" +
    "AABAAEABgAAAAAAAQAB//sAAAAAAAAAAAAAABgAAFAAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==";

# glyph B calls global subroutine 0 of an empty INDEX.
def const FIXTURE_CS_CALLSUBR as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAaU9TLzJHZEL2AAA" +
    "BAAAAAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApQAAAA" +
    "IbWF4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+g" +
    "AAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAAA" +
    "AAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA" +
    "/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQA" +
    "DAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEY" +
    "AUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAA" +
    "DAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcw" +
    "Pi/cHEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMCAAEABAARABr47A747O8W+CQG+1z5UAUOi4sVix29iwUOAAA" +
    "AAlgAAABkAGQ=";

# glyph B uses reserved operator 2.
def const FIXTURE_CS_RESERVED as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAak9TLzJHZEL2AAA" +
    "BAAAAAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApQAAAA" +
    "IbWF4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+g" +
    "AAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAAA" +
    "AAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAA" +
    "/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQA" +
    "DAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEY" +
    "AUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAA" +
    "DAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcw" +
    "Pi/cHEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMCAAEABAARABv47A747O8W+CQG+1z5UAUOi4sVvYsCvYsFDgA" +
    "AAlgAAABkAGQ=";

# glyph B: rlineto with one argument.
def const FIXTURE_CS_UNDERFLOW as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAZk9TLzJHZEL2AA" +
    "ABAAAAAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApAAAA" +
    "AIbWF4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+" +
    "gAAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAAA" +
    "AAAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAA" +
    "A/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcADQ" +
    "ADAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAE" +
    "YAUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAA" +
    "ADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBc" +
    "wPi/cHEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMCAAEABAARABf47A747O8W+CQG+1z5UAUOi4sVvQUOAAACWA" +
    "AAAGQAZA==";

# glyph B ends without endchar.
def const FIXTURE_CS_NO_ENDCHAR as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAZk9TLzJHZEL2A" +
    "AABAAAAAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApAAA" +
    "AAIbWF4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA" +
    "+gAAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAAAAAAAA" +
    "AAAAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAA" +
    "AA/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAABAA0AAAABAAAAAAACAAcAD" +
    "QADAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGA" +
    "EYAUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAA" +
    "AADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQB" +
    "cwPi/cHEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAABACIBAAMCAAEABAARABf47A747O8W+CQG+1z5UAUOi4sVvYsFAAACW" +
    "AAAAGQAZA==";

# glyph B: endchar with four seac arguments.
def const FIXTURE_CS_SEAC as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAZU9TLzJHZEL2AAABAAA" +
    "AAGBjbWFwAAwAlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApA" +
    "AAAAIbWF4cAADUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620" +
    "GXw889QADA+gAAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQ" +
    "AAQAAAAAAAAAAAAAAAAAAAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAEAAAAAAAAAAAAAAAA/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQ" +
    "ANgABAAAAAAABAA0AAAABAAAAAAACAAcADQADAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZ" +
    "SZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQByAGUAQwBGAEYAUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAM" +
    "AAQAAABQABAAgAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAQAEAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcwPi/cHEtARAAEBAQ5KZW5GaXh" +
    "0dXJlQ0ZGAAABACIBAAMCAAEABAARABb47A747O8W+CQG+1z5UAUOi4vMzQ4AAAACWAAAAGQAZA==";

func fontOf(b64 as string) {
    return parse(encoding.fromText("base64", $b64));
}
func parseOf(b64 as string) {
    fontOf($b64);
}
func pathOf(b64 as string, cp as int) {
    glyphPath(fontOf($b64), $cp);
}
func glyphOf(b64 as string, cp as int) {
    glyph(fontOf($b64), $cp);
}

# A composite that references a huge simple glyph many times stays within the
# component budget but assembled 1M points (800 MB, 10 s); the point budget
# stops it as kind "limit".
func testCompositePointBudgetThrows() {
    testing.assertThrowsArgs("glyphOf", [FIXTURE_POINT_BOMB, 66], "limit");
}

# flex1 sums only d1..d5 to choose its end direction; adding d6 in would turn
# this vertical flex horizontal (ending at 10 0).
func testFlexOneEndDirection() {
    testing.assertEqual(
        glyphPath(fontOf(FIXTURE_FLEX1), 66),
        "M 0 0 C 0 5 0 5 0 5 C 0 5 0 5 0 15 Z");
}

# Without ARGS_ARE_XY_VALUES a component's arguments are point numbers; they
# were taken as an offset of (2, 0).
func testCompositePointMatching() {
    def g as Glyph init glyph(fontOf(FIXTURE_POINT_MATCH), 66);
    testing.assertEqual(len($g.contours), 2);
    testing.assertEqual($g.contours[1].points[0], $g.contours[0].points[2]);
}

# Only the chosen family record is decoded: a Mac record that is not UTF-8
# failed the parse although a Windows record wins. UTF-16 surrogate pairs
# decode to one character.
func testFamilyNameRecords() {
    testing.assertEqual(name(fontOf(FIXTURE_MAC_NAME)), "Cafe");
    testing.assertEqual(name(fontOf(FIXTURE_SURROGATE_NAME)), "Ab𝐀");
}

# A component past the last glyph read loca from table padding and gave an
# empty glyph.
func testCompositeComponentPastNumGlyphs() {
    testing.assertThrowsArgs("glyphOf", [FIXTURE_COMPONENT_GID, 67], "font");
}

# Negative glyph ids read the bytes before hmtx; ids past numGlyphs returned
# the last advance.
func advanceGidOf(gid as int) {
    advanceGid(loadFixture(), $gid);
}
func advancesOf(gids as list of int) {
    advances(loadFixture(), $gids);
}
func testAdvanceGlyphIdRange() {
    testing.assertThrowsArgs("advanceGidOf", [-1], "font");
    testing.assertThrowsArgs("advanceGidOf", [4], "font");
    testing.assertThrowsArgs("advancesOf", [[1, -3]], "font");
    testing.assertEqual(
        advances(loadFixture(), [0, 3]),
        [advanceGid(loadFixture(), 0), advanceGid(loadFixture(), 3)]);
}

# A kern table with a zero-length subtable was walked 65,535 times; coverage
# bits for cross-stream (2) and minimum values (1) were ignored and those
# subtables summed as kerning; the override bit (3) replaces the sum.
func kernWithCoverage(coverage as int) {
    return kern(parse(patchedFixture("kern", 8, $coverage)), 65, 66);
}
func testKernSubtables() {
    testing.assertThrowsArgs("parseOf", [FIXTURE_KERN_LOOP], "font");
    testing.assertEqual(kernWithCoverage(0x0001), -50);
    testing.assertEqual(kernWithCoverage(0x0005), 0);
    testing.assertEqual(kernWithCoverage(0x0003), 0);
    testing.assertEqual(kernWithCoverage(0x0009), -50);
}

# Format 12 wins over format 4 (the tie kept the first record, which maps no
# emoji); a font with only unsupported subtables is refused instead of mapping
# every codepoint to .notdef.
func testCmapSubtableChoice() {
    testing.assertEqual(glyphId(fontOf(FIXTURE_UNI12), 0x1F600), 2);
    testing.assertThrowsArgs("parseOf", [FIXTURE_CMAP6], "font");
    testing.assertThrowsArgs("parseOf", [FIXTURE_CMAP14], "font");
}

# indexToLocFormat 2 was read as short loca.
func parseLocFormat(v as int) {
    parse(patchedFixture("head", 50, $v));
}
func testRejectsLocaFormat() {
    testing.assertThrowsArgs("parseLocFormat", [2], "font");
    testing.assertThrowsArgs("parseLocFormat", [0xFFFF], "font"); # -1
}

# directoryPatched returns the fixture with table `name`'s directory length set
# to `v`.
func directoryPatched(name as string, v as int) {
    def b as bytes init encoding.fromText("base64", FIXTURE);
    for (def i in 0..ushort($b, 4)) {
        def rec as int init 12 + $i * 16;
        if (tag($b, $rec) == $name) {
            $b = binary.setUint("be", $b, $rec + 12, $v, 4);
        }
    }
    return $b;
}
func parseDirectory(name as string, v as int) {
    parse(directoryPatched($name, $v));
}
# A table shorter than its fields, or running past the file, was read from
# whatever bytes followed.
func testRejectsTruncatedTables() {
    testing.assertThrowsArgs("parseDirectory", ["hhea", 10], "font");
    testing.assertThrowsArgs("parseDirectory", ["hmtx", 4], "font");
    testing.assertThrowsArgs("parseDirectory", ["glyf", 100000], "font");
}

# The Type2 interpreter skipped what it could not run and drew what was left:
# a missing subroutine, a reserved operator, missing arguments, a charstring
# without endchar, and seac (which drew nothing).
func testStrictCharstrings() {
    testing.assertThrowsArgs("pathOf", [FIXTURE_CS_CALLSUBR, 66], "font");
    testing.assertThrowsArgs("pathOf", [FIXTURE_CS_RESERVED, 66], "font");
    testing.assertThrowsArgs("pathOf", [FIXTURE_CS_UNDERFLOW, 66], "font");
    testing.assertThrowsArgs("pathOf", [FIXTURE_CS_NO_ENDCHAR, 66], "font");
    testing.assertThrowsArgs("pathOf", [FIXTURE_CS_SEAC, 66], "font");
}

# locaShortened returns the fixture with glyph A's (gid 1) loca end pulled in
# by two bytes: A's 23 bytes of outline no longer fit its 22-byte range.
func locaShortened() {
    def b as bytes init encoding.fromText("base64", FIXTURE);
    for (def i in 0..ushort($b, 4)) {
        def rec as int init 12 + $i * 16;
        if (tag($b, $rec) == "loca") {
            def at as int init ulong($b, $rec + 8) + 4;
            $b = binary.setUint("be", $b, $at, ushort($b, $at) - 1, 2);
        }
    }
    return $b;
}
func glyphOfShortened() {
    glyph(parse(locaShortened()), 65);
}
# A simple glyph read its coordinates from the bytes of the next glyph when its
# loca range was too short, and accepted contour end points that went back.
func testSimpleGlyphStaysInLocaRange() {
    testing.assertThrows("glyphOfShortened", "font");
    # contour ends 3 then 3: the second contour would be empty
    def g as bytes init encoding.fromText("hex", "00030003000011111111");
    testing.assertThrowsArgs("simpleGlyph", [$g, 0, 2, len($g)], "font");
}

# A composite glyph read its component records from the bytes of the next glyph
# when its loca range was too short. Glyph C fills its range.
func compositeCutBy(words as int) {
    def b as bytes init encoding.fromText("base64", FIXTURE);
    def end as int init ushort($b, fixtureTable($b, "loca") + 8);
    return glyph(parse(patchedFixture("loca", 8, $end - $words)), 67);
}
func testCompositeStaysInLocaRange() {
    testing.assertEqual(compositeCutBy(0), glyph(loadFixture(), 67));
    testing.assertThrowsArgs("compositeCutBy", [1], "font"); # the arguments are cut
    testing.assertThrowsArgs("compositeCutBy", [4], "font"); # nothing after the header
    testing.assertEqual(componentSize(ARGS_ARE_WORDS | WE_HAVE_A_TWO_BY_TWO), 16);
}

# A format-4 range offset leading past the subtable read the glyph id from
# whatever table follows.
func farRangeOffset() {
    return parse(patchedFixture("cmap", 48, 0x0014));
}
func glyphIdFar() {
    glyphId(farRangeOffset(), 65);
}
func glyphIdsFar() {
    glyphIds(farRangeOffset(), [65]);
}
func testCmapRangeOffsetStaysInSubtable() {
    testing.assertThrows("glyphIdFar", "font");
    testing.assertThrows("glyphIdsFar", "font");
}

# An FDSelect that names no font DICT for a glyph used font DICT 0.
func testFdSelectIsStrict() {
    def three as bytes init encoding.fromText("hex", "0300010000050004"); # glyphs 0-3: DICT 5
    testing.assertEqual(fdSelectLookup($three, 0, 3), 5);
    testing.assertThrowsArgs("fdSelectLookup", [$three, 0, 4], "font");
    def seven as bytes init encoding.fromText("hex", "0700010000050004");
    testing.assertThrowsArgs("fdSelectLookup", [$seven, 0, 1], "font");
}

# Two lines of half a unit each end one unit on, not two: glyph B's charstring is
# replaced by `0 0 rmoveto 0.5 0 0.5 0 rlineto endchar`.
func testCffFractionsAreSummedBeforeRounding() {
    def hex as string init encoding.toText("hex", encoding.fromText("base64", FIXTURE_FLEX1));
    def old as string init "8b8b158b908b8b8b8b8b8b8b8b950c250e";
    testing.assertTrue(strings.contains($hex, $old));
    def new as string init strings.replace(
        $hex,
        $old,
        "8b8b15" + "ff000080008b" + "ff000080008b" + "050e");
    testing.assertEqual(len($new), len($hex));
    testing.assertEqual(
        glyphPath(parse(encoding.fromText("hex", $new)), 66),
        "M 0 0 L 1 0 L 1 0 Z");
}

# A format-4 subtable's own length must cover its arrays and stay in the table:
# the glyph ids a range offset names are bounded by it.
func parseCmapLength(v as int) {
    parse(patchedFixture("cmap", 22, $v));
}
func testCmapSubtableLength() {
    parseCmapLength(32);
    testing.assertThrowsArgs("parseCmapLength", [31], "font");
    testing.assertThrowsArgs("parseCmapLength", [33], "font");
    testing.assertThrowsArgs("parseCmapLength", [0xFFFF], "font");
}

func dictOf(hex as string) {
    # four more bytes behind the DICT, as in a font
    return parseDict(encoding.fromText("hex", $hex + "00000000"), 0, len($hex) // 2);
}
func testCffDictLimits() {
    testing.assertEqual(dictOf(strings.replicate("8c", 48) + "05")[5][47], 1);
    testing.assertThrowsArgs("dictOf", [strings.replicate("8c", 49) + "05"], "font");
    for (def bad in ["16", "1b", "1f", "ff"]) {
        testing.assertThrowsArgs("dictOf", [$bad], "font"); # reserved
    }
    testing.assertThrowsArgs("dictOf", [strings.replicate("8c05", 32769)], "limit");
    testing.assertThrowsArgs("dictOf", ["1d00"], "font"); # cut off
}

# cffPatched is the CFF fixture with hex `old`, found once in it, replaced.
func cffPatched(old as string, new as string) {
    def hex as string init encoding.toText("hex", encoding.fromText("base64", FIXTURE_CFF));
    testing.assertEqual(strings.count($hex, $old), 1);
    return parse(encoding.fromText("hex", strings.replace($hex, $old, $new)));
}

# The Top DICT must name what glyphs are read from, inside the CFF table.
func testCffTopDictOffsets() {
    cffPatched("8bf70712d011", "8bf70712d011");
    for (def bad in [
        "8bf70712d010", # no CharStrings
        "8bf707128b11", # CharStrings at 0
        "95f70712d011" # a Private DICT of 10 bytes past the end
    ]) {
        testing.assertThrowsArgs("cffPatched", ["8bf70712d011", $bad], "font");
    }
}
