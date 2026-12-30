# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# pdf_test.j - white-box tests for pdf.j. Run with:
#
#     jennifer test modules/pdf_test.j
#
# These cover the builders and the private helpers (escapeString, colorComp,
# zeroPad, font tracking) and a byte-level sanity check on render output; the
# rendered PDF is validated with qpdf / pdftotext in the Go suite
# (cmd/jennifer/pdf_test.go). pdf.j already `use`s strings / lists /
# convert / compress, so the overlay only adds testing.
use crc;
use testing;
use time;
use encoding;
use images;

# The font-module TrueType fixture (glyphs A / B / C) and CFF fixture, base64.
def const TTF as string init "AAEAAAALAIAAAwAwT1MvMkdkQxAAAAE4AAAAYGNtYXAADACWAAABqAAAADRnbHlm830" +
    "+jQAAAegAAABGaGVhZC9UHlgAAAC8AAAANmhoZWEFwAJdAAAA9AAAACRobXR4CcQBGAAAAZgAAAAQa2Vybv/" +
    "y//AAAAIwAAAAHmxvY2EALwAaAAAB3AAAAAptYXhwAAgACwAAARgAAAAgbmFtZUAEQAgAAAJQAAAAaXBvc3Q" +
    "AUAAlAAACvAAAACoAAQAAAAEAAMWqXcpfDzz1AAED6AAAAADmj+1eAAAAAOaP7V4AZAAAArwCvAAAAAMAAgA" +
    "AAAAAAAABAAADIP84AFoCvABQAGQB9AABAAAAAAAAAAAAAAAAAAAABAABAAAABAAFAAEAAwABAAIAAAAAAAA" +
    "AAAAAAAAAAQABAAICcQGQAAUABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAA" +
    "AAAAAAD8/Pz8AAABBAEMDDP8kAGQAAAAAAAAAAAAAAAAB9AK8AAAAIAAAAlgAAAJYAGQCWABQArwAZAAAAAI" +
    "AAAADAAAAFAADAAEAAAAUAAQAIAAAAAQABAABAAAAQ///AAAAQf///8AAAQAAAAAAAAAAAAwAGgAjAAAAAQB" +
    "kAAAB9AK8AAIAADMhA2QBkMgCvAAAAQBkAAABwgJYAAQAADMRIBEQZAFeAlj+1P7U//8BLAAAArwCvAAHAAE" +
    "AyAAAAAAAAAABAAAAGgABAAIADAABAAAAAQAC/84AAQAD/+IAAAAAAAQANgABAAAAAAABAAoAAAABAAAAAAA" +
    "CAAcACgADAAEECQABABQAEQADAAEECQACAA4AJUplbkZpeHR1cmVSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQB" +
    "yAGUAUgBlAGcAdQBsAGEAcgAAAAACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAkACUAJgAA";
def const CFF as string init "T1RUTwAJAIAAAwAQQ0ZGIGUglzAAAAIoAAAAc09TLzJHZEL2AAABAAAAAGBjbWFwAAw" +
    "AlQAAAdQAAAA0aGVhZC6OHlgAAACcAAAANmhoZWEF1AH2AAAA1AAAACRobXR4ArwAZAAAApwAAAAIbWF4cAA" +
    "DUAAAAAD4AAAABm5hbWXxQu4lAAABYAAAAHJwb3N0AAMAAAAAAggAAAAgAAEAAAABAAA8620GXw889QADA+g" +
    "AAAAA5o/tXgAAAADmj+1eAGQAAAH0ArwAAAADAAIAAAAAAAAAAQAAAyD/OABaAlgAZABkAfQAAQAAAAAAAAA" +
    "AAAAAAAAAAAEAAFAAAAMAAAACAlgBkAAFAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAE" +
    "AAAAAAAAAAAAAAAA/Pz8/AAAAQQBCAwz/JABkAAAAAAAAAAAAAAAAAfQCvAAAACAAAAAAAAQANgABAAAAAAA" +
    "BAA0AAAABAAAAAAACAAcADQADAAEECQABABoAFAADAAEECQACAA4ALkplbkZpeHR1cmVDRkZSZWd1bGFyAEo" +
    "AZQBuAEYAaQB4AHQAdQByAGUAQwBGAEYAUgBlAGcAdQBsAGEAcgAAAAAAAgAAAAMAAAAUAAMAAQAAABQABAA" +
    "gAAAABAAEAAEAAABC//8AAABB////wAABAAAAAAADAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQA" +
    "EAQABAQEOSmVuRml4dHVyZUNGRgABAQET+BsC74v4iPlQBcwPi/cHEtARAAEBAQ5KZW5GaXh0dXJlQ0ZGAAA" +
    "BACIBAAMBAQQRKPjsDvjs7xb4JAb7XPlQBQ747O8W+OwH9/KL+8D7Kvsq+1yL+yofDgACWAAAAGQAZA==";

func ttfBytes() {
    return encoding.fromText("base64", TTF);
}

# Tiny 8x6 raster fixtures (base64): an opaque RGB PNG, an RGBA PNG (alpha ramp),
# and a baseline RGB JPEG - the three image code paths (predictor passthrough,
# alpha decode + soft mask, DCTDecode).
def const RGBPNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAIAAABxZ0isAAAAGklEQVR42mNkYGBQ" +
    "YBDBRCwMGiIMDFgQPSQAwgMFakXvt1IAAAAASUVORK5CYII=";
def const RGBAPNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAYAAAD+Bd/7AAAAGUlEQVR42mNkaPj" +
    "PwMDAoIALMzEQAINBAQDFdgJrNAocYQAAAABJRU5ErkJggg==";
def const JPGIMG as string init "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAUDBAQEAwUEBAQFBQUGBwwIBwcHBw8L" +
    "CwkMEQ8SEhEPERETFhwXExQaFRERGCEYGh0dHx8fExciJCIeJBweHx7/2wBDAQUFBQcGBw4ICA4eFBEUHh4eHh4eHh4e" +
    "Hh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh7/wAARCAAGAAgDASIAAhEBAxEB/8QAHwAAAQUB" +
    "AQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEI" +
    "I0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWG" +
    "h4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6" +
    "/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdh" +
    "cRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0" +
    "dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq" +
    "8vP09fb3+Pn6/9oADAMBAAIRAxEAPwCr8N/hHpf7vmLt2ooor08BVn7FanXwhnuY/wBmw/es/9k=";

func rgbPng() {
    return encoding.fromText("base64", RGBPNG);
}

func rgbaPng() {
    return encoding.fromText("base64", RGBAPNG);
}

func jpgImg() {
    return encoding.fromText("base64", JPGIMG);
}

# --- private helpers --------------------------------------------------------

func testEscapeString() {
    testing.assertEqual(escapeString("plain"), "plain");
    testing.assertEqual(escapeString("a(b)c"), "a\\(b\\)c");
    testing.assertEqual(escapeString("back\\slash"), "back\\\\slash");
    testing.assertEqual(escapeString("line\nbreak"), "line\\nbreak");
}

func testColorComp() {
    testing.assertEqual(colorComp(0), "0");
    testing.assertEqual(colorComp(255), "1");
    testing.assertTrue(strings.startsWith(colorComp(128), "0.5"));
}

func testZeroPad() {
    testing.assertEqual(zeroPad(42, 10), "0000000042");
    testing.assertEqual(zeroPad(0, 10), "0000000000");
    testing.assertEqual(zeroPad(1234567890, 10), "1234567890");
}

# --- builders ---------------------------------------------------------------

func testTextContent() {
    def p as Page init text(page(612, 792), 72, 720, "Helvetica", 24, "Hi");
    testing.assertEqual($p.content, "BT\n/Helvetica 24 Tf\n72 720 Td\n(Hi) Tj\nET\n");
    testing.assertEqual(len($p.fonts), 1);
    testing.assertEqual($p.fonts[0], "Helvetica");
}

func testTextEscapesInContent() {
    def p as Page init text(page(612, 792), 0, 0, "Courier", 10, "a(b)\\c");
    testing.assertTrue(strings.contains($p.content, "(a\\(b\\)\\\\c) Tj"));
}

func testUnknownFontThrows() {
    def threw as bool init false;
    try {
        text(page(612, 792), 0, 0, "ComicSans", 12, "no");
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testFontDedup() {
    def p as Page init page(612, 792);
    $p = text($p, 0, 0, "Helvetica", 12, "a");
    $p = text($p, 0, 20, "Helvetica", 12, "b");
    testing.assertEqual(len($p.fonts), 1); # same font once
    $p = text($p, 0, 40, "Times-Roman", 12, "c");
    testing.assertEqual(len($p.fonts), 2); # a second distinct font
}

func testLineContent() {
    def p as Page init line(page(612, 792), 72, 100, 540, 100);
    testing.assertEqual($p.content, "72 100 m\n540 100 l\nS\n");
}

func testRectFilledVsStroke() {
    def filled as Page init rect(page(612, 792), 10, 20, 30, 40, true);
    testing.assertEqual($filled.content, "10 20 30 40 re\nf\n");
    def stroked as Page init rect(page(612, 792), 10, 20, 30, 40, false);
    testing.assertEqual($stroked.content, "10 20 30 40 re\nS\n");
}

func testColorContent() {
    def p as Page init color(page(612, 792), 255, 0, 0);
    testing.assertEqual($p.content, "1 0 0 rg\n1 0 0 RG\n");
}

# --- render (byte-level sanity) ---------------------------------------------

func sampleDoc() {
    def p as Page init text(page(612, 792), 72, 720, "Helvetica", 24, "Hi");
    $p = rect($p, 72, 600, 200, 60, true);
    return addPage(document(), $p);
}

func testRenderHeaderBytes() {
    def out as bytes init render(sampleDoc());
    testing.assertEqual($out[0], 0x25); # %
    testing.assertEqual($out[1], 0x50); # P
    testing.assertEqual($out[2], 0x44); # D
    testing.assertEqual($out[3], 0x46); # F
    testing.assertTrue(len($out) > 200);
}

# A page tree with no kids is not a valid PDF (qpdf rejects it), so render
# refuses a document without pages instead of writing one.
func renderNoPages() {
    return render(document());
}
func renderBookmarkWithoutPages() {
    return render(bookmark(document(), 0, 700, "x", 1));
}
func testRenderEmptyDocumentThrows() {
    testing.assertThrows("renderNoPages", "pdf");
    testing.assertThrows("renderBookmarkWithoutPages", "pdf");
}

# --- metadata ---------------------------------------------------------------

func testDefaultProducer() {
    def doc as Document init document();
    testing.assertEqual($doc.info["Producer"], "Jennifer pdf");
    testing.assertEqual(len($doc.info), 1); # no CreationDate auto-stamped
}

func testInfoSetter() {
    def doc as Document init info(document(), "Title", "My Report");
    $doc = info($doc, "Author", "Ada");
    testing.assertEqual($doc.info["Title"], "My Report");
    testing.assertEqual($doc.info["Author"], "Ada");
    testing.assertEqual($doc.info["Producer"], "Jennifer pdf"); # default preserved
}

func testPdfDate() {
    testing.assertEqual(pdfDate(time.fromIso("2026-07-14T16:00:00Z")), "D:20260714160000+00'00'");
    testing.assertEqual(
        pdfDate(time.fromIso("2026-01-02T03:04:05+01:00")),
        "D:20260102030405+01'00'");
}

# --- embedded fonts -------------------------------------------------

func testScaleMetric() {
    testing.assertEqual(scaleMetric(1000, 1000), 1000); # 1:1 at 1000 upem
    testing.assertEqual(scaleMetric(1024, 2048), 500); # half em at 2048 upem
    testing.assertEqual(scaleMetric(-220, 1000), -220); # negative (descender)
}

func testHexGid() {
    testing.assertEqual(hexGid(0), "0000");
    testing.assertEqual(hexGid(65), "0041");
    testing.assertEqual(hexGid(0xABCD), "ABCD");
}

func testToUnicodeHex() {
    testing.assertEqual(toUnicodeHex(65), "0041"); # 'A'
    testing.assertEqual(toUnicodeHex(0x65E5), "65E5"); # a BMP CJK char
    testing.assertEqual(toUnicodeHex(0x1F600), "D83DDE00"); # astral -> surrogate pair
}

# textUnicode writes a hex-GID string and records each glyph used.
func testTextUnicodeContent() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def p as Page init textUnicode(page(400, 200), 40, 150, $lf, 24, "AB");
    # fixture maps A->gid 1, B->gid 2, so the run is <00010002>
    testing.assertTrue(strings.contains($p.content, "/Body 24 Tf"));
    testing.assertTrue(strings.contains($p.content, "<00010002> Tj"));
    testing.assertEqual(len($p.glyphUses), 2);
    testing.assertEqual($p.glyphUses[0].gid, 1);
    testing.assertEqual($p.glyphUses[0].cp, 65);
}

# A rendered document with an embedded font carries the Type0 composite, its
# CIDFontType2 descendant, the embedded FontFile2, and a ToUnicode map.
func testEmbeddedFontObjects() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def doc as Document init addFont(document(), $lf);
    $doc = addPage($doc, textUnicode(page(400, 200), 40, 150, $lf, 24, "ABC"));
    def out as bytes init render($doc);
    def s as string init encoding.decode("utf-8", bytesSlice($out, 0, 8));
    testing.assertEqual($s, "%PDF-1.7");
    def txt as string init pdfText($out);
    testing.assertTrue(strings.contains($txt, "/Subtype /Type0"));
    testing.assertTrue(strings.contains($txt, "/CIDFontType2"));
    testing.assertTrue(strings.contains($txt, "/FontFile2"));
    testing.assertTrue(strings.contains($txt, "/ToUnicode"));
    testing.assertTrue(strings.contains($txt, "/Encoding /Identity-H"));
}

# pdfText decodes the ASCII-clause bytes of a PDF (the object dictionaries are
# ASCII; the compressed streams are opaque but we only search the dictionaries).
func pdfText(out as bytes) {
    def sb as list of string init [];
    def i as int init 0;
    while ($i < len($out)) {
        def b as int init $out[$i];
        if ($b >= 32 and $b < 127) {
            $sb[] = convert.fromCodepoint($b);
        } else {
            $sb[] = "\n";
        }
        $i = $i + 1;
    }
    return strings.join($sb, "");
}

func bytesSlice(b as bytes, lo as int, hi as int) {
    def out as bytes;
    def i as int init $lo;
    while ($i < $hi) {
        $out[] = $b[$i];
        $i = $i + 1;
    }
    return $out;
}

# A resource name that could break out of the PDF /Font or /XObject dictionary
# must be rejected (injection guard), for both fonts and images.
func testLoadFontRejectsInjectingName() {
    def threw as bool init false;
    try {
        loadFont("Evil>> /OpenAction << /S /JavaScript >>", ttfBytes());
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

func testLoadImageRejectsInjectingName() {
    def threw as bool init false;
    try {
        loadImage("A B", rgbPng()); # a space is not a legal resource name
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testResourceNameAcceptsLettersDigits() {
    # a legal letters-then-digits name is accepted (no false positive)
    def lf as LoadedFont init loadFont("Body2", ttfBytes());
    testing.assertEqual($lf.name, "Body2");
    def img as Image init loadImage("Logo1", rgbPng());
    testing.assertEqual($img.name, "Logo1");
}

func testLoadFontRejectsCff() {
    def threw as bool init false;
    try {
        loadFont("X", encoding.fromText("base64", CFF));
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

# --- images ---------------------------------------------------------

func testBeHelpers() {
    def b as bytes;
    $b[] = 0x12;
    $b[] = 0x34;
    $b[] = 0x56;
    $b[] = 0x78;
    testing.assertEqual(beU16($b, 0), 0x1234);
    testing.assertEqual(beU16($b, 2), 0x5678);
    testing.assertEqual(beU32($b, 0), 0x12345678);
}

# An opaque RGB PNG embeds via a FlateDecode predictor: no pixel decode, /Predictor 15.
func testLoadImagePngRgb() {
    def img as Image init loadImage("Rgb", rgbPng());
    testing.assertEqual($img.width, 8);
    testing.assertEqual($img.height, 6);
    testing.assertEqual($img.colorSpace, "/DeviceRGB");
    testing.assertEqual($img.filter, "FlateDecode");
    testing.assertEqual($img.predictor, 15);
    testing.assertEqual($img.colors, 3);
    testing.assertEqual($img.bits, 8);
    testing.assertTrue(not $img.hasSmask);
}

# An RGBA PNG is decoded, split into a colour stream and an alpha soft mask.
func testLoadImagePngRgba() {
    def img as Image init loadImage("Rgba", rgbaPng());
    testing.assertEqual($img.width, 8);
    testing.assertEqual($img.height, 6);
    testing.assertEqual($img.colorSpace, "/DeviceRGB");
    testing.assertEqual($img.predictor, 0); # decoded, no predictor
    testing.assertTrue($img.hasSmask);
    testing.assertTrue(len($img.smask) > 0);
}

# A JPEG embeds as-is via DCTDecode.
func testLoadImageJpeg() {
    def img as Image init loadImage("Jpg", jpgImg());
    testing.assertEqual($img.width, 8);
    testing.assertEqual($img.height, 6);
    testing.assertEqual($img.colorSpace, "/DeviceRGB");
    testing.assertEqual($img.filter, "DCTDecode");
    testing.assertTrue(not $img.hasSmask);
}

func testLoadImageRejectsGarbage() {
    def threw as bool init false;
    def junk as bytes;
    def i as int init 0;
    while ($i < 20) {
        $junk[] = 0x41;
        $i = $i + 1;
    }
    try {
        loadImage("bad", $junk);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

# A glyph id past 0xFFFF cannot be a 2-byte Identity-H code; hexGid must reject
# it, not silently truncate to the low 16 bits.
func testHexGidRejectsOverflow() {
    def threw as bool init false;
    try {
        hexGid(0x10000);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

# A PNG whose chunk length runs past the buffer (truncated / hostile) is a clean
# pdf error, not a raw index-out-of-range abort.
func testLoadImageRejectsTruncated() {
    def threw as bool init false;
    try {
        loadImage("T", bytesSlice(rgbPng(), 0, 40));
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

func testDrawImageContent() {
    def img as Image init loadImage("Rgb", rgbPng());
    def p as Page init drawImage(page(200, 200), $img, 50, 700, 128, 96);
    testing.assertEqual($p.content, "q\n128 0 0 96 50 700 cm\n/Rgb Do\nQ\n");
}

# A rendered document with images carries image XObjects: an opaque predictor
# image, a soft-masked image, and a DCTDecode image, all listed in /XObject.
func testImageObjects() {
    def doc as Document init document();
    $doc = addImage($doc, loadImage("Rgb", rgbPng()));
    $doc = addImage($doc, loadImage("Rgba", rgbaPng()));
    $doc = addImage($doc, loadImage("Jpg", jpgImg()));
    def p as Page init drawImage(page(300, 300), loadImage("Rgb", rgbPng()), 10, 10, 80, 60);
    $doc = addPage($doc, $p);
    def txt as string init pdfText(render($doc));
    testing.assertTrue(strings.contains($txt, "/Subtype /Image"));
    testing.assertTrue(strings.contains($txt, "/Filter /DCTDecode"));
    testing.assertTrue(strings.contains($txt, "/SMask"));
    testing.assertTrue(strings.contains($txt, "/Predictor 15"));
    testing.assertTrue(strings.contains($txt, "/XObject << /Rgb"));
}

# --- text layout ----------------------------------------------------

func testMeasureEm() {
    testing.assertEqual(measureEm("Helvetica", "AV"), 1334); # 667 + 667
    testing.assertEqual(measureEm("Helvetica", " "), 278);
    testing.assertEqual(measureEm("Times-Roman", "A"), 722);
    testing.assertEqual(measureEm("Courier", "WWWW"), 2400); # monospaced 600
    testing.assertEqual(measureEm("Helvetica-Oblique", "AV"), 1334); # shares Helvetica
}

func testMeasureText() {
    testing.assertEqual(measureText("Helvetica", 12, "AV"), (1334 * 12) / 1000);
    testing.assertEqual(measureText("Courier", 10, "WWWW"), 24.0);
}

func testMeasureRejects() {
    def threw1 as bool init false;
    try {
        measureText("Arial", 12, "x");
    } catch (e) {
        $threw1 = true;
    }
    testing.assertTrue($threw1); # unknown font
    def threw2 as bool init false;
    try {
        measureText("Symbol", 12, "x");
    } catch (e) {
        $threw2 = true;
    }
    testing.assertTrue($threw2); # symbol font, no metrics
}

func testWrapText() {
    def lines as list of string init wrapText("Helvetica", 12, "aaa bbb ccc ddd eee fff", 60);
    testing.assertTrue(len($lines) >= 2);
    for (def l in $lines) {
        testing.assertTrue(measureText("Helvetica", 12, $l) <= 60);
    }
}

func testWrapHardNewline() {
    def lines as list of string init wrapText("Courier", 10, "one\ntwo\n\nfour", 500);
    testing.assertEqual(len($lines), 4); # one / two / blank / four
    testing.assertEqual($lines[0], "one");
    testing.assertEqual($lines[2], "");
    testing.assertEqual($lines[3], "four");
}

func testWrapCollapsesSpaces() {
    def lines as list of string init wrapText("Courier", 10, "a    b", 500);
    testing.assertEqual(len($lines), 1);
    testing.assertEqual($lines[0], "a b");
}

func testPackOverflow() {
    # a word wider than the column is hard-folded so no piece runs off the page
    def lines as list of string init wrapText("Helvetica", 12, "supercalifragilistic short", 20);
    testing.assertTrue(len($lines) > 2);
    def joined as string init strings.join($lines, "");
    testing.assertEqual($joined, "supercalifragilisticshort");
    for (def ln in $lines) {
        testing.assertTrue(len($ln) > 0);
        testing.assertTrue(measureText("Helvetica", 12, $ln) <= convert.toFloat(20));
    }
}

func testFoldLineFitsStaysWhole() {
    # a line that already fits is returned as a single piece, unchanged
    def pieces as list of string init foldLine("Helvetica", 12, "small", 200);
    testing.assertEqual(len($pieces), 1);
    testing.assertEqual($pieces[0], "small");
}

func testFoldLineBreaksAtSeam() {
    # a slash-joined identifier folds at a seam and loses nothing
    def pieces as list of string init foldLine("Courier", 10, "one/two/three/four/five/six", 40);
    testing.assertTrue(len($pieces) > 1);
    testing.assertEqual(strings.join($pieces, ""), "one/two/three/four/five/six");
    for (def p in $pieces) {
        testing.assertTrue(measureText("Courier", 10, $p) <= convert.toFloat(40));
    }
}

func testFoldLineHardCutNoSeam() {
    # a seamless token still folds (mid-token) rather than overflow
    def pieces as list of string init foldLine("Courier", 10, "aaaaaaaaaaaaaaaaaaaaaaaa", 40);
    testing.assertTrue(len($pieces) > 1);
    testing.assertEqual(strings.join($pieces, ""), "aaaaaaaaaaaaaaaaaaaaaaaa");
}

# arrowStr builds U+2190 (LEFTWARDS ARROW, not in WinAnsi) from its UTF-8 bytes,
# so the test needs no non-ASCII glyph in the source.
func arrowStr() {
    def b as bytes;
    $b[] = 0xE2;
    $b[] = 0x86;
    $b[] = 0x90;
    return encoding.decode("utf-8", $b);
}

func testToWinAnsiClean() {
    # a WinAnsi-clean string is returned unchanged
    testing.assertEqual(toWinAnsi("plain ASCII text", "?"), "plain ASCII text");
}

func testToWinAnsiReplace() {
    # an un-encodable arrow becomes the replacement
    testing.assertEqual(toWinAnsi("a" + arrowStr() + "b", "?"), "a?b");
}

func testToWinAnsiSkip() {
    # an empty replacement drops the un-encodable character
    testing.assertEqual(toWinAnsi("a" + arrowStr() + "b", ""), "ab");
}

func testAlignStart() {
    testing.assertEqual(alignStart(50, 300, 100.0, "left"), 50);
    testing.assertEqual(alignStart(50, 300, 100.0, "right"), 250); # 50 + (300 - 100)
    testing.assertEqual(alignStart(50, 300, 100.0, "center"), 150); # 50 + (300 - 100) / 2
}

func testTextBlockJustify() {
    def t as string init "the quick brown fox jumps over lazy dogs while the sun sets slowly";
    def j as Page init textBlock(page(400, 300), 50, 250, 150, "Helvetica", 12, 16, $t, "justify");
    def l as Page init textBlock(page(400, 300), 50, 250, 150, "Helvetica", 12, 16, $t, "left");
    testing.assertTrue(strings.contains($j.content, "Tj"));
    # justify places each word of a non-last line separately, so it emits more ops
    testing.assertTrue(len($j.content) > len($l.content));
}

func testTextBlockUnknownAlign() {
    def threw as bool init false;
    try {
        textBlock(page(400, 300), 0, 0, 100, "Helvetica", 12, 14, "hi", "middle");
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "pdf");
    }
    testing.assertTrue($threw);
}

func testMeasureTextUnicode() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def w as float init measureTextUnicode($lf, 20, "AB");
    testing.assertTrue($w > 0.0);
    # additive: width("AB") == width("A") + width("B")
    testing.assertEqual($w, measureTextUnicode($lf, 20, "A") + measureTextUnicode($lf, 20, "B"));
}

use convert;

func testRenderIsDeterministic() {
    # Same document renders to identical bytes (no timestamps): test-friendly.
    def doc as Document init info(document(), "Title", "Stable");
    $doc = addPage($doc, text(page(612, 792), 72, 720, "Helvetica", 12, "hi"));
    def a as bytes init render($doc);
    def b as bytes init render($doc);
    testing.assertEqual(len($a), len($b));
    def i as int init 0;
    while ($i < len($a)) {
        testing.assertEqual($a[$i], $b[$i]);
        $i = $i + 1;
    }
}

# --- outline / bookmarks ---
use binary;
use os;
use math;

func pdfContains(b as bytes, s as string) {
    return binary.contains($b, encoding.encode("utf-8", $s));
}

func testBookmarkOutlineTree() {
    def doc as Document init document();
    $doc = addPage($doc, page(612, 792));
    $doc = addPage($doc, page(612, 792));
    $doc = bookmark($doc, 0, 700, "A", 1);
    $doc = bookmark($doc, 0, 500, "B", 2);
    $doc = bookmark($doc, 1, 700, "C", 1);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains($out, "/Type /Outlines"));
    testing.assertTrue(pdfContains($out, "/PageMode /UseOutlines"));
    testing.assertTrue(pdfContains($out, "/Title (A)"));
    testing.assertTrue(pdfContains($out, "/Title (B)"));
    testing.assertTrue(pdfContains($out, "/Title (C)"));
    testing.assertTrue(pdfContains($out, "/Count 3"));
}

# bookmark / addFont / addImage update their parameter, not a copy of the document; the
# caller's document stays as it was (value semantics).
func testBookmarkLeavesTheCallersDocument() {
    def doc as Document init addPage(document(), page(612, 792));
    def marked as Document init bookmark($doc, 0, 700, "A", 1);
    testing.assertEqual(len($doc.outline), 0);
    testing.assertEqual(len($marked.outline), 1);
}

func testBookmarkEscapesParens() {
    def doc as Document init addPage(document(), page(612, 792));
    $doc = bookmark($doc, 0, 700, "a (b) c", 1);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains($out, "/Title (a \\(b\\) c)"));
}

# A literal `(...)` string carries no encoding, so a viewer reads it as
# PDFDocEncoding and raw UTF-8 in it becomes mojibake - a German bookmark read
# `FA1/4r` rather than `Fur` with an umlaut. Anything but ASCII goes out as
# UTF-16BE with a BOM, which is what the format says and what every viewer
# reads. The escape below is `Fur` with a u-umlaut.
func testBookmarkNonAsciiIsUtfSixteen() {
    def doc as Document init addPage(document(), page(612, 792));
    $doc = bookmark($doc, 0, 700, "F\u00fcr", 1);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains($out, "/Title <feff004600fc0072>"));
    testing.assertFalse(pdfContains($out, "F\u00fcr"));
}

# The BOM form is per string, not per document: an ASCII title beside a
# non-ASCII one stays a readable literal.
func testBookmarkAsciiStaysALiteral() {
    def doc as Document init addPage(document(), page(612, 792));
    $doc = bookmark($doc, 0, 700, "Intro", 1);
    $doc = bookmark($doc, 0, 500, "\u00dcbersicht", 2);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains($out, "/Title (Intro)"));
    testing.assertTrue(pdfContains($out, "/Title <feff00dc00620065007200730069006300680074>"));
}

# Beyond the BMP: an emoji in a heading is a surrogate pair, not a dropped
# character.
func testBookmarkOutsideTheBasicPlane() {
    def doc as Document init addPage(document(), page(612, 792));
    $doc = bookmark($doc, 0, 700, "a\U0001F600b", 1);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains($out, "/Title <feff0061d83dde000062>"));
}

func testNoOutlineWithoutBookmarks() {
    def out as bytes init render(addPage(document(), page(612, 792)));
    testing.assertFalse(pdfContains($out, "/Outlines"));
}

# Every link of a nested outline: siblings chain through /Prev and /Next,
# a parent names its first and last child, and /Count is the number of
# descendants. Entries 1..6 get objects 9..14 (two pages at 3-6, no fonts, the
# info dictionary at 7, the /Outlines root at 8).
func testBookmarkOutlineLinks() {
    def doc as Document init addPage(document(), page(612, 792));
    $doc = addPage($doc, page(612, 792));
    $doc = bookmark($doc, 0, 700, "A", 1);
    $doc = bookmark($doc, 0, 600, "A1", 2);
    $doc = bookmark($doc, 0, 500, "A1x", 3);
    $doc = bookmark($doc, 1, 700, "A2", 2);
    $doc = bookmark($doc, 1, 600, "B", 1);
    $doc = bookmark($doc, 1, 500, "C", 1);
    def out as bytes init render($doc);
    testing.assertTrue(pdfContains(
        $out,
        "8 0 obj\n<< /Type /Outlines /First 9 0 R /Last 14 0 R /Count 6 >>"));
    testing.assertTrue(pdfContains(
        $out,
        "/Title (A) /Parent 8 0 R /Next 13 0 R /First 10 0 R /Last 12 0 R /Count 3 "));
    testing.assertTrue(pdfContains(
        $out,
        "/Title (A1) /Parent 9 0 R /Next 12 0 R /First 11 0 R /Last 11 0 R /Count 1 "));
    testing.assertTrue(pdfContains($out, "/Title (A1x) /Parent 10 0 R /Dest"));
    testing.assertTrue(pdfContains($out, "/Title (A2) /Parent 9 0 R /Prev 10 0 R /Dest [5 0 R"));
    testing.assertTrue(pdfContains($out, "/Title (B) /Parent 8 0 R /Prev 9 0 R /Next 14 0 R "));
    testing.assertTrue(pdfContains($out, "/Title (C) /Parent 8 0 R /Prev 13 0 R /Dest"));
}

# A destination page that does not exist is the caller's mistake: a negative
# index throws at once, one past the last page when the document is rendered
# (pages may still be added after the bookmark), instead of being clamped.
func bookmarkNegativePage() {
    return bookmark(addPage(document(), page(612, 792)), -1, 700, "x", 1);
}
func renderBookmarkPastLastPage() {
    return render(bookmark(addPage(document(), page(612, 792)), 1, 700, "x", 1));
}
func testBookmarkRejectsMissingPage() {
    testing.assertThrows("bookmarkNegativePage", "pdf");
    testing.assertThrows("renderBookmarkPastLastPage", "pdf");
    # a bookmark added before its page is fine once the page exists
    def doc as Document init bookmark(addPage(document(), page(612, 792)), 1, 700, "x", 1);
    def out as bytes init render(addPage($doc, page(612, 792)));
    testing.assertTrue(pdfContains($out, "/Title (x)"));
}

func testBookmarkRejectsBadLevel() {
    def threw as bool init false;
    try {
        bookmark(document(), 0, 0, "x", 0);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

# --- operand validation ---

# Operands outside their range would be written into the content stream as is
# (a 0 x -10 MediaBox, a colour component of 1.18), and a non-positive wrap
# width split every word or character onto a line of its own: all throw "pdf".
func zeroPage() {
    return page(0, 100);
}
func negativePage() {
    return page(100, -10);
}
func colorAbove() {
    return color(page(200, 200), 256, 0, 0);
}
func colorBelow() {
    return color(page(200, 200), 0, -1, 0);
}
func drawColorAbove() {
    return draw(page(200, 200), [DrawOp.Color{red: 0, green: 0, blue: 1000}]);
}
func wrapZeroWidth() {
    return wrapText("Helvetica", 10, "hello world", 0);
}
func wrapUnicodeNegativeWidth() {
    return wrapTextUnicode(loadFont("F", ttfBytes()), 10, "AB", -5);
}
func foldZeroWidth() {
    return foldLine("Helvetica", 10, "hello", 0);
}
func blockZeroWidth() {
    return textBlock(page(200, 200), 10, 190, 0, "Helvetica", 10, 12, "hello", "left");
}
func blockUnicodeZeroWidth() {
    return textBlockUnicode(
        page(200, 200),
        10,
        190,
        0,
        loadFont("F", ttfBytes()),
        10,
        12,
        "AB",
        "left");
}
func testOperandsOutOfRangeThrow() {
    testing.assertThrows("zeroPage", "pdf");
    testing.assertThrows("negativePage", "pdf");
    testing.assertThrows("colorAbove", "pdf");
    testing.assertThrows("colorBelow", "pdf");
    testing.assertThrows("drawColorAbove", "pdf");
    testing.assertThrows("wrapZeroWidth", "pdf");
    testing.assertThrows("wrapUnicodeNegativeWidth", "pdf");
    testing.assertThrows("foldZeroWidth", "pdf");
    testing.assertThrows("blockZeroWidth", "pdf");
    testing.assertThrows("blockUnicodeZeroWidth", "pdf");
    # the bounds themselves are accepted
    def p as Page init color(page(1, 1), 0, 255, 0);
    testing.assertTrue(strings.contains($p.content, "0 1 0 rg"));
    testing.assertEqual(len(wrapText("Helvetica", 10, "hello world", 1)), 10);
}

# --- running headers / footers -------------------------------------

func testPageLabelDefaults() {
    def l as PageLabel init pageLabel();
    testing.assertEqual($l.font, "Helvetica");
    testing.assertEqual($l.size, 9);
    testing.assertEqual($l.margin, 36);
    testing.assertEqual($l.border, false);
    testing.assertEqual($l.left, "");
}

func testSubstPagePlaceholders() {
    testing.assertEqual(substPage("page %page%/%pages%", 13, 108), "page 13/108");
    testing.assertEqual(substPage("%page%/%pages%", 1, 3), "1/3");
    # a slot with no placeholder is unchanged; a stray percent survives
    testing.assertEqual(substPage("sample.pdf", 5, 9), "sample.pdf");
    testing.assertEqual(substPage("50% done", 1, 2), "50% done");
}

func testPageCountAccessors() {
    def d as Document init document();
    testing.assertEqual(getTotalPages($d), 0);
    testing.assertEqual(getCurrentPageNr($d), 1);
    $d = addPage($d, page(200, 200));
    testing.assertEqual(getTotalPages($d), 1);
    testing.assertEqual(getCurrentPageNr($d), 2);
}

func testDrawLabelPlacesAlignedText() {
    def f as PageLabel init pageLabel();
    $f.left = "sample.pdf";
    $f.center = "page %page%/%pages%";
    $f.right = "(c) 2026 J Team";
    def pg as Page init drawLabel(page(612, 792), $f, 13, 108, false, []);
    testing.assertTrue(strings.contains($pg.content, "sample.pdf"));
    testing.assertTrue(strings.contains($pg.content, "page 13/108"));
    # the parens of "(c)" are PDF-escaped in the content stream
    testing.assertTrue(strings.contains($pg.content, "2026 J Team"));
    # the label font is registered so render lists it in the page resources
    testing.assertTrue(lists.contains($pg.fonts, "Helvetica"));
}

func testDrawLabelBorderAddsStroke() {
    def f as PageLabel init pageLabel();
    $f.center = "x";
    def plain as Page init drawLabel(page(612, 792), $f, 1, 1, false, []);
    $f.border = true;
    def ruled as Page init drawLabel(page(612, 792), $f, 1, 1, false, []);
    testing.assertTrue(len($ruled.content) > len($plain.content));
    testing.assertTrue(strings.contains($ruled.content, " l\nS\n"));
}

func testRenderWithFooterAndHeader() {
    def d as Document init document();
    $d = addPage($d, text(page(612, 792), 72, 700, "Helvetica", 12, "body one"));
    $d = addPage($d, text(page(612, 792), 72, 700, "Helvetica", 12, "body two"));
    def f as PageLabel init pageLabel();
    $f.left = "sample.pdf";
    $f.right = "%page%/%pages%";
    $f.border = true;
    def plain as bytes init render($d);
    def withF as bytes init render(setFooter($d, $f));
    testing.assertTrue(pdfContains($withF, "%PDF"));
    testing.assertTrue(len($withF) > len($plain));
    # the original document is unchanged (render works on a copy)
    testing.assertFalse($d.footerOn);
}

func testSetFooterFlags() {
    def d as Document init document();
    testing.assertFalse($d.footerOn);
    testing.assertFalse($d.headerOn);
    def f as PageLabel init pageLabel();
    $f.center = "%page%";
    $d = setFooter($d, $f);
    testing.assertTrue($d.footerOn);
    testing.assertFalse($d.headerOn);
    $d = setHeader($d, $f);
    testing.assertTrue($d.headerOn);
}

# --- link annotations (/Annots /Link /URI) -------------------------

func testLinkAnnotationRenders() {
    def pg as Page init text(page(612, 792), 72, 700, "Helvetica", 12, "site");
    $pg = link($pg, 72, 696, 40, 14, "https://example.com/x");
    testing.assertEqual(len($pg.annots), 1);
    def out as bytes init render(addPage(document(), $pg));
    testing.assertTrue(pdfContains($out, "/Subtype /Link"));
    testing.assertTrue(pdfContains($out, "/S /URI"));
    testing.assertTrue(pdfContains($out, "/URI (https://example.com/x)"));
    # rect is lower-left (x,y) to upper-right (x+w, y+h)
    testing.assertTrue(pdfContains($out, "/Rect [72 696 112 710]"));
}

# The name tree's keys sort as the bytes of the names: a name before every
# name it is a prefix of ("fn-1" before "fn-10"), as ISO 32000 requires.
func testDestTreeSortsByBytes() {
    def ds as list of NamedDest init [
        NamedDest{name: "fn-10", page: 0, y: 1},
        NamedDest{name: "fn-1", page: 0, y: 2},
        NamedDest{name: "b", page: 0, y: 3},
        NamedDest{name: "fn-2", page: 0, y: 4}
    ];
    testing.assertEqual(
        destTree($ds, [5]),
        "<< /Names [<62> [5 0 R /XYZ null 3 null] <666e2d31> [5 0 R /XYZ null 2 null] " +
            "<666e2d3130> [5 0 R /XYZ null 1 null] <666e2d32> [5 0 R /XYZ null 4 null]] >>");
}

# --- marked content balance -----------------------------------------------

# An EMC with nothing open, or a page left with a sequence open, would be a
# malformed content stream: endTag, draw's EndTag and render refuse them.
func endTagNothingOpen() {
    return endTag(page(100, 100));
}
func endTagOnceTooOften() {
    return endTag(endTag(beginArtifact(page(100, 100))));
}
func drawEndTagNothingOpen() {
    return draw(page(100, 100), [DrawOp.BeginArtifact, DrawOp.EndTag, DrawOp.EndTag]);
}
func renderTagLeftOpen() {
    return render(addPage(document(), beginTag(page(100, 100), "P", 0)));
}
func renderDrawnTagLeftOpen() {
    return render(addPage(document(), draw(page(100, 100), [DrawOp.BeginTag{tag: "P", mcid: 0}])));
}
func testMarkedContentBalance() {
    testing.assertThrows("endTagNothingOpen", "pdf");
    testing.assertThrows("endTagOnceTooOften", "pdf");
    testing.assertThrows("drawEndTagNothingOpen", "pdf");
    testing.assertThrows("renderTagLeftOpen", "pdf");
    testing.assertThrows("renderDrawnTagLeftOpen", "pdf");
    def pg as Page init endTag(beginTag(beginArtifact(page(100, 100)), "P", 0));
    testing.assertEqual($pg.openTags, 1);
    $pg = draw(endTag($pg), [DrawOp.BeginTag{tag: "P", mcid: 1}, DrawOp.EndTag]);
    testing.assertEqual($pg.openTags, 0);
    testing.assertTrue(len(render(addPage(document(), $pg))) > 0);
}

func testNoAnnotsWithoutLinks() {
    def out as bytes init render(addPage(
        document(),
        text(page(612, 792), 72, 700, "Helvetica", 12, "x")));
    testing.assertFalse(pdfContains($out, "/Annots"));
}

func testLinkUriIsEscaped() {
    # PDF-special characters in a URI are escaped inside the string literal
    def pg as Page init link(page(200, 200), 0, 0, 50, 12, "https://x/a(b)c");
    def out as bytes init render(addPage(document(), $pg));
    testing.assertTrue(pdfContains($out, "/URI (https://x/a\\(b\\)c)"));
}

func testFooterSlotBecomesLink() {
    def d as Document init document();
    $d = addPage($d, text(page(612, 792), 72, 700, "Helvetica", 12, "body"));
    def f as PageLabel init pageLabel();
    $f.right = "example.com";
    $f.rightUri = "https://example.com";
    def out as bytes init render(setFooter($d, $f));
    testing.assertTrue(pdfContains($out, "/Subtype /Link"));
    testing.assertTrue(pdfContains($out, "/URI (https://example.com)"));
    # a slot without a URI adds no annotation
    def d2 as Document init document();
    $d2 = addPage($d2, text(page(612, 792), 72, 700, "Helvetica", 12, "body"));
    def f2 as PageLabel init pageLabel();
    $f2.right = "example.com";
    testing.assertFalse(pdfContains(render(setFooter($d2, $f2)), "/Annots"));
}

# PERFORMANCE: addPage copies the whole document (every prior page's content
# streams) per call, so building an N-page document with addPage in a loop is
# O(N^2). addPages attaches a batch in one copy; this builds a large document
# promptly (the loop here would be the quadratic the audit flagged) and produces
# the same page count as the one-by-one form.
func testAddPagesBatch() {
    def pgs as list of Page init [];
    def i as int init 0;
    while ($i < 300) {
        $pgs[] = text(page(612, 792), 72, 720, "Helvetica", 12, "x");
        $i = $i + 1;
    }
    def doc as Document init addPages(document(), $pgs);
    testing.assertEqual(len($doc.pages), 300);
    # equivalence with the single-page form
    def a as Document init addPages(document(), [page(612, 792), page(612, 792)]);
    def b as Document init addPage(addPage(document(), page(612, 792)), page(612, 792));
    testing.assertEqual(len($a.pages), len($b.pages));
}

# ROBUSTNESS: a malformed image (a truncated JPEG, an oversized-dimension PNG)
# fails with the module's own kind "pdf", not the raw kind "runtime" of a
# bytes-index / integer-overflow fault deep in parseJpeg / parsePng, so a caller
# dispatching on e.kind catches it.
func loadTruncatedJpeg() {
    def jp as bytes;
    def jbytes as list of int init [
        0xFF,
        0xD8,
        0xFF,
        0xE0,
        0x00,
        0x08,
        0x41,
        0x41,
        0x41,
        0x41,
        0xFF,
        0xC0,
        0x00
    ];
    for (def x in $jbytes) {
        $jp[] = $x;
    }
    return loadImage("img", $jp);
}
func loadOversizedPng() {
    def pn as bytes;
    def pbytes as list of int init [
        0x89,
        0x50,
        0x4E,
        0x47,
        0x0D,
        0x0A,
        0x1A,
        0x0A,
        0x00,
        0x00,
        0x00,
        0x0D,
        0x49,
        0x48,
        0x44,
        0x52,
        0xFF,
        0xFF,
        0xFF,
        0xFF,
        0xFF,
        0xFF,
        0xFF,
        0xFF,
        0x08,
        0x06,
        0x00,
        0x00,
        0x00,
        0x00,
        0x00,
        0x00,
        0x00
    ];
    for (def x in $pbytes) {
        $pn[] = $x;
    }
    return loadImage("img", $pn);
}
func testMalformedImageKindPdf() {
    testing.assertThrows("loadTruncatedJpeg", "pdf");
    testing.assertThrows("loadOversizedPng", "pdf");
}

# Text a standard-14 font cannot encode is the caller's input, so every path
# that draws or measures it throws the module's kind "pdf" (not encoding's
# "runtime") and names the first such character.
func drawOutsideWinAnsi() {
    return text(page(595, 842), 10, 10, "Helvetica", 10, "ab\u0144");
}
func batchOutsideWinAnsi() {
    return draw(
        page(595, 842),
        [DrawOp.Text{x: 10, y: 10, font: "Helvetica", size: 10, str: "\u2192"}]);
}
func measureOutsideWinAnsi() {
    return measureText("Courier", 10, "x\u2192");
}
func wrapOutsideWinAnsi() {
    return wrapText("Helvetica", 10, "one two \u2192", 40);
}
func foldOutsideWinAnsi() {
    return foldLine("Helvetica", 10, "\u2192\u2192\u2192", 5);
}
func footerOutsideWinAnsi() {
    def label as PageLabel init pageLabel();
    $label.left = "\u0144";
    return render(setFooter(addPage(document(), page(595, 842)), $label));
}
func testOutsideWinAnsiKindPdf() {
    testing.assertThrows("drawOutsideWinAnsi", "pdf");
    testing.assertThrows("batchOutsideWinAnsi", "pdf");
    testing.assertThrows("measureOutsideWinAnsi", "pdf");
    testing.assertThrows("wrapOutsideWinAnsi", "pdf");
    testing.assertThrows("foldOutsideWinAnsi", "pdf");
    testing.assertThrows("footerOutsideWinAnsi", "pdf");
    def message as string init "";
    try {
        drawOutsideWinAnsi();
    } catch (e) {
        $message = $e.message;
    }
    testing.assertContains($message, "U+0144");
    # Windows-1252 text outside Latin-1 still draws and measures.
    testing.assertTrue(measureText("Helvetica", 10, "Gr\u00fc\u00dfe \u20ac") > 0.0);
}

# pngChunk builds one PNG chunk (big-endian length, type, data, a zero CRC - the
# reader does not check it).
func pngChunk(kind as string, data as bytes) {
    def out as bytes;
    def n as int init len($data);
    for (def shift in [24, 16, 8, 0]) {
        $out[] = ($n >> $shift) & 0xff;
    }
    def body as bytes init binary.concat(encoding.encode("utf-8", $kind), $data);
    return binary.concat(binary.concat($out, $body), crc.compute("crc32", $body));
}

# rgbaPngOf builds an 8-bit RGBA PNG whose IHDR claims `w` x `h` pixels and whose
# IDAT inflates to `rawLen` bytes, whatever the dimensions imply.
func rgbaPngOf(w as int, h as int, rawLen as int) {
    def ihdr as bytes;
    for (def v in [$w, $h]) {
        for (def shift in [24, 16, 8, 0]) {
            $ihdr[] = ($v >> $shift) & 0xff;
        }
    }
    for (def b in [8, 6, 0, 0, 0]) { # depth 8, colour type 6 (RGBA), no interlace
        $ihdr[] = $b;
    }
    def sig as bytes;
    for (def b in [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]) {
        $sig[] = $b;
    }
    def idat as bytes init compress.pack(
        "zlib",
        binary.make($rawLen, 0),
        compress.PackOptions{level: "best"});
    def head as bytes init binary.concat($sig, pngChunk("IHDR", $ihdr));
    def body as bytes init binary.concat(
        pngChunk("IDAT", $idat),
        pngChunk("IEND", binary.make(0, 0)));
    return binary.concat($head, $body);
}

# The alpha path decodes no more pixel data than the dimensions imply, so a
# crafted PNG (1 x 1 declared, megabytes of zlib-packed zeros) fails fast with
# kind "pdf" instead of expanding first; the exact size still loads.
func testLoadImagePngCapsInflation() {
    def img as Image init loadImage("Ok", rgbaPngOf(2, 2, 2 * (2 * 4 + 1)));
    testing.assertEqual($img.width, 2);
    def msg as string init "";
    def bomb as bytes init rgbaPngOf(1, 1, 8388608);
    def t0 as time.Time init time.now();
    try {
        loadImage("Bomb", $bomb);
    } catch (e) {
        testing.assertEqual($e.kind, "pdf");
        $msg = $e.message;
    }
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(1000));
    testing.assertContains($msg, "too much pixel data");
    try {
        loadImage("Empty", rgbaPngOf(0, 1, 1));
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertTrue(strings.contains($msg, "zero width or height"));
}

# --- images-library fallback and imageFrom ---------------------------------

# Fixtures the direct PNG paths cannot embed (made with ImageMagick, -strip):
# a 3x3 red Adam7-interlaced RGB PNG, a 2x2 16-bit RGBA PNG (blue, half
# transparent), and a 2x1 RGB PNG whose tRNS colour key makes its green pixels
# transparent.
def const INTERLACEDPNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAMAAAADCAIAAAGuTRJ+AAAAHElEQVQI1" +
    "0XHoQEAAAgDIPT/n7dgsIEgTHBcXwpt8gUAmgbzmQAAAABJRU5ErkJggg==";
def const ALPHA16PNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACEAYAAAAiJtFnAAAAFklEQVQI12Nk" +
    "YGBg+P+/gQEGmBjQAABGrQKC7H9nFgAAAABJRU5ErkJggg==";
def const TRNSPNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAIAAAABCAIAAAB7QOjdAAAABnRSTlMAAAD/AAD" +
    "QPjN8AAAAD0lEQVQI12Nk+M/AwMAAAAUJAQFKZFTsAAAAAElFTkSuQmCC";

# An interlaced PNG is decoded by the images library and embedded as RGB pixels;
# it is opaque, so it carries no soft mask.
func testLoadImageInterlacedPng() {
    def img as Image init loadImage("Il", encoding.fromText("base64", INTERLACEDPNG));
    testing.assertEqual($img.width, 3);
    testing.assertEqual($img.height, 3);
    testing.assertEqual($img.colorSpace, "/DeviceRGB");
    testing.assertEqual($img.predictor, 0);
    testing.assertTrue(not $img.hasSmask);
    def rgb as bytes init compress.unpack("zlib", $img.data);
    testing.assertEqual(len($rgb), 27);
    testing.assertEqual([$rgb[0], $rgb[1], $rgb[2]], [255, 0, 0]);
}

# 16-bit alpha comes down to 8 bits per channel, with the alpha as a soft mask.
func testLoadImage16BitAlphaPng() {
    def img as Image init loadImage("A16", encoding.fromText("base64", ALPHA16PNG));
    testing.assertEqual($img.bits, 8);
    testing.assertTrue($img.hasSmask);
    def alpha as bytes init compress.unpack("zlib", $img.smask);
    testing.assertEqual(len($alpha), 4);
    testing.assertEqual($alpha[0], 128);
}

# A tRNS colour key becomes a soft mask instead of being dropped.
func testLoadImageTrnsPng() {
    def img as Image init loadImage("Key", encoding.fromText("base64", TRNSPNG));
    testing.assertTrue($img.hasSmask);
    testing.assertEqual(compress.unpack("zlib", $img.smask)[0], 0);
}

# A GIF embeds its first frame.
func testLoadImageGif() {
    def gif as bytes init images.encode("gif", images.create(5, 4, images.rgb(255, 255, 255)));
    def img as Image init loadImage("Gif", $gif);
    testing.assertEqual($img.width, 5);
    testing.assertEqual($img.height, 4);
    testing.assertEqual($img.filter, "FlateDecode");
    testing.assertTrue(not $img.hasSmask);
}

func loadBadGif() {
    # a GIF that declares a 1 x 1 screen and then ends: malformed, not large
    def junk as bytes init encoding.encode("utf-8", "GIF89a");
    for (def b in [1, 0, 1, 0, 0x80, 0, 0]) {
        $junk[] = $b;
    }
    return loadImage("Bad", $junk);
}

func loadHugeGif() {
    # a 1x1 GIF whose logical screen claims 60000 x 60000 pixels
    def gif as bytes init images.encode("gif", images.create(1, 1));
    for (def i in [6, 8]) {
        $gif[$i] = 0x60;
        $gif[$i + 1] = 0xea;
    }
    return loadImage("Huge", $gif);
}

# A broken fallback image keeps the module's own error kind; an oversized one
# is a reached cap, and the generic kind "limit" passes through unchanged.
func testLoadImageFallbackErrorKinds() {
    testing.assertThrows("loadBadGif", "pdf");
    testing.assertThrows("loadHugeGif", "limit");
}

# imageFrom embeds an images.Image directly: RGB pixels row by row, and a soft
# mask only when a pixel is translucent.
func testImageFrom() {
    def solid as Image init imageFrom("Solid", images.create(2, 1, images.rgb(10, 20, 30)));
    testing.assertEqual($solid.name, "Solid");
    testing.assertEqual($solid.width, 2);
    testing.assertTrue(not $solid.hasSmask);
    testing.assertEqual(
        compress.unpack("zlib", $solid.data),
        compress.unpack(
            "zlib",
            imageFrom("Same", images.create(2, 1, images.rgb(10, 20, 30))).data));
    def rgb as bytes init compress.unpack("zlib", $solid.data);
    testing.assertEqual([$rgb[3], $rgb[4], $rgb[5]], [10, 20, 30]);

    def shade as images.Color init images.Color{r: 0, g: 0, b: 0, a: 64};
    def faded as Image init imageFrom("Faded", images.create(2, 2, $shade));
    testing.assertTrue($faded.hasSmask);
    testing.assertEqual(compress.unpack("zlib", $faded.smask)[3], 64);

    def doc as Document init addImage(document(), $faded);
    $doc = addPage($doc, drawImage(page(200, 200), $faded, 10, 10, 50, 50));
    def out as string init pdfText(render($doc));
    testing.assertTrue(strings.contains($out, "/SMask"));
}

func imageFromBadName() {
    return imageFrom("not ok", images.create(1, 1));
}

func testImageFromRejectsBadName() {
    testing.assertThrows("imageFromBadName", "pdf");
}

# --- bounded header walks --------------------------------------------------

# pngWith builds an 8-bit RGB PNG of 256 x 256 whose body is these chunks.
func pngWith(chunks as list of bytes) {
    def sig as bytes;
    for (def b in [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]) {
        $sig[] = $b;
    }
    def ihdr as bytes;
    for (def b in [0, 0, 1, 0, 0, 0, 1, 0, 8, 2, 0, 0, 0]) {
        $ihdr[] = $b;
    }
    def parts as list of bytes init [$sig, pngChunk("IHDR", $ihdr)];
    for (def c in $chunks) {
        $parts[] = $c;
    }
    $parts[] = pngChunk("IEND", binary.make(0, 0));
    return binary.join($parts);
}

# loadError is the message loadImage fails with, checking it fails fast and
# as a reached cap: a flood is the generic kind "limit", not "pdf".
func loadError(data as bytes) {
    def t0 as time.Time init time.now();
    def msg as string init "";
    try {
        loadImage("Flood", $data);
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        $msg = $e.message;
    }
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(1000));
    return $msg;
}

# A flood of segments or chunks fails at a bound instead of being walked.
func testHeaderFloodsAreRefused() {
    def jpeg as list of bytes init [binary.make(2, 0xFF)];
    $jpeg[0][1] = 0xD8;
    def app0 as bytes init binary.make(4, 0);
    $app0[0] = 0xFF;
    $app0[1] = 0xE0;
    $app0[3] = 2;
    for (def i in 0..5000) {
        $jpeg[] = $app0;
    }
    testing.assertContains(loadError(binary.join($jpeg)), "more than 4096 JPEG markers");
    def text as bytes init pngChunk("tEXt", binary.make(0, 0));
    def texts as list of bytes init [];
    for (def i in 0..5000) {
        $texts[] = $text;
    }
    testing.assertContains(
        loadError(pngWith($texts)),
        "more than 4096 PNG chunks without image data");
    def empty as bytes init pngChunk("IDAT", binary.make(0, 0));
    def empties as list of bytes init [];
    for (def i in 0..5000) {
        $empties[] = $empty;
    }
    testing.assertContains(
        loadError(pngWith($empties)),
        "more than 4096 PNG chunks without image data");
    def tiny as bytes init pngChunk("IDAT", binary.make(1, 0));
    def tinies as list of bytes init [];
    for (def i in 0..5000) {
        $tinies[] = $tiny;
    }
    testing.assertContains(loadError(pngWith($tinies)), "too many small chunks");
    # many image-data chunks of a real size are fine: 1024 x 512 black pixels
    # as stored deflate blocks, in 5000 chunks of about 315 bytes
    def z as bytes init storedZlibZeros(512 * (1024 * 3 + 1));
    def parts as list of bytes init [];
    def at as int init 0;
    def step as int init len($z) // 5000 + 1;
    while ($at < len($z)) {
        def end as int init math.min($at + $step, len($z));
        $parts[] = pngChunk("IDAT", $z[$at..$end]);
        $at = $end;
    }
    testing.assertTrue(len($parts) > 4096);
    def img as Image init loadImage("Split", pngOf(1024, 512, 2, 8, $parts));
    testing.assertEqual($img.data, $z);
}

# storedZlibZeros is a zlib stream of `n` zero bytes in stored (uncompressed)
# deflate blocks. Its Adler-32 is n << 16 | 1 (mod 65521): the zeros leave the
# low sum at 1 and add 1 to the high sum per byte.
func storedZlibZeros(n as int) {
    def parts as list of bytes init [binary.fromUint("be", 0x7801, 2)];
    def left as int init $n;
    while ($left > 0 or len($parts) == 1) {
        def k as int init math.min($left, 65535);
        def hdr as bytes init binary.make(5, 0);
        if ($k == $left) {
            $hdr[0] = 1;
        }
        $hdr = binary.setUint("le", $hdr, 1, $k, 2);
        $hdr = binary.setUint("le", $hdr, 3, $k ^ 0xffff, 2);
        $parts[] = $hdr;
        $parts[] = binary.make($k, 0);
        $left = $left - $k;
    }
    $parts[] = binary.fromUint("be", (($n % 65521) << 16) | 1, 4);
    return binary.join($parts);
}

# pngOf builds a PNG of the given header fields whose body is these chunks.
func pngOf(w as int, h as int, colorType as int, bitDepth as int, chunks as list of bytes) {
    def sig as bytes;
    for (def b in [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]) {
        $sig[] = $b;
    }
    def ihdr as bytes init binary.make(13, 0);
    $ihdr = binary.setUint("be", $ihdr, 0, $w, 4);
    $ihdr = binary.setUint("be", $ihdr, 4, $h, 4);
    $ihdr[8] = $bitDepth;
    $ihdr[9] = $colorType;
    def parts as list of bytes init [$sig, pngChunk("IHDR", $ihdr)];
    for (def c in $chunks) {
        $parts[] = $c;
    }
    $parts[] = pngChunk("IEND", binary.make(0, 0));
    return binary.join($parts);
}

# --- batch forms and pre-mapped glyphs ---

# bookmarks appends a whole outline at once: the same entries, in order, as one
# bookmark call each.
func testBookmarksBatch() {
    def entries as list of OutlineEntry init [
        OutlineEntry{title: "A", page: 0, y: 700, level: 1},
        OutlineEntry{title: "B", page: 0, y: 500, level: 2},
        OutlineEntry{title: "C", page: 1, y: 700, level: 1}
    ];
    def base as Document init addPages(document(), [page(612, 792), page(612, 792)]);
    def one as Document init $base;
    for (def e in $entries) {
        $one = bookmark($one, $e.page, $e.y, $e.title, $e.level);
    }
    def batch as Document init bookmarks($base, $entries);
    testing.assertEqual($batch.outline, $one.outline);
    testing.assertEqual(render($batch), render($one));
    testing.assertEqual(len($base.outline), 0);
}

func bookmarksBadLevel() {
    return bookmarks(document(), [OutlineEntry{title: "x", page: 0, y: 0, level: 0}]);
}

func bookmarksBadPage() {
    return bookmarks(document(), [OutlineEntry{title: "x", page: -1, y: 0, level: 1}]);
}

func testBookmarksBatchChecksEveryEntry() {
    testing.assertThrows("bookmarksBadLevel", "pdf");
    testing.assertThrows("bookmarksBadPage", "pdf");
}

# addImages / addFonts register a list in order, as the one-at-a-time calls do.
func testAddImagesAndFontsBatch() {
    def a as Image init loadImage("A", encoding.fromText("base64", RGBPNG));
    def b as Image init loadImage("B", encoding.fromText("base64", RGBPNG));
    def one as Document init addImage(addImage(document(), $a), $b);
    testing.assertEqual(addImages(document(), [$a, $b]).images, $one.images);
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def lg as LoadedFont init loadFont("Head", ttfBytes());
    def fonts as Document init addFonts(document(), [$lf, $lg]);
    testing.assertEqual(len($fonts.embedded), 2);
    testing.assertEqual($fonts.embedded[1].name, "Head");
}

# textGlyphs draws glyph ids the caller mapped itself: the same bytes and glyph
# records as textUnicode for the same glyphs, without handing over the font.
func testTextGlyphsMatchesTextUnicode() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def viaFont as Page init textUnicode(page(400, 200), 40, 150, $lf, 24, "ABC");
    def viaIds as Page init textGlyphs(
        page(400, 200),
        40,
        150,
        "Body",
        24,
        [1, 2, 3],
        [65, 66, 67]);
    testing.assertEqual($viaIds, $viaFont);
    def op as DrawOp init DrawOp.Glyphs{
        x: 40,
        y: 150,
        font: "Body",
        size: 24,
        gids: [1, 2, 3],
        cps: [65, 66, 67]
    };
    testing.assertEqual(draw(page(400, 200), [$op]), $viaFont);
    def doc as Document init addPage(addFont(document(), $lf), $viaIds);
    testing.assertTrue(pdfContains(render($doc), "/ToUnicode"));
}

func glyphsBadName() {
    return textGlyphs(page(100, 100), 0, 0, "X>> /OpenAction", 10, [1], [65]);
}

func glyphsMismatch() {
    return textGlyphs(page(100, 100), 0, 0, "Body", 10, [1, 2], [65]);
}

func glyphsOutOfRange() {
    return draw(
        page(100, 100),
        [DrawOp.Glyphs{x: 0, y: 0, font: "Body", size: 10, gids: [70000], cps: [65]}]);
}

func testTextGlyphsChecksItsInput() {
    testing.assertThrows("glyphsBadName", "pdf");
    testing.assertThrows("glyphsMismatch", "pdf");
    testing.assertThrows("glyphsOutOfRange", "pdf");
}

# A repeated glyph is recorded once per page by textGlyphs / Glyphs ops; the
# rendered document is the same bytes as textUnicode's, which records each one.
func testTextGlyphsRecordsAGlyphOnce() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def viaFont as Page init textUnicode(page(400, 200), 40, 150, $lf, 24, "ABAB");
    def viaIds as Page init textGlyphs(
        page(400, 200),
        40,
        150,
        "Body",
        24,
        [1, 2, 1, 2],
        [65, 66, 65, 66]);
    $viaIds = draw(
        $viaIds,
        [DrawOp.Glyphs{x: 40, y: 100, font: "Body", size: 24, gids: [2, 3], cps: [66, 67]}]);
    $viaFont = textUnicode($viaFont, 40, 100, $lf, 24, "BC");
    testing.assertEqual(len($viaIds.glyphUses), 3);
    testing.assertEqual($viaIds.content, $viaFont.content);
    def a as Document init addPage(addFont(document(), $lf), $viaIds);
    def b as Document init addPage(addFont(document(), $lf), $viaFont);
    testing.assertEqual(render($a), render($b));
}

# The page keeps the set of the glyphs it records, so a Glyphs op neither
# rebuilds it from every record nor records a glyph a textUnicode drew already.
func testPageKeepsItsGlyphSet() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def pg as Page init textUnicode(page(400, 200), 40, 150, $lf, 24, "AB");
    testing.assertEqual(lists.sort(maps.keys($pg.glyphSeen)), ["Body 1", "Body 2"]);
    for (def y in [100, 80, 60]) {
        $pg = draw(
            $pg,
            [DrawOp.Glyphs{x: 40, y: $y, font: "Body", size: 24, gids: [2, 3], cps: [66, 67]}]);
    }
    $pg = textGlyphs($pg, 40, 40, "Body", 24, [3, 1], [67, 65]);
    testing.assertEqual(len($pg.glyphUses), 3);
    testing.assertEqual($pg.glyphUses[2].gid, 3);
    testing.assertEqual(len($pg.glyphSeen), 3);
}

# An embedded font named like a standard-14 font, or two embedded fonts under
# one name, wrote two entries under one key in the page's /Font dictionary.
func renderTwoBodies() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    render(addFonts(
        addPage(document(), textUnicode(page(100, 100), 1, 1, $lf, 9, "A")),
        [$lf, $lf]));
}
func renderEmbeddedCourier() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    $lf.name = "Courier";
    def pg as Page init text(page(100, 100), 1, 1, "Courier", 9, "a");
    render(addFont(addPage(document(), $pg), $lf));
}
func testEmbeddedFontNamesAreUnique() {
    testing.assertThrowsArgs("loadFont", ["Courier", ttfBytes()], "pdf");
    testing.assertThrows("renderTwoBodies", "pdf");
    testing.assertThrows("renderEmbeddedCourier", "pdf");
}

# A non-Latin URI threw at render (the WinAnsi text escape), and "é" went out
# as one Latin-1 byte; a URI is written as percent-encoded UTF-8.
func testLinkUriIsPercentEncoded() {
    def pg as Page init link(page(100, 100), 0, 0, 10, 10, "https://例え.jp/é x?(a)");
    def out as string init encoding.decode("iso-8859-1", render(addPage(document(), $pg)));
    testing.assertContains($out, "/URI (https://%E4%BE%8B%E3%81%88.jp/%C3%A9%20x?\\(a\\))");
    # an ASCII URI, percent escapes included, is written as it is
    $pg = link(page(100, 100), 0, 0, 10, 10, "https://a.example/%C3%A9");
    $out = encoding.decode("iso-8859-1", render(addPage(document(), $pg)));
    testing.assertContains($out, "/URI (https://a.example/%C3%A9)");
}

# textBlock left a word wider than the column whole (running off the page), so
# the block was shorter than the len(wrapText(...)) * leading its docs promise.
func testTextBlockFoldsLongWord() {
    def s as string init "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx yy";
    testing.assertEqual(len(wrapText("Helvetica", 10, $s, 40)), 5);
    def pg as Page init textBlock(page(200, 200), 0, 100, 40, "Helvetica", 10, 12, $s, "left");
    testing.assertContains($pg.content, "0 100 Td\n(xxxxxxxx) Tj");
    testing.assertContains($pg.content, "0 52 Td\n(yy) Tj");
}

# blockMillis is the fastest of three justified layouts of `n` repeats of a
# sentence, in milliseconds: with the base-14 font, or with `lf` when
# `unicode` is set.
func blockMillis(n as int, unicode as bool, lf as LoadedFont) as int {
    def best as int init -1;
    for (def r in 0..3) {
        def t0 as time.Time init time.now();
        if ($unicode) {
            def pg as Page init textBlockUnicode(
                page(612, 792),
                50,
                750,
                500,
                $lf,
                10,
                12,
                strings.replicate("ABC CBA AB BA ", $n),
                "justify");
            # each distinct glyph is recorded once: A, B, C and the space
            testing.assertEqual(len($pg.glyphUses), 4);
        } else {
            def pg as Page init textBlock(
                page(612, 792),
                50,
                750,
                500,
                "Helvetica",
                10,
                12,
                strings.replicate("lorem ipsum dolor sit amet ", $n),
                "justify");
            testing.assertContains($pg.content, "(amet) Tj");
        }
        def ms as int init time.milliseconds(time.sub(time.now(), $t0));
        if ($best < 0 or $ms < $best) {
            $best = $ms;
        }
    }
    return $best;
}

# A justified textBlock drew each word with its own text() call, copying the
# growing content stream per word (quadratic: 2 s for 8000 words), and
# textBlockUnicode measured each word with two whole-font copies. Four times
# the text takes about four times as long (sixteen if quadratic). Timing is
# noisy on a loaded machine: up to three attempts, one within the bound
# passes; a quadratic cost fails all three.
func testJustifiedTextBlockIsLinear() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    for (def unicode in [false, true]) {
        def tries as list of string init [];
        while (len($tries) < 3) {
            def small as int init blockMillis(400, $unicode, $lf);
            def big as int init blockMillis(1600, $unicode, $lf);
            if ($big < 8 * $small + 100) {
                break;
            }
            $tries[] = "400 in {$small} ms, 1600 in {$big} ms";
        }
        testing.assertEqual(
            "unicode {$unicode}: {$tries} within bound: {len($tries) < 3}",
            "unicode {$unicode}: {$tries} within bound: true");
    }
}

# renderImageWith renders a page drawing a 2x2 image whose `field` was set to
# `v` after imageFrom built it.
func renderImageWith(field as string, v as string) {
    def img as Image init imageFrom("Logo", images.create(2, 2, images.rgb(1, 2, 3)));
    if ($field == "name") {
        $img.name = $v;
    }
    if ($field == "colorSpace") {
        $img.colorSpace = $v;
    }
    if ($field == "filter") {
        $img.filter = $v;
    }
    if ($field == "decode") {
        $img.decode = $v;
    }
    def pg as Page init drawImage(page(100, 100), $img, 0, 0, 10, 10);
    render(addImage(addPage(document(), $pg), $img));
}
func renderPageFont(name as string) {
    def pg as Page init page(100, 100);
    $pg.fonts = [$name];
    render(addPage(document(), $pg));
}
func renderEmbeddedNamed(name as string) {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    $lf.name = $name;
    render(addFont(addPage(document(), page(100, 100)), $lf));
}
func renderTwoLogos() {
    def img as Image init imageFrom("Logo", images.create(2, 2, images.rgb(1, 2, 3)));
    render(addImages(addPage(document(), page(100, 100)), [$img, $img]));
}
# Fields loadImage / loadFont checked could be edited afterwards and were
# written into the PDF's dictionaries as they were: a name could close the
# /XObject dictionary and add an /OpenAction running JavaScript.
func testRenderChecksResourceFields() {
    def evil as string init "X 1 0 R >> >> /OpenAction << /S /JavaScript /JS (app.alert(1)) >>" +
        " /Y << /Z";
    testing.assertThrowsArgs("renderImageWith", ["name", $evil], "pdf");
    testing.assertThrowsArgs(
        "renderImageWith",
        ["colorSpace", "/DeviceRGB /OpenAction 9 0 R"],
        "pdf");
    testing.assertThrowsArgs(
        "renderImageWith",
        ["colorSpace", "[/Indexed /DeviceRGB 0 <00>]"],
        "pdf");
    testing.assertThrowsArgs("renderImageWith", ["filter", "FlateDecode /OpenAction 9 0 R"], "pdf");
    testing.assertThrowsArgs("renderImageWith", ["decode", " /OpenAction 9 0 R"], "pdf");
    testing.assertThrowsArgs("renderPageFont", ["Helvetica /OpenAction 9 0 R"], "pdf");
    testing.assertThrowsArgs("renderEmbeddedNamed", ["B >> /OpenAction 9 0 R"], "pdf");
    testing.assertThrows("renderTwoLogos", "pdf");
    # the values the builders write still render
    renderImageWith("colorSpace", "[/Indexed /DeviceRGB 1 <000000ffffff>]");
    renderImageWith("decode", " /Decode [1 0 1 0 1 0 1 0]");
    renderImageWith("filter", "DCTDecode");
}

func loadPngOf(w as int, h as int, colorType as int, bitDepth as int, idat as bytes) {
    loadImage("P", pngOf($w, $h, $colorType, $bitDepth, [pngChunk("IDAT", $idat)]));
}
# A PNG whose image data is embedded without decoding was taken with any bit
# depth, IDAT bytes that are not zlib or hold the wrong number of rows, and any
# size, past the pixel cap images.decode holds every other image to.
func testPngPassthroughIsChecked() {
    def rows as bytes init compress.pack("zlib", binary.make(4 * (4 * 3 + 1), 0));
    def img as Image init loadImage("P", pngOf(4, 4, 2, 8, [pngChunk("IDAT", $rows)]));
    testing.assertEqual($img.width, 4);
    testing.assertThrowsArgs("loadPngOf", [4, 4, 2, 3, $rows], "pdf");
    testing.assertThrowsArgs("loadPngOf", [4, 4, 3, 16, $rows], "pdf");
    testing.assertThrowsArgs(
        "loadPngOf",
        [4, 4, 2, 8, encoding.encode("utf-8", "not zlib")],
        "pdf");
    testing.assertThrowsArgs(
        "loadPngOf",
        [4, 4, 2, 8, compress.pack("zlib", binary.make(10, 0))],
        "pdf");
    testing.assertThrowsArgs("loadPngOf", [4, 5, 2, 8, $rows], "pdf");
    testing.assertThrowsArgs("loadPngOf", [40000, 40000, 2, 8, $rows], "limit");
}

# Text holding `(`, `)`, `\` or a character outside ASCII was escaped one byte
# at a time in the interpreter (0.9 s for this 500 KB line); it is escaped with
# whole-string replaces, to the same bytes.
func testEscapeStringIsFast() {
    testing.assertEqual(escapeString("a(b)\\c é\r\n\t€"), "a\\(b\\)\\\\c \\351\\r\\n\\011\\200");
    def s as string init strings.replicate("Row (1) on page \\2 café ", 20000);
    # Up to three attempts (timing is noisy on a loaded machine); escaping a
    # byte at a time fails all three.
    def tries as list of string init [];
    while (len($tries) < 3) {
        def t0 as time.Time init time.now();
        def pg as Page init text(page(10, 10), 1, 1, "Helvetica", 9, $s);
        def ms as int init time.milliseconds(time.sub(time.now(), $t0));
        testing.assertContains($pg.content, "(Row \\(1\\) on page \\\\2 caf\\351 Row");
        if ($ms < timeBudget(300)) {
            break;
        }
        $tries[] = "{$ms} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}

# --- JPEG headers --------------------------------------------------------

# jpegOf loads a JPEG given as the hex between its SOI and EOI markers.
func jpegOf(hex as string) {
    return loadImage("J", encoding.fromText("hex", "ffd8" + $hex + "ffd9"));
}

# JSOF is an RGB frame header of 200 x 100 without its first marker byte, JSOS a
# scan header.
def const JSOF as string init "c0001108006400c803012200021101031101";
def const JSOS as string init "ffda0002";

# A fill byte before a marker made the parser step over the marker: an Exif
# thumbnail's own frame header was then taken for the image's.
func testJpegFillBytes() {
    def exif as string init "e1001c45786966000000ffd8ffc0000b08000a0014010111000000ffd9";
    for (def fill in ["ff", "ffff", "ffffff", "ffffffff"]) {
        for (def lead in ["", $fill + $exif]) {
            def img as Image init jpegOf($lead + $fill + JSOF + JSOS);
            testing.assertEqual(
                [$img.width, $img.height, $img.bits, $img.colors],
                [200, 100, 8, 3]);
        }
    }
}

# Only the frames DCTDecode shows are taken, whole and with a scan after them.
func testJpegFrameIsChecked() {
    def rest as string init "0011" + "08006400c803012200021101031101";
    for (def sof in ["c0", "c1", "c2"]) {
        testing.assertEqual(jpegOf("ff" + $sof + $rest + JSOS).width, 200);
    }
    for (def sof in ["c3", "c5", "c9", "cf"]) {
        testing.assertThrowsArgs("jpegOf", ["ff" + $sof + $rest + JSOS], "pdf");
    }
    def frames as list of string init [
        "ffc0001100006400c803012200021101031101", # 0 bits
        "ffc000110c006400c803012200021101031101", # 12 bits
        "ffc0000e08006400c803012200021101", # one component short
        "ffc0000208006400c8"
    ];
    for (def f in $frames) {
        testing.assertThrowsArgs("jpegOf", [$f + JSOS], "pdf");
    }
    testing.assertThrowsArgs("jpegOf", ["ff" + JSOF], "pdf"); # no scan
    testing.assertThrowsArgs("jpegOf", ["ff" + JSOF + "ff" + JSOF + JSOS], "pdf");
    testing.assertThrowsArgs("jpegOf", ["ff" + JSOF + "ffc400ff00"], "pdf"); # cut segment
}

# --- what a page draws must be in the document -----------------------------

func renderUnregisteredFont() {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    return render(addPage(document(), textUnicode(page(100, 100), 1, 1, $lf, 9, "A")));
}
func renderUnregisteredImage(viaDraw as bool) {
    def img as Image init loadImage("Rgb", rgbPng());
    def pg as Page init page(100, 100);
    if ($viaDraw) {
        $pg = draw($pg, [DrawOp.Image{img: $img, x: 0, y: 0, width: 9, height: 9}]);
    } else {
        $pg = drawImage($pg, $img, 0, 0, 9, 9);
    }
    return render(addPage(document(), $pg));
}
func renderGlyph(gid as int) {
    def doc as Document init addFont(document(), loadFont("Body", ttfBytes()));
    return render(addPage($doc, textGlyphs(page(100, 100), 1, 1, "Body", 9, [$gid], [65])));
}
func glyphFor(cp as int) {
    return textGlyphs(page(100, 100), 1, 1, "Body", 9, [1], [$cp]);
}
func testDrawnResourcesAreRegistered() {
    testing.assertThrows("renderUnregisteredFont", "pdf");
    testing.assertThrowsArgs("renderUnregisteredImage", [false], "pdf");
    testing.assertThrowsArgs("renderUnregisteredImage", [true], "pdf");
    testing.assertTrue(len(renderGlyph(3)) > 0);
    testing.assertThrowsArgs("renderGlyph", [4], "pdf"); # the font has glyphs 0 to 3
}
func testTextGlyphsChecksCodePoints() {
    for (def cp in [-1, 0xD800, 0xDFFF, 0x110000]) {
        testing.assertThrowsArgs("glyphFor", [$cp], "pdf");
    }
    testing.assertEqual(glyphFor(0x10FFFF).glyphUses[0].cp, 0x10FFFF);
}

# Every character a font lacks shares glyph 0, so all of them copied as the
# first one.
func testMissingGlyphHasNoText() {
    testing.assertFalse(strings.contains(
        buildToUnicode([0, 1], {0: 0x65E5, 1: 65}),
        "<0000> <65E5>"));
    testing.assertContains(
        buildToUnicode([0, 1], {0: 0x65E5, 1: 65}),
        "1 beginbfchar\n<0001> <0041>");
    testing.assertFalse(strings.contains(buildToUnicode([0], {0: 0x65E5}), "beginbfchar"));
}

# A font without a family name wrote an empty /BaseFont and /FontName.
func testNamelessFontUsesTheResourceName() {
    def b as bytes init ttfBytes();
    $b[595] = 0; # the name table's record count
    def lf as LoadedFont init loadFont("Body", $b);
    testing.assertEqual(font.name($lf.f), "");
    def pg as Page init textUnicode(page(100, 100), 1, 1, $lf, 9, "A");
    def out as string init pdfText(render(addFont(addPage(document(), $pg), $lf)));
    testing.assertContains($out, "/BaseFont /Body ");
    testing.assertContains($out, "/FontName /Body ");
}

# Each page listed every image, so the file grew as pages x images.
func testImagesAreListedOnce() {
    def img as Image init loadImage("Rgb", rgbPng());
    def imgs as list of Image init [];
    def pgs as list of Page init [];
    for (def i in 0..20) {
        $img.name = "Img{$i}";
        $imgs[] = $img;
        $pgs[] = drawImage(page(100, 100), $img, 0, 0, 9, 9);
    }
    def out as string init pdfText(render(addPages(addImages(document(), $imgs), $pgs)));
    testing.assertEqual(len(strings.split($out, "/Img7 ")), 3); # resource, drawing
    testing.assertEqual(len(strings.split($out, "/XObject ")), 41); # 20 pages, 20 images
}

func testHandWrittenContentKeepsItsImages() {
    def pg as Page init page(100, 100);
    $pg.content = "q 9 0 0 9 0 0 cm /Rgb Do Q\n";
    def doc as Document init addImage(document(), loadImage("Rgb", rgbPng()));
    testing.assertContains(pdfText(render(addPage($doc, $pg))), "/XObject << /Rgb ");
}

# --- claims ---------------------------------------------------------------

# claimed is a one-page PDF/UA document of one element of type `tag` with the ID
# `id`, drawing `str`; with `linked`, the element also claims a link annotation.
func claimed(tag as string, id as string, str as string, linked as bool) {
    def lf as LoadedFont init loadFont("Body", ttfBytes());
    def pg as Page init beginTag(page(100, 100), "P", 0);
    $pg = endTag(textUnicode($pg, 1, 1, $lf, 9, $str));
    def kids as list of StructKid init [StructKid{elem: 0, kind: "mcid", ref: 0, page: 0}];
    if ($linked) {
        $pg = link($pg, 0, 0, 9, 9, "https://a.example/");
        $kids[] = StructKid{elem: 0, kind: "annot", ref: 0, page: 0};
    }
    def doc as Document init addFont(addPage(document(), $pg), $lf);
    $doc = structure($doc, [StructElem{tag: $tag, alt: "", id: $id, lang: "", attrs: {}}], $kids);
    return render(conformance(setLang(info($doc, "Title", "x"), "en"), true, ""));
}
func noteIds(first as string, second as string) {
    checkNoteIds([
        StructElem{tag: "Note", alt: "", id: $first, lang: "", attrs: {}},
        StructElem{tag: "P", alt: "", id: $second, lang: "", attrs: {}}
    ]);
}
func testClaimsAreChecked() {
    testing.assertTrue(len(claimed("P", "", "ABC", false)) > 0);
    testing.assertThrowsArgs("claimed", ["P", "", "A?", false], "pdf"); # no glyph for "?"
    testing.assertTrue(len(claimed("Link", "", "ABC", true)) > 0);
    testing.assertThrowsArgs("claimed", ["P", "", "ABC", true], "pdf");
    testing.assertTrue(len(claimed("Note", "n1", "ABC", false)) > 0);
    testing.assertThrowsArgs("claimed", ["Note", "", "ABC", false], "pdf");
    noteIds("a", "b");
    testing.assertThrowsArgs("noteIds", ["a", "a"], "pdf");
}

# A PDF name cannot hold U+0000; Document.info is a plain map, so render checks too.
func infoKey(key as string) {
    info(document(), $key, "v");
}
func renderInfoKey(key as string) {
    def doc as Document init addPage(document(), page(100, 100));
    $doc.info[$key] = "v";
    return render($doc);
}
func testInfoKeyIsAName() {
    renderInfoKey("My Key");
    for (def bad in ["", "a\u0000b"]) {
        testing.assertThrowsArgs("infoKey", [$bad], "pdf");
        testing.assertThrowsArgs("renderInfoKey", [$bad], "pdf");
    }
}

# A run of zero-width characters is one line, folded in one pass.
func testFoldLineControlCharacters() {
    testing.assertEqual(measureText("Helvetica", 10, "\t"), 0.0);
    def run as string init strings.replicate("\t", 20000);
    testing.assertEqual(foldLine("Helvetica", 10, $run, 300), [$run]);
    testing.assertEqual(foldLine("Helvetica", 10, "aaa aaa", 20), ["aaa ", "aaa"]);
}
