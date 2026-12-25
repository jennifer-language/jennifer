# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# csv_test.j - white-box tests for csv.j. Run with:
#
#     jennifer test modules/csv_test.j
#
# The overlay splices csv.j in front of this file, so the tests reach its
# private helpers (needsQuoteQ, quoteFieldQ, sanitizeField, lineBreaks) by bare
# identifier as well as its exported surface.
use convert;
use task;
use testing;

func testParseBasic() {
    def rows as list of list of string init parse("a,b,c\n1,2,3");
    testing.assertEqual(len($rows), 2);
    testing.assertEqual(len($rows[0]), 3);
    testing.assertEqual($rows[0][0], "a");
    testing.assertEqual($rows[0][2], "c");
    testing.assertEqual($rows[1][1], "2");
}

func testParseQuotedComma() {
    def rows as list of list of string init parse("\"Smith, J\",42");
    testing.assertEqual(len($rows[0]), 2);
    testing.assertEqual($rows[0][0], "Smith, J");
    testing.assertEqual($rows[0][1], "42");
}

func testParseDoubledQuote() {
    def rows as list of list of string init parse("\"he said \"\"hi\"\"\"");
    testing.assertEqual($rows[0][0], "he said \"hi\"");
}

func testParseEmbeddedNewline() {
    def rows as list of list of string init parse("a,\"line1\nline2\"\nb,c");
    testing.assertEqual(len($rows), 2);
    testing.assertEqual($rows[0][1], "line1\nline2");
    testing.assertEqual($rows[1][0], "b");
}

func testParseCRLF() {
    def rows as list of list of string init parse("a,b\r\nc,d\r\n");
    testing.assertEqual(len($rows), 2);
    testing.assertEqual($rows[0][1], "b");
    testing.assertEqual($rows[1][0], "c");
}

func testParseEdges() {
    testing.assertEqual(len(parse("")), 0); # empty input, no rows
    testing.assertEqual(len(parse("a,b\n")), 1); # trailing newline, no extra row
    def e as list of list of string init parse("\"\",x,");
    testing.assertEqual(len($e[0]), 3); # empty quoted, value, trailing empty
    testing.assertEqual($e[0][0], "");
    testing.assertEqual($e[0][1], "x");
    testing.assertEqual($e[0][2], "");
}

func testFormatQuoting() {
    def rows as list of list of string init [];
    $rows[] = ["plain", "has,comma", "has\"quote", "has\nnewline"];
    def out as string init format($rows);
    testing.assertEqual($out, "plain,\"has,comma\",\"has\"\"quote\",\"has\nnewline\"");
}

func testRoundTrip() {
    def src as string init "name,note\n\"Smith, J\",\"a \"\"quote\"\" and, comma\"\nAda,plain";
    def rows as list of list of string init parse($src);
    def back as list of list of string init parse(format($rows));
    testing.assertEqual(len($back), len($rows));
    testing.assertEqual($back[1][0], "Smith, J");
    testing.assertEqual($back[1][1], "a \"quote\" and, comma");
    testing.assertEqual($back[2][1], "plain");
}

func testTSVDelimiter() {
    def rows as list of list of string init parse("a\tb\tc", dialect("\t"));
    testing.assertEqual(len($rows[0]), 3);
    testing.assertEqual($rows[0][1], "b");
    def out as string init format($rows, dialect("\t"));
    testing.assertEqual($out, "a\tb\tc");
}

# The delimiter forms were removed in 0.30.0: calling one is an error.
func testWithFormsRemoved() {
    for (def name in ["parseWith", "formatWith", "formatSafeWith", "readerWith", "writerWith"]) {
        def msg as string init "defined";
        try {
            testing.assertThrowsArgs($name, [], "csv");
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertContains($msg, "function \"{$name}\" is not defined");
    }
}

func testToRecords() {
    def rows as list of list of string init parse("name,age\nAda,36\nGrace,45");
    def recs as list of map of string to string init toRecords($rows);
    testing.assertEqual(len($recs), 2);
    testing.assertEqual($recs[0]["name"], "Ada");
    testing.assertEqual($recs[0]["age"], "36");
    testing.assertEqual($recs[1]["name"], "Grace");
}

# A row of another width than the header, and a header naming a column twice,
# are errors: padding or dropping fields would hide broken input.
func toRecordsShortRow() {
    return toRecords([["a", "b", "c"], ["1", "2"]]);
}
func toRecordsLongRow() {
    return toRecords([["a", "b"], ["1", "2", "3"]]);
}
func toRecordsDuplicateHeader() {
    return toRecords([["a", "a"], ["1", "2"]]);
}
func testToRecordsRejectsBadShapes() {
    testing.assertThrows("toRecordsShortRow", "csv");
    testing.assertThrows("toRecordsLongRow", "csv");
    testing.assertThrows("toRecordsDuplicateHeader", "csv");
}

func testToRecordsEmpty() {
    testing.assertEqual(len(toRecords([])), 0);
}

func testFromRecords() {
    def recs as list of map of string to string init [];
    def one as map of string to string init {};
    $one["name"] = "Ada";
    $one["age"] = "36";
    $recs[] = $one;
    def rows as list of list of string init fromRecords(["name", "age"], $recs);
    testing.assertEqual(len($rows), 2);
    testing.assertEqual($rows[0][0], "name"); # header row
    testing.assertEqual($rows[1][0], "Ada");
    testing.assertEqual($rows[1][1], "36");
}

# A record lacking a header key, one with a key the header does not name, and
# a header naming a column twice are errors.
func fromRecordsMissingKey() {
    return fromRecords(["name", "age"], [{"name": "Ada"}]);
}
func fromRecordsExtraKey() {
    return fromRecords(["name"], [{"name": "Ada", "age": "36"}]);
}
func fromRecordsDuplicateHeader() {
    return fromRecords(["name", "name"], [{"name": "Ada"}]);
}
func testFromRecordsRejectsBadShapes() {
    testing.assertThrows("fromRecordsMissingKey", "csv");
    testing.assertThrows("fromRecordsExtraKey", "csv");
    testing.assertThrows("fromRecordsDuplicateHeader", "csv");
}

func testRecordsRoundTrip() {
    def rows as list of list of string init parse("name,age\nAda,36\nGrace,45");
    def recs as list of map of string to string init toRecords($rows);
    def back as list of list of string init fromRecords(["name", "age"], $recs);
    testing.assertEqual(format($back), format($rows));
}

# White-box: private quoting helpers reached by bare identifier.
func testPrivateNeedsQuote() {
    def d as Dialect init dialect(",");
    testing.assertFalse(needsQuoteQ("plain", $d, false));
    testing.assertTrue(needsQuoteQ("a,b", $d, false));
    testing.assertTrue(needsQuoteQ("a\"b", $d, false));
    testing.assertTrue(needsQuoteQ("a\nb", $d, false));
    testing.assertTrue(needsQuoteQ("a\rb", $d, false));
    testing.assertFalse(needsQuoteQ("a,b", dialect("\t"), false)); # not the delimiter
    testing.assertFalse(needsQuoteQ(" a ", $d, false)); # spaces are data
    $d.trim = true;
    testing.assertTrue(needsQuoteQ(" a ", $d, false)); # trimming would strip them
    $d.comment = "#";
    testing.assertTrue(needsQuoteQ("#x", $d, true)); # would read as a comment line
    testing.assertFalse(needsQuoteQ("#x", $d, false)); # not a record's first field
}

func testPrivateQuoteField() {
    def d as Dialect init dialect(",");
    testing.assertEqual(quoteFieldQ("plain", $d, false), "plain");
    testing.assertEqual(quoteFieldQ("a,b", $d, false), "\"a,b\"");
    testing.assertEqual(quoteFieldQ("a\"b", $d, false), "\"a\"\"b\"");
}

# --- formula-injection mitigation (CWE-1236) ------------------------

# White-box: the private sanitizeField neutraliser.
func testPrivateSanitizeField() {
    testing.assertEqual(sanitizeField("=SUM(A1)"), "'=SUM(A1)");
    testing.assertEqual(sanitizeField("+1"), "'+1");
    testing.assertEqual(sanitizeField("-1"), "'-1");
    testing.assertEqual(sanitizeField("@ref"), "'@ref");
    testing.assertEqual(sanitizeField("\tx"), "'\tx"); # leading tab
    testing.assertEqual(sanitizeField("\rx"), "'\rx"); # leading CR
    testing.assertEqual(sanitizeField("plain"), "plain"); # normal untouched
    testing.assertEqual(sanitizeField(""), ""); # empty untouched
    testing.assertEqual(sanitizeField("a=b"), "a=b"); # only the FIRST char matters
}

func testFormatSafeNeutralises() {
    def rows as list of list of string init [];
    $rows[] = ["=1+2", "+cmd", "-2", "@ref", "\tinj", "normal"];
    def back as list of list of string init parse(formatSafe($rows));
    testing.assertEqual($back[0][0], "'=1+2");
    testing.assertEqual($back[0][1], "'+cmd");
    testing.assertEqual($back[0][2], "'-2");
    testing.assertEqual($back[0][3], "'@ref");
    testing.assertEqual($back[0][4], "'\tinj");
    testing.assertEqual($back[0][5], "normal"); # left alone
}

func testFormatSafeDialect() {
    def rows as list of list of string init [];
    $rows[] = ["=danger", "ok"];
    def out as string init formatSafe($rows, dialect("\t"));
    testing.assertEqual($out, "'=danger\tok");
}

# --- dialects -------------------------------------------------------

func testDialectDefaults() {
    def d as Dialect init dialect(";");
    testing.assertEqual($d.delimiter, ";");
    testing.assertEqual($d.quote, "\"");
    testing.assertEqual($d.comment, "");
    testing.assertFalse($d.trim);
    testing.assertEqual($d.width, 0);
}

# Dialect{} is standard CSV: the omitted dialect, dialect(",") and a Dialect
# made without fields agree.
func testEmptyDialectIsStandard() {
    def empty as Dialect;
    testing.assertEqual($empty, dialect(","));
    def text as string init "a,\"b,c\"\n1,2";
    testing.assertEqual(parse($text, $empty), parse($text));
    def rows as list of list of string init [["a", "b;c"], ["=1", "2"]];
    testing.assertEqual(format($rows, $empty), format($rows));
    testing.assertEqual(formatSafe($rows, $empty), formatSafe($rows));
}

# The deprecated Dialect names still call the merged functions.
func testDeprecatedDialectNames() {
    def d as Dialect init dialect(";");
    testing.assertEqual(parseDialect("a;b", $d), parse("a;b", $d));
    testing.assertEqual(formatDialect([["a", "b"]], $d), "a;b");
    testing.assertEqual(formatSafeDialect([["=a", "b"]], $d), "'=a;b");
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    def w as Writer init writerDialect(fs.open($path, "write"), $d);
    writeRow($w, ["x", "y"]);
    closeWriter($w);
    def r as Reader init readerDialect(fs.open($path, "read"), $d);
    testing.assertEqual(readRow($r), ["x", "y"]);
    closeReader($r);
    fs.remove($path);
}

func testParseDialectSemicolonCommentTrim() {
    def d as Dialect init Dialect{delimiter: ";", quote: "\"", comment: "#", trim: true, width: 0};
    def text as string init "# a header comment\n a ; b ; c \nx;y;z\n# trailing comment";
    def rows as list of list of string init parse($text, $d);
    testing.assertEqual(len($rows), 2);
    testing.assertEqual($rows[0][0], "a"); # unquoted field trimmed
    testing.assertEqual($rows[0][1], "b");
    testing.assertEqual($rows[0][2], "c");
    testing.assertEqual($rows[1][0], "x");
    testing.assertEqual($rows[1][2], "z");
}

func testParseDialectQuotedKeepsWhitespace() {
    # A quoted field keeps its whitespace even under trim=true.
    def d as Dialect init Dialect{delimiter: ";", quote: "\"", comment: "", trim: true, width: 0};
    def rows as list of list of string init parse("\" keep \"; drop ", $d);
    testing.assertEqual($rows[0][0], " keep ");
    testing.assertEqual($rows[0][1], "drop");
}

func testFormatDialect() {
    def rows as list of list of string init [];
    $rows[] = ["a;b", "plain"];
    def d as Dialect init dialect(";");
    # The field carrying the delimiter is quoted with the dialect quote char.
    testing.assertEqual(format($rows, $d), "\"a;b\";plain");
}

# --- streaming reader / writer round-trip ---------------------------

func testStreamCsvRoundTrip() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    def wf as fs.File init fs.open($path, "write");
    def w as Writer init writer($wf);
    writeRow($w, ["name", "note"]);
    writeRow($w, ["Smith, J", "hi"]); # embedded comma forces quoting
    writeRow($w, ["Ada", "plain"]);
    closeWriter($w);

    def rf as fs.File init fs.open($path, "read");
    def r as Reader init reader($rf);
    def rows as list of list of string init [];
    while (not readerEof($r)) {
        def row as list of string init readRow($r);
        if (len($row) > 0) {
            $rows[] = $row;
        }
    }
    closeReader($r);
    fs.remove($path);

    testing.assertEqual(len($rows), 3);
    testing.assertEqual($rows[0][0], "name");
    testing.assertEqual($rows[1][0], "Smith, J"); # quoted comma survived streaming
    testing.assertEqual($rows[1][1], "hi");
    testing.assertEqual($rows[2][1], "plain");
}

func testStreamCsvQuotedNewlineSpansLines() {
    # A quoted field with an embedded newline spans two physical lines; readRow
    # must read the whole record.
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    fs.writeString($path, "a,\"x\ny\"\nb,c\n");

    def rf as fs.File init fs.open($path, "read");
    def r as Reader init reader($rf);
    def first as list of string init readRow($r);
    def second as list of string init readRow($r);
    closeReader($r);
    fs.remove($path);

    testing.assertEqual(len($first), 2);
    testing.assertEqual($first[1], "x\ny");
    testing.assertEqual($second[0], "b");
    testing.assertEqual($second[1], "c");
}

func testLineBreaks() {
    testing.assertEqual(lineBreaks(""), 0);
    testing.assertEqual(lineBreaks("a\nb\r\nc\rd"), 3); # LF, CRLF, bare CR
}

# A delimiter or quote that cannot delimit fields is an error, not a silent
# one-field-per-line parse.
func parseBadDelim() {
    return parse("a;;b", dialect(";;"));
}
func formatBadDelim() {
    return format([["a"]], dialect(""));
}
func formatSafeBadDelim() {
    return formatSafe([["a"]], dialect("\n"));
}
func readerBadQuote() {
    def d as Dialect init dialect(",");
    $d.quote = "";
    return reader(fs.open(fs.makeTempFile("", "csv-", ".csv"), "read"), $d);
}
func writerBadWidth() {
    def d as Dialect init dialect(",");
    $d.width = -2;
    return writer(fs.open(fs.makeTempFile("", "csv-", ".csv"), "write"), $d);
}
func dialectQuoteIsDelim() {
    def d as Dialect init dialect(",");
    $d.quote = ",";
    return parse("a,b", $d);
}
func testBadDelimiterRejected() {
    testing.assertThrows("parseBadDelim", "csv");
    testing.assertThrows("formatBadDelim", "csv");
    testing.assertThrows("formatSafeBadDelim", "csv");
    testing.assertThrows("readerBadQuote", "csv");
    testing.assertThrows("writerBadWidth", "csv");
    testing.assertThrows("dialectQuoteIsDelim", "csv");
}

# The native split path and the scanner agree on quoted fields that hold the
# delimiter, doubled quotes and line breaks, and on CRLF records.
func testQuotedFieldsAcrossPaths() {
    def text as string init "a,\"b,c\",\"say \"\"hi\"\"\"\r\n\"multi\nline\",x,y";
    testing.assertEqual(parse($text), [["a", "b,c", "say \"hi\""], ["multi\nline", "x", "y"]]);
}

# --- strict quoting (RFC 4180) --------------------------------------

# messageOf returns the csv error parse raises on text, or "" when it parses.
func messageOf(text as string) {
    try {
        parse($text);
    } catch (e) {
        return $e.message;
    }
    return "";
}

func testBareQuoteInUnquotedFieldIsAnError() {
    testing.assertEqual(
        messageOf("id,v,w\n1,5\" disk,x\n2,y,z\n"),
        "csv: a quote inside an unquoted field at line 2, column 4");
    testing.assertEqual(
        messageOf("q\"r,s"),
        "csv: a quote inside an unquoted field at line 1, column 2");
}

func testTextAfterClosingQuoteIsAnError() {
    testing.assertEqual(
        messageOf("\"ab\"c,d"),
        "csv: text after a closing quote at line 1, column 5");
    testing.assertEqual(
        messageOf("a,\"b\" "),
        "csv: text after a closing quote at line 1, column 6");
}

func testUnclosedQuoteIsAnError() {
    testing.assertEqual(
        messageOf("a,b\n1,\"x\ny"),
        "csv: the quoted field opened at line 2, column 3 is not closed");
}

func testErrorPositionsCountLinesInsideQuotes() {
    # The quoted field spans lines 1-2; the bad quote is on line 3.
    testing.assertEqual(
        messageOf("\"a\nb\",c\nd,e\"f"),
        "csv: a quote inside an unquoted field at line 3, column 4");
    # Bare CR records go through the scanner and count lines the same way.
    testing.assertEqual(
        messageOf("a,b\rc,d\"x"),
        "csv: a quote inside an unquoted field at line 2, column 4");
}

func testTrimAllowsSpacesAroundQuotedFields() {
    def d as Dialect init dialect(",");
    $d.trim = true;
    testing.assertEqual(parse("a, \"b, c\" ,d", $d), [["a", "b, c", "d"]]);
}

func spacesAroundQuotesUntrimmed() {
    return parse("a, \"b\"");
}
func testSpacesBeforeQuoteWithoutTrimIsAnError() {
    testing.assertThrows("spacesAroundQuotesUntrimmed", "csv");
}

# --- record widths --------------------------------------------------

func testRaggedRecordsAreAnError() {
    testing.assertEqual(messageOf("a,b\nc"), "csv: record 2 has 1 fields, expected 2");
    testing.assertEqual(messageOf("a,b\nc,d,e"), "csv: record 2 has 3 fields, expected 2");
}

func testDialectWidth() {
    def d as Dialect init dialect(",");
    $d.width = -1;
    testing.assertEqual(parse("a,b\nc", $d), [["a", "b"], ["c"]]);
    $d.width = 3;
    testing.assertEqual(parse("a,b,c", $d), [["a", "b", "c"]]);
}

func dialectWidthMismatch() {
    def d as Dialect init dialect(",");
    $d.width = 3;
    return parse("a,b", $d);
}
func dialectWidthInvalid() {
    def d as Dialect init dialect(",");
    $d.width = -2;
    return parse("a", $d);
}
func testDialectWidthErrors() {
    testing.assertThrows("dialectWidthMismatch", "csv");
    testing.assertThrows("dialectWidthInvalid", "csv");
}

# A blank line is a record with one empty field (RFC 4180: a record is one or
# more fields, a field may be empty).
func testBlankLineIsOneEmptyField() {
    testing.assertEqual(parse("a\n\nb"), [["a"], [""], ["b"]]);
    testing.assertEqual(messageOf("a,b\n\nc,d"), "csv: record 2 has 1 fields, expected 2");
}

# --- formatting -----------------------------------------------------

func testFormatUsesCRLF() {
    testing.assertEqual(format([["a", "b"], ["c", "d"]]), "a,b\r\nc,d");
    testing.assertEqual(format([["a", "b"], ["c", "d"]], dialect(";")), "a;b\r\nc;d");
}

func testFormatLoneEmptyFieldRoundTrips() {
    def rows as list of list of string init [["a"], [""], ["b"]];
    testing.assertEqual(format($rows), "a\r\n\"\"\r\nb");
    testing.assertEqual(parse(format($rows)), $rows);
    testing.assertEqual(parse(format([[""]])), [[""]]);
}

# formatRecord writes a row that needs no quoting as one join: each case is a
# row such a shortcut could get wrong (a delimiter, quote or line break inside
# a field, padding under trim, a comment prefix in the first field) next to
# rows it may take. Cases: delimiter, quote, comment, trim, the fields
# (joined with "|"), the record.
func testFormatRecordQuotesWhatTheJoinHides() {
    def cases as list of list of string init [
        [",", "\"", "", "", "a|b|c", "a,b,c"],
        [",", "\"", "", "", "a,b|c", "\"a,b\",c"],
        [",", "\"", "", "", "a|b,|c", "a,\"b,\",c"],
        [",", "\"", "", "", ",||", "\",\",,"],
        [",", "\"", "", "", "a\"b|c", "\"a\"\"b\",c"],
        [",", "\"", "", "", "a|b\nc", "a,\"b\nc\""],
        [",", "\"", "", "", "a\r|b", "\"a\r\",b"],
        [",", "\"", "", "", " a | b ", " a , b "],
        [",", "\"", "", "t", " a |b", "\" a \",b"],
        [",", "\"", "", "t", "a|b\t", "a,\"b\t\""],
        [",", "\"", "", "t", "a|b", "a,b"],
        [",", "\"", "#", "", "#a|b", "\"#a\",b"],
        [",", "\"", "#", "", "a|#b", "a,#b"],
        [",", "\"", "//", "", "/a|b", "/a,b"],
        [";", "'", "", "", "a,b|c'd|e;f", "a,b;'c''d';'e;f'"],
        [";", "'", "", "", "a\"b|c", "a\"b;c"],
        ["\t", "\"", "", "", "a b|\t", "a b\t\"\t\""],
        [",", "\"", "", "", "|", ","],
        [",", "\"", "", "", "||", ",,"],
        [",", "\"", "", "", "é|\U0001F600", "é,\U0001F600"]
    ];
    for (def c in $cases) {
        def d as Dialect init dialect($c[0]);
        $d.quote = $c[1];
        $d.comment = $c[2];
        $d.trim = $c[3] == "t";
        $d.width = -1;
        def row as list of string init strings.split($c[4], "|");
        testing.assertEqual(format([$row], $d), $c[5]);
        testing.assertEqual(parse($c[5], $d), [$row]);
    }
}

func formatEmptyRow() {
    return format([["a"], []]);
}
func formatRaggedRows() {
    return format([["a", "b"], ["c"]]);
}
func testFormatRejectsUnwritableRows() {
    testing.assertThrows("formatEmptyRow", "csv");
    testing.assertThrows("formatRaggedRows", "csv");
}

func testFormatDialectRoundTripsTrimAndComments() {
    def d as Dialect init dialect(",");
    $d.trim = true;
    $d.comment = "#";
    def rows as list of list of string init [[" padded ", "#not a comment"], ["#x", "y"]];
    testing.assertEqual(parse(format($rows, $d), $d), $rows);
    $d.width = -1;
    testing.assertEqual(format([["a", "b"], ["c"]], $d), "a,b\r\nc");
}

# --- streaming reader -----------------------------------------------

# streamed writes text to a temporary file and reads every record back with
# readRow.
func streamed(text as string) {
    return streamedDialect($text, dialect(","));
}

# streamedDialect is streamed under a dialect.
func streamedDialect(text as string, d as Dialect) {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, $text);
    def r as Reader init reader(fs.open($path, "read"), $d);
    defer closeReader($r);
    def rows as list of list of string init [];
    while (not readerEof($r)) {
        $rows[] = readRow($r);
    }
    return $rows;
}

func testReadRowMatchesParse() {
    def inputs as list of string init [
        "a,b\rc,d\re,f\n",
        "id,text\r\n1,\"line1\r\nline2\"\r\n2,x\r\n",
        "a\n\nb\n",
        "a,b\nc,d",
        "a,\"x\ry\",\"\"\"q\"\"\"\r\n",
        "\"\"\r\n\"\"",
        "é,ü\nö,\"ä\nß\"\n"
    ];
    for (def text in $inputs) {
        testing.assertEqual(streamed($text), parse($text));
    }
}

# reader honours every Dialect field as parse does.
func testReadRowDialectMatchesParseDialect() {
    def semi as Dialect init Dialect{
        delimiter: ";",
        quote: "'",
        comment: "#",
        trim: true,
        width: 0
    };
    def any as Dialect init dialect("\t");
    $any.width = -1;
    def multi as Dialect init dialect(",");
    $multi.comment = "//";
    def cases as list of string init [
        "# head\n a ; b \n'x;\ny' ; z\n# tail",
        "  'q\n'  ;'r''s'\r\n#c\r\n1;2",
        "#only\n#comments\n",
        "#a\r#b\rx;y\r"
    ];
    for (def text in $cases) {
        testing.assertEqual(streamedDialect($text, $semi), parse($text, $semi));
    }
    def ragged as string init "a\tb\nc\n\td\te\n";
    testing.assertEqual(streamedDialect($ragged, $any), parse($ragged, $any));
    def slashes as string init "//x\n/,y\n//\n\"//\",z\n";
    testing.assertEqual(streamedDialect($slashes, $multi), parse($slashes, $multi));
    testing.assertEqual(streamedDialect("#only\n#comments", $semi), []);
}

# Comment lines that cross the reader's chunk boundary, and a comment prefix
# split between two chunks.
func testReadRowCommentsAcrossChunks() {
    def d as Dialect init dialect(",");
    $d.comment = "##";
    def long as string init "##" + strings.replicate("c", READ_CHUNK);
    def text as string init $long + "\r\na,b\r\n" + $long + "\n";
    testing.assertEqual(streamedDialect($text, $d), [["a", "b"]]);
    def pad as string init strings.replicate("p", READ_CHUNK - 4);
    def split as string init $pad + ",q\r\n##x\nr,s\n";
    testing.assertEqual(streamedDialect($split, $d), [[$pad, "q"], ["r", "s"]]);
}

# A comment line counts as a line in a later record's error position.
func testReadRowCommentLineNumbers() {
    def d as Dialect init dialect(",");
    $d.comment = "#";
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, "#c\na,b\n#c\nc,d\"e\n");
    def r as Reader init reader(fs.open($path, "read"), $d);
    defer closeReader($r);
    testing.assertEqual(readRow($r), ["a", "b"]);
    def message as string init "";
    try {
        readRow($r);
    } catch (e) {
        $message = $e.message;
    }
    testing.assertEqual($message, "csv: a quote inside an unquoted field at line 4, column 4");
    testing.assertTrue(readerEof($r));
}

func readFixedWidth() {
    def d as Dialect init dialect(",");
    $d.width = 3;
    return streamedDialect("a,b\n", $d);
}
func testReadRowFixedWidth() {
    testing.assertThrows("readFixedWidth", "csv");
    def d as Dialect init dialect(",");
    $d.width = 2;
    testing.assertEqual(streamedDialect("a,b\nc,d", $d), [["a", "b"], ["c", "d"]]);
}

func testReadRowEmptyFile() {
    testing.assertEqual(streamed(""), []);
}

# Records that cross the reader's chunk boundary, including a CRLF split
# between two chunks (the CR is the first chunk's last character).
func testReadRowAcrossChunks() {
    def long as string init strings.replicate("x", READ_CHUNK - 3);
    def text as string init $long + ",a\r\nb,c\r\n";
    testing.assertEqual(streamed($text), [[$long, "a"], ["b", "c"]]);
    def field as string init strings.replicate("y\r\n", READ_CHUNK);
    def quoted as string init "k,\"" + $field + "\"\nm,n\n";
    testing.assertEqual(streamed($quoted), [["k", $field], ["m", "n"]]);
}

# A quoted field over many lines, each with an escaped quote, is read in
# linear time: the reader once re-checked the record from its start at every
# line break (5000 lines took minutes).
func testReadRowLongQuotedField() {
    def field as string init strings.replicate("x\"y\n", 5000);
    def text as string init "a,\"" + strings.replace($field, '"', '""') + "\"\nb,c\n";
    testing.assertEqual(streamed($text), [["a", $field], ["b", "c"]]);
}

# The quoting check that decides whether a line break is inside a quoted field
# stops a record at a fault, whichever line of the field it is on.
func testReadRowQuotingFaultsInMultilineFields() {
    def rows as list of string init [];
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, "a,\"b\nc\"d\ne,f\n\"g\"\"\nh\"\"\"\n");
    def r as Reader init reader(fs.open($path, "read"));
    defer closeReader($r);
    while (not readerEof($r)) {
        try {
            $rows[] = strings.join(readRow($r), "|");
        } catch (e) {
            $rows[] = $e.message;
        }
    }
    testing.assertEqual(
        $rows,
        [
            "csv: text after a closing quote at line 2, column 3",
            "e|f",
            "csv: record 3 has 1 fields, expected 2"
        ]);
}

# A malformed record is consumed before its error, so reading goes on with the
# next record; a stray quote does not swallow the rest of the file.
func testReadRowErrorsAndContinues() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, "id,v\n1,5\" disk\n2,y\n3\n4,z\n");
    def r as Reader init reader(fs.open($path, "read"));
    defer closeReader($r);
    testing.assertEqual(readRow($r), ["id", "v"]);
    def messages as list of string init [];
    def rows as list of list of string init [];
    while (not readerEof($r)) {
        try {
            $rows[] = readRow($r);
        } catch (e) {
            $messages[] = $e.message;
        }
    }
    testing.assertEqual($rows, [["2", "y"], ["4", "z"]]);
    testing.assertEqual(
        $messages,
        [
            "csv: a quote inside an unquoted field at line 2, column 4",
            "csv: record 4 has 1 fields, expected 2"
        ]);
}

# --- streaming writer -----------------------------------------------

func testWriteRowCRLFAndLoneEmptyField() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"));
    writeRow($w, ["a", "b,c"]);
    writeRow($w, ["", ""]);
    closeWriter($w);
    testing.assertEqual(fs.readString($path), "a,\"b,c\"\r\n,\r\n");
    def w1 as Writer init writer(fs.open($path, "write"));
    writeRow($w1, [""]);
    closeWriter($w1);
    testing.assertEqual(fs.readString($path), "\"\"\r\n");
    testing.assertEqual(streamed(fs.readString($path)), [[""]]);
}

func writeRaggedRow() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"));
    defer closeWriter($w);
    writeRow($w, ["a", "b"]);
    writeRow($w, ["c"]);
}
func writeEmptyRow() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"));
    defer closeWriter($w);
    writeRow($w, []);
}
# writer writes what format writes, and reader reads it
# back: quote, trimming, comment prefix and width.
func testWriteRowDialectRoundTrip() {
    def d as Dialect init Dialect{delimiter: ";", quote: "'", comment: "#", trim: true, width: -1};
    def rows as list of list of string init [
        ["#not a comment", " pad "],
        ["it's"],
        ["a;b", "", "c"]
    ];
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"), $d);
    for (def row in $rows) {
        writeRow($w, $row);
    }
    closeWriter($w);
    testing.assertEqual(fs.readString($path), format($rows, $d) + "\r\n");
    testing.assertEqual(streamedDialect(fs.readString($path), $d), $rows);
}

func writeFixedWidth() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def d as Dialect init dialect(",");
    $d.width = 3;
    def w as Writer init writer(fs.open($path, "write"), $d);
    defer closeWriter($w);
    writeRow($w, ["a", "b"]);
}
func testWriteRowRejectsUnwritableRows() {
    testing.assertThrows("writeFixedWidth", "csv");
    testing.assertThrows("writeRaggedRow", "csv");
    testing.assertThrows("writeEmptyRow", "csv");
}

# --- JSON records ------------------------------------------------------

func testFromJsonTakesKeysInOrderFirstSeen() {
    def v as json.Value init json.decode(
        '[{"name": "ada", "age": 36, "admin": true}, {"name": "bob", "score": 1.5, "age": null}]');
    testing.assertEqual(
        fromJson($v, []),
        [["name", "age", "admin", "score"], ["ada", "36", "true", ""], ["bob", "", "", "1.5"]]);
    # A header picks and orders the columns; a key it leaves out is missing.
    testing.assertEqual(
        fromJson($v, ["score", "name", "age", "admin"])[1],
        ["", "ada", "36", "true"]);
    testing.assertEqual(fromJson(json.decode("[]"), []), []);
    # Keys with `/` and `~` reach their values (JSON Pointer escaping).
    testing.assertEqual(
        fromJson(json.decode('[{"a/b": "x", "c~d": "y"}]'), []),
        [["a/b", "c~d"], ["x", "y"]]);
}

func fromJsonNotAList() {
    fromJson(json.decode('{"a": 1}'), []);
}
func fromJsonNotObjects() {
    fromJson(json.decode('[{"a": 1}, 2]'), []);
}
func fromJsonNested() {
    fromJson(json.decode('[{"a": {"b": 1}}]'), []);
}
func fromJsonNestedList() {
    fromJson(json.decode('[{"a": [1]}]'), []);
}
func fromJsonUnknownKey() {
    fromJson(json.decode('[{"a": 1, "b": 2}]'), ["a"]);
}
func fromJsonDuplicateHeader() {
    fromJson(json.decode('[{"a": 1}]'), ["a", "a"]);
}
func testFromJsonRefuses() {
    testing.assertThrows("fromJsonNotAList", "csv");
    testing.assertThrows("fromJsonNotObjects", "csv");
    testing.assertThrows("fromJsonNested", "csv");
    testing.assertThrows("fromJsonNestedList", "csv");
    testing.assertThrows("fromJsonUnknownKey", "csv");
    testing.assertThrows("fromJsonDuplicateHeader", "csv");
}

func testToJsonKeepsStrings() {
    def v as json.Value init toJson(parse("name,age,zip\nada,36,007\nbob,,x"));
    testing.assertEqual(
        json.encode($v),
        '[{"name":"ada","age":"36","zip":"007"},{"name":"bob","age":"","zip":"x"}]');
    testing.assertEqual(json.encode(toJson([])), "[]");
    # String values round-trip through fromJson.
    def rows as list of list of string init [["a", "b"], ["1", "x,y"], ["", "\"q\""]];
    testing.assertEqual(fromJson(toJson($rows), []), $rows);
}

func toJsonEmptyName() {
    toJson([["a", ""], ["1", "2"]]);
}
func toJsonDuplicate() {
    toJson([["a", "a"], ["1", "2"]]);
}
func toJsonShortRow() {
    toJson([["a", "b"], ["1"]]);
}
func testToJsonRefuses() {
    testing.assertThrows("toJsonEmptyName", "csv");
    testing.assertThrows("toJsonDuplicate", "csv");
    testing.assertThrows("toJsonShortRow", "csv");
}

# --- whole-text parsing without a per-character list ------------------

# A text with bare-CR record separators longer than strings.chars takes is
# parsed like any other: CR files once went through a scanner that listed
# every character (4194304 at most).
func testParseLongBareCRText() {
    def long as string init strings.replicate("x", 4194304);
    def rows as list of list of string init parse($long + "\ry\r");
    testing.assertEqual(len($rows), 2);
    testing.assertEqual(len($rows[0][0]), 4194304);
    testing.assertEqual($rows[1], ["y"]);
}

# A stray quote in such a text is a csv error with its position.
func testParseLongBareCRTextStrayQuote() {
    def long as string init strings.replicate("x", 4194304);
    def kind as string init "";
    def message as string init "";
    try {
        parse($long + "\ra\"b\r");
    } catch (e) {
        $kind = $e.kind;
        $message = $e.message;
    }
    testing.assertEqual($kind, "csv");
    testing.assertEqual($message, "csv: a quote inside an unquoted field at line 2, column 2");
}

# Records, CRLFs and multi-line quoted fields that straddle the blocks a long
# text is cut into parse as they do in a short one.
func testParseAcrossBlocks() {
    def pad as string init strings.replicate("p", 65530);
    def field as string init "q\r\nr\ns\rt";
    def text as string init $pad + ",a\r\nb,\"" + $field + "\"\r\n" + $pad + "x,\"\"\"\"\rc,d";
    def want as list of list of string init [
        [$pad, "a"],
        ["b", $field],
        [$pad + "x", "\""],
        ["c", "d"]
    ];
    testing.assertEqual(parse($text), $want);
    testing.assertEqual(streamed($text), $want);
    def long as string init strings.replicate("ab\n", 30000) + "x\"y\n" +
        strings.replicate("c\n", 9);
    def quoted as string init "k,\"" + strings.replace($long, "\"", "\"\"") + "\"\nm,n";
    testing.assertEqual(parse($quoted), [["k", $long], ["m", "n"]]);
    testing.assertEqual(
        messageOf($quoted + "\"\n"),
        "csv: a quote inside an unquoted field at line 30012, column 4");
}

# --- streaming reader: record cap ---------------------------------------

# A record over 16 MiB is kind "limit" and stops the reader; one at the cap
# is read.
func testReadRowRecordCap() {
    def cap as int init 16777216;
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, strings.replicate("x", $cap) + "\na\n");
    def r1 as Reader init reader(fs.open($path, "read"));
    defer closeReader($r1);
    testing.assertEqual(len(readRow($r1)[0]), $cap);
    testing.assertEqual(readRow($r1), ["a"]);
    fs.writeString($path, "a\n\"" + strings.replicate("y\n", $cap // 2) + "\"\nb\n");
    def r as Reader init reader(fs.open($path, "read"));
    defer closeReader($r);
    testing.assertEqual(readRow($r), ["a"]);
    def kind as string init "";
    try {
        readRow($r);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "limit");
    testing.assertTrue(readerEof($r));
    testing.assertEqual(readRow($r), []);
}

# With trimming, a quote after the spaces that follow a closing quote is a
# fault that ends its record at the line break, as any other fault does.
func testReadRowTrimFaultEndsRecord() {
    def d as Dialect init dialect(",");
    $d.trim = true;
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, "\"a\" \"b\nc,d\n");
    def r as Reader init reader(fs.open($path, "read"), $d);
    defer closeReader($r);
    def kind as string init "";
    try {
        readRow($r);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "csv");
    testing.assertEqual(readRow($r), ["c", "d"]);
}

# --- dialect checks ---------------------------------------------------

# A comment prefix holding the delimiter, the quote or a line break is refused
# wherever a dialect is used: a record could read back as a comment.
func commentHoldsDelim() {
    def d as Dialect init dialect(",");
    $d.comment = ",";
    return parse("a,b", $d);
}
func commentHoldsQuote() {
    def d as Dialect init dialect(",");
    $d.comment = "#\"";
    return format([["a"]], $d);
}
func commentHoldsLF() {
    def d as Dialect init dialect(",");
    $d.comment = "#\n";
    return writer(fs.open(fs.makeTempFile("", "csv-", ".csv"), "write"), $d);
}
func commentHoldsCR() {
    def d as Dialect init dialect(";");
    $d.comment = "\r";
    return reader(fs.open(fs.makeTempFile("", "csv-", ".csv"), "read"), $d);
}
func testCommentPrefixChecked() {
    testing.assertThrows("commentHoldsDelim", "csv");
    testing.assertThrows("commentHoldsQuote", "csv");
    testing.assertThrows("commentHoldsLF", "csv");
    testing.assertThrows("commentHoldsCR", "csv");
}

# formatSafe refuses a quote a spreadsheet reads as the start of a formula:
# every quoted field would begin with it.
func safeQuoteEquals() {
    def d as Dialect init dialect(",");
    $d.quote = "=";
    return formatSafe([["a,b", "c"]], $d);
}
func safeQuoteTab() {
    def d as Dialect init dialect(",");
    $d.quote = "\t";
    return formatSafe([["a"]], $d);
}
func testFormatSafeRefusesFormulaQuote() {
    testing.assertThrows("safeQuoteEquals", "csv");
    testing.assertThrows("safeQuoteTab", "csv");
    def d as Dialect init dialect(",");
    $d.quote = "'";
    testing.assertEqual(formatSafe([["=a,b", "c"]], $d), "'''=a,b',c");
}

# --- JSON edge cases ----------------------------------------------------

# No objects give the header row alone, or no rows without a header, which
# format writes as "".
func testFromJsonEmpty() {
    testing.assertEqual(fromJson(json.decode("[]"), ["a", "b"]), [["a", "b"]]);
    testing.assertEqual(fromJson(json.decode("[]"), []), []);
    testing.assertEqual(format(fromJson(json.decode("[]"), [])), "");
    testing.assertEqual(format(fromJson(json.decode("[]"), ["a"])), "a");
}

func fromJsonEmptyKey() {
    fromJson(json.decode('[{"": 1, "a": 2}]'), []);
}
func fromJsonEmptyHeaderName() {
    fromJson(json.decode('[{"a": 1}]'), ["", "a"]);
}
func fromJsonNoKeys() {
    fromJson(json.decode('[{}, {}]'), []);
}
func testFromJsonRefusesUnwritableColumns() {
    testing.assertThrows("fromJsonEmptyKey", "csv");
    testing.assertThrows("fromJsonEmptyHeaderName", "csv");
    testing.assertThrows("fromJsonNoKeys", "csv");
}

# --- injection-safe streaming writer ----------------------------------------

func writeSafeFormulaQuote() {
    def d as Dialect init dialect(",");
    $d.quote = "@";
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"), $d);
    defer closeWriter($w);
    writeRowSafe($w, ["a"]);
}
func testWriteRowSafe() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    def w as Writer init writer(fs.open($path, "write"));
    writeRowSafe($w, ["=SUM(A1)", "-5", "a,b"]);
    writeRowSafe($w, ["@x", "\tt", "ok"]);
    closeWriter($w);
    def rows as list of list of string init [["=SUM(A1)", "-5", "a,b"], ["@x", "\tt", "ok"]];
    testing.assertEqual(fs.readString($path), formatSafe($rows) + "\r\n");
    testing.assertThrows("writeSafeFormulaQuote", "csv");
}

# --- table size cap -----------------------------------------------------

# Objects that share no keys: the table has the square of their number.
func fromJsonSparse() {
    def parts as list of string init [];
    for (def i in 0..3200) {
        $parts[] = '{"k' + convert.toString($i) + '":1}';
    }
    fromJson(json.decode("[" + strings.join($parts, ",") + "]"), []);
}
func fromJsonWideHeader() {
    def header as list of string init [];
    for (def i in 0..2001) {
        $header[] = "c{$i}";
    }
    fromJson(json.decode("[" + strings.replicate('{},', 4999) + '{}]'), $header);
}
func testFromJsonFieldCap() {
    testing.assertThrows("fromJsonSparse", "limit");
    testing.assertThrows("fromJsonWideHeader", "limit");
    testing.assertEqual(
        fromJson(json.decode('[{"a":1},{"b":2,"c":3}]'), []),
        [["a", "b", "c"], ["1", "", ""], ["", "2", "3"]]);
}

# --- cancelled calls ------------------------------------------------------

# afterCancel waits for the task's cancellation, so the next loop the task runs
# throws "cancelled".
func afterCancel() {
    try {
        def turns as int init 0;
        while ($turns >= 0) {
            $turns = $turns + 1;
        }
    } catch (e) {
        return $e.kind;
    }
}
# readKind runs a reader call in a task of its own with a time limit, so a
# reader left without its state fails the test instead of hanging it.
func readKind(r as Reader, eof as bool) as string {
    def t as task of string init spawn {
        try {
            if ($eof) {
                readerEof($r);
            } else {
                readRow($r);
            }
        } catch (e) {
            return $e.kind;
        }
        return "";
    };
    return task.waitTimeout($t, 10000);
}
func cancelledReader(path as string, eof as bool) as Reader {
    def d as Dialect init dialect(",");
    $d.comment = "#";
    def r as Reader init reader(fs.open($path, "read"), $d);
    def t as task of string init spawn {
        afterCancel();
        if ($eof) {
            readerEof($r);
        } else {
            readRow($r);
        }
        return "";
    };
    task.cancel($t);
    try {
        task.wait($t);
    } catch (e) {
        testing.assertEqual($e.kind, "cancelled");
    }
    return $r;
}
func testCancelledReadLeavesNoReaderHanging() {
    def path as string init fs.makeTempFile("", "csv-", ".csv");
    defer fs.remove($path);
    fs.writeString($path, "a,b\n1,2\n");
    for (def eof in [false, true]) {
        def r as Reader init cancelledReader($path, $eof);
        testing.assertEqual(readKind($r, false), "closed");
        testing.assertEqual(readKind($r, true), "closed");
        testing.assertEqual(readKind($r, false), "closed");
        closeReader($r);
    }
}
