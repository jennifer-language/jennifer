# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# barcode_test.j - white-box tests for barcode.j (+ the spliced barcode_ecc.inc.j).
# Run with:
#
#     jennifer test modules/barcode_test.j
#
# Pinned against known vectors (Reed-Solomon, format / version BCH, byte-mode
# codewords, 1D bar patterns, PNG signature) and structural round-trips, all
# offline; the "does it actually scan" check is the Go suite decoding a rendered
# PNG. barcode.j already `use`s lists / maps / strings / convert / compress /
# crc / encoding, so the overlay only adds testing.
use encoding;
use testing;
use math;
use time;

# base is the default Options, `barcode.Options{}` to a caller; here the
# overlay makes Options a local struct, whose literal must name `maxPixels`.
func base() as Options {
    def o as Options;
    return $o;
}

# An SVG colour containing a quote (an attribute-breakout attempt) is rejected;
# a valid hex colour passes.
func testSafeColorRejects() {
    testing.assertEqual(safeColor("#ff0000"), "#ff0000");
    def threw as bool init false;
    try {
        safeColor("#000\" onload=\"alert(1)");
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

# An empty colour would write fill="": svg refuses it, either colour.
func testSvgEmptyColourRefused() {
    testing.assertThrows("svgEmptyForeground", "barcode");
    testing.assertThrows("svgEmptyBackground", "barcode");
}

func svgEmptyForeground() {
    def o as Options init base();
    $o.foreground = "";
    svg(encode("qr", "x"), $o);
}

func svgEmptyBackground() {
    def o as Options init base();
    $o.background = "";
    svg(encode("code128", "x"), $o);
}

func testReedSolomonVector() {
    # thonky "HELLO WORLD" v1-M: 16 data codewords -> 10 EC codewords.
    def field as GF init buildGF();
    def data as list of int init [
        32,
        91,
        11,
        120,
        209,
        114,
        220,
        77,
        67,
        64,
        236,
        17,
        236,
        17,
        236,
        17
    ];
    def ec as list of int init rsEncode($field, $data, 10);
    def want as list of int init [196, 35, 39, 119, 235, 215, 231, 226, 93, 23];
    testing.assertEqual(len($ec), 10);
    def i as int init 0;
    while ($i < 10) {
        testing.assertEqual($ec[$i], $want[$i]);
        $i = $i + 1;
    }
}

func testGfMul() {
    def field as GF init buildGF();
    testing.assertEqual(gfMul($field, 2, 2), 4);
    testing.assertEqual(gfMul($field, 128, 2), 29); # reduction by 0x11d
    testing.assertEqual(gfMul($field, 0, 5), 0);
}

func testFormatBch() {
    testing.assertEqual(formatValue("M", 0), 0x5412);
    testing.assertEqual(formatValue("L", 0), 0x77c4);
}

func testVersionBch() {
    testing.assertEqual(versionValue(7), 0x07c94);
}

func testByteModeCodewords() {
    # "Hi" at version 1-M: 0100 (byte mode) 00000010 (len 2) then H, i, terminator.
    def cw as list of int init encodeData(encoding.encode("utf-8", "Hi"), "byte", false, 1, "M");
    testing.assertEqual(len($cw), 16); # v1-M total data codewords
    testing.assertEqual($cw[0], 0x40);
    testing.assertEqual($cw[1], 0x24);
    testing.assertEqual($cw[2], 0x86);
    testing.assertEqual($cw[3], 0x90);
    testing.assertEqual($cw[4], 236); # first pad byte 0xEC
    testing.assertEqual($cw[5], 17); # 0x11
}

func testCodeThirtyNinePattern() {
    testing.assertEqual(code39Char("*"), "100101101101");
    testing.assertEqual(code39Char("0"), "101001101101");
}

# The fields declare the defaults, so a zero Options renders; an explicit 0
# scale or height and an empty EC level are refused.
func svgWith(o as Options) {
    svg(encode("code128", "AB", $o), $o);
}
func qrWith(o as Options) {
    encode("qr", "HI", $o);
}

func testOptionsFieldDefaults() {
    def o as Options;
    testing.assertEqual($o.scale, 8);
    testing.assertEqual($o.height, 40);
    testing.assertEqual($o.quiet, 4);
    testing.assertEqual($o.ecLevel, "M");
    testing.assertEqual($o.foreground, "#000000");
    testing.assertTrue($o.humanReadable);
    def bad as Options init $o;
    $bad.scale = 0;
    testing.assertThrowsArgs("svgWith", [$bad], "barcode");
    $bad = $o;
    $bad.height = 0;
    testing.assertThrowsArgs("svgWith", [$bad], "barcode");
    $bad = $o;
    $bad.ecLevel = "";
    testing.assertThrowsArgs("qrWith", [$bad], "barcode");
}

func testQrStructure() {
    def o as Options;
    def qr as Symbol init encode("qr", "HI", $o);
    testing.assertEqual($qr.kind, SymbolKind.Matrix);
    testing.assertEqual($qr.size, 21); # version 1
    def m as list of list of bool init matrix($qr);
    # top-left finder: solid dark border row, then a light separator at col 7
    def c as int init 0;
    while ($c < 7) {
        testing.assertTrue($m[0][$c]);
        $c = $c + 1;
    }
    testing.assertTrue(not $m[0][7]);
    # finder inner ring: (1,1) is light, (2,2)..(4,4) dark centre
    testing.assertTrue(not $m[1][1]);
    testing.assertTrue($m[3][3]);
}

# A version-2 symbol's alignment pattern, centred at (18, 18), is the 5x5
# dark ring, light ring and dark centre of ISO/IEC 18004 module by module, not
# with its centre row and column all dark.
func testQrAlignmentPattern() {
    def o as Options;
    def qr as Symbol init encode("qr", "HELLO WORLD 1234567890 ABCDE", $o);
    testing.assertEqual($qr.size, 25); # version 2
    def m as list of list of bool init matrix($qr);
    def want as list of string init ["11111", "10001", "10101", "10001", "11111"];
    for (def r in 0..5) {
        def got as string init "";
        for (def c in 0..5) {
            if ($m[16 + $r][16 + $c]) {
                $got = $got + "1";
            } else {
                $got = $got + "0";
            }
        }
        testing.assertEqual($got, $want[$r]);
    }
    # The helper alone, on a blank 5x5 canvas.
    def reserved as list of list of bool init [];
    for (def r in 0..5) {
        $reserved[] = [false, false, false, false, false];
    }
    def cv as Canvas init placeAlignment(Canvas{mods: newGrid(5, 0), reserved: $reserved}, 2, 2);
    testing.assertEqual(
        $cv.mods,
        [[1, 1, 1, 1, 1], [1, 0, 0, 0, 1], [1, 0, 1, 0, 1], [1, 0, 0, 0, 1], [1, 1, 1, 1, 1]]);
}

func testLinearSymbol() {
    def o as Options;
    def sym as Symbol init encode("code128", "ABC", $o);
    testing.assertEqual($sym.kind, SymbolKind.Linear);
    testing.assertTrue(len($sym.bars) > 0);
    # bar widths start with a bar and are all positive
    for (def w in $sym.bars) {
        testing.assertTrue($w > 0);
    }
}

# Code 128 reference symbol: "A" in set B is value 33; the checksum is
# (104 + 33*1) % 103 = 34. Start B / 33 / 34 are 11-module patterns and the
# stop is 13 modules (the 11-module stop char plus the 2-module termination
# bar), 46 modules total. The symbol must end with the 2-wide termination
# bar; a doubled termination makes the final bar 4 wide and unscannable.
func testCodeOneTwentyEightReference() {
    def o as Options;
    def sym as Symbol init encode("code128", "A", $o);
    def want as list of int init [
        2,
        1,
        1,
        2,
        1,
        4,
        1,
        1,
        1,
        3,
        2,
        3,
        1,
        3,
        1,
        1,
        2,
        3,
        2,
        3,
        3,
        1,
        1,
        1,
        2
    ];
    testing.assertEqual($sym.bars, $want);
    def total as int init 0;
    for (def w in $sym.bars) {
        $total = $total + $w;
    }
    testing.assertEqual($total, 46);
}

func testPngSignature() {
    def o as Options;
    def qr as Symbol init encode("qr", "HI", $o);
    def img as bytes init png($qr, $o);
    testing.assertEqual($img[0], 137);
    testing.assertEqual($img[1], 80); # 'P'
    testing.assertEqual($img[2], 78); # 'N'
    testing.assertEqual($img[3], 71); # 'G'
    testing.assertTrue(len($img) > 50);
}

# --- UPC-A / UPC-E / Code93 / GS1-128 ---

# barBits renders a Linear symbol's bar runs back to a "1"=bar module string.
func barBits(sym as Symbol) {
    def out as string init "";
    def dark as bool init true;
    for (def w in $sym.bars) {
        def ch as string init "0";
        if ($dark) {
            $ch = "1";
        }
        def i as int init 0;
        while ($i < $w) {
            $out = $out + $ch;
            $i = $i + 1;
        }
        $dark = not $dark;
    }
    return $out;
}

# UPC-A is EAN-13 with a leading 0 - the two symbols are bit-identical.
func testUpcaIsEan13() {
    def o as Options;
    def a as Symbol init encode("upca", "03600029145", $o);
    def e as Symbol init encode("ean13", "0036000291452", $o);
    testing.assertEqual($a.bars, $e.bars);
}

# UPC-E "04252614" (number system 0, body 425261, check 4) expands to UPC-A
# 042100005264; the module string is pinned against an independent reference.
func testUpceReferenceAndExpand() {
    testing.assertEqual(upceCheck(0, [4, 2, 5, 2, 6, 1]), 4);
    testing.assertEqual(upceExpand(0, [4, 2, 5, 2, 6, 1]), [0, 4, 2, 1, 0, 0, 0, 0, 5, 2, 6]);
    def o as Options;
    testing.assertEqual(
        barBits(encode("upce", "04252614", $o)),
        "101001110100100110111001001101101011110011001010101");
}

# The human-readable text of EAN / UPC carries the check digit, computed when
# the data leaves it out, so it matches what the bars encode.
func testEanUpcTextHasCheckDigit() {
    def o as Options;
    testing.assertEqual(encode("ean13", "400638133393", $o).text, "4006381333931");
    testing.assertEqual(encode("ean13", "4006381333931", $o).text, "4006381333931");
    testing.assertEqual(encode("ean8", "9638507", $o).text, "96385074");
    testing.assertEqual(encode("ean8", "96385074", $o).text, "96385074");
    testing.assertEqual(encode("upca", "03600029145", $o).text, "036000291452");
    testing.assertEqual(encode("upca", "036000291452", $o).text, "036000291452");
    testing.assertEqual(encode("upce", "425261", $o).text, "04252614");
    testing.assertEqual(encode("upce", "0425261", $o).text, "04252614");
    testing.assertEqual(encode("upce", "04252614", $o).text, "04252614");
    def sym as Symbol init encode("ean13", "400638133393", $o);
    testing.assertContains(svg($sym, $o), ">4006381333931</text>");
}

func testUpceRejectsBadCheck() {
    def o as Options;
    def threw as bool init false;
    try {
        encode("upce", "04252615", $o); # wrong check digit (should be 4)
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

# Code 93 "TEST93": the two check characters are C=41 K=6, pinned against an
# independent reference bit string.
func testCode93Reference() {
    def vals as list of int init [29, 14, 28, 29, 9, 3]; # T E S T 9 3
    testing.assertEqual(code93Check($vals, 20), 41);
    def withC as list of int init $vals;
    $withC[] = 41;
    testing.assertEqual(code93Check($withC, 15), 6);
    def o as Options;
    testing.assertEqual(
        barBits(encode("code93", "TEST93", $o)),
        "10101111011010011011001001011010110011010011010000101010100001010111011010010001" +
            "01010111101");
}

# GS1-128 leads with FNC1 (102) and separates a variable-length element string
# from the next AI with another FNC1; a fixed-length AI gets no separator.
func testGs1FixedLengthNoSeparator() {
    testing.assertEqual(gs1Fixed("01"), [2, 14]); # GTIN, fixed
    testing.assertEqual(len(gs1Fixed("10")), 0); # batch/lot, variable
    def els as list of int init gs1Elements("(01)09501101020917(10)ABC123");
    testing.assertEqual($els[0], 102); # leading FNC1
    testing.assertEqual(len($els), 25); # 1 + 16 + 8, no separator (01 is fixed)
    # no FNC1 appears after the leading one
    def i as int init 1;
    while ($i < len($els)) {
        testing.assertFalse($els[$i] == 102);
        $i = $i + 1;
    }
}

func testGs1VariableInsertsSeparator() {
    # AI 10 (variable) precedes AI 11 (fixed date), so a FNC1 separator is inserted.
    def els as list of int init gs1Elements("(10)ABC(11)260101");
    def seps as int init 0;
    for (def v in $els) {
        if ($v == 102) {
            $seps = $seps + 1;
        }
    }
    testing.assertEqual($seps, 2); # leading FNC1 + one separator
}

# --- QR versions 11-40 + numeric / alphanumeric modes ---

# The QR spec's worked example: "01234567" in version 1-M numeric mode produces
# these 16 data codewords.
func testQrNumericSpecVector() {
    def cw as list of int init encodeData(
        encoding.encode("utf-8", "01234567"),
        "numeric",
        false,
        1,
        "M");
    testing.assertEqual(
        $cw,
        [16, 32, 12, 86, 97, 128, 236, 17, 236, 17, 236, 17, 236, 17, 236, 17]);
}

func testQrModeSelection() {
    testing.assertEqual(chooseMode(encoding.encode("utf-8", "12345")), "numeric");
    testing.assertEqual(chooseMode(encoding.encode("utf-8", "HELLO WORLD")), "alphanumeric");
    testing.assertEqual(chooseMode(encoding.encode("utf-8", "Hello")), "byte"); # lowercase -> byte
    testing.assertEqual(chooseMode(encoding.encode("utf-8", "")), "byte");
}

func testQrAlnumValue() {
    testing.assertEqual(alnumValue(convert.toCodepoint("0")), 0);
    testing.assertEqual(alnumValue(convert.toCodepoint("A")), 10);
    testing.assertEqual(alnumValue(convert.toCodepoint(":")), 44);
    testing.assertEqual(alnumValue(convert.toCodepoint("a")), -1); # lowercase not in set
}

# Alphanumeric pairs pack 11 bits each: "HE" -> 17*45+14 = 779, "LO" -> ...
func testQrAlphanumericPacking() {
    def cw as list of int init encodeData(
        encoding.encode("utf-8", "HE"),
        "alphanumeric",
        false,
        1,
        "M");
    # mode 0010, count 000000010 (2), 779 as 11 bits 01100001011 -> 0x20 0x13 0x0B
    testing.assertEqual($cw[0], 32); # 0x20
    testing.assertEqual($cw[1], 19); # 0x13
    testing.assertEqual($cw[2], 11); # 0x0B
}

# Version selection reaches beyond version 10 for large payloads, and the whole
# 1-40 block table is present.
# A byte-mode payload with non-ASCII bytes gets an ECI(26) UTF-8 declaration so a
# reader decodes it as UTF-8; pure-ASCII byte mode and the digit modes do not.
func testQrEci() {
    testing.assertTrue(qrUsesEci("byte", encoding.encode("utf-8", "café")));
    testing.assertFalse(qrUsesEci("byte", encoding.encode("utf-8", "cafe")));
    testing.assertFalse(qrUsesEci("numeric", encoding.encode("utf-8", "12345")));
    # the ECI header is mode 0111 + designator 00011010 (26): first codeword 0x71
    def cw as list of int init encodeData(encoding.encode("utf-8", "é"), "byte", true, 1, "M");
    testing.assertEqual($cw[0], 113); # 0111 0001 (ECI mode + start of designator)
}

func testQrHighVersionSelection() {
    testing.assertTrue(selectVersion("numeric", 700, false, "M") >= 11);
    testing.assertEqual(selectVersion("byte", 2000, false, "L"), 33); # 2000 bytes at L -> v33
    testing.assertEqual(len(QR_BLOCKS["40-H"]), 5); # v40 present
    testing.assertEqual(len(QR_ALIGN[39]), 7); # v40 alignment centres
}

# --- DataMatrix ECC200 ---

func testDmEncodeAscii() {
    # digit pairs -> value+130; a lone char / letter -> value+1
    testing.assertEqual(dmEncodeAscii(encoding.encode("utf-8", "42")), [172]); # 42+130
    testing.assertEqual(dmEncodeAscii(encoding.encode("utf-8", "A")), [66]); # 65+1
    # "12"->142, "3"->51+1
    testing.assertEqual(dmEncodeAscii(encoding.encode("utf-8", "123")), [142, 52]);
}

# Non-ASCII (UTF-8) data starts with the UTF-8 ECI (codeword 241, then ECI 26
# as 27) before the upper-shifted bytes, so a reader does not take them as ISO
# 8859-1; ASCII data carries no ECI.
func testDmUtf8Eci() {
    # "é" is C3 A9: upper shift 235, then 0xC3 - 128 + 1 = 68 and 0xA9 - 128 + 1 = 42.
    testing.assertEqual(
        dmEncodeAscii(encoding.encode("utf-8", "Aé")),
        [241, 27, 66, 235, 68, 235, 42]);
    testing.assertEqual(dmEncodeAscii(encoding.encode("utf-8", "AB")), [66, 67]);
    # The symbol is sized for the ECI too: six codewords need 14x14, not 12x12.
    def o as Options;
    testing.assertEqual(encode("datamatrix", "é", $o).size, 14);
    testing.assertEqual(encode("datamatrix", "AB", $o).size, 10);
}

func testDmSymbolSelection() {
    testing.assertEqual(dmSymbolFor(3)[0], 10); # 10x10 holds 3
    testing.assertEqual(dmSymbolFor(5)[0], 12);
    testing.assertEqual(dmSymbolFor(12)[0], 16);
    testing.assertEqual(dmSymbolFor(44)[0], 26); # largest single-region square
}

func testDmTooLargeThrows() {
    def o as Options;
    # 90 digits -> 45 digit-pair codewords, over the 44-codeword single-region max
    def big as string init strings.replicate("1234567890", 9);
    def threw as bool init false;
    try {
        encode("datamatrix", $big, $o);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "barcode");
    }
    testing.assertTrue($threw);
}

# The full 10x10 symbol for "123456" is pinned against zint (an independent,
# spec-conformant ECC200 encoder) - byte-for-byte identical.
func testDmMatrixReference() {
    def o as Options;
    def sym as Symbol init encode("datamatrix", "123456", $o);
    testing.assertEqual($sym.kind, SymbolKind.Matrix);
    testing.assertEqual($sym.size, 10);
    def want as list of string init [
        "1010101010",
        "1100101101",
        "1100000100",
        "1100011101",
        "1100001000",
        "1000001111",
        "1110110000",
        "1111011001",
        "1001110100",
        "1111111111"
    ];
    def m as list of list of bool init matrix($sym);
    def r as int init 0;
    while ($r < 10) {
        def line as string init "";
        for (def cell in $m[$r]) {
            if ($cell) {
                $line = $line + "1";
            } else {
                $line = $line + "0";
            }
        }
        testing.assertEqual($line, $want[$r]);
        $r = $r + 1;
    }
    # finder: left column and bottom row are solid dark
    def k as int init 0;
    while ($k < 10) {
        testing.assertTrue($m[$k][0]); # left L
        testing.assertTrue($m[9][$k]); # bottom L
        $k = $k + 1;
    }
}

# The terminal renderer wraps the symbol in a 4-module quiet zone (2 blank
# half-block lines top/bottom, 4 light columns each side) so a camera QR scanner
# can find the finder patterns.
func testTerminalQuietZone() {
    def o as Options;
    def art as string init terminal(encode("qr", "HI", $o)); # v1 = 21x21
    def lines as list of string init strings.split($art, "\n");
    # the padded grid is 21 + 8 = 29 modules; rendered 2 rows per line -> 15 lines
    # (plus a trailing empty from the final newline)
    testing.assertEqual(len($lines[0]), 29); # width = size + 2*quiet
    testing.assertTrue(isBlankLine($lines[0])); # top quiet zone
    testing.assertTrue(isBlankLine($lines[1]));
    testing.assertFalse(isBlankLine($lines[2])); # symbol begins
    # each symbol line keeps 4 light columns on the left
    testing.assertEqual($lines[2][..4], "    ");
}

func isBlankLine(line as string) {
    for (def ch in strings.chars($line)) {
        if (not ($ch == " ")) {
            return false;
        }
    }
    return true;
}

# A 1D SVG carries a human-readable text line by default; it can be turned off,
# and 2D codes never get one.
func testHumanReadableText() {
    def o as Options;
    def sym as Symbol init encode("ean13", "0036000291452", $o);
    def out as string init svg($sym, $o);
    testing.assertContains($out, "<text");
    testing.assertContains($out, ">0036000291452</text>");
    testing.assertContains($out, "text-anchor=\"middle\"");
    # turning the option off removes the text line
    def off as Options init $o;
    $off.humanReadable = false;
    testing.assertFalse(containsText(svg($sym, $off)));
    # a QR (2D) never gets a text line
    testing.assertFalse(containsText(svg(encode("qr", "HI", $o), $o)));
}

func testHumanReadableEscapesXml() {
    def o as Options;
    testing.assertContains(svg(encode("code128", "A&B", $o), $o), ">A&amp;B</text>");
}

func containsText(svgDoc as string) {
    return strings.contains($svgDoc, "<text");
}
use strings;

func testUnknownSymbologyThrows() {
    def o as Options;
    def threw as bool init false;
    try {
        encode("nosuch", "x", $o);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "barcode");
    }
    testing.assertTrue($threw);
}

# PERFORMANCE/DOS: QR mask-penalty rule 3 must not forward the whole grid per cell
# (a `list of list` is not borrow-safe, so each forward deep-copied the grid,
# making mask scoring O(size^4)). Testing against a 1-D line lifted once per
# row / column keeps it O(size^2), so a larger QR encodes promptly.
func testQrLargePayloadFast() {
    def o as Options;
    def qr as Symbol init encode("qr", strings.replicate("x", 120), $o);
    testing.assertEqual($qr.kind, SymbolKind.Matrix);
    testing.assertTrue($qr.size >= 41); # a larger version than the "HI" (size 21) case
}

# Code 39 has no lowercase: the symbol carries the uppercased text it encodes.
func testCode39TextIsUppercased() {
    def s as Symbol init encode("code39", "abc-1");
    testing.assertEqual($s.text, "ABC-1");
    testing.assertEqual($s.bars, encode("code39", "ABC-1").bars);
}

# renderWith renders a code128 symbol with one option set out of range.
func renderWith(field as string, value as int, asPng as bool) {
    def o as Options;
    match ($field) {
        when "scale" { $o.scale = $value; }
        when "quiet" { $o.quiet = $value; }
        else { $o.height = $value; }
    }
    def s as Symbol init encode("code128", "123");
    if ($asPng) {
        png($s, $o);
    } else {
        svg($s, $o);
    }
    return null;
}

func badHeightSvg() {
    renderWith("height", -5, false);
}

func hugeHeightPng() {
    renderWith("height", 1000000, true);
}

func zeroScaleSvg() {
    renderWith("scale", 0, false);
}

func hugeScalePng() {
    renderWith("scale", 101, true);
}

func negativeQuietSvg() {
    renderWith("quiet", -1, false);
}

# A scale, quiet zone or bar height outside its range is an error, not
# silently adjusted to the nearest allowed value.
func testRenderDimensionsOutOfRangeThrow() {
    testing.assertThrows("badHeightSvg", "barcode");
    testing.assertThrows("hugeHeightPng", "barcode");
    testing.assertThrows("zeroScaleSvg", "barcode");
    testing.assertThrows("hugeScalePng", "barcode");
    testing.assertThrows("negativeQuietSvg", "barcode");
    # the bounds themselves are fine
    def o as Options;
    $o.scale = 100;
    $o.quiet = 0;
    $o.height = 1000;
    testing.assertTrue(len(svg(encode("code128", "123"), $o)) > 0);
}

# encodeErr encodes and returns the thrown kind and message ("" when it encodes).
func encodeErr(sym as string, data as string, level as string) {
    def o as Options;
    $o.ecLevel = $level;
    try {
        encode($sym, $data, $o);
    } catch (e) {
        return $e.kind + ": " + $e.message;
    }
    return "";
}

# An unknown QR EC level is a "barcode" error, not a runtime map-lookup failure.
func testQrUnknownEcLevelThrows() {
    testing.assertEqual(encodeErr("qr", "abc", "X"), "barcode: barcode: unknown QR EC level: X");
    testing.assertEqual(encodeErr("qr", "abc", "m"), "barcode: barcode: unknown QR EC level: m");
    testing.assertEqual(encodeErr("qr", "abc", "H"), "");
}

# An empty payload makes an unscannable 1D symbol (start / stop only): refused.
func testLinearEmptyDataThrows() {
    def syms as list of string init ["code128", "code93", "code39", "itf", "gs1-128"];
    $syms[] = "ean13";
    $syms[] = "ean8";
    $syms[] = "upca";
    $syms[] = "upce";
    for (def sym in $syms) {
        testing.assertTrue(strings.startsWith(encodeErr($sym, "", "M"), "barcode: "));
    }
    # a 2D symbol of empty data is valid and still encodes
    testing.assertEqual(encodeErr("qr", "", "M"), "");
}

# Code 93 encodes the data uppercased, so its text says what scans (like Code 39).
func testCode93TextIsUppercased() {
    def s as Symbol init encode("code93", "abc-1");
    testing.assertEqual($s.text, "ABC-1");
    testing.assertEqual($s.bars, encode("code93", "ABC-1").bars);
}

# GS1-128 element strings are validated: AI digits, predefined lengths, numeric
# fixed values, check digits, non-empty values from character set 82.
func testGs1Validation() {
    def ok as list of string init [
        "(01)09501101020917(10)ABC123",
        "(00)106141412345678908",
        "(10)ABC(01)09501101020917",
        "(3103)000189(17)261231",
        "(414)9501101020917",
        "(21)a-b/c"
    ];
    for (def d in $ok) {
        testing.assertEqual(encodeErr("gs1-128", $d, "M"), "");
    }
    def bad as list of string init [
        "(01)123", # too short
        "(01)0950110102091A", # not numeric
        "(01)09501101020918", # check digit
        "(00)106141412345678909", # SSCC check digit
        "()x", # empty AI
        "(AB)hello", # non-digit AI
        "(12345)x", # AI too long
        "(310)000189", # 31nn needs a 4-digit AI
        "(10)", # empty value
        "(10)a b", # space is not in set 82
        "(10)é" # nor is a non-ASCII letter
    ];
    for (def d in $bad) {
        def err as string init encodeErr("gs1-128", $d, "M");
        testing.assertTrue(strings.startsWith($err, "barcode: barcode: gs1-128: "));
    }
}

func overQuietCap() {
    renderWith("quiet", 17, false);
}

# A QR of 1,800 characters at scale 100 is 9,700 x 9,700 pixels: over
# MAX_PIXELS, refused before its rows are built.
func overPixelCap() {
    def o as Options;
    $o.scale = 100;
    png(encode("qr", strings.replicate("A", 1800)), $o);
}

func testQuietAndPixelCaps() {
    testing.assertEqual(MAX_QUIET, 16);
    testing.assertThrows("overQuietCap", "barcode");
    def o as Options;
    $o.quiet = 16;
    testing.assertTrue(len(png(encode("code128", "123"), $o)) > 0);
    testing.assertEqual(MAX_PIXELS, 67108864);
    testing.assertThrows("overPixelCap", "limit");
}

# A 21 x 21 QR with a 4-module quiet zone at scale 8 is 232 x 232 = 53,824
# pixels.
func smallQrPng(maxPixels as int) {
    def o as Options;
    $o.maxPixels = $maxPixels;
    return png(encode("qr", "A"), $o);
}

func underLoweredPixelCap() {
    smallQrPng(53823);
}

func negativePixelCap() {
    smallQrPng(-1);
}

func code128UnderPixelCap() {
    def o as Options;
    $o.maxPixels = 100;
    png(encode("code128", "123"), $o);
}

# opts.maxPixels lowers MAX_PIXELS for both a 2D and a 1D raster; 0 is the
# default; a value above the default raises it (math.MAX_INT is unlimited); a
# negative value is the caller's mistake.
func testMaxPixelsOption() {
    testing.assertEqual(base().maxPixels, 0);
    testing.assertTrue(len(smallQrPng(0)) > 0);
    testing.assertTrue(len(smallQrPng(53824)) > 0);
    testing.assertTrue(len(smallQrPng(MAX_PIXELS)) > 0);
    testing.assertThrows("underLoweredPixelCap", "limit");
    testing.assertThrows("code128UnderPixelCap", "limit");
    testing.assertThrows("negativePixelCap", "barcode");
    testing.assertTrue(len(smallQrPng(MAX_PIXELS + 1)) > 0);
    testing.assertTrue(len(smallQrPng(math.MAX_INT)) > 0);
}

# The options argument is optional: encode, svg and png without it equal the
# calls with a zero Options (`barcode.Options{}` to a caller).
func testOptionsArgumentOptional() {
    def o as Options;
    for (def sym in ["qr", "datamatrix", "code128", "ean13"]) {
        def data as string init "4006381333931";
        if ($sym == "ean13") {
            $data = "400638133393";
        }
        def s as Symbol init encode($sym, $data);
        testing.assertTrue($s == encode($sym, $data, $o));
        testing.assertEqual(svg($s), svg($s, $o));
        testing.assertEqual(png($s), png($s, $o));
    }
}

func encodeAs(symbology as string, data as string) {
    encode($symbology, $data);
}

# Only a to z are uppercased: the dotless i and the long s, whose capitals are
# I and S, are no Code 39 / Code 93 characters.
func testUppercasingIsAsciiOnly() {
    for (def sym in ["code39", "code93"]) {
        testing.assertThrowsArgs("encodeAs", [$sym, "a\u0131"], "barcode");
        testing.assertThrowsArgs("encodeAs", [$sym, "a\u017f"], "barcode");
        testing.assertEqual(encode($sym, "ab1").bars, encode($sym, "AB1").bars);
        testing.assertEqual(encode($sym, "ab1").text, "AB1");
    }
}

# QR rule 4: 10 per full 5 % the dark share lies away from half, the same on both
# sides (ISO 18004, 7.8.3.1).
func testQrBalancePenalty() {
    for (def c in [
        [500, 0],
        [455, 0],
        [545, 0],
        [450, 0],
        [550, 0],
        [449, 10],
        [551, 10],
        [401, 10],
        [599, 10],
        [399, 20],
        [601, 20],
        [0, 90],
        [1000, 90]
    ]) {
        testing.assertEqual(balancePenalty($c[0], 1000), $c[1]);
    }
}

# The other rules on small grids, counted by hand.
func testQrPenaltyRules() {
    def light as bytes init flatGrid(newGrid(6, 0));
    testing.assertEqual(runPenalty($light), 24); # 6 rows of 6, each 6 - 2
    testing.assertEqual(blockPenalty($light, 6), 75); # 25 overlapping blocks
    def grid as list of list of int init newGrid(11, 0);
    $grid[2] = [1, 0, 1, 1, 1, 0, 1, 0, 0, 0, 0];
    def rows as bytes init flatGrid($grid);
    testing.assertEqual(finderRuns($rows), 1);
    testing.assertEqual(finderRuns(turnedGrid($rows, 11)), 0);
    testing.assertEqual(turnedGrid(turnedGrid($rows, 11), 11), $rows);
}

func tooLarge(symbology as string, n as int) {
    encode($symbology, strings.replicate("1", $n));
}

# The capacity is checked before the data is scanned: megabytes are refused at
# once.
func testMatrixCapacityIsCheckedFirst() {
    def start as time.Time init time.now();
    testing.assertThrowsArgs("tooLarge", ["qr", 5000000], "barcode");
    testing.assertThrowsArgs("tooLarge", ["datamatrix", 5000000], "barcode");
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $start)) < 4000);
    testing.assertEqual(encode("datamatrix", strings.replicate("1", 88)).size, 26);
    testing.assertThrowsArgs("tooLarge", ["datamatrix", 89], "barcode");
    def o as Options;
    $o.ecLevel = "L";
    testing.assertEqual(encode("qr", strings.replicate("1", 7089), $o).size, 177);
}

func gs1Message(data as string) as string {
    try {
        encode("gs1-128", $data);
    } catch (e) {
        return $e.message;
    }
    return "";
}

# A long AI is quoted only in part.
func testGs1LongAi() {
    def m as string init gs1Message("(" + strings.replicate("1", 100000) + ")x");
    testing.assertContains($m, "must be 2 to 4 digits");
    testing.assertTrue(len($m) < 200);
    testing.assertContains(gs1Message("(10)" + strings.replicate("A", 100000)), "longer than 90");
    testing.assertContains(gs1Message("(10"), "unclosed");
}
