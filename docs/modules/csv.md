# `csv` - RFC 4180 comma-separated values

Import with `import "csv.j" as csv;`. Parses CSV text into rows of string
fields and formats rows back into text. Pure Jennifer over the `strings`,
`lists`, `maps`, `json`, `encoding`, `fs` and `channel` libraries, so it runs on
either binary. The delimiter is configurable, so the same code reads and writes
TSV and other single-character-separated formats. Parsing is strict: malformed
quoting and records of different widths are errors, never silently repaired.

| Step | How |
| ---- | --- |
| Lines | index searches and `strings.split` on LF and CR, in blocks (65536 characters for `parse`, 4096 for the reader) |
| Records | a line with an even number of quotes ends its record; any other is checked quote by quote, so a stray quote ends its record at the line break |
| Fields | `strings.split` on the delimiter; a record the split cannot take (a quoting fault, spaces around a quoted field with `trim`) is scanned field by field with index searches, which accepts it or names the fault |

No step walks the text one character at a time, so time and memory grow
linearly with the input, whatever its line breaks.

```jennifer
use io;
import "csv.j" as csv;

def rows as list of list of string init csv.parse("name,note\n\"Smith, J\",hi");
io.printf("%s | %s\n", $rows[1][0], $rows[1][1]);        # Smith, J | hi

def recs as list of map of string to string init csv.toRecords($rows);
io.printf("%s\n", $recs[0]["note"]);                      # hi
```

Runnable: [`examples/modules/csv_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/csv_demo.j).

## Surface

| Call                              | Returns                          | Notes                                                                        |
| --------------------------------- | -------------------------------- | ---------------------------------------------------------------------------- |
| `csv.parse(s)`                    | `list of list of string`         | Parse standard comma-delimited CSV into rows of fields.                      |
| `csv.format(rows)`                | `string`                         | Encode rows as comma-delimited CSV; quotes fields that need it. **Unsafe for spreadsheets** (see below). |
| `csv.formatSafe(rows)`            | `string`                         | Like `format`, but neutralises spreadsheet formula injection. The export-to-spreadsheet path. |
| `csv.dialect(delim)`              | `csv.Dialect`                    | A dialect with the given delimiter and defaults (quote `"`, no comment, no trim, width 0); `csv.dialect("\t")` for TSV. |
| `csv.parseDialect(text, d)`       | `list of list of string`         | Parse under a `csv.Dialect` (delimiter, quote, comment-line skip, trim, record width). |
| `csv.formatDialect(rows, d)`      | `string`                         | Format under a `csv.Dialect` (delimiter, quote and width).                   |
| `csv.formatSafeDialect(rows, d)`  | `string`                         | Like `formatDialect`, injection-neutralised.                                 |
| `csv.toRecords(rows)`             | `list of map of string to string`| Treat row 0 as a header; map each later row to a header-keyed record.        |
| `csv.fromRecords(header, records)`| `list of list of string`         | Inverse: a header row followed by one row per record, in `header` order.     |
| `csv.fromJson(v, header)`        | `list of list of string`         | A JSON list of objects as rows, header first; `[]` takes the keys in the order first seen. See [JSON records](#json-records). |
| `csv.toJson(rows)`                | `json.Value`                     | Rows (header first) as a JSON list of objects, every value a string. |
| `csv.reader(file)` / `readerDialect(file, d)` | `csv.Reader`         | Wrap an open read-mode `fs.File` as a streaming reader.                      |
| `csv.readRow(reader)`             | `list of string`                 | Read the next record, as `parse` would; `[]` once none is left.              |
| `csv.readerEof(reader)`           | `bool`                           | True once no further record remains; loop `while (not readerEof($r))`.       |
| `csv.writer(file)` / `writerDialect(file, d)` | `csv.Writer`         | Wrap an open write/append-mode `fs.File` as a streaming writer.              |
| `csv.writeRow(writer, fields)`    | `null`                           | Append one quoted-as-needed record terminated by CRLF. **Unsafe for spreadsheets.** |
| `csv.writeRowSafe(writer, fields)` | `null`                          | Like `writeRow`, injection-neutralised as `formatSafe` is.                   |
| `csv.MAX_RECORD_BYTES`            | `int`                            | 16777216: the largest record `readRow` frames, in UTF-8 bytes.              |
| `csv.closeReader(reader)` / `closeWriter(writer)` | `null`         | Close the underlying file handle.                                            |

## Parsing (RFC 4180)

`parse` and `parseDialect` implement the [RFC 4180](https://www.rfc-editor.org/rfc/rfc4180)
rules:

- Fields are separated by the delimiter (a comma by default); records by
  `CRLF`, `LF` or a bare `CR` outside quotes (RFC 4180 names only `CRLF`; the
  other two are what real files use).
- A field wrapped in `"` may contain the delimiter, line breaks, and
  quotes; an embedded quote is written doubled (`""`) and decodes to one.
  Spaces are part of a field.
- An empty input yields no rows; a trailing record separator does **not**
  add an empty trailing row. A separator with nothing after it *within* a
  record is a real empty field (`a,` is two fields, the second empty), and a
  blank line is a record with one empty field, `[""]`.
- Every record must have as many fields as the first (RFC 4180 section 2.4);
  `Dialect.width` changes the rule.
- Any other use of the quote is an error with its position: a quote inside an
  unquoted field (`5" disk`), text after a closing quote (`"ab"c`), and a quote
  that is never closed.
- The delimiter and the quote must each be one character, not a line break,
  and differ from each other.

Every fault is an `Error{kind: "csv"}`:

```text
csv: a quote inside an unquoted field at line 2, column 4
csv: text after a closing quote at line 1, column 5
csv: the quoted field opened at line 2, column 3 is not closed
csv: record 2 has 1 fields, expected 2
```

Lines count from 1 and include those inside quoted fields and comment lines;
columns count characters from 1. Other numbers in messages:

| Message names | Counts |
| ------------- | ------ |
| `record N` (parse, `readRow`) | records from 1, comment lines not counted |
| `row N` (`format`, `writeRow`, `toRecords`, `toJson`) | rows of the list from 1; for `toRecords` / `toJson` the header is row 1 |
| `record N` (`fromRecords`) | records of the list from 1 |
| `element N` (`fromJson`) | the 0-based index in the JSON list, as a JSON Pointer names it |

A UTF-8 byte order mark is not stripped: it stays at the start of the first
field (with a header, the first column name). Remove it first if the input
may carry one (`strings.trimPrefix(text, "\uFEFF")`).

```jennifer
import "csv.j" as csv;

# Embedded comma, doubled quote, and newline all survive.
def rows as list of list of string init csv.parse("\"Smith, J\",\"said \"\"hi\"\"\",\"two\nlines\"");
# rows[0] == ["Smith, J", "said \"hi\"", "two\nlines"]
```

## Formatting

`format` / `formatDialect` are the inverse. A field is quoted only when it
carries the delimiter, a quote, or a line break; embedded quotes double.
Records are joined with `CRLF` (RFC 4180) and **no trailing line break**, so
`parse(format(rows))` returns the rows:

```jennifer
use io;
import "csv.j" as csv;

def rows as list of list of string init [];
$rows[] = ["plain", "has,comma", "q\"uote"];
io.printf("%s\n", csv.format($rows));
# plain,"has,comma","q""uote"
```

- A row that is one empty field is written `""`: unquoted it would be an
  empty line, which at the end of the text reads back as no record.
- A row with no fields cannot be written (a CSV record has at least one) and
  is an error, as are rows of different widths.
- Only the **record separators** normalise: an `LF`- or `CR`-terminated input
  re-emits with `CRLF` between records. Line breaks *inside* a quoted field
  are field content and pass through verbatim.

## Spreadsheet formula injection (use `formatSafe`)

**`format` / `formatDialect` are UNSAFE for a CSV that a spreadsheet will
open.** RFC 4180 quoting does not stop CSV formula injection
([CWE-1236](https://cwe.mitre.org/data/definitions/1236.html)): a field
whose first character is `=`, `+`, `-`, `@`, a tab (`0x09`), or a CR
(`0x0D`) is interpreted by Excel and Google Sheets as a **formula** on
import, so a value like `=SUM(...)`, or a payload like
`=cmd|'/c calc'!A1`, executes in the victim's spreadsheet.

`formatSafe` / `formatSafeDialect` (and `writeRowSafe` for the streaming
writer) behave like `format` / `formatDialect` (`writeRow`) but, before
quoting, prefix any such field with a single apostrophe (`'`), which every
major spreadsheet treats as "this cell is literal text":

```jennifer
use io;
import "csv.j" as csv;

def rows as list of list of string init [];
$rows[] = ["=SUM(A1:A9)", "normal"];
io.printf("%s\n", csv.formatSafe($rows));
# '=SUM(A1:A9),normal      <- the formula is now inert text on import
```

Only a field's **first** character is inspected (so `a=b` is untouched),
and a normal field is left exactly as `format` would write it. A negative
number starts with `-` too, so `-5` is written `'-5` and opens as the text
`-5`, not a number: convert such a column in the spreadsheet if it must stay
numeric. The dialect's quote must not be `=`, `+`, `-`, `@` or a tab (a CR is
never a quote): every quoted field would start with it, so these are refused
(kind `"csv"`). Use plain `format` only when the target is another program
that parses CSV as data, never a spreadsheet.

## Dialects

`csv.Dialect` groups the non-standard settings, so a `;`-delimited,
`#`-commented, whitespace-padded file is read in one call:

| Field | Type | Default | Meaning |
| ----- | ---- | ------- | ------- |
| `delimiter` | `string` | (argument) | the single-character field delimiter |
| `quote` | `string` | `"` | the quote character |
| `comment` | `string` | `""` | a comment-line prefix; `""` for none; must not hold the delimiter, the quote, a CR or an LF |
| `trim` | `bool` | `false` | trim whitespace around fields on parse |
| `width` | `int` | `0` | fields per record: `0` as many as the first, a count, or `-1` any |

`csv.dialect(delim)` builds one with the defaults (quote `"`, no comment, no
trim, width 0); set the other fields to customise. `parseDialect` reads under
it, `formatDialect` writes under it so that `parseDialect` with the same
dialect returns the rows:

```jennifer
import "csv.j" as csv;

def d as csv.Dialect init csv.dialect(";");
$d.comment = "#";
$d.trim = true;
def rows as list of list of string init csv.parseDialect("# note\n a ; b ;c", $d);
# rows == [["a", "b", "c"]]
```

- **`comment`** skips a physical line only when the line's **record** starts
  with the prefix (outside any quoted field), so a `#` inside data is safe. A
  prefix holding the delimiter, the quote, a CR or an LF is refused (kind
  `"csv"`) wherever the dialect is used: with it a record could read back as a
  comment. Without them, a formatted record starts with the prefix only when
  its first field does, and that field is quoted.
- **`trim`** trims **unquoted** fields, and allows spaces and tabs before an
  opening and after a closing quote (`a, "b"`); a quoted field keeps its
  content verbatim (`"  keep  "` stays `  keep  `). Without `trim`, a space
  before a quote is a quote inside an unquoted field.
- **`width`** is the number of fields every record must have: `0` (default)
  as many as the first record, a count, or `-1` for records of any width.
  `formatDialect` checks rows the same way.
- On write, `formatDialect` quotes a field with surrounding whitespace when
  `trim` is set, and a record's first field starting with the `comment`
  prefix, so neither changes on the way back.
- `parse` / `format` / `formatSafe` / `reader` / `writer` use `dialect(",")`.
- `readerDialect` and `writerDialect` honour every field the same way, so a
  streamed file reads and writes as `parseDialect` / `formatDialect` do.

## Streaming a large file

For a table too large to hold in memory, `csv.reader` / `csv.writer` wrap an
open `fs.File` handle and process one record at a time. The file and the
reader's buffer are handles shared by every copy of the `Reader`, so
successive `readRow` calls advance the same stream. `readRow` returns what
`parse` would: a quoted field may span lines, `CRLF`, `LF` and a bare `CR`
end a record, line breaks inside quotes are kept verbatim, and the same
quoting and width rules apply. It reads the file in 4096-character chunks,
and a long line or a quoted field over many lines costs linear time:

```jennifer
use fs;
import "csv.j" as csv;

def rf as fs.File init fs.open("big.csv", "read");
def r as csv.Reader init csv.reader($rf);
while (not csv.readerEof($r)) {
    def row as list of string init csv.readRow($r);
    # process one record without loading the whole file
}
csv.closeReader($r);

def wf as fs.File init fs.open("out.csv", "write");
def w as csv.Writer init csv.writer($wf);
csv.writeRow($w, ["name", "note"]);
csv.writeRow($w, ["Smith, J", "hi"]);   # embedded comma auto-quoted
csv.closeWriter($w);
```

- `readerEof` is the loop guard; `readRow` returns `[]` once no record is
  left (a blank line is `[""]`).
- A malformed record is consumed before its error is thrown, so a caller that
  catches the error can read on. A stray quote ends the record at its line
  break; it does not pull in the rest of the file.
- A record over `csv.MAX_RECORD_BYTES` (16 MiB of UTF-8, its line breaks
  inside quoted fields included; a comment line counts too) is kind `"limit"`
  from `readRow` or `readerEof`. It stops the reader: nothing after it can be
  framed, so `readerEof` is true and `readRow` returns `[]` afterwards.
  `parse` has no such cap: its input is already in memory.
- A failed read (invalid UTF-8, a closed handle) passes on with its own kind.
- `writeRow` ends each record with `CRLF`, writes a lone empty field as `""`,
  and rejects a row with no fields or not as many as the first; nothing is
  written then. `writeRowSafe` writes the same record injection-neutralised;
  use it for a file a spreadsheet opens.
- `readerDialect` / `writerDialect` take a `csv.Dialect`, for streaming TSV
  (`csv.dialect("\t")`) or any other dialect; every field is honoured: comment
  lines are skipped where a record starts (and counted in error positions),
  and `width` sets the rule `readRow` and `writeRow` check.
- The `state` field of `Reader` and `Writer` is internal: build them with
  `reader` / `readerDialect` / `writer` / `writerDialect`.

## Header-keyed records

`toRecords` pairs the header row with the data rows, giving one
`map of string to string` per record keyed by column name; `fromRecords`
rebuilds rows from records and an explicit header:

```jennifer
import "csv.j" as csv;

def rows as list of list of string init csv.parse("name,age\nAda,36\nGrace,45");
def recs as list of map of string to string init csv.toRecords($rows);
# recs[0] == {"name": "Ada", "age": "36"}

def back as list of list of string init csv.fromRecords(["name", "age"], $recs);
# back == [["name","age"], ["Ada","36"], ["Grace","45"]]
```

- `toRecords` requires one field per header name in every row, and a header
  that names each column once; anything else is a `csv` error.
- `fromRecords` takes the header **explicitly** rather than reading it off
  the records, because map iteration order is insertion order per record
  and would not give a stable column order across records. Every record must
  have exactly the header's keys: a missing key and a key the header does not
  name are `csv` errors.
- `toRecords([])` is `[]`; a header-only input yields an empty record list.

## JSON records

`fromJson` turns a JSON list of objects (a `json.decode` result, a REST
answer, a part of a [`flatdb`](flatdb.md) store) into rows, and `toJson` turns
rows back into one:

```jennifer
use io;
use json;
import "csv.j" as csv;

def users as json.Value init json.decode('[{"name": "ada", "age": 36}, {"name": "bob", "admin": true}]');
io.printf("%s\n", csv.formatSafe(csv.fromJson($users, [])));
# name,age,admin
# ada,36,
# bob,,true

def back as json.Value init csv.toJson(csv.parse("name,zip\nada,007"));
io.printf("%s\n", json.encode($back));   # [{"name":"ada","zip":"007"}]
```

| | `fromJson(v, header)` | `toJson(rows)` |
| - | --- | --- |
| Columns | `header`, or with `[]` every key in the order first seen | the first row |
| Values | a string as it is, a number or boolean as `json.encode` writes it, `null` or a missing key as an empty field | every value a string; nothing is guessed (`007` stays `"007"`, `true` stays `"true"`) |
| No objects | `[header]` with a header, `[]` with `[]` (`format` writes `""`) | `[]` for no rows or a header alone |
| Refused (kind `"csv"`) | `v` not a list of objects; an object or list as a value; a key the header does not name; an empty key or column name; a header naming a column twice; objects without any key (no column) | a header naming a column twice or with an empty name; a row of another width |

`json.encode` writes a number in its own form, not as the source text had it:
`1e300` becomes `1e+300`; `1.0`, `-0.0` and an integer outside int64 keep their
digits.

CSV has no types, so a round trip gives strings back: a caller converts the
columns it knows. Use `formatSafe` for a file a spreadsheet opens.

## Out of scope

No type inference (numbers, booleans, dates): every field is a `string`,
and the caller converts with `convert.toInt` / `convert.toFloat`. For
whole-file work, read with `fs.readString` (or slurp stdin) and hand the
text to `parse`.

## Deprecated

Still working; `jennifer lint` reports a call (L301).

| Call | Use instead | Removed in |
| ---- | ----------- | ---------- |
| `csv.parseWith(s, delim)` | `csv.parseDialect(s, csv.dialect(delim))` | 0.30.0 |
| `csv.formatWith(rows, delim)` | `csv.formatDialect(rows, csv.dialect(delim))` | 0.30.0 |
| `csv.formatSafeWith(rows, delim)` | `csv.formatSafeDialect(rows, csv.dialect(delim))` | 0.30.0 |
| `csv.readerWith(file, delim)` | `csv.readerDialect(file, csv.dialect(delim))` | 0.30.0 |
| `csv.writerWith(file, delim)` | `csv.writerDialect(file, csv.dialect(delim))` | 0.30.0 |

## See also

- [strings.md](../libraries/strings.md) - `split` / `indexOf` / `join` /
  `replace`, which `csv` builds its parser and encoder on.
- [maps.md](../libraries/maps.md) - `has` / `keys`, used by the record
  helpers.
- [fs.md](../libraries/fs.md) - `readString` to load a CSV file to hand to
  `parse`.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [CSV and spreadsheets in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/csv-sheets/) | strict parsing, dialects, streaming and formula-safe writing |

## API reference

Every exported function, struct and constant of `csv`, with its signature, generated
from the module's doc comments: [the `csv` API reference](../api/csv.md).
