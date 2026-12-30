# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# feed_test.j - white-box tests for feed.j. Run with:
#
#     jennifer test modules/feed_test.j
#
# The overlay splices feed.j in front of this file, so the tests reach its
# private helpers (rssDate, parseRssDate, parseAtomDate, textOf, kindOf, epoch,
# isSet) by bare identifier as well as its exported surface. Build / parse
# round-trips and date handling are pure; the networked fetch is covered by the
# Go test (cmd/jennifer/feed_test.go).
use testing;

# A fixed instant used across the round-trip tests.
func nowStamp() {
    return time.fromIso("2026-07-20T14:30:00Z");
}

# sample builds a one-entry feed with every field set.
func sample() {
    def e as Entry init entryContent(
        entrySummary(
            entryUpdated(
                entryPublished(
                    entryId(entry("First Post", "https://example.org/1"), "id-1"),
                    nowStamp()),
                nowStamp()),
            "A summary & <tag>"),
        "Full body");
    return add(
        feedAuthor(feedUpdated(feed("My Blog", "https://example.org"), nowStamp()), "Ann"),
        $e);
}

func testFeedConstructorDefaults() {
    def f as Feed init feed("T", "L");
    testing.assertEqual($f.title, "T");
    testing.assertEqual($f.link, "L");
    testing.assertEqual(len($f.entries), 0);
    testing.assertFalse(isSet($f.updated)); # unset by default
}

func testEntryConstructorDefaults() {
    def e as Entry init entry("Title", "Link");
    testing.assertEqual($e.title, "Title");
    testing.assertEqual($e.id, "");
    testing.assertEqual($e.summary, "");
    testing.assertEqual($e.content, "");
    testing.assertFalse(isSet($e.published));
}

func testBuildersAreValueSemantic() {
    def base as Entry init entry("t", "l");
    def withId as Entry init entryId($base, "x");
    testing.assertEqual($base.id, ""); # original untouched
    testing.assertEqual($withId.id, "x");
    def f as Feed init feed("t", "l");
    def added as Feed init add($f, $base);
    testing.assertEqual(len($f.entries), 0); # original untouched
    testing.assertEqual(len($added.entries), 1);
}

func testKindDetection() {
    testing.assertEqual(kind(build("rss", sample())), "rss");
    testing.assertEqual(kind(build("atom", sample())), "atom");
}

func testBuildRejectsUnknownFormat() {
    testing.assertThrows("buildJson", "feed");
}
func buildJson() {
    build("json", sample());
}

func testParseRejectsNonFeed() {
    testing.assertThrows("parseHtml", "feed");
}
func parseHtml() {
    parse("<html><body>nope</body></html>");
}

func testBuildRssStructure() {
    def out as string init build("rss", sample());
    testing.assertContains($out, "<rss");
    testing.assertContains($out, "<channel>");
    testing.assertContains($out, "<item>");
    # A guid that is not a URL says so (RSS 2.0 reads it as a permalink otherwise).
    testing.assertContains($out, "<guid isPermaLink=\"false\">id-1</guid>");
    testing.assertContains($out, "<pubDate>");
}

func testBuildAtomStructure() {
    def out as string init build("atom", sample());
    testing.assertContains($out, "<feed");
    testing.assertContains($out, "<entry>");
    testing.assertContains($out, "<id>id-1</id>");
    testing.assertContains($out, "href=\"https://example.org/1\"");
    testing.assertContains($out, "<content>");
}

func testRssRoundTrip() {
    def f as Feed init parse(build("rss", sample()));
    testing.assertEqual($f.title, "My Blog");
    testing.assertEqual($f.link, "https://example.org");
    testing.assertEqual(len($f.entries), 1);
    def e as Entry init $f.entries[0];
    testing.assertEqual($e.title, "First Post");
    testing.assertEqual($e.link, "https://example.org/1");
    testing.assertEqual($e.id, "id-1");
    testing.assertEqual($e.summary, "A summary & <tag>"); # entities survive
    testing.assertEqual(time.iso($e.published), "2026-07-20T14:30:00Z");
}

func testAtomRoundTrip() {
    def f as Feed init parse(build("atom", sample()));
    testing.assertEqual($f.title, "My Blog");
    testing.assertEqual($f.link, "https://example.org");
    testing.assertEqual(time.iso($f.updated), "2026-07-20T14:30:00Z");
    def e as Entry init $f.entries[0];
    testing.assertEqual($e.title, "First Post");
    testing.assertEqual($e.link, "https://example.org/1"); # from href attribute
    testing.assertEqual($e.id, "id-1");
    testing.assertEqual($e.content, "Full body");
    testing.assertEqual(time.iso($e.published), "2026-07-20T14:30:00Z");
    testing.assertEqual(time.iso($e.updated), "2026-07-20T14:30:00Z");
}

func testEscapingRoundTrip() {
    def e as Entry init entrySummary(entry("Tom & Jerry <fun>", "l"), "a < b && c > d");
    def f as Feed init add(feedUpdated(feedAuthor(feed("F", "L"), "A"), nowStamp()), $e);
    def rss as Entry init parse(build("rss", $f)).entries[0];
    testing.assertEqual($rss.title, "Tom & Jerry <fun>");
    testing.assertEqual($rss.summary, "a < b && c > d");
    def atom as Entry init parse(build("atom", $f)).entries[0];
    testing.assertEqual($atom.title, "Tom & Jerry <fun>");
}

func testUnsetDatesOmitted() {
    def f as Feed init add(feed("F", "L"), entry("e", "l")); # no dates set
    def rss as string init build("rss", $f);
    testing.assertFalse(containsStr($rss, "<pubDate>"));
    testing.assertFalse(containsStr($rss, "<lastBuildDate>"));
    # Atom requires <updated> on the feed and on each entry: an entry with no
    # date of its own takes the feed's, and no <published> is written.
    def atom as string init build("atom", feedAuthor(feedUpdated($f, nowStamp()), "A"));
    testing.assertFalse(containsStr($atom, "<published>"));
    testing.assertEqual(len(strings.split($atom, "<updated>2026-07-20T14:30:00Z</updated>")), 3);
    # And round-trip leaves them unset.
    testing.assertFalse(isSet(parse($rss).entries[0].published));
}

# containsStr: a small substring predicate (the module does not `use strings`,
# so the test imports it below).
func containsStr(haystack as string, needle as string) {
    return strings.contains($haystack, $needle);
}
use strings;

func testRssDateFormat() {
    testing.assertEqual(rssDate(nowStamp()), "Mon, 20 Jul 2026 14:30:00 +0000");
}

func testParseRssDateBothForms() {
    testing.assertEqual(
        time.iso(parseRssDate("Mon, 20 Jul 2026 14:30:00 +0000")),
        "2026-07-20T14:30:00Z");
    # Bare form (no weekday) also parses.
    testing.assertEqual(
        time.iso(parseRssDate("20 Jul 2026 14:30:00 +0000")),
        "2026-07-20T14:30:00Z");
}

func rssBadDate() {
    parseRssDate("not a date");
}
func atomBadDate() {
    parseAtomDate("garbage");
}
func testParseDateStrict() {
    # A malformed date is an error, not a silent epoch.
    testing.assertThrows("rssBadDate", "feed");
    testing.assertThrows("atomBadDate", "feed");
}

# The RFC 822 forms RSS feeds use: GMT / UT / Z and North American zone names,
# a 1-digit day, no seconds, no day name, a 2-digit year, any case.
func testParseRssDateRfc822Forms() {
    def want as int init 1136214245; # 2006-01-02T15:04:05Z
    for (def d in [
        "Mon, 02 Jan 2006 15:04:05 GMT",
        "Mon, 02 Jan 2006 15:04:05 UT",
        "Mon, 02 Jan 2006 15:04:05 Z",
        "Mon, 2 Jan 2006 15:04:05 +0000",
        "Mon, 02 Jan 2006 10:04:05 EST",
        "Mon, 02 Jan 2006 08:04:05 PDT",
        "Mon,02 Jan 2006 15:04:05 GMT",
        "02 Jan 06 15:04:05 GMT",
        "  mon, 02 JAN 2006 15:04:05 gmt  "
    ]) {
        testing.assertEqual(time.unix(parseRssDate($d)), $want);
    }
    testing.assertEqual(
        time.iso(parseRssDate("Mon, 02 Jan 2006 15:04 +0000")),
        "2006-01-02T15:04:00Z");
    testing.assertEqual(time.iso(parseRssDate("1 Jan 99 00:00 GMT")), "1999-01-01T00:00:00Z");
}

func badRssDate(d as string) {
    try {
        parseRssDate($d);
    } catch (e) {
        return $e.kind;
    }
    return "";
}
func testParseRssDateRefusesBadDates() {
    for (def d in [
        "",
        "Mon, 30 Feb 2006 15:04:05 GMT",
        "Mon, 02 Jan 2006 24:00:00 GMT",
        "Mon, 02 Jan 2006 15:04:05",
        "Mon, 02 Jan 2006 15:04:05 A",
        "Mon, 02 Jan 2006 15:04:05 +9999",
        "Xyz, 02 Jan 2006 15:04:05 GMT",
        "02 Jan 206 15:04:05 GMT",
        "2006-01-02T15:04:05Z"
    ]) {
        testing.assertEqual(badRssDate($d), "feed");
    }
}

# parseKind parses a document and returns the kind it threw ("" when none).
func parseKind(doc as string) {
    try {
        parse($doc);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

func testABadDateFailsTheParse() {
    def rss as string init "<rss version=\"2.0\"><channel><title>C</title><item><title>i</title>" +
        "<pubDate>yesterday</pubDate></item></channel></rss>";
    testing.assertEqual(parseKind($rss), "feed");
    def atom as string init "<feed xmlns=\"http://www.w3.org/2005/Atom\"><title>F</title>" +
        "<entry><title>E</title><updated>2024-01-02</updated></entry></feed>";
    testing.assertEqual(parseKind($atom), "feed");
    # an absent date is unset, not an error
    def plain as string init "<rss version=\"2.0\"><channel><title>C</title>" +
        "<item><title>i</title>" +
        "</item></channel></rss>";
    testing.assertFalse(isSet(parse($plain).entries[0].published));
}

# An Atom type="xhtml" construct is the markup inside its XHTML <div>.
func testAtomXhtmlContent() {
    def doc as string init "<feed xmlns=\"http://www.w3.org/2005/Atom\"><title type=\"xhtml\">" +
        "<div xmlns=\"http://www.w3.org/1999/xhtml\">A <i>B</i></div></title>" +
        "<entry><title>E</title>" +
        "<content type=\"xhtml\"><div xmlns=\"http://www.w3.org/1999/xhtml\" class=\"a&gt;b\">" +
        "<p>Hello &amp; <b>world</b></p></div></content>" +
        "<summary type=\"html\">&lt;p&gt;hi&lt;/p&gt;</summary></entry></feed>";
    def f as Feed init parse($doc);
    testing.assertEqual($f.title, "A <i>B</i>");
    testing.assertEqual($f.entries[0].content, "<p>Hello &amp; <b>world</b></p>");
    testing.assertEqual($f.entries[0].summary, "<p>hi</p>");
    def empty as string init "<feed xmlns=\"http://www.w3.org/2005/Atom\"><entry><title>E</title>" +
        "<content type=\"xhtml\"><div xmlns=\"http://www.w3.org/1999/xhtml\"/></content>" +
        "</entry></feed>";
    testing.assertEqual(parse($empty).entries[0].content, "");
    # no div, a div outside XHTML, or text beside the div is malformed
    for (def body in [
        "<content type=\"xhtml\">plain</content>",
        "<content type=\"xhtml\"><div>x</div></content>",
        "<content type=\"xhtml\">t<div xmlns=\"http://www.w3.org/1999/xhtml\">x</div></content>"
    ]) {
        testing.assertEqual(
            parseKind("<feed xmlns=\"http://www.w3.org/2005/Atom\"><entry>" + $body +
                "</entry></feed>"),
            "feed");
    }
}

func testBadEnclosureLengthFailsTheParse() {
    for (def length in ["-5", "abc", "", "1.5"]) {
        def doc as string init "<rss version=\"2.0\"><channel><title>C</title>" +
            "<item><title>i</title>" +
            "<enclosure url=\"https://x/a.mp3\" length=\"" + $length +
            "\" type=\"audio/mpeg\"/></item>" +
            "</channel></rss>";
        testing.assertEqual(parseKind($doc), "feed");
    }
}

func testRssNeedsAChannel() {
    testing.assertEqual(
        parseKind("<rss version=\"2.0\"><title>T</title><item><title>i</title></item></rss>"),
        "feed");
}

func testParseAtomDate() {
    testing.assertEqual(time.iso(parseAtomDate("2026-07-20T14:30:00Z")), "2026-07-20T14:30:00Z");
}

func testTextOfAndKindOf() {
    def root as xml.Value init xml.decode("<rss><channel><title>Hi</title></channel></rss>");
    testing.assertEqual(textOf(xml.get($root, "channel"), "title", {}), "Hi");
    testing.assertEqual(textOf(xml.get($root, "channel"), "missing", {}), "");
    testing.assertEqual(kindOf($root), "rss");
    testing.assertEqual(
        kindOf(xml.decode("<feed xmlns=\"http://www.w3.org/2005/Atom\"></feed>")),
        "atom");
}

func testAtomLink() {
    def e as xml.Value init xml.decode("<entry><link href=\"http://x/1\"/></entry>");
    testing.assertEqual(atomLink($e, {}), "http://x/1");
    testing.assertEqual(atomLink(xml.decode("<entry></entry>"), {}), "");
}

func testEmptyFeedRoundTrips() {
    def f as Feed init feedAuthor(feedUpdated(feed("Empty", "https://x"), nowStamp()), "A");
    testing.assertEqual(len(parse(build("rss", $f)).entries), 0);
    testing.assertEqual(len(parse(build("atom", $f)).entries), 0);
}

# ---- enclosure, author, categories ----

# A podcast-style feed with author, categories and a media enclosure.
func podcast() {
    def e as Entry init entryEnclosure(
        entryCategory(
            entryCategory(entryAuthor(entry("Ep 1", "https://p.example/1"), "Jane Host"), "Tech"),
            "News"),
        "https://p.example/1.mp3",
        12345678,
        "audio/mpeg");
    def f as Feed init feedCategory(
        feedAuthor(feed("Show", "https://p.example"), "Jane Host"),
        "Technology");
    return add($f, $e);
}

func testPodcastRssRoundTrip() {
    def out as string init build("rss", podcast());
    testing.assertContains($out, "<managingEditor>Jane Host</managingEditor>");
    testing.assertContains($out, "<author>Jane Host</author>");
    testing.assertContains($out, "url=\"https://p.example/1.mp3\"");
    testing.assertContains($out, "length=\"12345678\"");
    def f as Feed init parse($out);
    testing.assertEqual($f.author, "Jane Host");
    testing.assertEqual($f.categories[0], "Technology");
    def e as Entry init $f.entries[0];
    testing.assertEqual($e.author, "Jane Host");
    testing.assertEqual(len($e.categories), 2);
    testing.assertEqual($e.categories[0], "Tech");
    testing.assertEqual($e.enclosure.url, "https://p.example/1.mp3");
    testing.assertEqual($e.enclosure.length, 12345678);
    testing.assertEqual($e.enclosure.type, "audio/mpeg");
    testing.assertTrue(hasEnclosure($e));
}

func testPodcastAtomRoundTrip() {
    def out as string init build("atom", feedUpdated(podcast(), nowStamp()));
    testing.assertContains($out, "<name>Jane Host</name>");
    testing.assertContains($out, "term=\"Technology\"");
    testing.assertContains($out, "rel=\"enclosure\"");
    def f as Feed init parse($out);
    testing.assertEqual($f.author, "Jane Host");
    def e as Entry init $f.entries[0];
    testing.assertEqual($e.author, "Jane Host");
    testing.assertEqual(len($e.categories), 2);
    testing.assertEqual($e.enclosure.url, "https://p.example/1.mp3");
    testing.assertEqual($e.enclosure.length, 12345678);
    # the item's alternate link is the page URL, not the enclosure media URL
    testing.assertEqual($e.link, "https://p.example/1");
}

# RSS author falls back to Dublin Core <dc:creator> when <author> is absent.
func testRssAuthorDcCreatorFallback() {
    def x as string init "<rss version=\"2.0\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\">" +
        "<channel>" +
        "<title>C</title><item><title>i</title><dc:creator>Bob</dc:creator></item></channel></rss>";
    testing.assertEqual(parse($x).entries[0].author, "Bob");
}

# A missing enclosure length is 0 (unknown).
func testEnclosureBlankLength() {
    def x as string init "<rss version=\"2.0\"><channel><title>C</title><item><title>i</title>" +
        "<enclosure url=\"http://x/a.mp3\" type=\"audio/mpeg\"/></item></channel></rss>";
    def e as Entry init parse($x).entries[0];
    testing.assertEqual($e.enclosure.length, 0);
    testing.assertEqual($e.enclosure.url, "http://x/a.mp3");
}

# Unset author / categories / enclosure emit nothing and parse back empty.
func testOptionalFieldsOmitted() {
    def out as string init build("rss", add(feed("F", "L"), entry("e", "l")));
    testing.assertFalse(containsStr($out, "managingEditor"));
    testing.assertFalse(containsStr($out, "enclosure"));
    def e as Entry init parse($out).entries[0];
    testing.assertEqual($e.author, "");
    testing.assertEqual(len($e.categories), 0);
    testing.assertFalse(hasEnclosure($e));
}

func testNewBuildersValueSemantic() {
    def base as Entry init entry("t", "l");
    testing.assertEqual(len(entryCategory($base, "x").categories), 1);
    testing.assertEqual(len($base.categories), 0); # original untouched
    testing.assertEqual(entryAuthor($base, "A").author, "A");
    testing.assertEqual($base.author, "");
}

# An empty-string category is skipped on build (as parse drops it), so it does
# not emit a hollow <category></category> and the round-trip count is exact.
func testEmptyCategorySkippedOnBuild() {
    def f as Feed init add(feed("F", "L"), entryCategory(entry("e", "l"), ""));
    def out as string init build("rss", $f);
    testing.assertFalse(containsStr($out, "<category>"));
    testing.assertEqual(len(parse($out).entries[0].categories), 0);
}

# Feed-level and item-level metadata never leak across the nesting boundary.
func testFeedItemMetadataIsolation() {
    def x as string init "<rss version=\"2.0\"><channel><title>C</title>" +
        "<managingEditor>Boss</managingEditor>" +
        "<item><title>i</title><author>Writer</author><category>ItemCat</category></item>" +
        "</channel></rss>";
    def f as Feed init parse($x);
    testing.assertEqual($f.author, "Boss"); # channel author, not the item's
    testing.assertEqual(len($f.categories), 0); # item's category does not leak up
    testing.assertEqual($f.entries[0].author, "Writer");
    testing.assertEqual($f.entries[0].categories[0], "ItemCat");
}

# Feeds are read by namespace, not by the prefixes a document chose: Dublin Core
# under any prefix, and Atom as a default namespace or under a prefix. A <feed>
# outside the Atom namespace is not an Atom feed.
func testNamespacesByUri() {
    def rss as string init "<rss xmlns:creator=\"http://purl.org/dc/elements/1.1/\"><channel>" +
        "<title>T</title>" +
        "<item><title>I</title><creator:creator>ann</creator:creator></item></channel></rss>";
    testing.assertEqual(parse($rss).entries[0].author, "ann");
    def atom as string init "http://www.w3.org/2005/Atom";
    for (def doc in [
        "<feed xmlns=\"{$atom}\"><title>F</title><entry><title>E</title></entry></feed>",
        "<a:feed xmlns:a=\"{$atom}\"><a:title>F</a:title><a:entry><a:title>E</a:title>" +
            "</a:entry></a:feed>"
    ]) {
        def f as Feed init parse($doc);
        testing.assertEqual(kind($doc), "atom");
        testing.assertEqual($f.title, "F");
        testing.assertEqual($f.entries[0].title, "E");
    }
    testing.assertEqual(
        parseKind("<feed><title>F</title><entry><title>E</title></entry></feed>"),
        "feed");
    testing.assertEqual(
        parseKind("<feed xmlns=\"http://example.org/x\"><title>F</title></feed>"),
        "feed");
}

# ---- valid output (RSS 2.0 channel description, Atom required elements) ----

# RSS 2.0 requires title, link and description in every channel.
func testBuildRssHasChannelDescription() {
    def out as string init build("rss", add(feed("F", "https://x"), entry("e", "https://x/1")));
    testing.assertTrue(
        containsStr($out, "<description></description>") or containsStr($out, "<description/>"));
}

# Atom requires an id, a title and an updated date on the feed and every entry,
# and an author on the feed or every entry (RFC 4287 4.1.1, 4.1.2).
func testBuildAtomHasRequiredElements() {
    def e as Entry init entryPublished(entry("e", "https://x/1"), nowStamp());
    def f as Feed init add(feedAuthor(feed("F", "https://x"), "A"), $e);
    def out as string init build("atom", $f);
    testing.assertContains($out, "<id>https://x</id>");
    testing.assertContains($out, "<id>https://x/1</id>");
    # The feed's updated date is the latest entry date when it has none.
    testing.assertEqual(len(strings.split($out, "<updated>2026-07-20T14:30:00Z</updated>")), 3);
    def back as Feed init parse($out);
    testing.assertEqual($back.entries[0].id, "https://x/1");
}

func atomNoLink() {
    build("atom", feedAuthor(feedUpdated(feed("F", ""), nowStamp()), "A"));
}
func atomNoDate() {
    build("atom", add(feedAuthor(feed("F", "https://x"), "A"), entry("e", "https://x/1")));
}
func atomNoAuthor() {
    build("atom", add(feedUpdated(feed("F", "https://x"), nowStamp()), entry("e", "https://x/1")));
}
func atomEntryNoId() {
    def e as Entry init entryContent(entry("e", ""), "body");
    build("atom", add(feedAuthor(feedUpdated(feed("F", "https://x"), nowStamp()), "A"), $e));
}
func atomEntryNoLinkNoContent() {
    def e as Entry init entryId(entry("e", ""), "urn:x:1");
    build("atom", add(feedAuthor(feedUpdated(feed("F", "https://x"), nowStamp()), "A"), $e));
}

# A feed Atom cannot carry is refused rather than written invalid.
func testBuildAtomRefusesIncompleteFeed() {
    testing.assertThrows("atomNoLink", "feed");
    testing.assertThrows("atomNoDate", "feed");
    testing.assertThrows("atomNoAuthor", "feed");
    testing.assertThrows("atomEntryNoId", "feed");
    testing.assertThrows("atomEntryNoLinkNoContent", "feed");
}

func rssControlTitle() {
    build("rss", add(feed("F", "https://x"), entry("Hi\u0001", "https://x/1")));
}
func atomControlAttr() {
    def e as Entry init entryEnclosure(
        entry("e", "https://x/1"),
        "https://x/\u001f.mp3",
        1,
        "audio/mpeg");
    build("atom", add(feedAuthor(feedUpdated(feed("F", "https://x"), nowStamp()), "A"), $e));
}

# A control character XML cannot hold is the module's own "feed" error, not
# the xml library's runtime error.
func testBuildRefusesControlCharacters() {
    testing.assertThrows("rssControlTitle", "feed");
    testing.assertThrows("atomControlAttr", "feed");
}

# Text that is not XML is the module's own error, as a non-feed document is;
# parse and kind agree.
func testNotXmlIsAFeedError() {
    for (def text in ["", "plain text", "<rss><channel>", "<rss></channel></rss>"]) {
        testing.assertEqual(parseKind($text), "feed");
        testing.assertEqual(kindKind($text), "feed");
    }
}
func kindKind(text as string) {
    try {
        kind($text);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# A cap of the xml decoder is not rewrapped: it stays kind "limit".
func testXmlDecoderCapStaysLimit() {
    def doc as string init strings.replicate("<a>", 2000) + strings.replicate("</a>", 2000);
    testing.assertEqual(parseKind($doc), "limit");
    testing.assertEqual(kindKind($doc), "limit");
}

# --- text types and enclosure length ---------------------------------------

func testAtomTextTypesRoundTrip() {
    def atom as string init '<feed xmlns="http://www.w3.org/2005/Atom"><id>i</id>' +
        '<title type="html">a &lt;b&gt;</title><link href="https://e"/>' +
        '<updated>2026-01-01T00:00:00Z</updated><author><name>a</name></author>' +
        '<entry><id>1</id><title type="text">t</title><updated>2026-01-01T00:00:00Z</updated>' +
        '<summary type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><i>s</i></div></summary>' +
        '<content type="html">&lt;p&gt;hi&lt;/p&gt;</content></entry>' +
        '<entry><id>2</id><title>u</title><updated>2026-01-01T00:00:00Z</updated>' +
        '<content type="text/markdown"># hi</content></entry></feed>';
    def f as Feed init parse($atom);
    testing.assertEqual($f.titleType, "html");
    def types as list of string init [];
    for (def e in $f.entries) {
        $types[] = $e.titleType + "," + $e.summaryType + "," + $e.contentType;
    }
    testing.assertEqual($types, [",html,html", ",,text/markdown"]);
    def out as string init build("atom", $f);
    testing.assertContains($out, '<title type="html">a &lt;b&gt;</title>');
    testing.assertContains($out, '<title>t</title>');
    testing.assertContains($out, '<content type="html">&lt;p&gt;hi&lt;/p&gt;</content>');
    testing.assertContains($out, '<content type="text/markdown"># hi</content>');
    testing.assertEqual(parse($out).entries, $f.entries);
}

func buildTyped(field as string, type as string) {
    def e as Entry init entryContent(entry("t", "https://e/1"), "x");
    $e = entrySummary($e, "s");
    if ($field == "content") {
        $e.contentType = $type;
    } else {
        $e.summaryType = $type;
    }
    return build(
        "atom",
        add(feedAuthor(feedUpdated(feed("t", "https://e"), time.fromUnix(1)), "a"), $e));
}
func buildNegativeLength(format as string) {
    def e as Entry init entryEnclosure(
        entry("a", "https://e/1"),
        "https://e/a.mp3",
        -5,
        "audio/mpeg");
    return build(
        $format,
        add(feedAuthor(feedUpdated(feed("t", "https://e"), time.fromUnix(1)), "a"), $e));
}
func testBuildRefusesBadTypesAndLength() {
    testing.assertThrowsArgs("buildTyped", ["content", "xhtml"], "feed");
    testing.assertThrowsArgs("buildTyped", ["content", "application/xml"], "feed");
    testing.assertThrowsArgs("buildTyped", ["content", "image/svg+xml"], "feed");
    testing.assertThrowsArgs("buildTyped", ["summary", "text/markdown"], "feed");
    testing.assertThrowsArgs("buildNegativeLength", ["rss"], "feed");
    testing.assertThrowsArgs("buildNegativeLength", ["atom"], "feed");
}

func atomWith(parts as string) as string {
    return '<feed xmlns="http://www.w3.org/2005/Atom"><id>i</id>' +
        '<updated>2026-01-01T00:00:00Z</updated><entry><id>1</id>' +
        '<updated>2026-01-01T00:00:00Z</updated>' + $parts + '</entry></feed>';
}

# Markup in a text or html construct must be escaped: an element there is
# refused, not dropped from the text. So is a type the construct cannot have.
func testAtomTextHoldsNoElements() {
    for (def bad in [
        '<title type="html">a<b>bold</b>c</title>',
        '<title>a<b>bold</b>c</title>',
        '<summary type="text"><p>x</p></summary>',
        '<content type="html"><p>x</p></content>',
        '<title type="bogus">a</title>',
        '<summary type="text/markdown">a</summary>'
    ]) {
        testing.assertEqual(parseKind(atomWith($bad)), "feed");
    }
    testing.assertEqual(parse(atomWith('<title>a <!-- c -->b</title>')).entries[0].title, "a b");
}

# An XML media type holds one element, returned as its markup; elements anywhere
# a text belongs are refused.
func testContentOfAnXmlType() {
    def head as string init '<feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><entry>';
    def svg as string init '<content type="image/svg+xml"><svg xmlns="http://www.w3.org/2000/svg">' +
        '<g/></svg></content>';
    def got as string init parse($head + $svg + "</entry></feed>").entries[0].content;
    testing.assertContains($got, "<svg");
    testing.assertContains($got, "<g");
    for (def bad in [
        '<content type="application/xml"><a/><b/></content>',
        '<content type="application/xml">x<a/></content>',
        '<content type="text/plain">x<a/></content>',
        '<content type="nonsense">x</content>',
        '<id>1<b/></id>'
    ]) {
        testing.assertEqual(parseKind($head + $bad + "</entry></feed>"), "feed");
    }
    for (def bad in ['<title>a <b>c</b></title>', '<guid>1<b/></guid>', '<author>x<b/></author>']) {
        testing.assertEqual(
            parseKind('<rss version="2.0"><channel><title>t</title><item>' + $bad +
                "</item></channel></rss>"),
            "feed");
    }
}
