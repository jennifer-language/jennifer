# `rst` - read and render reStructuredText

Import with `import "rst.j" as rst;`. Reads reStructuredText (rST) into a
[`doctree`](doctree.md) document - the same tree [`markdown.parse`](markdown.md)
builds - so one set of renderers serves both formats: HTML, XHTML, styled
terminal text and PDF. Parsing is lenient: malformed markup is kept as text and
does not throw (only a reached limit does, or any problem under `strict`);
`check` reports what was wrong. Pure Jennifer, no file I/O
(nothing in a document can read from the host). Runs on either binary.

```jennifer
use io;
import "rst.j" as rst;
import "doctree.j" as doctree;

def src as string init "Guide\n=====\n\nSome *emphasis*, ``code`` and a link_.\n\n.. _link: https://example.org\n";
io.printf("%s\n", rst.toHtml($src));

def doc as doctree.Node init rst.parse($src);
io.printf("%s\n", rst.title($doc));                 # Guide
for (def d in rst.check($src)) {
    io.printf("%s line %d: %s\n", $d.severity, $d.line, $d.message);
}
```

The `doctree` import is there only because the script names `doctree.Node`.
Import aliases are not transitive: `rst` imports `doctree` for itself, but that
does not give your file the name. A script that only calls `rst.*`
(`rst.toHtml(src)`) needs only the `rst` import. Add the `doctree` one when
you write `doctree.` yourself, to type a tree or to walk or render it.

## Surface

| Call | Returns | Notes |
| --- | --- | --- |
| `rst.parse(src, opts?)` | `doctree.Node` | Parse to the document root (`typeOf` `"document"`), with an `Options` when given; walk, transform and render it with [`doctree`](doctree.md). |
| `rst.check(src)` | `list of Diagnostic` | The problems in the document, in source order; empty when it is clean. |
| `rst.parseChecked(src, opts?)` | `Result` | `parse` and the problems of that same parse, from one run: `Result{doc, diags}`; `opts` left out is `Options{}`. |
| `rst.roleLink(role, content)` | `doctree.Node` | The `link` a `:pep:` / `:rfc:` role makes of `content`, for another reader offering those roles; throws `"rst"` with the diagnostic `check` would report for an invalid number or another role. |
| `rst.toHtml(src, opts?)` | `string` | Render to HTML. Safe by default: everything is escaped and link targets go through doctree's URL filter. An `Options` sets `allowRawHtml`, heading levels, strictness. |
| `rst.toXhtml(src)` | `string` | Well-formed XHTML (void elements self-close). |
| `rst.toAnsi(src)` | `string` | Terminal text with `ansi` styling (self-suppressing). |
| `rst.title(doc)` | `string` | The promoted document title's text, or `""`. |
| `rst.write(tree, opts?)` | `string` | Write a `doctree` tree as reST that `parse` reads back as the tree, with a `WriteOptions` (left out: `WriteOptions{}`; see [Writing a tree](#writing-a-tree)). |
| `rst.docinfo(doc)` | `map of string to string` | The bibliographic fields (`:Author:`, `:Version:`, ...) keyed by lowercased name. |

For PDF, render the tree: `doctree.renderPdf(rst.parse(src))`.

`Options` (`Options{}` is the default):

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `strict` | `bool` | false | Throw the first warning or error as an `"rst"` error instead of recovering. |
| `allowRawHtml` | `bool` | false | Pass raw HTML through when rendering (trusted input only). |
| `initialHeadingLevel` | `int` | 1 | The HTML level of the top heading, 1-6 (another value is an `"rst"` error); deeper sections follow, capped at 6. |
| `noTitlePromotion` | `bool` | false | Keep a lone top-level title as an ordinary section heading. |

A `Diagnostic` has `severity` (`"warning"`: recovered from, likely unintended;
`"error"`: markup that could not be read as written), `line` (1-based) and
`message`. A `Result` (from `parseChecked`) has `doc`, the document root,
and `diags`, its problems as `check` lists them.

## Supported reStructuredText

Blocks:

- **Section titles**, underlined or over- and underlined. Levels come from the
  order the adornment styles first appear, as in docutils. A lone top-level title
  is promoted to the document title (`class="title"`), and a lone subtitle under
  it; `noTitlePromotion` turns that off. Each section gets an `id` slug, and
  so does every named target; a slug taken already is numbered (`-2`). A line
  that opens another element (`- a`, `.. _x:`) is never a title. The classes of
  a `.. class::` before a title are the heading's. Nesting past six levels renders at level 6, with a
  warning. A title or transition in a nested body (a list item, a quote, a
  definition) is an error and leaves nothing, as in docutils.
- **Transitions** (`----`), **paragraphs**, **block quotes** (nesting) with
  `-- attribution`, **line blocks** (`| line`), **doctest blocks** (`>>>`).
- **Literal blocks** after `::` (the `Paragraph::`, `Paragraph ::` and lone `::`
  forms), indented or quoted.
- **Lists**: bullet (`-`, `*`, `+`, ...); enumerated - arabic, alphabetic and
  roman, in the `1.` / `1)` / `(1)` forms, with a start value and auto-numbered
  `#.`; definition lists with `: classifiers`; field lists; option lists. A
  list item with text after its marker is indented to that text, as in
  docutils: lines indented further keep the difference (`- a::` opens an
  indented literal block), and a line indented less ends the item. A line
  that opens another body element (a bullet, a field, `..`) ends a definition
  list.
- **Docinfo**: a field list at the top (after any title) becomes the
  bibliographic `docinfo`; its `dedication` and `abstract` fields become topics.
  The promoted title and subtitle and the docinfo fields also fill the root's
  [`meta`](doctree.md#document-metadata): `Author` / `Authors` (a list, or
  text split at `;`, else `,`) the authors, `Date` the date, `Keywords` the
  keywords, any other field `extra` under its lowercased name.
- **Positions**: every block node's `line` and `col` say where it starts
  (tabs expanded to 8-column stops; see
  [Source positions](doctree.md#source-positions)). A footnote's or
  citation's source line is its `line`; `level` is 0 outside headings.
- **Tables**: grid tables, with cells spanning rows and columns and a `+===+`
  line ending the header rows; simple tables, with multi-line rows (a line whose
  first column is blank continues the row), a `-` underline grouping a row's
  columns into spanning cells, and a border line ending the header rows. A
  simple table ends at its second border below the top, or at a border before a
  blank line; text right under it is reported. A
  cell holds any body elements (lists, code, nested tables); a cell that is one
  paragraph renders without the `<p>`. A table that cannot be read (ragged
  lines, no bottom border, a border unlike the top one, text in a column margin) is kept as a literal block
  and reported.
- **Comments** (`.. text`) are dropped, and so are a paragraph or block quote
  left with nothing (a lone `\`, an indented `----`).

Directives:

| Directive | Becomes |
| --- | --- |
| `attention`, `caution`, `danger`, `error`, `hint`, `important`, `note`, `tip`, `warning` | an `admonition` node, `lang` the kind: `<div class="admonition admonition-note">` |
| `admonition:: Title` | an admonition with that title, its class from the title (`admonition-my-title`) |
| `code` / `code-block` / `sourcecode` `[:: lang]` | a `code` block, `lang` lowercased (`class="language-python"`). Sphinx's options (`linenos`, `emphasize-lines`, `caption`, ...) are accepted and ignored |
| `math` | each blank-line-separated block a [`math`](doctree.md#more-kinds) node, the TeX kept as written (`<div class="math">\[...\]</div>`) |
| `image:: uri` | a paragraph holding the image; `alt` (default: the URI), `width`, `height`, `scale`, `align` (an `align-*` class), `target` (a URI or `name_`, which links it) |
| `figure:: uri` | a `figure`: the image, the first content paragraph as `caption`, the rest as `legend` (content opening with an empty `..` comment has no caption); the image options, `figclass`, `figwidth` |
| `topic:: Title` / `sidebar:: Title` | a `topic` (a sidebar has class `sidebar`) |
| `rubric:: text` | a `rubric` |
| `epigraph` / `highlights` / `pull-quote` | a block quote, with attribution, classed by the directive name |
| `container:: classes` / `compound` | a `container` with those classes (`compound`) |
| `class:: names` | the classes go to each block of its content, or with no content to the next element |
| `raw:: html` | an `html_block`: escaped unless `Options.allowRawHtml`; other formats are dropped |
| `contents:: [Title]` | a [`toc`](doctree.md#more-kinds) over the whole document, titled "Contents" by default; `depth` counts from the first section's level and the document title is listed too. With `local`, a `topic` (class `contents local`) of links to the current section's subsections. Top level only |
| `list-table:: [Title]` | a table from a two-level bullet list; `header-rows`, `stub-columns` (class `stub`), `align`; the title is the `<caption>` |
| `csv-table:: [Title]` | a table from inline CSV, parsed by [`csv`](csv.md); `header` (CSV for the header row), `header-rows`, `delim` (one character, `tab`, `space`), `quote`, `keepspace`, `stub-columns`, `align`. Short rows are padded |
| substitution `replace` / `unicode` / `image` | see references below |

Every directive takes `:class:` (added to the node's classes) and `:name:`
(an internal target: the node gets that `id` and `name_` links to it). An
unknown option is reported and ignored. A directive is kept as a literal block
and reported when it misses its required argument or content, has an invalid
option value or an option twice, or has content it does not take (`image`,
`rubric`, `contents`). An option value goes on over further indented lines.

An image's or figure's options are checked as docutils checks them:

| Option | Accepts |
| --- | --- |
| `width` | a decimal number with an optional unit `em` `ex` `px` `in` `cm` `mm` `pt` `pc` or `%` (`50%`, `2.5em`, `100`) |
| `height` | the same without `%` |
| `scale` | a non-negative whole number, optionally followed by `%`; checked, without effect on the output |
| `align` | `left`, `center` or `right` (any case); `top`, `middle` or `bottom` for an image in a substitution definition |

Inline: `*emphasis*`, `**strong**`, ` ``literal`` `, interpreted text with
roles (`:emphasis:`, `:strong:`, `:literal:`, `:code:`, `:math:` - a
`math_inline` node, its TeX with the backslashes as written -, `:sub:`,
`:sup:`, `:title-reference:` - the default -, `:abbreviation:`, `:pep:`,
`:rfc:`), inline targets (`` _`name` ``) and backslash escapes, under rST's
rules for where markup may start and end. An unknown role stays as text.
`:pep:` takes a number from 0 to 9999; `:rfc:` a number from 1 to 99999 and an
optional section (`` :rfc:`2822#section-3` ``, kept as the link's fragment).
Any other content is reported and kept as text.

References and targets:

- Named (`name_`, `` `a phrase`_ ``; case- and space-insensitive) and anonymous
  (`name__`, paired with `__ uri` targets in order) references.
- An embedded URI (`` `text <https://...>`_ ``) or alias (`` `text <name_>`_ ``);
  both define the text as a name.
- External (`.. _name: uri`), internal (`.. _name:` - gives the next element an
  `id`) and indirect (`.. _a: b_`) targets; section titles are implicit targets.
  Targets on consecutive lines share the last one's URI or element.
- Standalone URLs and email addresses.
- Footnotes - manual `[1]_`, auto-numbered `[#]_` / `[#label]_`, symbol `[*]_` -
  and citations (`[CIT2002]_`), with links back from each note.
- Substitutions (`|name|`, `|name|_`) defined with the `replace`, `unicode` or
  `image` directives.

A reference to an unknown target stays as its source text and is reported by
`check`; so are duplicate targets and note labels (the first one counts), mismatched anonymous references and
undefined or circular substitutions. A `javascript:` (or other unsafe) target
is filtered: the link renders with `href="#"`.

## Writing a tree

`write(tree, opts)` turns a tree into reStructuredText that `parse` reads back
as the same tree. What reST cannot express is refused with a `"doctree"`
error naming the node's JSON Pointer, or left out when `onLoss` is `"drop"`.
Either way the output is read back before it is returned: it must hold the
tree, less what `"drop"` left out, or the write is refused. What the reader
derives on its own (a section's `id`, the class and metadata of a lone title,
a table's `headerRows`) is allowed (see
[doctree](doctree.md#writing-markdown-rest-and-myst)).

| `WriteOptions` field | Default | Meaning |
| -------------------- | ------- | ------- |
| `width` | 0 | wrap paragraphs at the spaces of their text to this many columns; 0 writes a paragraph on one line |
| `bullet` | `"-"` | `-`, `*` or `+`; `""` is refused |
| `headingChars` | `=-~^"'+` | seven different adornment characters, level 1 first; with a subtitle the second is the subtitle's and levels from 2 move one down; `""` is refused |
| `onLoss` | `"refuse"` | `"drop"` leaves out what reST cannot express; `""` is refused |
| `extension` | none | `func(doctree.Node) as string`: writes an [extension node](doctree.md#extensions) as raw reST; output holding one is not read back |

| Construct | Written as |
| --------- | ---------- |
| section | the title over an underline; levels follow the order the characters first appear, so the first heading is level 1 and none is more than one below the one before (else a loss at its `level`; `"drop"` gives it the level rst can write, as it does a lone level-2 title after a lone title, which would read as the subtitle) |
| inline markup | `*`, `**`, ``` `` ```, roles (`:sub:`, `:sup:`, `:abbr:`, `:math:`, `:literal:`), `` `text <url>`__ ``, with an escaped space (`\ `) where the context needs one |
| code | `::` for a `literal-block`, its lines for a `doctest-block` (`pycon`), `.. code:: lang` (with its `:class:`) otherwise |
| blocks | lists, definition, field and option lists (an empty comment `..` between two in a row, and as an empty definition), quotes with attributions, line blocks, grid tables, notes, and the directives `parse` reads |
| maths | a run of `math` nodes with the same class as one `.. math::`, a blank line between them (so a node indented past another keeps its indent) |
| a block's `id` | `.. _id:` before it, when the reader's rule gives the id back from that name (lowercase letters, digits and hyphens, starting with a letter); a target ending a body for an empty container holding only an `id` |
| a block's classes | the part its own markup does not write (a paragraph's, a list's, a table's, a field list's after `field-list`) as `.. class::` before it |
| contents list | `.. contents:: Title` with its `:depth:`; one `parse` made of a `:local:` contents again with `:local:` when it has no title (the reader makes its links again), else a `.. topic::` of its class |
| a table with a `title` | `.. list-table:: Title` |
| a `span` of class `target` | an inline target, when its `id` is the one its text gives |
| an image inside a link, alone in its paragraph, item or cell or a figure's first child | `.. image::` or `.. figure::` with `:target:` |
| footnote | `.. [1]` with its number; `.. [*]` for a symbol label, when the symbols are in the order the reader gives them |
| a lone paragraph of an item, a definition or a cell | its text, which is how the reader takes it: not a loss |

`WRITE_CAPS` lists what `write` expresses. Refused besides what it lacks:
inline markup holding markup (`"drop"` writes its text) or starting or ending
with a space (`"drop"` puts the space outside), a list `start` of more than 9
digits, text holding
a tab or line end (a URL or email address in text is escaped, `\:` and `\@`,
so the reader does not link it), document metadata the reader would not take
from the blocks written (a `meta.title` without a lone level-1 title opening
the document, docinfo fields without their field list), a
paragraph starting or ending with white space other than a space (a space is
kept by an escape) or written as a line of one
repeated punctuation character (allowed when it is the only line and shorter
than 4 characters), a doctest block whose text does not start with `>>>` or
holds a blank line, a section title or transition below the top level, a code block,
maths or raw HTML whose lines are all indented or end in spaces, an
enumerator reST has no form for, cell spans, an empty block (a quote, a
paragraph, a list), a term without a definition or with several, a footnote
label that is no number or symbol, or that two notes share, a reference to no
note. Under `"drop"` a line break becomes a space, a term without a definition
gets an empty one, a term's definitions become one, a footnote takes the next
free number, and an image linked inside a run of text becomes its alt text. A
heading's, figure's or
table's [`number`](doctree.md#numbering) is a loss: the reader has no
`sectnum`.

## Not supported

- **Other directives**: `parsed-literal`, `line-block`, `table`, `sectnum`,
  `header` / `footer`, `meta`, `title`, `default-role`, `role` and all Sphinx
  extensions (`toctree`, `autodoc`, ...). An unknown directive is kept as a
  literal block of its source, so nothing silently disappears, and `check`
  reports it as an error.
- **File access of any kind**, by design: `include` and the `:file:` / `:url:`
  options of `raw` and `csv-table` are refused with an error.
- The `:escape:` option of `csv-table`, refused with an error: a quote in a
  quoted field is doubled.
- Custom roles (`.. role::`) and `default-role`.
- `contents` inside a nested body (a quote, a list item), section numbering and
  backlinks from the table of contents.
- `csv-table` with `:delim: tab`: tabs in the source are expanded to spaces
  before the table is read (as docutils does), so the content has no tabs left
  to split on. Use another delimiter.
- Wide (CJK) characters in grid and simple tables: columns are counted in
  characters, not display cells.

## Limits

| Limit | Value |
| ----- | ----- |
| source size | 2,097,152 characters |
| nesting depth | 100 levels |
| nodes, inline ones included (counted while they are parsed; what substitutions expand to and the entries of `local` contents lists, before they are built) | 100,000 |
| characters substitutions and the URLs of references expand to; the symbols of `[*]` footnotes | 16,777,216 |
| lines times columns of one simple table | 1,000,000 |
| cells in one table (grid, simple or `csv-table`) | 20,000 |

Past any of them is a catchable kind `"limit"` error. The limits are fixed
safety bounds of the parser, not options. Two bounds tell a loop from a long
chain and report a diagnostic, not a `"limit"` error: substitutions nested
more than 8 deep are a circular substitution, and a chain of more than 20
indirect targets an unknown target. The first problem under
`Options{strict: true}` is an `"rst"` error.

Time and memory grow with the source inside these limits. Measured on a desktop
CPU: a 1 MB chapter of ordinary reST takes about 8 seconds and 250 MB; the slowest sources
found take about 8 seconds for each 100 KB, and the limits stop them within about
15 seconds and 400 MB of memory. A server that reads untrusted documents needs
a smaller size limit of its own, or a task it can cancel.

## See also

- [doctree.md](doctree.md) - the document tree `parse` returns, its accessors
  and renderers (including PDF).
- [markdown.md](markdown.md) - the Markdown reader for the same tree.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Inside a document pipeline: doctree, MyST, reST and fonts](https://academy.jennifer-lang.dev/talks/mplx/doctree/) | reStructuredText read into the same doctree |

## API reference

Every exported function, struct and constant of `rst`, with its signature, generated
from the module's doc comments: [the `rst` API reference](../api/rst.md).
