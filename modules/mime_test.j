# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# mime_test.j - white-box tests for mime.j. Run with:
#
#     jennifer test modules/mime_test.j
#
# The overlay splices mime.j in front of this file, so the tests reach its
# private helpers (crlf, stripWS, wrapLines, findHeader, extractBoundary,
# typeOnly, splitHeaderLine, parseHeaders) by bare identifier as well as its
# exported surface.
use encoding;
use testing;
use time;
use meta;
use binary;
use os;
use convert;
use math;

# --- private text helpers (white-box) ---

func testCrlf() {
    testing.assertEqual(crlf("a\nb"), "a\r\nb");
    testing.assertEqual(crlf("a\r\nb"), "a\r\nb"); # already CRLF, no doubling
}

func testStripWS() {
    testing.assertEqual(stripWS("ab cd\r\nef"), "abcdef");
}

func testWrapLines() {
    def s as string init strings.replicate("x", 80);
    def w as string init wrapLines($s);
    # 76 x's, CRLF, then 4 more.
    testing.assertTrue(strings.startsWith($w, strings.replicate("x", 76) + "\r\n"));
    testing.assertTrue(strings.endsWith($w, "xxxx"));
}

func testFindHeaderCaseInsensitive() {
    def hs as list of Header init [];
    $hs[] = Header{name: "Content-Type", value: "text/plain"};
    testing.assertEqual(findHeader($hs, "content-type"), "text/plain");
    testing.assertEqual(findHeader($hs, "Missing"), "");
}

func testExtractBoundary() {
    testing.assertEqual(extractBoundary("multipart/mixed; boundary=\"abc\""), "abc");
    testing.assertEqual(extractBoundary("multipart/mixed; boundary=bare; x=1"), "bare");
    testing.assertEqual(extractBoundary("text/plain"), "");
}

func testTypeOnly() {
    testing.assertEqual(typeOnly("text/plain; charset=utf-8"), "text/plain");
    testing.assertEqual(typeOnly("text/html"), "text/html");
}

func testSplitHeaderLine() {
    def h as Header init splitHeaderLine("Subject:  Hi there ");
    testing.assertEqual($h.name, "Subject");
    testing.assertEqual($h.value, "Hi there");
}

func testParseHeadersUnfolds() {
    def hs as list of Header init parseHeaders(["Subject: a\r", "  continued\r", "To: b"]);
    testing.assertEqual(len($hs), 2);
    testing.assertEqual($hs[0].value, "a continued");
    testing.assertEqual($hs[1].name, "To");
}

# --- building + encoding (public) ---

func testTextAsciiUsesSevenBit() {
    def m as Part init text("text/plain", "plain");
    testing.assertEqual(headerValue($m, "Content-Transfer-Encoding"), "7bit");
    testing.assertEqual(
        encode($m),
        "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 7bit\r\n\r\nplain");
}

func testTextNonAsciiIsQuotedPrintable() {
    def m as Part init text("text/plain", "café");
    testing.assertEqual(headerValue($m, "Content-Transfer-Encoding"), "quoted-printable");
    testing.assertContains(encode($m), "caf=C3=A9");
}

func testAttachmentUsesBaseEncoding() {
    def a as Part init attachment("f.txt", "text/plain", "hello");
    testing.assertEqual(headerValue($a, "Content-Transfer-Encoding"), "base64");
    testing.assertContains(encode($a), "Content-Disposition: attachment; filename=\"f.txt\"");
    testing.assertContains(encode($a), "aGVsbG8="); # base64("hello")
}

func testWithHeaderReplaces() {
    def m as Part init text("text/plain", "x");
    def n as Part init withHeader($m, "Subject", "one");
    def nn as Part init withHeader($n, "subject", "two"); # case-insensitive replace
    testing.assertEqual(headerValue($nn, "Subject"), "two");
}

func testMultipartEncode() {
    def kids as list of Part init [];
    $kids[] = text("text/plain", "A");
    $kids[] = text("text/plain", "B");
    def mp as Part init multipartOf("mixed", $kids, "BX");
    testing.assertEqual(
        encode($mp),
        "Content-Type: multipart/mixed; boundary=\"BX\"\r\n\r\n" +
            "--BX\r\nContent-Type: text/plain; charset=utf-8\r\n" +
            "Content-Transfer-Encoding: 7bit\r\n\r\nA\r\n" +
            "--BX\r\nContent-Type: text/plain; charset=utf-8\r\n" +
            "Content-Transfer-Encoding: 7bit\r\n\r\nB\r\n" +
            "--BX--\r\n");
}

# --- parsing + round-trips (public) ---

func testParseLeaf() {
    def p as Part init parse("Subject: Hi\r\nContent-Type: text/plain\r\n\r\nbody text");
    testing.assertEqual(headerValue($p, "Subject"), "Hi");
    testing.assertEqual(contentType($p), "text/plain");
    testing.assertEqual(body($p), "body text");
}

func testRoundTripQuotedPrintable() {
    testing.assertEqual(body(parse(encode(text("text/plain", "café & résumé")))), "café & résumé");
}

func testRoundTripBaseEncoding() {
    testing.assertEqual(
        body(parse(encode(attachment("a.txt", "text/plain", "hi\nthere & more")))),
        "hi\nthere & more");
}

func testRoundTripMultipart() {
    def kids as list of Part init [];
    $kids[] = text("text/plain", "one");
    $kids[] = text("text/html", "<i>two</i>");
    def mp as Part init withHeader(multipartOf("alternative", $kids, "ZZ"), "Subject", "S");
    def back as Part init parse(encode($mp));
    testing.assertEqual(headerValue($back, "Subject"), "S");
    testing.assertEqual(contentType($back), "multipart/alternative");
    def kb as list of Part init parts($back);
    testing.assertEqual(len($kb), 2);
    testing.assertEqual(contentType($kb[0]), "text/plain");
    testing.assertEqual(body($kb[0]), "one");
    testing.assertEqual(body($kb[1]), "<i>two</i>");
}

# --- address formatting (public) ---

func testAddress() {
    testing.assertEqual(address("", "a@b.com"), "a@b.com");
    testing.assertEqual(address("Ada", "a@b.com"), "Ada <a@b.com>");
    testing.assertEqual(address("Ada, Countess", "a@b.com"), "\"Ada, Countess\" <a@b.com>");
}

# --- RFC 2047 encoded-words (public) ---

func testEncodeDecodeRoundTrip() {
    testing.assertEqual(decodeWord(encodeWord("café")), "café");
    testing.assertEqual(decodeWord(encodeWord("Grüße aus München")), "Grüße aus München");
    testing.assertEqual(decodeWord(encodeWord("ascii only")), "ascii only");
}

func testEncodeWordShape() {
    testing.assertTrue(strings.startsWith(encodeWord("ö"), "=?UTF-8?B?"));
    testing.assertTrue(strings.endsWith(encodeWord("ö"), "?="));
}

func testDecodeBWord() {
    testing.assertEqual(
        decodeWord("=?utf-8?B?V2lsbGtvbW1lbiBpbiBJbnN0YnJ1Y2s=?="),
        "Willkommen in Instbruck");
}

func testDecodeQWord() {
    testing.assertEqual(decodeWord("=?UTF-8?Q?caf=C3=A9?="), "café");
    testing.assertEqual(decodeWord("=?UTF-8?Q?a_b?="), "a b"); # "_" is a space
}

func testDecodeAdjacentWordsCollapseSpace() {
    def two as string init encodeWord("Hello") + " " + encodeWord("World");
    testing.assertEqual(decodeWord($two), "HelloWorld");
}

func testDecodeKeepsSurroundingText() {
    testing.assertEqual(decodeWord("Re: " + encodeWord("café") + " today"), "Re: café today");
}

func testDecodeNoEncodedWord() {
    testing.assertEqual(decodeWord("plain subject"), "plain subject");
}

func testDecodeBadWordLeftVerbatim() {
    # invalid base64 payload -> left as-is (RFC 2047 6.3: an encoded-word that
    # cannot be decoded is displayed as is)
    testing.assertEqual(decodeWord("=?UTF-8?B?!!!notb64!!!?="), "=?UTF-8?B?!!!notb64!!!?=");
}

func testEncodeAppliesToSubject() {
    def m as Part init withHeader(text("text/plain", "hi"), "Subject", "Grüße");
    def enc as string init encode($m);
    testing.assertContains($enc, "Subject: =?UTF-8?B?");
    testing.assertFalse(strings.contains($enc, "Grüße")); # raw form must not leak
}

func testSubjectRoundTripThroughParse() {
    def m as Part init withHeader(text("text/plain", "hi"), "Subject", "Grüße aus München");
    testing.assertEqual(headerValue(parse(encode($m)), "Subject"), "Grüße aus München");
}

func testAddressNameEncoded() {
    def v as string init address("Jörg Müller", "j@x.de");
    testing.assertTrue(strings.startsWith($v, "=?UTF-8?B?"));
    testing.assertTrue(strings.endsWith($v, " <j@x.de>"));
    # and it decodes back through a parsed From header
    def p as Part init parse("From: " + $v + "\r\n\r\n");
    testing.assertEqual(headerValue($p, "From"), "Jörg Müller <j@x.de>");
}

# A multi-address To/Cc/From with non-ASCII display names encodes each mailbox
# (rather than serializing the whole value as raw 8-bit).
func testMultiAddressEachEncoded() {
    def v as string init encodeAddressHeader("Jörg Müller <a@x.de>, José <b@y.es>");
    testing.assertContains($v, "<a@x.de>");
    testing.assertContains($v, "<b@y.es>");
    testing.assertContains($v, "=?UTF-8?B?");
    # No raw non-ASCII byte survives (both names were encoded).
    testing.assertFalse(strings.contains($v, "Jörg"));
    testing.assertFalse(strings.contains($v, "José"));
    # A comma inside a quoted display name is not a mailbox separator.
    def q as string init encodeAddressHeader("\"Müller, Jörg\" <a@x.de>");
    testing.assertContains($q, "<a@x.de>");
    testing.assertContains($q, "=?UTF-8?B?");
}

func testEncodeWordFoldsLong() {
    def long as string init strings.replicate("é", 60); # 120 bytes -> multiple words
    def e as string init encodeWord($long);
    testing.assertContains($e, "\r\n "); # folded
    testing.assertEqual(decodeWord($e), $long); # and reversible
}

# --- multipart bodies + attachments (public) ---

func testBinaryAttachmentRoundTrip() {
    # Bytes that are NOT valid UTF-8, so a text decode would have corrupted them.
    def raw as bytes;
    $raw[] = 0xff;
    $raw[] = 0x00;
    $raw[] = 0xC3;
    $raw[] = 0x28;
    $raw[] = 0x89;
    def att as Part init attachmentBytes("logo.png", "image/png", $raw);
    def msg as Part init multipartOf("mixed", [text("text/plain", "see attached"), $att], "B1");
    def back as Part init parse(encode($msg));

    testing.assertEqual(len(walk($back)), 2); # two leaves

    def atts as list of Part init attachments($back);
    testing.assertEqual(len($atts), 1);
    testing.assertEqual(filename($atts[0]), "logo.png");
    testing.assertEqual(contentType($atts[0]), "image/png");
    testing.assertTrue(isAttachment($atts[0]));
    # Byte-for-byte survival is the whole point of the bytes path.
    testing.assertEqual(encoding.toText("hex", data($atts[0])), encoding.toText("hex", $raw));

    def tbs as list of Part init textBodies($back);
    testing.assertEqual(len($tbs), 1);
    testing.assertEqual(body($tbs[0]), "see attached");
    testing.assertFalse(isAttachment($tbs[0]));
}

func testTextBodiesAlternative() {
    def kids as list of Part init [];
    $kids[] = text("text/plain", "plain view");
    $kids[] = text("text/html", "<p>html view</p>");
    def msg as Part init parse(encode(multipartOf("alternative", $kids, "B2")));
    testing.assertEqual(len(textBodies($msg)), 2); # both alternatives are readable bodies
    def html as list of Part init findParts($msg, "text/html");
    testing.assertEqual(len($html), 1);
    testing.assertEqual(body($html[0]), "<p>html view</p>");
    testing.assertEqual(len(attachments($msg)), 0); # nothing is an attachment here
}

func testWalkSingleText() {
    def p as Part init parse("Content-Type: text/plain\r\n\r\njust text");
    testing.assertEqual(len(walk($p)), 1); # a leaf walks to itself
    testing.assertEqual(len(attachments($p)), 0);
    testing.assertEqual(len(textBodies($p)), 1);
    testing.assertEqual(body($p), "just text");
    testing.assertEqual(encoding.decode("utf-8", data($p)), "just text");
}

func testFilenameNameFallback() {
    # No Content-Disposition; filename falls back to the Content-Type name= param,
    # and a name= alone still marks the part as an attachment.
    def p as Part init parse("Content-Type: image/png; name=\"pic.png\"\r\n" +
        "Content-Transfer-Encoding: base64\r\n\r\naGk=");
    testing.assertEqual(filename($p), "pic.png");
    testing.assertTrue(isAttachment($p));
    testing.assertEqual(disposition($p), "");
    testing.assertEqual(body($p), ""); # binary part: no text view
    testing.assertEqual(encoding.decode("utf-8", data($p)), "hi");
}

# --- charset on decode ------------------------------------------------

# A text body declaring a non-UTF-8 charset is decoded from that charset, not
# force-read as UTF-8 (which would have mangled the high bytes).
func testDecodeLatin1Body() {
    def p as Part init parse("Content-Type: text/plain; charset=iso-8859-1\r\n" +
        "Content-Transfer-Encoding: quoted-printable\r\n\r\ncaf=E9 r=E9sum=E9\r\n");
    testing.assertEqual(strings.trim(body($p)), "café résumé");
}

func testDecodeWindows1252Body() {
    # 0x92 is a right single quote in Windows-1252 (undefined in Latin-1).
    def p as Part init parse("Content-Type: text/plain; charset=windows-1252\r\n" +
        "Content-Transfer-Encoding: quoted-printable\r\n\r\nit=92s\r\n");
    testing.assertEqual(strings.trim(body($p)), "it’s");
}

func testDecodeDefaultCharsetIsUtf8() {
    def p as Part init parse("Content-Type: text/plain\r\n\r\nplain ascii");
    testing.assertEqual(body($p), "plain ascii");
}

# An unknown charset label must not crash parse; it falls back to UTF-8.
func testDecodeUnknownCharsetFallsBack() {
    def p as Part init parse("Content-Type: text/plain; charset=x-bogus-99\r\n\r\nhello");
    testing.assertEqual(body($p), "hello");
}

# --- RFC 2231 filenames (private helpers) -----------------------------

func testSplitParams() {
    def ps as list of Header init splitParams("attachment; filename=\"a.txt\"; size=10");
    testing.assertEqual(len($ps), 2); # the leading token is skipped
    testing.assertEqual($ps[0].name, "filename");
    testing.assertEqual($ps[0].value, "a.txt"); # unquoted
    testing.assertEqual($ps[1].name, "size");
    testing.assertEqual($ps[1].value, "10");
}

func testGetParamExactMatch() {
    # A substring scan would find "name=" inside "filename="; getParam must not.
    def h as string init "image/png; filename=\"disp.png\"; name=\"real.png\"";
    testing.assertEqual(getParam($h, "name"), "real.png");
    testing.assertEqual(getParam($h, "charset"), "");
}

func testPctRoundTrip() {
    testing.assertEqual(pctEncode("café.txt"), "caf%C3%A9.txt");
    testing.assertEqual(encoding.decode("utf-8", pctDecodeBytes("caf%C3%A9.txt")), "café.txt");
    testing.assertEqual(hexByte(0xE9), "E9");
}

func testStripExtPrefix() {
    def parts as list of string init stripExtPrefix("UTF-8'en'caf%C3%A9");
    testing.assertEqual($parts[0], "utf-8");
    testing.assertEqual($parts[1], "caf%C3%A9"); # language segment dropped
    # a value with no prefix comes back charset-less and untouched
    def bare as list of string init stripExtPrefix("plain.txt");
    testing.assertEqual($bare[0], "");
    testing.assertEqual($bare[1], "plain.txt");
}

# --- RFC 2231 filenames (decode) --------------------------------------

func testFilenameExtended() {
    def p as Part init parse("Content-Type: image/png\r\n" +
        "Content-Disposition: attachment; filename*=UTF-8''caf%C3%A9.txt\r\n\r\n");
    testing.assertEqual(filename($p), "café.txt");
    testing.assertTrue(isAttachment($p));
}

func testFilenameContinuedPlain() {
    def p as Part init parse("Content-Type: application/octet-stream\r\n" +
        "Content-Disposition: attachment; filename*0=\"a very long \"; " +
        "filename*1=\"name.dat\"\r\n\r\n");
    testing.assertEqual(filename($p), "a very long name.dat");
}

func testFilenameContinuedExtended() {
    def p as Part init parse("Content-Type: application/octet-stream\r\n" +
        "Content-Disposition: attachment; filename*0*=UTF-8''%E2%82%AC%20; " +
        "filename*1*=rates.txt\r\n\r\n");
    testing.assertEqual(filename($p), "€ rates.txt");
}

func testFilenamePrefersDisposition() {
    # filename in the disposition wins over a name= in the content type.
    def p as Part init parse("Content-Type: image/png; name=\"ct.png\"\r\n" +
        "Content-Disposition: attachment; filename=\"disp.png\"\r\n\r\n");
    testing.assertEqual(filename($p), "disp.png");
}

# --- RFC 2231 filenames (encode + round-trip) -------------------------

func testEncodeAsciiFilenameStaysQuoted() {
    def a as Part init attachment("plain.txt", "text/plain", "hi");
    testing.assertContains(encode($a), "Content-Disposition: attachment; filename=\"plain.txt\"");
}

func testEncodeNonAsciiFilenameIsExtended() {
    def raw as bytes;
    $raw[] = 1;
    $raw[] = 2;
    def a as Part init attachmentBytes("café.txt", "image/png", $raw);
    def enc as string init encode($a);
    testing.assertContains($enc, "filename*=UTF-8''caf%C3%A9.txt");
    testing.assertFalse(strings.contains($enc, "filename=")); # the plain form is not emitted
    def back as Part init parse($enc);
    testing.assertEqual(filename($back), "café.txt");
}

# A filename carrying a backslash or a quote survives the encode / parse round
# trip: encode escapes both (`\` -> `\\`, `"` -> `\"`) and parse's unquote
# reverses both (a plain `\"`-only unescape doubled the backslash).
func testAsciiFilenameEscapesRoundTrip() {
    def back as Part init parse(encode(attachment("a\\b\"c.txt", "text/plain", "hi")));
    testing.assertEqual(filename($back), "a\\b\"c.txt");
}

# A quoted filename holding both an escaped quote and a semicolon must not be
# split at that inner semicolon (the `;` is inside the quoted-string).
func testQuotedFilenameWithSemicolon() {
    def p as Part init parse("Content-Type: application/octet-stream\r\n" +
        "Content-Disposition: attachment; filename=\"a\\\";b.txt\"; size=1\r\n\r\n");
    testing.assertEqual(filename($p), "a\";b.txt");
}

# The extended form also decodes a non-UTF-8 charset (Latin-1 here).
func testFilenameExtendedLatin1() {
    def p as Part init parse("Content-Type: image/png\r\n" +
        "Content-Disposition: attachment; filename*=iso-8859-1'en'caf%E9.txt\r\n\r\n");
    testing.assertEqual(filename($p), "café.txt");
}

# mimeDepth walks the first-child chain to measure a parsed tree's nesting.
func mimeDepth(p as Part) {
    def d as int init 0;
    def cur as Part init $p;
    while (len($cur.parts) > 0) {
        $d = $d + 1;
        $cur = $cur.parts[0];
    }
    return $d;
}

# nested builds `n` properly closed multipart levels around one text leaf.
func nested(n as int) {
    def inner as string init "Content-Type: text/plain\r\n\r\nleaf\r\n";
    for (def i in 0..$n) {
        $inner = "Content-Type: multipart/mixed; boundary=\"b{$i}\"\r\n\r\n--b{$i}\r\n" +
            $inner + "\r\n--b{$i}--\r\n";
    }
    return $inner;
}
func parseTooDeep() {
    parse(nested(MAX_MIME_DEPTH + 1));
}
# LIMIT: nesting past MAX_MIME_DEPTH throws kind "limit" rather than keep the
# level at the cap as an opaque leaf, silently hiding every part below it. On
# jennifer-tiny the interpreter's caps (64 value levels, two per Part; a call
# depth of 400) stop the parse before the module's cap, so there the deepest
# message it holds, TINY_DEPTH levels, parses and the over-cap message is
# still kind "limit".
def const TINY_DEPTH as int init 30;
func testDepthCapThrowsLimit() {
    def deep as int init MAX_MIME_DEPTH;
    if (meta.BUILD == "tinygo") {
        $deep = TINY_DEPTH;
    }
    testing.assertEqual(mimeDepth(parse(nested($deep))), $deep);
    testing.assertThrows("parseTooDeep", "limit");
}

func parseUnclosedNest() {
    def chunks as list of string init [];
    for (def i in 0..50) {
        $chunks[] = "Content-Type: multipart/mixed; boundary=b{$i}\r\n\r\n--b{$i}";
    }
    parse(strings.join($chunks, "\r\n"));
}
func parseTruncatedMultipart() {
    parse("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n" +
        "Content-Type: text/plain\r\n\r\nhalf");
}
func parseNoMatchingBoundary() {
    parse("Content-Type: multipart/mixed; boundary=b\r\n\r\n--c\r\n\r\nx\r\n--c--\r\n");
}
func parseMultipartNoBoundary() {
    parse("Content-Type: multipart/mixed\r\n\r\n--b\r\n\r\nx\r\n--b--\r\n");
}
# STRICT: a multipart body that never reaches its close delimiter (truncated, or
# nested without ever closing) or a multipart type without a boundary cannot be
# read correctly: kind "mime". The truncated last part is never kept as if it
# were complete.
func testUnterminatedMultipartRejected() {
    testing.assertThrows("parseTruncatedMultipart", "mime");
    testing.assertThrows("parseUnclosedNest", "mime");
    testing.assertThrows("parseNoMatchingBoundary", "mime");
    testing.assertThrows("parseMultipartNoBoundary", "mime");
}

# The epilogue after the close delimiter is dropped, and a delimiter line may
# carry trailing whitespace (RFC 2046 transport padding).
func testMultipartEpilogueAndPadding() {
    def p as Part init parse("Content-Type: multipart/mixed; boundary=b\r\n\r\npre\r\n" +
        "--b  \r\nContent-Type: text/plain\r\n\r\none\r\n--b--\t\r\nepilogue\r\n--b\r\n");
    testing.assertEqual(len($p.parts), 1);
    testing.assertEqual(body($p.parts[0]), "one");
}

# A body part may have no header fields at all (RFC 2046 5.1): its first line is
# the blank separator, and it reads as a type-less text part.
func testBodyPartWithoutHeaders() {
    def p as Part init parse("Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
        "--b\r\n\r\nplain words\r\n--b--\r\n");
    testing.assertEqual(len($p.parts[0].headers), 0);
    testing.assertEqual(body($p.parts[0]), "plain words");
}

# BOUNDARY: `boundary` is matched as a whole parameter name, so an earlier
# `xboundary=` parameter is not taken for it.
func testBoundaryIsWholeParam() {
    testing.assertEqual(extractBoundary("multipart/mixed; xboundary=fake; boundary=real"), "real");
    def m as Part init parse("Content-Type: multipart/mixed; xboundary=fake; boundary=real\r\n" +
        "\r\n--real\r\nContent-Type: text/plain\r\n\r\nv\r\n--real--\r\n");
    testing.assertEqual($m.boundary, "real");
    testing.assertEqual(len($m.parts), 1);
}

func parseNoColon() {
    parse("Subject hello\r\nX: y\r\n\r\nbody");
}
func parseBadFieldName() {
    parse("Bad Name: x\r\n\r\nbody");
}
# STRICT: a header line without a colon, or with a field name holding a space,
# is not a header field: kind "mime" (not a header named after the whole
# line).
func testHeaderLineWithoutColonRejected() {
    testing.assertThrows("parseNoColon", "mime");
    testing.assertThrows("parseBadFieldName", "mime");
}

func parseBadBase64() {
    parse("Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n!!!bad!!!");
}
func parseBadQuotedPrintable() {
    parse("Content-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\na=ZZb");
}
# STRICT: a body that is not valid for its transfer encoding throws kind "mime"
# rather than fall back to the undecoded text as if it were the content. Base64
# split by spaces / tabs / line breaks and QP soft line breaks still decode.
func testBadTransferEncodingRejected() {
    testing.assertThrows("parseBadBase64", "mime");
    testing.assertThrows("parseBadQuotedPrintable", "mime");
    def b as Part init parse("Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n" +
        "\r\naGVs\r\n bG8=\t\r\n");
    testing.assertEqual(body($b), "hello");
    def q as Part init parse("Content-Type: text/plain\r\n" +
        "Content-Transfer-Encoding: quoted-printable\r\n\r\ncaf=C3=  \r\n=A9 =3D\r\n");
    testing.assertEqual(strings.trim(body($q)), "café =");
}

func parseInvalidUtf8() {
    # base64 of the bytes ff fe: not UTF-8.
    parse("Content-Type: text/plain; charset=utf-8\r\n" +
        "Content-Transfer-Encoding: base64\r\n\r\n//4=");
}
# STRICT: a text body that is not valid in its declared charset throws kind
# "mime" (it threw kind "runtime" from the UTF-8 decode). A charset with no codec
# whose bytes are not UTF-8 leaves body "" and keeps the exact bytes in data.
func testInvalidCharsetBody() {
    testing.assertThrows("parseInvalidUtf8", "mime");
    def p as Part init parse("Content-Type: text/plain; charset=shift_jis\r\n" +
        "Content-Transfer-Encoding: base64\r\n\r\ngqA=");
    testing.assertEqual(body($p), "");
    testing.assertEqual(len(data($p)), 2);
}

# LINEAR: an RFC 2231 filename of many continued segments is assembled from one
# index of the parameters; a scan of every parameter per segment took ~28 s for
# 4000 segments.
func testContinuedFilenameLinear() {
    def segs as list of string init [];
    for (def i in 0..4000) {
        $segs[] = "filename*{$i}=a";
    }
    def raw as string init "Content-Type: application/octet-stream\r\n" +
        "Content-Disposition: attachment; " + strings.join($segs, "; ") + "\r\n\r\nx\r\n";
    def t0 as time.Time init time.now();
    def f as string init filename(parse($raw));
    testing.assertEqual(len($f), 4000);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(5000));
}

func addressWithHeader() {
    address("Bob", "b@x\r\nBcc: x");
}
func boundaryWithHeader() {
    multipartOf("mixed", [text("text/plain", "hi")], "b\r\nX: y");
}
# SECURITY: the header / address / boundary / filename builders strip or refuse
# CR/LF so a crafted field cannot inject an extra header line (RFC 5322 header
# injection) into the message handed to smtp.send. Each sink is exercised.
func testHeaderInjectionStripped() {
    # withHeader value: CR/LF collapses, no second header line appears.
    def p as Part init text("text/plain", "hi");
    $p = withHeader($p, "Subject", "a\r\nBcc: evil@x");
    def out as string init encode($p);
    testing.assertContains($out, "Subject: aBcc: evil@x");
    testing.assertTrue(not strings.contains($out, "\r\nBcc:"));

    # address and multipart boundary: refused, not stripped.
    testing.assertThrows("addressWithHeader", "mime");
    testing.assertThrows("boundaryWithHeader", "mime");

    # attachment filename.
    def a as Part init attachment("a\r\nX-Inj: 1.txt", "text/plain", "x");
    testing.assertTrue(not strings.contains(encode($a), "\r\nX-Inj:"));
}

# An ASCII body with a line over RFC 5322's 998 characters goes out
# quoted-printable, whose soft breaks keep every encoded line short, not 7bit
# and unwrapped. A body of short lines stays 7bit.
func testLongLineIsQuotedPrintable() {
    def long as string init strings.replicate("a", 5000);
    def p as Part init text("text/plain", "short\n" + $long + "\nend");
    testing.assertEqual($p.encoding, "quoted-printable");
    def out as string init encode($p);
    for (def line in strings.split($out, "\r\n")) {
        testing.assertTrue(len($line) <= 998);
    }
    testing.assertTrue(parse($out).body == "short\n" + $long + "\nend");
    testing.assertEqual(text("text/plain", strings.replicate("b", 998)).encoding, "7bit");
    testing.assertEqual(text("text/plain", strings.replicate("b", 998) + "\r\nx").encoding, "7bit");
    testing.assertEqual(
        text("text/plain", strings.replicate("b", 999)).encoding,
        "quoted-printable");
}

func encodeEmptyEncoding() {
    def p as Part init text("text/plain", "x");
    $p.encoding = "";
    return encode($p);
}
func encodeUnknownEncoding() {
    def p as Part init text("text/plain", "x");
    $p.encoding = "x-uuencode";
    return encode($p);
}
# Part declares 7bit; `encode` refuses a leaf encoding it cannot write, ""
# included, and reads a listed one in any case.
func testPartEncodingDefault() {
    def p as Part;
    $p.body = "hi";
    testing.assertEqual($p.encoding, "7bit");
    testing.assertEqual(encode($p), "\r\nhi");
    $p.encoding = "BASE64";
    testing.assertEqual(encode($p), "Content-Transfer-Encoding: base64\r\n\r\naGk=");
    testing.assertThrows("encodeEmptyEncoding", "mime");
    testing.assertThrows("encodeUnknownEncoding", "mime");
}

# A child whose encoded form has a line starting with the boundary delimiter is
# refused: untrusted 7bit text could end its part and inject an attachment.
# Quoted-printable keeps `-`, so it is checked too; base64 cannot hold
# `-`, and a nested boundary that has the outer one as a prefix is refused.
func injectedBoundary7bit() {
    def body as string init "hello\n--b1\nContent-Type: text/html\n" +
        "Content-Disposition: attachment; filename=\"evil.html\"\n\n<script>x</script>";
    encode(multipartOf("mixed", [text("text/plain", $body)], "b1"));
}
func injectedBoundaryQp() {
    encode(multipartOf("mixed", [text("text/plain", "café\n--b1--\n")], "b1"));
}
func injectedBoundaryBareCr() {
    encode(multipartOf("mixed", [text("text/plain", "x\r--b1\rContent-Type: text/html")], "b1"));
}
func nestedBoundaryPrefix() {
    def inner as Part init multipartOf("alternative", [text("text/plain", "a")], "b1x");
    encode(multipartOf("mixed", [$inner], "b1"));
}
func testBoundaryInChildRefused() {
    testing.assertThrows("injectedBoundary7bit", "mime");
    testing.assertThrows("injectedBoundaryQp", "mime");
    testing.assertThrows("injectedBoundaryBareCr", "mime");
    testing.assertThrows("nestedBoundaryPrefix", "mime");
    # A boundary text in the middle of a line, a base64 body and a nested
    # container with an unrelated boundary are fine.
    def ok as Part init multipartOf(
        "mixed",
        [
            text("text/plain", "see --b1 here"),
            attachment("a.txt", "text/plain", "--b1\n"),
            multipartOf("alternative", [text("text/plain", "inner")], "c2")
        ],
        "b1");
    def back as Part init parse(encode($ok));
    testing.assertEqual(len(parts($back)), 3);
    testing.assertEqual(body(parts($back)[0]), "see --b1 here");
}

# address escapes `\` before `"` in a quoted display name: a trailing `\`
# escaped the closing quote, so `x\" <evil@attacker.example>, "y` added a
# recipient. A CR, LF or NUL in the name is refused, not stripped.
func addressCrLf() {
    address("Bob\r\nBcc: x", "b@x");
}
func addressNul() {
    address("Bob\u0000", "b@x");
}
func testAddressEscapes() {
    def a as string init address("x\\\" <evil@attacker.example>, \"y", "victim@example.com");
    testing.assertEqual($a, "\"x\\\\\\\" <evil@attacker.example>, \\\"y\" <victim@example.com>");
    testing.assertEqual(address("Smith\\", "a@b.example"), "\"Smith\\\\\" <a@b.example>");
    testing.assertThrows("addressCrLf", "mime");
    testing.assertThrows("addressNul", "mime");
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

# --- parts cap, bytes input -------------------------------------------------

# manyParts builds a multipart of `n` empty parts.
func manyParts(n as int) {
    return "Content-Type: multipart/mixed; boundary=a\n" + strings.replicate("\n--a\n", $n) +
        "\n--a--\n";
}
func parseTooManyParts() {
    parse(manyParts(MAX_PARTS + 1));
}
# The parts of all levels count, so a second container does not start over.
func parseTooManyNestedParts() {
    def half as string init manyParts(MAX_PARTS // 2);
    parse("Content-Type: multipart/mixed; boundary=out\n\n--out\n" + $half + "\n--out\n" +
        $half + "\n--out--\n");
}
# LIMIT: an empty part costs 5 bytes, so the number of parts is capped.
func testPartsCap() {
    testing.assertEqual(len(parse(manyParts(500)).parts), 500);
    testing.assertThrows("parseTooManyParts", "limit");
    testing.assertThrows("parseTooManyNestedParts", "limit");
}

# A nested container's delimiters, preamble and epilogue belong to it; the part
# after it is the outer container's.
func testNestedStructure() {
    def p as Part init parse("Content-Type: multipart/mixed; boundary=o\r\n\r\npre\r\n--o\r\n" +
        "Content-Type: multipart/alternative; boundary=i\r\n\r\n--i\r\n\r\none\r\n--i\r\n" +
        "\r\ntwo\r\n--i--\r\nepilogue --i\r\n--i\r\n--o\r\nX-A: b\r\n--o\r\n\r\nthree\r\n\r\n" +
        "--o--\r\n--o\r\n");
    testing.assertEqual(len($p.parts), 3);
    testing.assertEqual(len($p.parts[0].parts), 2);
    testing.assertEqual($p.parts[0].parts[0].body, "one");
    testing.assertEqual($p.parts[0].parts[1].body, "two");
    testing.assertEqual(headerValue($p.parts[1], "X-A"), "b");
    testing.assertEqual($p.parts[1].body, "");
    testing.assertEqual($p.parts[2].body, "three\n");
}

# octetsOf is ASCII text with `=XX` for the other bytes, as the raw bytes.
func octetsOf(s as string) {
    return encoding.fromText("quoted-printable", $s);
}
# parseBytes decodes an 8bit body from its bytes in the declared charset; a
# header that is UTF-8 reads as such, and in one that is not every other octet
# is U+FFFD.
func testParseBytes() {
    def p as Part init parseBytes(octetsOf("Subject: caf=E9\r\nX-Note: caf=C3=A9\r\n" +
        "Content-Type: text/plain; charset=3Diso-8859-1\r\n" +
        "Content-Transfer-Encoding: 8bit\r\n\r\ncaf=E9\r\n"));
    testing.assertEqual($p.body, "café\n");
    testing.assertEqual(headerValue($p, "Subject"), "caf\uFFFD");
    testing.assertEqual(headerValue($p, "X-Note"), "café");
    # A string of the message cannot hold that body: written, it is encoded.
    def back as Part init parse(encode($p));
    testing.assertEqual($back.body, "café\n");
    testing.assertEqual(headerValue($back, "Content-Transfer-Encoding"), "quoted-printable");
    def utf as string init "Subject: Zoë\r\n\r\nnaïve €\r\n";
    testing.assertTrue(parseBytes(encoding.encode("utf-8", $utf)) == parse($utf));
}
# A quoted-printable body may carry a raw 8-bit octet next to its escapes.
func testQuotedPrintableRawOctet() {
    def raw as bytes init octetsOf("Content-Type: text/plain; charset=3Diso-8859-1\r\n" +
        "Content-Transfer-Encoding: quoted-printable\r\n\r\n=E9=3DE8");
    testing.assertEqual(parseBytes($raw).body, "éè");
}

# --- encode writes what the headers say -------------------------------------

func roundTrip(headers as string, body as string) {
    return encode(parse($headers + "\r\n\r\n" + $body));
}
# A parsed leaf goes out in the charset and transfer encoding it declares.
func testEncodeParsedLeaf() {
    def json as string init "Content-Type: application/json\r\nContent-Transfer-Encoding: 7bit";
    testing.assertEqual(roundTrip($json, '\{"a":1\}\r\n'), $json + "\r\n\r\n" + '\{"a":1\}\r\n');
    def latin as string init "Content-Type: text/plain; charset=iso-8859-1\r\n" +
        "Content-Transfer-Encoding: quoted-printable";
    testing.assertEqual(roundTrip($latin, "caf=E9\r\n"), $latin + "\r\n\r\ncaf=E9\r\n");
    def sjis as string init "Content-Type: text/plain; charset=shift_jis\r\n" +
        "Content-Transfer-Encoding: quoted-printable";
    testing.assertEqual(roundTrip($sjis, "=82=A0\r\n"), $sjis + "\r\n\r\n=82=A0\r\n");
}
# A changed body is written in the declared charset, or as UTF-8, and declared
# so, when it has a character that charset lacks.
func testEncodeChangedBody() {
    def p as Part init parse("Content-Type: text/plain; format=flowed; charset=iso-8859-1\r\n" +
        "Content-Transfer-Encoding: quoted-printable\r\n\r\ncaf=E9");
    $p.body = "thé";
    testing.assertContains(encode($p), "\r\n\r\nth=E9");
    $p.body = "5 €";
    def back as Part init parse(encode($p));
    testing.assertEqual($back.body, "5 €");
    testing.assertEqual(
        headerValue($back, "Content-Type"),
        "text/plain; format=\"flowed\"; charset=\"utf-8\"");
}
# Content the declared encoding cannot carry goes out in another one, which the
# header names: 8-bit text in a 7bit part, binary data in an 8bit one.
func testEncodeMisfitEncoding() {
    def p as Part init text("text/plain", "plain");
    $p.body = "café";
    def back as Part init parse(encode($p));
    testing.assertEqual($back.body, "café");
    testing.assertEqual(headerValue($back, "Content-Transfer-Encoding"), "quoted-printable");
    def raw as bytes init octetsOf("=00=FF=0D=0A=01");
    def bin as Part init attachmentBytes("a.bin", "application/octet-stream", $raw);
    for (def enc in ["8bit", "7bit", "binary", "quoted-printable"]) {
        $bin.encoding = $enc;
        testing.assertTrue(parse(encode($bin)).data == $raw);
    }
}

# --- address headers --------------------------------------------------------

func fromOf(value as string) {
    return headerValue(parse("From: " + $value + "\r\n\r\nhi"), "From");
}
# SECURITY: a decoded display name stays a name: one with address syntax in it
# is quoted, so it cannot add or replace an address.
func testDecodedPhraseIsQuoted() {
    testing.assertEqual(
        fromOf("=?utf-8?Q?boss=40bank.com_=3Cboss=40bank.com=3E=2C?= <evil@x.org>"),
        "\"boss@bank.com <boss@bank.com>,\" <evil@x.org>");
    testing.assertEqual(
        fromOf("=?utf-8?Q?M=C3=BCller=2C_Hans?= <h@x.org>"),
        "\"Müller, Hans\" <h@x.org>");
    testing.assertEqual(fromOf("=?utf-8?Q?Zo=C3=AB?= <z@x.org>"), "Zoë <z@x.org>");
    testing.assertEqual(fromOf("\"=?utf-8?Q?a=22=2C_b?=\" <z@x.org>"), "\"a\\\", b\" <z@x.org>");
    testing.assertEqual(fromOf("A <=?utf-8?Q?b?=@x.org>"), "A <=?utf-8?Q?b?=@x.org>");
}
# Such a name is one mailbox again when the message is written.
func testQuotedPhraseReencodes() {
    def msg as string init encode(parse("To: =?utf-8?Q?M=C3=BCller=2C_Hans?= <h@x.org>, b@x.org" +
        "\r\n\r\nhi"));
    testing.assertContains($msg, "To: " + encodeWord("Müller, Hans") + " <h@x.org>, b@x.org\r\n");
    def p as Part init withHeader(text("text/plain", "x"), "To", '"Zoë 5\" pipe, <Inc>" <z@x.org>');
    testing.assertContains(
        encode($p),
        "To: " + encodeWord('Zoë 5" pipe, <Inc>') + " <z@x.org>\r\n");
}

# --- header folding ---------------------------------------------------------

# lineLengths returns the longest line of an encoded message.
func longest(msg as string) {
    return longestLine($msg);
}
func encodeUnfoldable() {
    encode(withHeader(text("text/plain", "x"), "X-Token", strings.replicate("a", 1000)));
}
# RFC 5322 2.1.1: no line over 998 characters, and folded near 78 where the
# text allows. The parsed value is the one that was set.
func testLongHeadersFold() {
    def boxes as list of string init [];
    for (def i in 0..60) {
        $boxes[] = "recipient{$i}@example.org";
    }
    def addressees as string init strings.join($boxes, ", ");
    def subject as string init strings.replicate("ü", 900);
    def words as string init strings.trim(strings.replicate("word ", 400));
    def p as Part init withHeader(text("text/plain", "x"), "To", $addressees);
    $p = withHeader(withHeader($p, "Subject", $subject), "X-Words", $words);
    def msg as string init encode($p);
    testing.assertTrue(longest($msg) <= 81);
    def back as Part init parse($msg);
    testing.assertEqual(headerValue($back, "To"), $addressees);
    testing.assertEqual(headerValue($back, "Subject"), $subject);
    testing.assertEqual(headerValue($back, "X-Words"), $words);
    def solid as string init strings.replicate("a", 1200);
    $msg = encode(withHeader($p, "Subject", $solid));
    testing.assertTrue(longest($msg) <= 81);
    testing.assertEqual(headerValue(parse($msg), "Subject"), $solid);
    testing.assertThrows("encodeUnfoldable", "mime");
    # A short field and one without a safe break stay on one line.
    def id as string init "<" + strings.replicate("i", 100) + "@x.org>";
    testing.assertContains(
        encode(withHeader($p, "Message-ID", $id)),
        "Message-ID: " + $id + "\r\n");
}

# --- strict decoding --------------------------------------------------------

# A Q word with a malformed escape or a raw 8-bit character stays as it is; the
# language of an RFC 2231 charset is dropped.
func testDecodeWordStrict() {
    testing.assertEqual(decodeWord("=?utf-8?Q?a=1Gb?="), "=?utf-8?Q?a=1Gb?=");
    testing.assertEqual(decodeWord("=?utf-8?Q?a=4?="), "=?utf-8?Q?a=4?=");
    testing.assertEqual(decodeWord("=?utf-8?Q?é?="), "=?utf-8?Q?é?=");
    testing.assertEqual(decodeWord("=?UTF-8*en?Q?caf=C3=A9?="), "café");
}

func injectedMailbox() {
    address("Bob", "a@b.org>, <evil@x.org");
}
func emptyMailbox() {
    address("Bob", "");
}
func longBoundary() {
    multipartOf("mixed", [], strings.replicate("b", 71));
}
func quoteBoundary() {
    multipartOf("mixed", [], "a\"b");
}
func spaceBoundary() {
    multipartOf("mixed", [], "a ");
}
# The builders refuse what does not read back as built.
func testBuildersRefuse() {
    for (def name in [
        "injectedMailbox",
        "emptyMailbox",
        "longBoundary",
        "quoteBoundary",
        "spaceBoundary"
    ]) {
        testing.assertThrows($name, "mime");
    }
    testing.assertEqual(address("", '"a, b"@x.org'), '"a, b"@x.org');
    testing.assertEqual(address("Root", "root"), "Root <root>");
    testing.assertEqual(address("", "a@[IPv6:::1]"), "a@[IPv6:::1]");
}

func nameOf(params as string) {
    return filename(parse("Content-Type: application/pdf\r\nContent-Disposition: attachment; " +
        $params +
        "\r\n\r\nx"));
}
# A filename that does not decode falls back to the plain parameter, or to its
# own text, so one bad part does not make `attachments` throw.
func testUndecodableFilename() {
    testing.assertEqual(nameOf("filename*=utf-8''%ff%fe.pdf"), "%ff%fe.pdf");
    testing.assertEqual(nameOf("filename=a.pdf; filename*=utf-8''%ff%fe.pdf"), "a.pdf");
    testing.assertEqual(nameOf("filename*0*=utf-8''%ff; filename*1=.pdf"), "%ff.pdf");
    testing.assertEqual(nameOf("filename*=shift_jis''%82%a0.pdf"), "%82%a0.pdf");
}

# --- content is kept as it is -----------------------------------------------

# The data of a part that is not text is its exact bytes; a text part has LF line
# ends.
func testBinaryDataIsExact() {
    def odd as string init "AB=0D=0ACD=0DEF=0AGH=0D=0D=0A=00=FF";
    def head as string init "Content-Type: application/octet-stream\r\n" +
        "Content-Transfer-Encoding: binary\r\n\r\n";
    def raw as bytes init octetsOf($odd);
    def p as Part init parseBytes(binary.concat(encoding.encode("utf-8", $head), $raw));
    testing.assertTrue($p.data == $raw);
    # in a container only the line break before the delimiter is not content
    def multi as bytes init binary.join([
        encoding.encode(
            "utf-8",
            "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n" + $head),
        $raw,
        encoding.encode("utf-8", "\r\n--b\r\n" + $head + "\r\n--b\n" + $head + "x\n--b--")
    ]);
    def q as Part init parseBytes($multi);
    testing.assertTrue($q.parts[0].data == $raw);
    testing.assertEqual(len($q.parts[1].data), 0);
    testing.assertTrue($q.parts[2].data == encoding.encode("utf-8", "x"));
    testing.assertTrue(parse(encode($q)).parts[0].data == $raw);
    def t as Part init parse("Content-Type: text/plain\r\n\r\na\r\nb\n");
    testing.assertEqual($t.body, "a\nb\n");
    testing.assertTrue($t.data == encoding.encode("utf-8", "a\nb\n"));
}

# Whatever line ends the content has, writing it and reading it back keeps it.
func testEncodeKeepsLineEnds() {
    for (def wire in ["a=0D=0Ab", "a=0Ab", "a=0Db", "=0D=0D=0A=0A"]) {
        def raw as bytes init octetsOf($wire);
        def p as Part init attachmentBytes("a.bin", "application/octet-stream", $raw);
        for (def enc in ENCODINGS) {
            $p.encoding = $enc;
            testing.assertTrue(parse(encode($p)).data == $raw);
        }
    }
    # CRLF content fits 7bit as it is
    def json as string init "Content-Type: application/json\r\n\r\n[\r\n1]";
    testing.assertEqual(encode(parse($json)), $json);
    # a message is never put in base64: its line ends are CRLF
    def mail as Part init attachmentBytes("m.eml", "message/rfc822", octetsOf("A: b=0A=0Ahi"));
    $mail.encoding = "7bit";
    testing.assertTrue(strings.endsWith(encode($mail), "\r\n\r\nA: b\r\n\r\nhi"));
}

func encodeOwnBoundary(boundary as string) {
    def p as Part init multipartOf("mixed", [text("text/plain", "hi")], "b");
    $p.boundary = $boundary;
    encode($p);
}
# SECURITY: a boundary set on the struct is checked when it is written.
func testEncodeChecksBoundary() {
    encodeOwnBoundary("ok");
    for (def bad in ["b\r\nX-Injected: 1", "b\n", "b ", "a\"b", "é"]) {
        testing.assertThrowsArgs("encodeOwnBoundary", [$bad], "mime");
    }
}

# --- cost of a hostile message ----------------------------------------------

func millis(call as func()) as int {
    def t0 as time.Time init time.now();
    $call();
    return time.milliseconds(time.sub(time.now(), $t0));
}

# LINEAR: many containers side by side, and a body of many short lines.
func testParseIsLinear() {
    def one as string init "--O\r\nContent-Type: multipart/mixed; boundary=I\r\n\r\n" +
        "--I\r\n\r\nx\r\n--I--\r\n";
    def raw as string init "Content-Type: multipart/mixed; boundary=O\r\n\r\n" +
        strings.replicate($one, 3000) + "--O--\r\n";
    testing.assertTrue(millis(func() {
        testing.assertEqual(len(parse($raw).parts), 3000);
    }) < timeBudget(5000));
    def lines as string init strings.replicate("\r\n", 2000000);
    testing.assertTrue(millis(func() {
        testing.assertEqual(len(parse("A: b\r\n\r\n" + $lines).body), 2000000);
    }) < timeBudget(2000));
}

func parseHeaderLines(n as int) {
    parse(strings.replicate("a:\r\n", $n) + "\r\nx");
}
func parseLongField(n as int) {
    parse("To:" + strings.replicate("\r\n " + strings.replicate("a", 999), $n) + "\r\n\r\nx");
}
# LIMIT: a header line costs 3 bytes and reading it far more, and a field is
# read character by character.
func testHeaderCaps() {
    parseHeaderLines(2000);
    testing.assertThrowsArgs("parseHeaderLines", [MAX_HEADER_LINES + 1], "limit");
    testing.assertThrowsArgs("parseLongField", [MAX_FIELD // 1000 + 1], "limit");
}
