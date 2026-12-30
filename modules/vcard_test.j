# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# vcard_test.j - white-box tests for vcard.j. Run with:
#
#     jennifer test modules/vcard_test.j
#
# The overlay splices vcard.j (and, through its include, ical_vcard_shared.inc.j) in front
# of this file, so the tests reach the private helpers (encodeAdr,
# splitStructured, component, escapeText, unescapeText, fold, propName) by bare
# identifier as well as the exported surface. vcard.j already `use`s strings /
# lists, so the overlay only adds testing.
use testing;

func sample() {
    def c as Card init card("Ada Lovelace; Countess");
    $c = withName($c, "Lovelace", "Ada");
    $c = withOrg($c, "Analytical Engines, Ltd.", "Mathematician");
    $c = addEmail($c, "ada@example.com");
    $c = addEmail($c, "countess@example.org");
    $c = addPhone($c, "+44-20-7946-0000");
    $c = addAddress($c, address("12 St James's Sq", "London", "", "SW1Y 4LE", "UK"));
    $c = withUrl($c, "https://example.com/ada");
    $c = withNote($c, "First programmer.\nLoved, notes; and semis.");
    return $c;
}

# --- shared content-line codec (private, from ical_vcard_shared.inc.j) ----------

func testEscapeShared() {
    testing.assertEqual(escapeText("a,b;c"), "a\\,b\\;c");
    testing.assertEqual(unescapeText("a\\,b\\;c"), "a,b;c");
}

func testFoldShared() {
    def long as string init "NOTE:" + strings.replicate("y", 200);
    testing.assertEqual(unfold(fold($long)), $long);
}

# --- structured values (private) --------------------------------------------

func testEncodeAdr() {
    def a as Address init address("1 High St", "Springfield", "IL", "62701", "USA");
    testing.assertEqual(encodeAdr($a), ";;1 High St;Springfield;IL;62701;USA");
}

func testSplitStructured() {
    def parts as list of string init splitStructured("Lovelace;Ada;;;");
    testing.assertEqual(len($parts), 5);
    testing.assertEqual($parts[0], "Lovelace");
    testing.assertEqual($parts[1], "Ada");
    testing.assertEqual($parts[4], "");
}

func testSplitStructuredKeepsEscapedSemicolon() {
    # An escaped `\;` is not a component boundary.
    def parts as list of string init splitStructured("O'Brien\\; Jr;Pat");
    testing.assertEqual(len($parts), 2);
    testing.assertEqual(unescapeText($parts[0]), "O'Brien; Jr");
    testing.assertEqual($parts[1], "Pat");
}

func testComponentOutOfRange() {
    def parts as list of string init splitStructured("a;b");
    testing.assertEqual(component($parts, 0), "a");
    testing.assertEqual(component($parts, 5), ""); # missing component -> ""
}

# --- encode (exported) ------------------------------------------------------

func testEncodeStructure() {
    def text as string init encode(sample());
    testing.assertTrue(strings.startsWith($text, "BEGIN:VCARD\r\n"));
    testing.assertTrue(strings.contains($text, "VERSION:4.0\r\n"));
    testing.assertTrue(strings.contains($text, "FN:Ada Lovelace\\; Countess\r\n"));
    testing.assertTrue(strings.contains($text, "N:Lovelace;Ada;;;\r\n"));
    testing.assertTrue(strings.contains($text, "ORG:Analytical Engines\\, Ltd.\r\n"));
    testing.assertTrue(strings.contains($text, "ADR:;;12 St James's Sq;London;;SW1Y 4LE;UK\r\n"));
    testing.assertTrue(strings.contains($text, "END:VCARD\r\n"));
}

func testEncodeOmitsEmptyFields() {
    def text as string init encode(card("Just A Name"));
    testing.assertTrue(strings.contains($text, "FN:Just A Name\r\n"));
    testing.assertFalse(strings.contains($text, "ORG"));
    testing.assertFalse(strings.contains($text, "TITLE"));
    testing.assertFalse(strings.contains($text, "\r\nN:")); # the N property line (not FN)
    testing.assertFalse(strings.contains($text, "ADR"));
    testing.assertFalse(strings.contains($text, "NOTE"));
}

# --- parse + round-trip (exported) ------------------------------------------

func testRoundTrip() {
    def cards as list of Card init parse(encode(sample()));
    testing.assertEqual(len($cards), 1);
    def c as Card init $cards[0];
    testing.assertEqual($c.formattedName, "Ada Lovelace; Countess");
    testing.assertEqual($c.family, "Lovelace");
    testing.assertEqual($c.given, "Ada");
    testing.assertEqual($c.organization, "Analytical Engines, Ltd.");
    testing.assertEqual($c.title, "Mathematician");
    testing.assertEqual(len($c.emails), 2);
    testing.assertEqual($c.emails[1].value, "countess@example.org");
    testing.assertEqual($c.phones[0].value, "+44-20-7946-0000");
    testing.assertEqual(len($c.addresses), 1);
    testing.assertEqual($c.addresses[0].locality, "London");
    testing.assertEqual($c.addresses[0].postalCode, "SW1Y 4LE");
    testing.assertEqual($c.url, "https://example.com/ada");
    testing.assertEqual($c.note, "First programmer.\nLoved, notes; and semis.");
}

func testEncodeAllAndParseMany() {
    def cards as list of Card init [];
    $cards[] = card("First Person");
    $cards[] = withName(card("Second Person"), "Second", "Person");
    def text as string init encodeAll($cards);
    def back as list of Card init parse($text);
    testing.assertEqual(len($back), 2);
    testing.assertEqual($back[0].formattedName, "First Person");
    testing.assertEqual($back[1].family, "Second");
}

func testParseReadsTypeParameters() {
    def src as string init "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Param User\r\n" +
        "EMAIL;TYPE=work:work@x.com\r\nTEL;TYPE=cell:+15550000\r\nEND:VCARD\r\n";
    def cards as list of Card init parse($src);
    testing.assertEqual(len($cards), 1);
    testing.assertEqual($cards[0].emails[0].value, "work@x.com");
    testing.assertEqual($cards[0].emails[0].type, "work");
    testing.assertEqual($cards[0].phones[0].value, "+15550000");
    testing.assertEqual($cards[0].phones[0].type, "cell");
}

# --- full N, TYPE round-trip, common fields ---

func testFullNameRoundTrip() {
    def c as Card init withFullName(
        card("Dr. Pat O'Brien Jr."),
        "O'Brien",
        "Pat",
        "Q",
        "Dr.",
        "Jr.");
    def back as Card init parse(encode($c))[0];
    testing.assertEqual($back.family, "O'Brien");
    testing.assertEqual($back.given, "Pat");
    testing.assertEqual($back.additional, "Q");
    testing.assertEqual($back.prefixes, "Dr.");
    testing.assertEqual($back.suffixes, "Jr.");
}

func testTypedContactsRoundTrip() {
    def c as Card init addPhoneTyped(
        addEmailTyped(addEmailTyped(card("T"), "w@x.com", "work"), "h@x.com", "home"),
        "+15551234",
        "cell");
    $c = addAddress($c, addressTyped("1 St", "Town", "ST", "00000", "US", "home"));
    def text as string init encode($c);
    testing.assertContains($text, "EMAIL;TYPE=work:w@x.com\r\n");
    testing.assertContains($text, "ADR;TYPE=home:;;1 St;Town;ST;00000;US\r\n");
    def back as Card init parse($text)[0];
    testing.assertEqual($back.emails[0].type, "work");
    testing.assertEqual($back.emails[1].type, "home");
    testing.assertEqual($back.phones[0].type, "cell");
    testing.assertEqual($back.addresses[0].type, "home");
}

# A TYPE value containing a `;` / `:` / `,` is quoted so it cannot inject a
# spurious parameter or truncate the value.
func testTypeParameterQuotedWhenSpecial() {
    def c as Card init card("Z");
    $c = addEmailTyped($c, "e@x.com", "work;X=1");
    def text as string init encode($c);
    testing.assertContains($text, "EMAIL;TYPE=\"work;X=1\":e@x.com\r\n");
    def back as Card init parse($text)[0];
    testing.assertEqual($back.emails[0].value, "e@x.com");
    testing.assertEqual($back.emails[0].type, "work;X=1");
}

func testCommonFieldsRoundTrip() {
    def c as Card init withPhoto(
        withBday(withNickname(card("Ada"), "The Countess"), "18151210"),
        "https://x/ada.jpg");
    $c = addCategory(addCategory($c, "vip"), "math, science");
    def text as string init encode($c);
    testing.assertContains($text, "NICKNAME:The Countess\r\n");
    testing.assertContains($text, "BDAY:18151210\r\n");
    testing.assertContains($text, "PHOTO:https://x/ada.jpg\r\n");
    # the comma inside a category value is escaped; the list separator is not
    testing.assertContains($text, "CATEGORIES:vip,math\\, science\r\n");
    def back as Card init parse($text)[0];
    testing.assertEqual($back.nickname, "The Countess");
    testing.assertEqual($back.bday, "18151210");
    testing.assertEqual($back.photo, "https://x/ada.jpg");
    testing.assertEqual(len($back.categories), 2);
    testing.assertEqual($back.categories[1], "math, science");
}

func testParseOrgTakesFirstComponent() {
    def src as string init "BEGIN:VCARD\r\nFN:X\r\nORG:Acme;Engineering;Backend\r\nEND:VCARD\r\n";
    def cards as list of Card init parse($src);
    testing.assertEqual($cards[0].organization, "Acme");
}

func testParseFoldedNote() {
    def src as string init "BEGIN:VCARD\r\nFN:Folded\r\nNOTE:first part \r\n and second\r\n" +
        "END:VCARD\r\n";
    def cards as list of Card init parse($src);
    testing.assertEqual($cards[0].note, "first part and second");
}

func testParseEmptyYieldsNoCards() {
    testing.assertEqual(len(parse("")), 0);
    testing.assertEqual(len(parse("\r\n\r\n")), 0);
}

func emitBday(value as string) as string {
    return emitLine("BDAY", $value);
}

# A CR / LF in a property value is refused, so it cannot end the line and inject
# a forged property into the .vcf / .ics stream.
func testEmitLineRefusesLineBreaks() {
    testing.assertEqual(emitBday("1990"), "BDAY:1990");
    testing.assertThrowsArgs("emitBday", ["1990\r\nXEVIL:injected"], "vcard");
    testing.assertThrowsArgs("emitBday", ["1990\r"], "vcard");
}

# A TYPE parameter holding a quote cannot inject a parameter.
func testTypeParamCannotInject() {
    def name as string init typedProp("EMAIL", "work\";PREF=1");
    testing.assertEqual(paramValue($name, "TYPE"), "work\";PREF=1");
    testing.assertEqual(paramValue($name, "PREF"), "");
}

# --- strict parsing: VcardError ---------------------------------------------

func crlf(s as string) {
    return strings.replace($s, "\n", "\r\n");
}

# parseFault returns "kind@line" of the error parse throws, or "ok".
func parseFault(text as string) {
    try {
        parse($text);
    } catch (e) {
        if ($e.kind == "vcard") {
            def ve as VcardError init $e;
            return "vcard@{$ve.line}";
        }
        return $e.kind;
    }
    return "ok";
}

func testParseRejectsMalformedCards() {
    testing.assertEqual(parseFault("not a vcard at all"), "vcard@1");
    testing.assertEqual(parseFault(crlf("NOTE:x\nBEGIN:VCARD\nFN:A\nEND:VCARD\n")), "vcard@1");
    # no END:VCARD: reported at its BEGIN
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nVERSION:4.0\nFN:Ada\n")), "vcard@1");
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nFN:A\nBEGIN:VCARD\nFN:B\nEND:VCARD\nEND:VCARD\n")),
        "vcard@3");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nFN:A\nGARBAGE\nEND:VCARD\n")), "vcard@3");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nFN:A\nEND:VCALENDAR\n")), "vcard@3");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nVERSION:5.0\nFN:A\nEND:VCARD\n")), "vcard@2");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nFN:A\nEND:VCARD\njunk\n")), "vcard@4");
}

func testParseRequiresFnExceptIn21() {
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nVERSION:4.0\nN:L;A;;;\nEND:VCARD\n")),
        "vcard@1");
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nVERSION:3.0\nN:L;A;;;\nEND:VCARD\n")),
        "vcard@1");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nN:L;A;;;\nEND:VCARD\n")), "vcard@1");
    def c as Card init parse(crlf("BEGIN:VCARD\nVERSION:2.1\nN:L;A;;;\nEND:VCARD\n"))[0];
    testing.assertEqual($c.family, "L");
}

func testParseErrorIsVcardError() {
    def caught as bool init false;
    try {
        parse(crlf("BEGIN:VCARD\nFN:A\nX\nEND:VCARD\n"));
    } catch (e) {
        $caught = true;
        def ve as VcardError init $e;
        testing.assertEqual($ve.kind, "vcard");
        testing.assertEqual($ve.line, 3);
        testing.assertTrue(strings.startsWith($ve.message, "line 3: "));
    }
    testing.assertTrue($caught);
}

# A property group prefix (`item1.EMAIL`, as Apple Contacts writes) is stripped.
func testParseStripsGroupPrefix() {
    def c as Card init parse(
        crlf("BEGIN:VCARD\nVERSION:3.0\nFN:A\nitem1.EMAIL;type=INTERNET:x@y\n" +
            "item1.X-ABLabel:home\nitem2.TEL:+1\nEND:VCARD\n"))[0];
    testing.assertEqual(len($c.emails), 1);
    testing.assertEqual($c.emails[0].value, "x@y");
    testing.assertEqual($c.emails[0].type, "INTERNET");
    testing.assertEqual($c.phones[0].value, "+1");
    testing.assertEqual(parseFault(crlf("BEGIN:VCARD\nFN:A\n.EMAIL:x\nEND:VCARD\n")), "vcard@3");
}

# vCard 2.1 quoted-printable values decode, soft line breaks included, in their
# CHARSET.
func testParseQuotedPrintable21() {
    def src as string init crlf(
        "BEGIN:VCARD\nVERSION:2.1\nFN;ENCODING=QUOTED-PRINTABLE;CHARSET=UTF-8:Ad=C3=A9\n" +
            "NOTE;QUOTED-PRINTABLE:line one=0D=0Aline =\ntwo\n" +
            "ADR;HOME;ENCODING=QUOTED-PRINTABLE;CHARSET=ISO-8859-1:;;Stra=DFe 1;K=F6ln;;;\n" +
            "TEL;WORK:+1\nEND:VCARD\n");
    def c as Card init parse($src)[0];
    testing.assertEqual($c.formattedName, "Adé");
    testing.assertEqual($c.note, "line one\r\nline two");
    testing.assertEqual($c.addresses[0].street, "Straße 1");
    testing.assertEqual($c.addresses[0].locality, "Köln");
    testing.assertEqual($c.phones[0].value, "+1");
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nVERSION:2.1\nFN;QUOTED-PRINTABLE:a=ZZ\nEND:VCARD\n")),
        "vcard@3");
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nVERSION:2.1\nFN;QUOTED-PRINTABLE:a=C3\nEND:VCARD\n")),
        "vcard@3");
    testing.assertEqual(
        parseFault(
            crlf("BEGIN:VCARD\nVERSION:2.1\nFN;QUOTED-PRINTABLE;CHARSET=X-NONE:a\nEND:VCARD\n")),
        "vcard@3");
}

# A property a card holds at most once (VERSION, N, BDAY) is refused when
# repeated, not read last-wins; the count restarts in each card.
func testParseRejectsRepeatedProperty() {
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\r\nVERSION:3.0\r\nEND:VCARD\r\n"),
        "vcard@4");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\r\nN:a;b;;;\r\nN:c;d;;;\r\nEND:VCARD\r\n"),
        "vcard@5");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\r\nBDAY:1990\r\nBDAY:1991\r\nEND:VCARD\r\n"),
        "vcard@5");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\r\nEND:VCARD\r\nBEGIN:VCARD\r\n" +
            "VERSION:4.0\r\nFN:B\r\nEND:VCARD\r\n"),
        "ok");
}

# A backslash in a 3.0 / 4.0 text value must start `\\` `\;` `\,` `\n` `\N`
# (RFC 6350 3.4); `\q` is refused rather than read as `q`. vCard 2.1 has no such
# escapes, so its backslashes are left alone.
func testParseRejectsInvalidEscape() {
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\\qB\r\nEND:VCARD\r\n"),
        "vcard@3");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\nN:a\\x;b;;;\r\nEND:VCARD\r\n"),
        "vcard@4");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\r\nNOTE:end\\\r\nEND:VCARD\r\n"),
        "vcard@4");
    testing.assertEqual(
        parse("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:A\\, B\\\\C\\nD\r\nEND:VCARD\r\n")[0].formattedName,
        "A, B\\C\nD");
    testing.assertEqual(
        parseFault("BEGIN:VCARD\r\nVERSION:2.1\r\nNOTE:C:\\temp\r\nEND:VCARD\r\n"),
        "ok");
}

# --- vCard 2.1 text, repeats, inline photos, raw values ----------------------

func oneCard(version as string, body as string) as Card {
    return parse(crlf("BEGIN:VCARD\n" + $body + "VERSION:" + $version + "\nFN:x\nEND:VCARD\n"))[0];
}

# 2.1 has only the escape `\;`, wherever VERSION stands in the card.
func testVersion21KeepsBackslashes() {
    def c as Card init oneCard(
        "2.1",
        'NOTE:C:\temp\new\;x' + "\n" + 'N:a\;b;c\d;e\' + "\n" + 'CATEGORIES:p\q,r' + "\n" +
            'ORG:A\;B;Unit' + "\n" + 'ADR:;;S\n 1;L;;;' + "\n");
    testing.assertEqual($c.note, 'C:\temp\new;x');
    testing.assertEqual([$c.family, $c.given, $c.additional], ['a;b', 'c\d', 'e\']);
    testing.assertEqual($c.categories, ['p\q', "r"]);
    testing.assertEqual($c.organization, "A;B");
    testing.assertEqual($c.addresses[0].street, 'S\n 1');
    testing.assertEqual(parse(encode($c))[0].note, $c.note);
}

func testRepeatedProperties() {
    def c as Card init oneCard(
        "4.0",
        "CATEGORIES:a,b\nCATEGORIES:c\nNICKNAME:Al,Bo\nNICKNAME:Cy\nNOTE:one\nNOTE:two\n" +
            "TITLE:t1\nTITLE:t2\nURL:u1\nURL:u2\nORG:o1\nORG:o2\nPHOTO:p1\nPHOTO:p2\nFN:first\n");
    testing.assertEqual($c.categories, ["a", "b", "c"]);
    testing.assertEqual($c.nickname, "Al,Bo,Cy");
    testing.assertEqual(
        [$c.note, $c.title, $c.url, $c.organization, $c.photo, $c.formattedName],
        ["one", "t1", "u1", "o1", "p1", "first"]);
}

func testUrlIsNotText() {
    def c as Card init withUrl(card("x"), "https://e.org/a,b;c");
    testing.assertContains(encode($c), "URL:https://e.org/a,b;c\r\n");
    testing.assertEqual(parse(encode($c))[0].url, $c.url);
    testing.assertEqual(oneCard("4.0", 'URL:https://e.org/a\,b\;c' + "\n").url, $c.url);
}

func encodeNote(note as string) {
    encode(withNote(card("x"), $note));
}
func encodeUrl(url as string) {
    encode(withUrl(card("x"), $url));
}
func encodePhoto(uri as string) {
    encode(withPhoto(card("x"), $uri));
}
func encodeEmailType(type as string) {
    encode(addEmailTyped(card("x"), "e", $type));
}
func testEncodeRefusesControls() {
    testing.assertThrowsArgs("encodeNote", ["a\u0000b"], "vcard");
    testing.assertThrowsArgs("encodeNote", ["a\u001bb"], "vcard");
    testing.assertThrowsArgs("encodeNote", ["a\u007fb"], "vcard");
    testing.assertThrowsArgs("encodeEmailType", ["a\u0007"], "vcard");
    testing.assertThrowsArgs("encodeUrl", ["http://e/\r\nX:1"], "vcard");
    testing.assertThrowsArgs("encodeUrl", ['http:\\e'], "vcard");
    testing.assertThrowsArgs("encodePhoto", ["http://e/\nX:1"], "vcard");
    testing.assertEqual(parse(encode(withNote(card("x"), "a\tb\nc")))[0].note, "a\tb\nc");
}

func testQuotedParameterList() {
    testing.assertEqual(paramValue('TEL;TYPE="work","home"', "TYPE"), "work,home");
    testing.assertEqual(paramValue('TEL;TYPE="a;b,c";PREF=1', "TYPE"), "a;b,c");
    testing.assertEqual(paramValue('TEL;TYPE="a;b",c;PREF=1', "PREF"), "1");
    testing.assertEqual(paramValue('TEL;TYPE=""', "TYPE"), "");
}

func testInlinePhotoBecomesDataUri() {
    def jpeg as string init "data:image/jpeg;base64,/9j/4AAQ";
    def c as Card init oneCard("3.0", "PHOTO;ENCODING=b;TYPE=JPEG:/9j/\n 4AAQ\n");
    testing.assertEqual($c.photo, $jpeg);
    testing.assertContains(encode($c), "PHOTO:" + $jpeg + "\r\n");
    testing.assertEqual(oneCard("2.1", "PHOTO;JPEG;BASE64:/9j/4AAQ\n").photo, $jpeg);
    testing.assertEqual(oneCard("2.1", "PHOTO;ENCODING=BASE64;JPEG:/9j/4AAQ\n").photo, $jpeg);
    testing.assertEqual(
        oneCard("3.0", "PHOTO;ENCODING=b:/9j/4AAQ\n").photo,
        "data:application/octet-stream;base64,/9j/4AAQ");
    testing.assertEqual(oneCard("3.0", "PHOTO;VALUE=uri:http://e/p.jpg\n").photo, "http://e/p.jpg");
    testing.assertEqual(
        parseFault(crlf("BEGIN:VCARD\nVERSION:3.0\nFN:x\nPHOTO;ENCODING=b:/9j*\nEND:VCARD\n")),
        "vcard@4");
}

# What encode refuses to write, parse refuses to read; a quote belongs around a
# whole parameter value.
func testParseRefusesControlsAndStrayQuotes() {
    for (def bad in [
        "4.0\nFN:x\nNOTE:a\u0000b",
        "4.0\nFN:x\nTEL;TYPE=\"a\"\"b\":1",
        "3.0\nFN:x\nTEL;TYPE=a\"b\":1",
        "2.1\nFN:x\nNOTE;ENCODING=QUOTED-PRINTABLE:a=00"
    ]) {
        testing.assertEqual(
            parseFault(crlf("BEGIN:VCARD\nVERSION:" + $bad + "\nEND:VCARD\n")),
            "vcard@4");
    }
    testing.assertEqual(oneCard("2.1", "NOTE;ENCODING=QUOTED-PRINTABLE:a=0D=0Ab\n").note, "a\r\nb");
}

# A 2.1 value of many escaped semicolons is read in time linear in its length.
func testManyEscapedSemicolons() {
    def c as Card init oneCard("2.1", "ORG:" + strings.replicate("a\\;", 50000) + "\n");
    testing.assertEqual(len($c.organization), 100000);
}
