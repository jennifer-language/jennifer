# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# multipart_test.j - white-box tests for multipart.j. Run with:
#
#     jennifer test modules/multipart_test.j
#
# Pure build / parse round-trips and header extraction, no network. multipart.j
# already `use`s strings / convert / lists / math, so the overlay only adds
# testing.
use encoding;
use testing;

# asString decodes an all-ASCII body for exact comparison.
func asString(b as bytes) {
    return encoding.decode("utf-8", $b);
}

# A body missing the closing "--boundary--" (a truncated / torn upload) is
# rejected, not silently accepted as a complete multipart.
func testTornBodyRejected() {
    def torn as bytes init encoding.encode(
        "utf-8",
        "--Z\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n1\r\n");
    def threw as bool init false;
    def kind as string init "";
    try {
        parse("multipart/form-data; boundary=Z", $torn);
    } catch (e) {
        $threw = true;
        $kind = $e.kind;
    }
    testing.assertTrue($threw);
    testing.assertEqual($kind, "multipart");
}

func testBuildExactBody() {
    def parts as list of Part init [field("title", "hi"), field("n", "42")];
    def form as Built init buildBoundary($parts, "B");
    testing.assertEqual($form.contentType, "multipart/form-data; boundary=B");
    testing.assertEqual(
        asString($form.body),
        "--B\r\nContent-Disposition: form-data; name=\"title\"\r\n\r\nhi\r\n" +
            "--B\r\nContent-Disposition: form-data; name=\"n\"\r\n\r\n42\r\n" +
            "--B--\r\n");
}

# buildWith was removed in 0.30.0: calling it is an error.
func testRemovedBuildWith() {
    def msg as string init "defined";
    try {
        testing.assertThrowsArgs("buildWith", [], "multipart");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "function \"buildWith\" is not defined");
}

func testBuildFilePart() {
    def parts as list of Part init [
        file("doc", "a.txt", "text/plain", encoding.encode("utf-8", "body"))
    ];
    def form as Built init buildBoundary($parts, "X");
    testing.assertEqual(
        asString($form.body),
        "--X\r\nContent-Disposition: form-data; name=\"doc\"; filename=\"a.txt\"\r\n" +
            "Content-Type: text/plain\r\n\r\nbody\r\n--X--\r\n");
}

func testRoundTripFields() {
    def parts as list of Part init [field("a", "one"), field("b", "two & more")];
    def form as Built init buildBoundary($parts, "Z");
    def back as list of Part init parse($form.contentType, $form.body);
    testing.assertEqual(len($back), 2);
    testing.assertEqual($back[0].name, "a");
    testing.assertEqual(text($back[0]), "one");
    testing.assertEqual($back[1].name, "b");
    testing.assertEqual(text($back[1]), "two & more");
    testing.assertTrue(not isFile($back[0]));
}

func testRoundTripBinaryFile() {
    def data as bytes;
    $data[] = 0;
    $data[] = 255;
    $data[] = 13;
    $data[] = 10;
    def parts as list of Part init [file("f", "x.bin", "application/octet-stream", $data)];
    def form as Built init buildBoundary($parts, "BND");
    def back as list of Part init parse($form.contentType, $form.body);
    testing.assertEqual(len($back), 1);
    testing.assertTrue(isFile($back[0]));
    testing.assertEqual($back[0].filename, "x.bin");
    testing.assertEqual($back[0].contentType, "application/octet-stream");
    testing.assertEqual(len($back[0].data), 4);
    testing.assertEqual($back[0].data[1], 255);
    testing.assertEqual($back[0].data[3], 10);
}

# The boundary and part-header rules of `encoding.parseMultipart`, through
# parse: a quoted boundary, one followed by another parameter, and a
# Content-Type without one.
func oneField(contentType as string, boundary as string) {
    return parse(
        $contentType,
        encoding.encode(
            "utf-8",
            "--" + $boundary + "\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nv\r\n--" +
                $boundary + "--\r\n"));
}
func noBoundary() {
    return oneField("text/plain", "B");
}
func testBoundaryExtraction() {
    testing.assertEqual(text(oneField("multipart/form-data; boundary=abc", "abc")[0]), "v");
    testing.assertEqual(text(oneField("multipart/form-data; boundary=\"a b c\"", "a b c")[0]), "v");
    testing.assertEqual(
        text(oneField("multipart/form-data; boundary=xyz; charset=utf-8", "xyz")[0]),
        "v");
    testing.assertThrows("noBoundary", "multipart");
}

# partWith parses one part whose header block is `headers`.
func partWith(headers as string) {
    def ps as list of Part init parse(
        "multipart/form-data; boundary=B",
        encoding.encode("utf-8", "--B\r\n" + $headers + "\r\n\r\nx\r\n--B--\r\n"));
    return $ps[0];
}

func testPartHeaderParams() {
    def p as Part init partWith(
        "Content-Disposition: form-data; name=\"field\"; filename=\"up.png\"\r\n" +
            "Content-Type: image/png");
    testing.assertEqual($p.name, "field");
    testing.assertEqual($p.filename, "up.png");
    testing.assertEqual($p.contentType, "image/png");
}

# name must not match inside filename even when filename comes first, an
# escaped quote is unescaped, and a ';' inside quotes is not a separator.
func testPartParamKeyBoundary() {
    def p as Part init partWith(
        "Content-Disposition: form-data; filename=\"a.png\"; name=\"real\"");
    testing.assertEqual($p.name, "real");
    testing.assertEqual($p.filename, "a.png");
    def q as Part init partWith("Content-Disposition: form-data; name=\"a\\\"b;c\"");
    testing.assertEqual($q.name, "a\"b;c");
}

# buildBoundary must escape (and neutralize CRLF in) name / filename so a crafted
# value cannot inject headers or a premature body separator; the escaped value
# round-trips through parse.
func testBuildEscapesParams() {
    def parts as list of Part init [
        Part{
            name: "f",
            filename: "a\".txt",
            contentType: "",
            data: encoding.encode("utf-8", "x"),
            path: ""
        }
    ];
    def form as Built init buildBoundary($parts, "B");
    def text as string init encoding.decode("utf-8", $form.body);
    testing.assertContains($text, "filename=\"a\\\".txt\"");
    testing.assertFalse(strings.contains($text, "a\".txt\"")); # not the raw unescaped form
    def back as list of Part init parse($form.contentType, $form.body);
    testing.assertEqual($back[0].filename, "a\".txt");
}

func testParseHandWritten() {
    def raw as string init "--B\r\nContent-Disposition: form-data; name=\"user\"\r\n\r\n" +
        "alice\r\n--B--\r\n";
    def back as list of Part init parse(
        "multipart/form-data; boundary=B",
        encoding.encode("utf-8", $raw));
    testing.assertEqual(len($back), 1);
    testing.assertEqual($back[0].name, "user");
    testing.assertEqual(text($back[0]), "alice");
}

func testGenerateBoundaryShape() {
    def b as string init generateBoundary();
    testing.assertTrue(strings.startsWith($b, "----JenniferFormBoundary"));
    testing.assertEqual(len($b), 24 + 24);
}

# SECURITY: a part Content-Type with CR/LF is stripped so it cannot inject an
# extra header line or a premature body separator. name / filename were already
# stripped by escapeParam; the content type was written raw before.
func testContentTypeInjectionStripped() {
    def parts as list of Part init [
        file("f", "a.txt", "text/plain\r\nX-Inj2: 1", encoding.encode("utf-8", "x"))
    ];
    def body as string init asString(buildBoundary($parts, "B").body);
    testing.assertTrue(not strings.contains($body, "\r\nX-Inj2:"));
    testing.assertContains($body, "Content-Type: text/plainX-Inj2: 1\r\n");
}

func badBoundary() {
    return buildBoundary([field("a", "b")], "x\r\nInjected: 1");
}
func collidingBoundary() {
    return buildBoundary([field("a", "pre --XYZ post")], "XYZ");
}
# An explicit boundary must be RFC 2046-shaped and must not occur in the data.
func testBuildWithChecksBoundary() {
    testing.assertThrows("badBoundary", "multipart");
    testing.assertThrows("collidingBoundary", "multipart");
    def ok as Built init buildBoundary([field("a", "b")], "simple-boundary");
    testing.assertEqual($ok.contentType, "multipart/form-data; boundary=simple-boundary");
}

# A boundary that is no RFC 2045 token goes out quoted, and parses back.
func testBuildWithQuotesNonTokenBoundary() {
    def b as Built init buildBoundary([field("a", "b")], "x y:z=1");
    testing.assertEqual($b.contentType, 'multipart/form-data; boundary="x y:z=1"');
    def back as list of Part init parse($b.contentType, $b.body);
    testing.assertEqual(text($back[0]), "b");
}

# MAX_PARTS is the part cap `encoding.parseMultipart` enforces (kind "limit").
def const MAX_PARTS as int init 1000;

# A body of more than MAX_PARTS parts is refused as a limit before it is all
# parsed; MAX_PARTS itself is fine.
func partsBody(n as int) {
    def one as string init "--B\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nx\r\n";
    return encoding.encode("utf-8", strings.replicate($one, $n) + "--B--\r\n");
}
func tooManyParts() {
    parse("multipart/form-data; boundary=B", partsBody(MAX_PARTS + 1));
}
func testPartCountCap() {
    testing.assertEqual(
        len(parse("multipart/form-data; boundary=B", partsBody(MAX_PARTS))),
        MAX_PARTS);
    testing.assertThrows("tooManyParts", "limit");
}

func parseText(body as string) {
    return parse("multipart/form-data; boundary=b", encoding.encode("utf-8", $body));
}
func parsePhantomPrefix() {
    parseText("--b\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nline1\r\n" +
        "--bXname=\"x\"\r\n\r\nINJECTED\r\n--b--\r\n");
}
func parsePhantomFirst() {
    parseText("--bXX\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nv\r\n--b--\r\n");
}
# STRICT: "--boundary" followed by more than transport padding is no delimiter,
# and RFC 2046 forbids the boundary at the start of a body-part line: kind
# "multipart". Splitting there would invent a phantom part.
func testPhantomDelimiterRejected() {
    testing.assertThrows("parsePhantomPrefix", "multipart");
    testing.assertThrows("parsePhantomFirst", "multipart");
    # Transport padding after a delimiter is allowed.
    def ps as list of Part init parseText(
        "--b \t\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nv\r\n--b--\r\n");
    testing.assertEqual(text($ps[0]), "v");
}

# name / filename come from Content-Disposition only: the same parameters on
# another header (Content-Type's `name=`, an X- header) are not read.
func testNameOnlyFromDisposition() {
    def ps as list of Part init parseText(
        "--b\r\nContent-Type: text/plain; name=\"evil\"\r\nX-Note: x; filename=\"evil.exe\"\r\n" +
            "Content-Disposition: form-data; name=\"real\"\r\n\r\nv\r\n--b--\r\n");
    testing.assertEqual($ps[0].name, "real");
    testing.assertEqual($ps[0].filename, "");
    testing.assertEqual($ps[0].contentType, "text/plain; name=\"evil\"");
}

func parseNoDisposition() {
    parseText("--b\r\nContent-Type: text/plain\r\n\r\nv\r\n--b--\r\n");
}
func parseNoName() {
    parseText("--b\r\nContent-Disposition: form-data; filename=\"a.txt\"\r\n\r\nv\r\n--b--\r\n");
}
func parseNotFormData() {
    parseText("--b\r\nContent-Disposition: attachment; name=\"a\"\r\n\r\nv\r\n--b--\r\n");
}
func parseNoColon() {
    parseText("--b\r\nContent-Disposition: form-data; name=\"a\"\r\nbogus\r\n\r\nv\r\n--b--\r\n");
}
func parseOpenQuote() {
    parseText("--b\r\nContent-Disposition: form-data; name=\"a\r\n\r\nv\r\n--b--\r\n");
}
# STRICT: RFC 7578 4.2 requires `Content-Disposition: form-data` with a `name`
# on every part; a part without it, a header line without a colon, or an
# unterminated quoted parameter is malformed. An empty name is still a name.
func testPartWithoutFormDataNameRejected() {
    testing.assertThrows("parseNoDisposition", "multipart");
    testing.assertThrows("parseNoName", "multipart");
    testing.assertThrows("parseNotFormData", "multipart");
    testing.assertThrows("parseNoColon", "multipart");
    testing.assertThrows("parseOpenQuote", "multipart");
    def ps as list of Part init parseText(
        "--b\r\nContent-Disposition: Form-Data; name=\"\"\r\n\r\nv\r\n--b--\r\n");
    testing.assertEqual($ps[0].name, "");
}

# BOUNDARY: `boundary` is matched as a whole parameter name, so an earlier
# `xboundary=` parameter is not taken for it.
func testBoundaryIsWholeParam() {
    def ps as list of Part init parse(
        "multipart/form-data; xboundary=fake; boundary=real",
        encoding.encode(
            "utf-8",
            "--real\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nv\r\n--real--\r\n"));
    testing.assertEqual(len($ps), 1);
}

func mpText(s as string) {
    return encoding.encode("utf-8", $s);
}
func bigPartHeader() {
    parse(
        "multipart/form-data; boundary=B",
        mpText(
            "--B\r\nContent-Disposition: form-data; name=\"a\"; x=" +
                strings.replicate("x", 16384) +
                "\r\n\r\nv\r\n--B--\r\n"));
}
func longPartName() {
    parse(
        "multipart/form-data; boundary=B",
        mpText(
            "--B\r\nContent-Disposition: form-data; name=\"" + strings.replicate("n", 1025) +
                "\"\r\n\r\nv\r\n--B--\r\n"));
}
func headerNotUtf8() {
    parse(
        "multipart/form-data; boundary=B",
        binary.join([
            mpText("--B\r\nContent-Disposition: form-data; name=\""),
            encoding.fromText("hex", "ff"),
            mpText("\"\r\n\r\nv\r\n--B--\r\n")
        ]));
}
# M29.2: parse runs in Go with a 16 KiB part-header and 1 KiB name cap; a
# header that is not UTF-8 is malformed (kind "multipart", not "runtime").
func testPartHeaderCaps() {
    testing.assertThrows("bigPartHeader", "limit");
    testing.assertThrows("longPartName", "limit");
    testing.assertThrows("headerNotUtf8", "multipart");
}

# ---- buildParts (M30.10) ----

# buildParts turns a form into data pieces (headers and in-memory parts,
# adjacent ones merged) and a file piece for each fileFrom part; the pieces,
# with the file's content in place, parse back as the form.
func testBuildParts() {
    def form as Streamed init buildParts([
        field("a", "1"),
        fileFrom("f", "big.bin", "application/octet-stream", "/data/big.bin"),
        file("m", "m.txt", "text/plain", encoding.encode("utf-8", "mem"))
    ]);
    testing.assertTrue(strings.startsWith($form.contentType, "multipart/form-data; boundary="));
    testing.assertEqual(len($form.parts), 3);
    testing.assertEqual($form.parts[0].path, "");
    testing.assertEqual($form.parts[1].path, "/data/big.bin");
    testing.assertEqual(len($form.parts[1].data), 0);
    testing.assertEqual($form.parts[2].path, "");
    def body as bytes init binary.join([
        $form.parts[0].data,
        encoding.encode("utf-8", "FILE"),
        $form.parts[2].data
    ]);
    def back as list of Part init parse($form.contentType, $body);
    testing.assertEqual(len($back), 3);
    testing.assertEqual(text($back[0]), "1");
    testing.assertEqual($back[1].filename, "big.bin");
    testing.assertEqual($back[1].contentType, "application/octet-stream");
    testing.assertEqual(text($back[1]), "FILE");
    testing.assertEqual(text($back[2]), "mem");
    testing.assertEqual($back[2].path, "");
}

func buildWithPathPart() {
    build([fileFrom("f", "x", "text/plain", "/etc/hostname")]);
}

func buildPartsBoth() {
    def p as Part init fileFrom("f", "x", "text/plain", "/etc/hostname");
    $p.data = encoding.encode("utf-8", "x");
    buildParts([$p]);
}

# build reads no files: a fileFrom part is for buildParts; a part may not set
# both data and path.
func testBuildRefusesPathParts() {
    testing.assertThrows("buildWithPathPart", "multipart");
    testing.assertThrows("buildPartsBoth", "multipart");
}

# text on a body that is not UTF-8 is this module's error.
func textNotUtf8() {
    def raw as bytes init encoding.fromText("hex", "ff00");
    text(file("f", "f.bin", "application/octet-stream", $raw));
}
func testTextNotUtf8() {
    testing.assertThrows("textNotUtf8", "multipart");
}

# A parse error names the module once, not the library behind it.
func testParseErrorNamesOneSource() {
    def msg as string init "";
    try {
        noBoundary();
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertTrue(strings.startsWith($msg, "multipart: "));
    testing.assertFalse(strings.contains($msg, "encoding."));
}
