# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# White-box tests for modules/uri.j. Run: jennifer test modules/uri_test.j
#
# The overlay splices uri.j in front of this file, so the tests reach both its
# exported surface and its private helpers (removeDotSegments, mergePath) by
# bare identifier.

use encoding;
use testing;

# --- percent encode / decode ---

func testEncodeUnreservedAndReserved() {
    testing.assertEqual(encode("aZ9-._~"), "aZ9-._~"); # unreserved stays literal
    testing.assertEqual(encode("a b&c=1/?#"), "a%20b%26c%3D1%2F%3F%23");
    testing.assertEqual(encode("café"), "caf%C3%A9"); # multi-byte UTF-8
}

func testDecodeRoundTrip() {
    testing.assertEqual(decode("caf%C3%A9"), "café");
    testing.assertEqual(decode("a%20b"), "a b");
    testing.assertEqual(decode("a+b"), "a+b"); # "+" is literal here (RFC 3986)
}

func badPercent() {
    return decode("bad%zz");
}
func testDecodeMalformedThrows() {
    testing.assertThrows("badPercent", "uri");
    testing.assertThrowsArgs("decode", ["a%2"], "uri");
    testing.assertThrowsArgs("decode", ["%FF"], "uri"); # not valid UTF-8
    testing.assertThrowsArgs("decodeForm", ["%zz"], "uri");
    testing.assertThrowsArgs("parseQuery", ["a=%zz"], "uri");
}

# The message names the public function the caller used, not the codec.
func testDecodeErrorNamesCaller() {
    def msg as string init "";
    try {
        decode("%ZZ");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertEqual($msg, "uri.decode: invalid % escape \"%ZZ\"");
    try {
        parseQuery("k=%FF");
    } catch (e) {
        $msg = $e.message;
    }
    # the caller first, then the library function that found the fault
    testing.assertEqual(
        $msg,
        "uri.parseQuery: encoding.parseForm: decoded bytes are not valid UTF-8");
}

# --- form encode / decode (application/x-www-form-urlencoded) ---

func testFormEncodeSpaceAsPlus() {
    testing.assertEqual(encodeForm("a b"), "a+b"); # space -> "+"
    testing.assertEqual(encodeForm("a+b"), "a%2Bb"); # literal "+" escapes
    testing.assertEqual(encodeForm("x&y=1"), "x%26y%3D1");
}

func testFormDecode() {
    testing.assertEqual(decodeForm("a+b"), "a b"); # "+" -> space
    testing.assertEqual(decodeForm("a%2Bb"), "a+b"); # "%2B" -> literal "+"
    testing.assertEqual(decodeForm("caf%C3%A9"), "café");
}

# --- parse / build ---

func testParseFullUrl() {
    def u as Uri init parse("https://user@example.com:8443/a/b?x=1&y=2#top");
    testing.assertEqual($u.scheme, "https");
    testing.assertEqual($u.user, "user");
    testing.assertEqual($u.host, "example.com");
    testing.assertEqual($u.port, "8443");
    testing.assertEqual($u.path, "/a/b");
    testing.assertEqual($u.query, "x=1&y=2");
    testing.assertEqual($u.fragment, "top");
    testing.assertEqual(build($u), "https://user@example.com:8443/a/b?x=1&y=2#top");
}

func testParseNoAuthorityAndNoPort() {
    def m as Uri init parse("mailto:alice@example.com"); # scheme, no "//"
    testing.assertEqual($m.scheme, "mailto");
    testing.assertEqual($m.host, "");
    testing.assertEqual($m.path, "alice@example.com");

    def h as Uri init parse("http://host/only/path"); # no port, no user
    testing.assertEqual($h.host, "host");
    testing.assertEqual($h.port, "");
    testing.assertEqual($h.path, "/only/path");
}

func testParseRelativeAndIpv6() {
    def r as Uri init parse("/just/a/path?q=1"); # no scheme, no authority
    testing.assertEqual($r.scheme, "");
    testing.assertEqual($r.host, "");
    testing.assertEqual($r.path, "/just/a/path");
    testing.assertEqual($r.query, "q=1");

    def v6 as Uri init parse("http://[::1]:9000/x"); # IPv6 literal host
    testing.assertEqual($v6.host, "[::1]");
    testing.assertEqual($v6.port, "9000");

    def bare as Uri init parse("http://example.com"); # authority, empty path
    testing.assertEqual($bare.host, "example.com");
    testing.assertEqual($bare.path, "");
}

func testBuildPartial() {
    def only as Uri init Uri{
        scheme: "",
        user: "",
        host: "",
        port: "",
        path: "/rel",
        query: "",
        fragment: ""
    };
    testing.assertEqual(build($only), "/rel");
}

# --- query strings ---

func testBuildQueryEncodesAndOrders() {
    def m as map of string to string init {};
    $m["name"] = "a b";
    $m["tag"] = "x&y";
    testing.assertEqual(buildQuery($m), "name=a+b&tag=x%26y"); # form: space -> "+", insertion order
    def empty as map of string to string init {};
    testing.assertEqual(buildQuery($empty), "");
}

func testParseQuery() {
    def m as map of string to string init parseQuery("a=1&b=hello+world&c=%20x&flag");
    testing.assertEqual($m["a"], "1");
    testing.assertEqual($m["b"], "hello world"); # "+" -> space
    testing.assertEqual($m["c"], " x"); # "%20" -> space
    testing.assertEqual($m["flag"], ""); # bare key -> ""
    def none as map of string to string init parseQuery("");
    testing.assertEqual(len($none), 0);
    def dbl as map of string to string init parseQuery("a=1&&b=2"); # empty pair skipped
    testing.assertEqual(len($dbl), 2);
}

func testQueryRoundTrip() {
    def m as map of string to string init {};
    $m["q"] = "a b/c&d";
    $m["n"] = "42";
    def back as map of string to string init parseQuery(buildQuery($m));
    testing.assertEqual($back["q"], "a b/c&d");
    testing.assertEqual($back["n"], "42");
}

# --- reference resolution (RFC 3986 section 5) ---

func testResolveRelativePaths() {
    def base as string init "http://h/a/b/page.html";
    testing.assertEqual(resolve($base, "sibling"), "http://h/a/b/sibling");
    testing.assertEqual(resolve($base, "../img.png"), "http://h/a/img.png");
    testing.assertEqual(resolve($base, "../../top"), "http://h/top");
    testing.assertEqual(resolve($base, "./here"), "http://h/a/b/here");
    testing.assertEqual(resolve($base, "/root/x"), "http://h/root/x");
}

func testResolveEdgeCases() {
    def base as string init "http://h/a/b?oldq#oldf";
    # An empty reference path keeps the base path; an empty query falls back to base query.
    testing.assertEqual(resolve($base, "#newf"), "http://h/a/b?oldq#newf");
    testing.assertEqual(resolve($base, "?newq"), "http://h/a/b?newq");
    # An absolute reference (own scheme) is returned as-is, dot-normalised.
    testing.assertEqual(resolve($base, "https://other/x/../y"), "https://other/y");
    # A network-path reference (starts with "//") swaps the authority.
    testing.assertEqual(resolve($base, "//other/z"), "http://other/z");
}

# An empty authority ("///x") is still an authority (RFC 3986 section 5.2.2):
# it replaces the base's, not just its path.
func testResolveEmptyAuthority() {
    testing.assertEqual(resolve("http://a/b", "///x"), "http:///x");
    testing.assertEqual(resolve("http://a/b", "//:8080/x"), "http://:8080/x");
    testing.assertEqual(resolve("http:///b/c", "g"), "http:///b/g");
    testing.assertEqual(resolve("http://a/b", "http:///x/../y"), "http:///y");
    testing.assertEqual(resolve("file:///etc/hosts", "passwd"), "file:///etc/passwd");
    testing.assertEqual(resolve("http://a/b", "//h/x"), "http://h/x");
}

# "?" alone replaces the base's query with an empty one (RFC 3986 5.2.2).
func testResolveEmptyQuery() {
    testing.assertEqual(resolve("http://h/a?q=1", "?"), "http://h/a");
    testing.assertEqual(resolve("http://h/a?q=1", "?#f"), "http://h/a#f");
    testing.assertEqual(resolve("http://h/a?q=1", "#a?b"), "http://h/a?q=1#a?b");
}

# Without a host, a path never turns into an authority, nor its first segment
# into a scheme.
func testAPathStaysAPath() {
    testing.assertEqual(resolve("/", "/.//evil.example/x"), "/.//evil.example/x");
    testing.assertEqual(resolve("/app/page", "..//evil.example/x"), "/.//evil.example/x");
    testing.assertEqual(resolve("urn:x", "/.//evil.example"), "urn:/.//evil.example");
    testing.assertEqual(resolve("http://h/", "/.//x"), "http://h//x");
    testing.assertEqual(resolve("a", "./b:c"), "./b:c");
    def u as Uri;
    $u.path = "//evil.example";
    testing.assertEqual(build($u), "/.//evil.example");
    testing.assertEqual(parse(build($u)).host, "");
    $u.path = "a/b:c";
    testing.assertEqual(build($u), "a/b:c");
    testing.assertEqual(build(parse("///x")), "/x");
}

func testDotSegmentHelpers() {
    testing.assertEqual(removeDotSegments("/a/b/c/./../../g"), "/a/g");
    testing.assertEqual(removeDotSegments("mid/content=5/../6"), "mid/6");
    testing.assertEqual(removeDotSegments("/../a"), "/a"); # ".." at root is dropped
    testing.assertEqual(removeDotSegments("a/./b"), "a/b");
    # Leading and lone dot-segment forms.
    testing.assertEqual(removeDotSegments("../a"), "a");
    testing.assertEqual(removeDotSegments("./a"), "a");
    testing.assertEqual(removeDotSegments("/."), "/");
    testing.assertEqual(removeDotSegments("/.."), "/");
    testing.assertEqual(removeDotSegments("."), "");
    testing.assertEqual(removeDotSegments(".."), "");
    # mergePath edges: base with authority + empty path, and a slashless base path.
    testing.assertEqual(resolve("http://h", "rel"), "http://h/rel");
    def noSlash as Uri init Uri{
        scheme: "",
        user: "",
        host: "",
        port: "",
        path: "noslash",
        query: "",
        fragment: ""
    };
    testing.assertEqual(mergePath($noSlash, false, "x"), "x");
}

# The examples of RFC 3986 section 5.4 (normal and abnormal), base "http://a/b/c/d;p?q".
func testResolveRfcExamples() {
    def cases as map of string to string init {
        "g:h": "g:h",
        "g": "http://a/b/c/g",
        "./g": "http://a/b/c/g",
        "g/": "http://a/b/c/g/",
        "/g": "http://a/g",
        "//g": "http://g",
        "?y": "http://a/b/c/d;p?y",
        "g?y": "http://a/b/c/g?y",
        "#s": "http://a/b/c/d;p?q#s",
        "g#s": "http://a/b/c/g#s",
        "g?y#s": "http://a/b/c/g?y#s",
        ";x": "http://a/b/c/;x",
        "g;x": "http://a/b/c/g;x",
        "g;x?y#s": "http://a/b/c/g;x?y#s",
        "": "http://a/b/c/d;p?q",
        ".": "http://a/b/c/",
        "./": "http://a/b/c/",
        "..": "http://a/b/",
        "../": "http://a/b/",
        "../g": "http://a/b/g",
        "../..": "http://a/",
        "../../": "http://a/",
        "../../g": "http://a/g",
        "../../../g": "http://a/g",
        "../../../../g": "http://a/g",
        "/./g": "http://a/g",
        "/../g": "http://a/g",
        "g.": "http://a/b/c/g.",
        ".g": "http://a/b/c/.g",
        "g..": "http://a/b/c/g..",
        "..g": "http://a/b/c/..g",
        "./../g": "http://a/b/g",
        "./g/.": "http://a/b/c/g/",
        "g/./h": "http://a/b/c/g/h",
        "g/../h": "http://a/b/c/h",
        "g;x=1/./y": "http://a/b/c/g;x=1/y",
        "g;x=1/../y": "http://a/b/c/y",
        "g?y/./x": "http://a/b/c/g?y/./x",
        "g?y/../x": "http://a/b/c/g?y/../x",
        "g#s/./x": "http://a/b/c/g#s/./x",
        "g#s/../x": "http://a/b/c/g#s/../x",
        "http:g": "http:g"
    };
    for (def ref in $cases) {
        testing.assertEqual(resolve("http://a/b/c/d;p?q", $ref), $cases[$ref]);
    }
}

# More dot-segment shapes, and a long path (linear, not quadratic).
func testDotSegmentsMore() {
    testing.assertEqual(removeDotSegments("a/../b"), "/b"); # the RFC's own result
    testing.assertEqual(removeDotSegments("a//b/./"), "a//b/");
    testing.assertEqual(removeDotSegments("/a/b/.."), "/a/");
    testing.assertEqual(removeDotSegments("./../."), "");
    testing.assertEqual(removeDotSegments(""), "");
    def segs as list of string init [];
    def ups as list of string init [];
    def i as int init 0;
    while ($i < 20000) {
        $segs[] = "s";
        $ups[] = "..";
        $i = $i + 1;
    }
    def long as string init "/" + strings.join($segs, "/") + "/" + strings.join($ups, "/") + "/x";
    testing.assertEqual(removeDotSegments($long), "/x");
}

func testParseUserinfoAndScheme() {
    def u as Uri init parse("http://u:p@ss@h:1/x");
    testing.assertEqual($u.user, "u:p@ss");
    testing.assertEqual($u.host, "h");
    testing.assertEqual($u.port, "1");
    # not a scheme name: a relative reference
    def r as Uri init parse("git@host:22/x");
    testing.assertEqual($r.scheme, "");
    testing.assertEqual($r.path, "git@host:22/x");
    testing.assertEqual(parse("1http://x").scheme, "");
    testing.assertEqual(parse("a+b.c-d://h").scheme, "a+b.c-d");
    testing.assertEqual(resolve("http://h/a/b", "git@host:22/x"), "http://h/a/git@host:22/x");
}

func testFileUrls() {
    testing.assertEqual(build(parse("file:///etc/passwd")), "file:///etc/passwd");
    testing.assertEqual(build(parse("file:/etc/passwd")), "file:///etc/passwd");
    testing.assertEqual(resolve("file:///s/a.json", "b.json"), "file:///s/b.json");
    testing.assertEqual(resolve("file:///s/a.json", "#/defs/x"), "file:///s/a.json#/defs/x");
    testing.assertEqual(build(parse("mailto:x@y")), "mailto:x@y");
}

# The authority ends after the host or goes on with ":" and a decimal port of at
# most 65535. Junk after an IP literal's "]" is not dropped silently
# (`http://[::1]junk/` is no host [::1]), and a port is not any text.
func testParseRejectsMalformedAuthority() {
    testing.assertThrowsArgs("parse", ["http://[::1]junk/"], "uri");
    testing.assertThrowsArgs("parse", ["http://[::1/x"], "uri");
    testing.assertThrowsArgs("parse", ["http://a:b:c/x"], "uri");
    testing.assertThrowsArgs("parse", ["http://a:-5/"], "uri");
    testing.assertThrowsArgs("parse", ["http://a:65536/"], "uri");
    testing.assertThrowsArgs("parse", ["http://a:99999999999999999999/"], "uri");
    testing.assertThrowsArgs("resolve", ["http://a:x/", "b"], "uri");
    testing.assertEqual(parse("http://[::1]:65535/x").port, "65535");
    testing.assertEqual(parse("http://a:0080/").port, "0080");
    testing.assertEqual(parse("http://a:/").port, "");
    testing.assertEqual(parse("http://[::1]/").host, "[::1]");
}

func queryTooManyPairs() {
    parseQuery(strings.replicate("a=1&", 10001));
}
# M29.2: the split runs in Go; empty pairs cost nothing, a pair cap is "limit".
func testParseQueryBounded() {
    testing.assertEqual(len(parseQuery(strings.replicate("&", 100000))), 0);
    testing.assertEqual(parseQuery(strings.replicate("a=1&", 10000))["a"], "1");
    testing.assertThrows("queryTooManyPairs", "limit");
}

# SECURITY: a space, control character or backslash makes programs disagree on
# the host (a browser reads `\` as `/` and drops a tab), so none is taken.
func testParseRejectsAmbiguousCharacters() {
    for (def bad in [
        'http://evil.example\@good.example/x',
        'http:/\evil.example',
        '/\evil.example',
        "http://good.example\t.evil.example/",
        "http://a b/",
        " http://a/",
        "http://a/x\n",
        "http://a/?q=a b",
        "http://a/#\u0000",
        "http://a/\u007f"
    ]) {
        testing.assertThrowsArgs("parse", [$bad], "uri");
        testing.assertThrowsArgs("resolve", ["http://h/", $bad], "uri");
    }
    testing.assertEqual(parse("http://a/b%20c%5Cd?x=ü").path, "/b%20c%5Cd");
}
