# `markdown` - read and render CommonMark

Import with `import "markdown.j" as markdown;`. Reads
[CommonMark](https://commonmark.org) Markdown - plus the GitHub extensions
(tables, task lists, strikethrough, footnotes, alerts) and a few others - into
a [`doctree`](doctree.md) document, and renders it to HTML, XHTML, styled
terminal text or PDF through doctree's renderers. It also writes Markdown text
(the authoring helpers). Pure Jennifer, using CommonMark's own block and inline
algorithms. Runs on either binary.

```jennifer
use io;
import "markdown.j" as markdown;

io.printf("%s\n", markdown.toHtml("# Hi\n\nA **bold** word."));
# <h1>Hi</h1><p>A <strong>bold</strong> word.</p>

io.printf("%s\n", markdown.toAnsi("- one\n- two"));   # styled on a TTY
```

Runnable: [`examples/modules/markdown_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/markdown_demo.j).

## Surface

Reading and rendering (Markdown text in):

| Call                  | Returns  | Notes                                                            |
| --------------------- | -------- | --------------------------------------------------------------- |
| `markdown.parse(md, opts?)` | `doctree.Node` | Parse to the document root (`typeOf` `"document"`); walk, transform and render it with [`doctree`](doctree.md). `ParseOptions`: `math: true` reads TeX maths (see [Maths](#maths)), `inlineMath: true` with it only the inline form, `maxNodes` lowers the node cap, `frontMatter: true` a YAML front-matter block into the root's `meta` (see [Front matter](#front-matter)). |
| `markdown.frontMatterMeta(yaml)` | `doctree.Meta` | The metadata a front-matter block's YAML gives; kind `"markdown"` for one of the wrong shape. |
| `markdown.toHtml(md, opts?)` | `string` | Render to HTML: block elements concatenated, no indentation. Safe by default: raw HTML in the source is escaped; `HtmlOptions{allowRawHtml: true}` passes it through (trusted input only). |
| `markdown.toXhtml(md)` | `string` | Render to well-formed XHTML (void elements self-close, boolean attributes expand, a table cell's alignment is `style="text-align: ..."` instead of `align`) - an XHTML / EPUB content document. Raw HTML is escaped, as `toHtml`. |
| `markdown.toAnsi(md)` | `string` | Render to terminal text with `ansi` styling (self-suppressing). |
| `markdown.toPdf(md, opts?)` | `bytes` | Lay the document out to a paginated PDF; a `doctree.PdfOptions` sets page size, margins, fonts, metadata, bookmarks, images (left out: `doctree.pdfDefaults()`). |
| `markdown.write(tree, opts?)` | `string` | Write any `doctree` tree as Markdown that `parse` reads back as the tree (see [Writing a tree](#writing-a-tree)). |

`opts?` is optional; left out it is the options struct made without fields.

The `to*` calls are shortcuts: `toHtml(md)` is `doctree.render("html",
markdown.parse(md))`, `toPdf(md, opts)` is `doctree.renderPdf(markdown.parse(md), opts)`.
Reach for `parse` and the [`doctree`](doctree.md) calls to inspect or transform a
document before rendering it, or for a running header / footer
(`doctree.renderPdfDoc`).

Authoring (build Markdown text - the inverse):

| Call                         | Returns  | Notes                                                     |
| ---------------------------- | -------- | --------------------------------------------------------- |
| `markdown.header(level, s)`  | `string` | ATX heading; `level` is `"h1"`..`"h6"` (throws otherwise). A line break becomes a space, a closing run of `#` is escaped. |
| `markdown.style(kind, s)`    | `string` | Inline emphasis; `kind` is `"bold"` / `"italic"` / `"code"`. A code span's backtick run is longer than any in `s` (padded with a space where needed), a line break in it becomes a space, and an empty one throws. |
| `markdown.link(text, url)`   | `string` | `[text](<url>)`: `\`, `[` and `]` in the text are escaped and a line break becomes a space; `\`, `<`, `>` and an `&` that would start an entity in the URL are escaped, and a line break in it throws. |
| `markdown.bullets(items)`    | `string` | Unordered list, one `- item` per item; an item's later lines are indented under it. |
| `markdown.numbered(items)`   | `string` | Ordered list, `1. item` upward; an item's later lines are indented under it. |
| `markdown.codeBlock(text)`   | `string` | Fenced code block around verbatim text; the fence is a backtick run longer than any in the text (at least three). |
| `markdown.table(headings, aligns, rows)` | `string` | GFM table from column headings, per-column alignment, and rows. |
| `markdown.tablePretty(md)`   | `string` | Reformat every table's source columns to line up; other lines untouched. Throws `"limit"` or `"markdown"` where `parse` would. |

## Supported Markdown

**CommonMark 0.31.2.** The parser passes 644 of the specification's 652
examples (98.8%, compared structurally with the reference output). The eight it
does not are deliberate: five autolinks or links to a URL scheme outside the
[`html.safeUrl`](html.md) allowlist (`irc:`, `localhost:`, a made-up scheme)
render with `href="#"`; two put soft line breaks inside a raw `<pre>`, where a
soft break here is a space; one uses HTML5-only entity names (`&HilbertSpace;`).

Blocks:

| Block | Syntax | Node |
| --- | --- | --- |
| Heading | `# H` ... `###### H` (closing `#`s allowed), or text underlined with `===` / `---` | `heading` |
| Paragraph | text lines; a line may continue it lazily inside a quote or item | `paragraph` |
| Block quote | `> ...`, holding any blocks | `quote` |
| List | `-` / `*` / `+`, `1.` / `1)` (the first number is kept as `attr "start"`); items hold any blocks | `list` / `item` |
| Code | fenced with ```` ``` ```` or `~~~` (the info string's first word is `lang`, the whole of it `attr "info"`), or indented four spaces | `code` |
| Thematic break | `---`, `***`, `___` (spaces allowed) | `thematic_break` |
| HTML block | the seven CommonMark kinds (`<div>`, `<!-- -->`, `<script>`, ...) | `html_block` |
| Link reference definition | `[label]: url "title"` anywhere in the document | (used by links) |

A list is **tight** unless blank lines separate its items or the blocks inside
one: a tight list's items hold their text directly (`<li>a</li>`), a loose
one's hold paragraphs (`<li><p>a</p></li>`), as in CommonMark.

Inlines:

| Inline | Syntax | Node | ANSI |
| --- | --- | --- | --- |
| Emphasis / strong | `*a*` / `_a_`, `**a**` / `__a__` (CommonMark's delimiter rules) | `emphasis` / `strong` | italic / bold |
| Code span | `` `a` ``, ``` `` a`b `` ``` | `codespan` | cyan |
| Link | `[text](url "title")`, `[text][label]`, `[text][]`, `[label]` | `link` | underline + ` (url)` |
| Autolink | `<https://x>`, `<a@b.com>` (`mailto:` added) | `link` | underline + ` (url)` |
| Image | `![alt](url "title")` and the reference forms | `image` | `[image] alt (url)` |
| Hard break | two spaces or a `\` at the end of a line | `line_break` | a newline |
| Raw HTML | `<span>`, `<!-- -->`, ... | `html_inline` | as written |
| Escapes and entities | `\*`, `&amp;`, `&ouml;`, `&#35;` | `text` | - |

A soft line break (a plain newline in a paragraph) becomes a space. Named
entities are the HTML 4 set (Latin-1, Greek, math and typographic names) plus
`&apos;`; an unknown name stays as written.

Extensions:

| Extension | Syntax | Node |
| --- | --- | --- |
| Table (GFM) | `\| a \| b \|` over a `\| --- \| :-: \|` delimiter row | `table` / `row` / `cell` |
| Task list (GFM) | `- [ ] todo` / `- [x] done` | `item` with `task` / `checked` attrs |
| Strikethrough (GFM) | `~~text~~` | `strikethrough` |
| Footnote (GFM) | `text[^1]` and a `[^1]: note` definition (continued four spaces in) | `footnote_ref`, `footnote` |
| Alert (GitHub) | `> [!NOTE]` opening a quote | `admonition` (below) |
| Highlight | `==text==` | `highlight` |
| Sub / superscript | `~x~` / `^x^` (no spaces inside) | `subscript` / `superscript` |
| Definition list | a term line, then `: definition` lines (continued indented) | `definition_list` / `def_term` / `def_desc` |
| Attribute list | `## H {#id .class}`, `[t](u){.button target="_blank"}`, `![a](u){width="20"}` | `attrs` |

**Footnotes** are numbered in the order they are first referenced; a second
reference to the same note gets an id of its own (`fnref-1-2`), and every note
links back to its first reference. The referenced notes are appended to the
document in that order, as `footnote` nodes; a note never referenced is
dropped, and a reference to a note that does not exist stays as text.

**Attribute lists.** A `{#id .class key="value"}` trailing a heading, or
immediately after a link or image, sets that node's attributes - a stable
heading anchor (`## Title {#my-anchor}` -> `<h2 id="my-anchor">`), extra
classes, a `target="_blank"` link, an image `width`. HTML/XHTML emit them;
ANSI/PDF ignore them. An `align` key (any case) takes `left`, `right`, `center`
or `justify`; any other value is a parse error, kind `"markdown"`, whose
message names the source line (`markdown: line 3: align must be ...`). In a `.j` string literal a cooked `"...{...}"` treats
`{...}` as interpolation, so write Markdown that contains attribute lists (or
any literal brace) as a raw `'...'` string, or read it from a file.

A link's `href`, an autolink's target, and an image's `src` all pass through the
same scheme allowlist ([`html.safeUrl`](html.md)), so `javascript:` and other
script schemes render as `#`.

### Admonitions

A blockquote that opens with an alert marker is an `admonition` node rather than
a `quote`:

```markdown
> [!NOTE]
> Useful to know, and not in the way of the sentence you were reading.

> [!WARNING] Mind the gap
> A marker can carry its own title.
```

Five kinds - `NOTE`, `TIP`, `IMPORTANT`, `WARNING`, `CAUTION` - spelled in any
case. `attr(node, "kind")` is the kind in lower case, `attr(node, "title")` the
custom title or `""`, and the marker itself is gone: it is structure rather than
content, so `text(node)` is the body alone. Everything else the quotation holds -
paragraphs, lists, code, a nested admonition - is its children.

A sixth word, or a marker that is not the whole of what precedes the title, is a
quotation: `> [!NOTES]` and `> [!NOTE]: as it happens` both parse as `quote`.
A renderer unaware of the syntax reads every admonition as a quote, so the
syntax degrades to plain Markdown (unlike `:::note`).

The title is plain text, not inline Markdown, and only the parser can see it: by
the time the block exists the line break after the marker has been folded into a
space, and `> [!NOTE] Mind the gap` is then indistinguishable from a marker with
a body on the next line.

`toHtml` writes the conventional class names, so a stylesheet written for another
generator's callouts already matches (this module ships none). `toAnsi` prints
the label in bold above the quotation. In a PDF the label is a bold paragraph at
the head of the panel; `PdfOptions.admonitionLabels` localizes the labels:

```jennifer
$o.admonitionLabels = {"note": "Hinweis", "warning": "Warnung"};
```

A kind missing from the map uses its own name; a custom title overrides both.

## HTML output and safety

**Safe by default for untrusted Markdown.** Raw HTML in the source - a block
(`<div>...`) or inline (`a <span>b</span>`) - is escaped, so rendering a README,
a comment, or any publisher-supplied Markdown cannot inject a `<script>` or an
event-handler attribute (`<img onerror=...>`, a stored-XSS vector); it renders
as visible text. Everything the renderer builds (text, link URLs, image
attributes) is escaped too - see [doctree's HTML output](doctree.md#html-output-and-safety).

For trusted Markdown where raw HTML is intended (your own docs using
`<details>`, `<div align>`, `<kbd>`, badges), opt back in to verbatim
passthrough of both kinds:

```jennifer
def opts as markdown.HtmlOptions;
$opts.allowRawHtml = true;
markdown.toHtml($trustedMd, $opts);
```

`allowRawHtml` defaults to false, so `toHtml(md)` and `toHtml` with the
zero options are identical. Markup inside a raw tag is never parsed:
`<a title="*x*">` keeps its asterisks either way.

## Reading the document tree

`markdown.parse(md)` returns the document as a [`doctree.Node`](doctree.md) tree,
so it can be inspected or transformed (pull the headings for a table of contents,
rewrite links, lint) and then rendered:

```jennifer
use io;
import "markdown.j" as markdown;
import "doctree.j" as doctree;

def doc as doctree.Node init markdown.parse("# Title\n\nSee [docs](https://example.com).\n");
for (def h in doctree.findAll($doc, "heading")) {
    io.printf("H{doctree.level($h)}: {doctree.text($h)}\n");   # H1: Title
}
io.printf("{doctree.render('html', $doc)}\n");
```

Markdown builds the block kinds `"document"`, `"heading"`, `"paragraph"`,
`"code"`, `"list"`, `"item"`, `"table"`, `"row"`, `"cell"`, `"quote"`,
`"admonition"`, `"definition_list"`, `"def_term"`, `"def_desc"`, `"footnote"`,
`"thematic_break"`, `"html_block"`, `"page_break"`, and the inline kinds `"text"`,
`"codespan"`, `"strong"`, `"emphasis"`, `"strikethrough"`, `"highlight"`,
`"subscript"`, `"superscript"`, `"link"`, `"image"`, `"footnote_ref"`,
`"line_break"`, `"html_inline"`. The parse has the fixed [limits](#limits)
below, so a pathological document is a catchable kind `"limit"` error rather
than an unbounded parse or silently dropped formatting.

## Authoring Markdown

The authoring helpers build Markdown *text*, which a program can then render
with `toHtml` / `toAnsi`:

```jennifer
use io;
import "markdown.j" as markdown;

def items as list of string init ["fast", "small", "strict"];
def doc as string init markdown.header("h1", "Jennifer") + "\n\n";
$doc = $doc + "It is " + markdown.style("bold", "great") + ". Features:\n\n";
$doc = $doc + markdown.bullets($items) + "\n\n";
$doc = $doc + "See " + markdown.link("the docs", "https://example/docs") + ".";

io.printf("%s\n", $doc);                  # Markdown source
io.printf("%s\n", markdown.toHtml($doc)); # ... or rendered
```

Text is inserted as Markdown, so a `*` in a heading or a list item still
emphasises; escape such characters yourself when they are data. Each helper
keeps its own structure whole whatever the text holds, so its output reads back
through `toHtml` as written: a code fence or span is longer than any backtick run
inside it, a link's text cannot close the link early and its URL may hold spaces
and parentheses, and a list item's later lines stay in the item.
`header` throws a catchable `value` error on a level outside `"h1"`..`"h6"`,
`style` on a `kind` other than `"bold"` / `"italic"` / `"code"` or an empty code
span, and `link` on a URL holding a line break.

### Tables

`table` turns tabular data into a [GFM](https://github.github.com/gfm/)
table in one call: column `headings`, per-column `aligns` (`"left"` /
`"right"` / `"center"` / `"none"`, or `[]` for all-default), and `rows` (each
a `list of string`):

```jennifer
def rows as list of list of string init [];
$rows[] = ["Ada", "95"];
$rows[] = ["Bo", "88"];
io.printf("%s\n", markdown.table(["Name", "Score"], ["left", "right"], $rows));
# | Name | Score |
# | :--- | ---: |
# | Ada | 95 |
# | Bo | 88 |
```

Columns follow `headings`: a short row is padded with empty cells and extra
cells are dropped, so every row is the same width. A `|` in a cell is escaped
to `\|` and a newline becomes a space, so cell content can't break the table.
An `align` value outside the four names throws a catchable `value` error.

The reader understands GFM tables too, so an authored table round-trips:
`toHtml(markdown.table(...))` renders a `<table>` (with per-column `align`),
and `toAnsi` renders aligned terminal columns. A parsed table needs a header
row, a delimiter row (`| --- | :--: |`), and its data rows; cell content is
inline-parsed (emphasis / code / links work in cells), and a table interrupts
an open paragraph.

`tablePretty` reformats the source of every table in a document so its
columns line up, and leaves every non-table line exactly as written:

```jennifer
def messy as string init "| Name | Score |\n|:-|-:|\n| Ada | 95 |";
io.printf("%s\n", markdown.tablePretty($messy));
# | Name | Score |
# | :--- | ----: |
# | Ada  |    95 |
```

Each column is padded to its widest cell (minimum three, so the delimiter
keeps its dashes), data cells follow the column's alignment, and an escaped
`\|` is preserved. It is idempotent.

### Front matter

`---` is a thematic break in CommonMark, so a YAML front-matter block is read
only with `ParseOptions{frontMatter: true}`: a first line
`---`, the YAML, then a `---` or `...` line. Its keys fill the document root's
[`meta`](doctree.md#document-metadata) (`title`, `subtitle`, `author` /
`authors`, `date`, `lang` / `language`, `keywords`, other scalars into
`extra`), and its lines stay blank, so every block keeps its source line. A
first `---` with no closing line is read as Markdown. YAML that does not
decode, a top level that is not a mapping, a known key of the wrong shape and
both spellings of one key are kind `"markdown"`.

### Source positions

`parse` records where each block starts in its `line` and `col` (1-based,
tabs in the indentation counted to 4-column stops; see
[Source positions](doctree.md#source-positions)). A table cell has its row's
line and no column; inline nodes have no position.

### Maths

`$` is ordinary text in CommonMark, so maths is read only with
`ParseOptions{math: true}`. The TeX is kept as written,
backslashes and all, in a [`math` / `math_inline`](doctree.md#more-kinds)
node:

| Syntax | Becomes |
| ------ | ------- |
| `$x^2$` | `math_inline`. The opening `$` needs a non-space after it; the next unescaped `$` closes when a non-space precedes it and no digit follows, else the opening `$` is text, so `$5 and $10` stays text |
| `$$x$$` inside a paragraph | `math_inline` |
| a line starting with `$$` (up to three spaces in), up to a line of `$$` alone | `math`; text after the opening `$$` is its first line, `$$x$$` alone on a line is one line. Unclosed, it runs to the end of its container, as a code fence does |

A code span or an escaped `\$` that starts first wins; emphasis characters
inside maths are TeX. Inside, `\$` does not close the maths.

## Writing a tree

`write(tree, opts)` turns a tree (from `parse`, another reader, or built by
hand) into Markdown; `parse` reads the result back as the same tree, so a
DOCX, reST or MyST document can become Markdown. What Markdown cannot express
is refused with a `"doctree"` error naming the node's JSON Pointer, or left
out when `onLoss` is `"drop"`: the part the pointer names (a node, an
attribute, a field) is taken out of the tree and the rest written again.
Under either `onLoss` the output is read back before it is returned and must
hold the tree written, less what was left out; a write that does not read
back is refused (see [doctree](doctree.md#writing-markdown-rest-and-myst)).

```jennifer
def o as markdown.WriteOptions;
io.printf("%s", markdown.write(rst.parse("Some *text* and ``code``.\n\nA section\n=========\n\nB\n=\n"), $o));
# Some *text* and `code`.
#
# # A section {id="a-section"}
#
# # B {id="b"}
```

| `WriteOptions` field | Default | Meaning |
| -------------------- | ------- | ------- |
| `width` | 0 | wrap paragraphs at the spaces of their text to this many columns; 0 writes a paragraph on one line |
| `bullet` | `"-"` | `-`, `*` or `+`; a list right after another takes another bullet so the two stay apart; `""` is refused |
| `emphasis` | `"*"` | `*` or `_`; the other where the preferred one cannot open or close; `""` is refused |
| `strong` | `"**"` | `**` or `__`, with the same fallback; `""` is refused |
| `headingStyle` | `"atx"` | `"setext"` underlines levels 1 and 2; `""` is refused |
| `onLoss` | `"refuse"` | `"drop"` leaves out what Markdown cannot express; `""` is refused |
| `extension` | none | `func(doctree.Node) as string`: writes an [extension node](doctree.md#extensions) as raw Markdown; output holding one is not read back |

| Construct | Written as |
| --------- | ---------- |
| text | escaped: `\` before each character inline markup could take, an entity for a line end, for white space at a line's ends and for a first character that would open a block |
| heading | ATX `#` (or setext), its attributes as `{key="value"}`, a [`number`](doctree.md#numbering) among them |
| code block | a backtick fence longer than any inside (tilde when the info holds a backtick), its `info` |
| maths | `$...$` (`$$...$$` when the TeX starts or ends with a space), a `$$` block; read back with `ParseOptions.math` |
| metadata | YAML front matter; read back with `ParseOptions.frontMatter` |
| admonition | a GitHub alert, kinds `note`, `tip`, `important`, `warning`, `caution` |
| footnote | `[^1]` and `[^1]: ...`, numbered by first reference, the notes at the end of the document as the reader puts them |

`WRITE_CAPS` lists what `write` expresses. A styled run's delimiters (`*` or
`_`, `**` or `__`) are chosen with its neighbours and the runs around it in
view, the preferred ones first. Refused besides what it lacks: an emphasis or
other styled run no delimiter opens and closes where it stands (`a*(b)*c` has
no Markdown form; nor, as the writer gives every run delimiters of its own, a
run nested at the edge of others that only a shared run such as `***` can
open between punctuation), a subscript or superscript holding a space,
a code span holding a line end, a line break ending a paragraph or a styled
run (a link's text may end with one) or in an ATX heading or a cell, a table
whose rows differ in length or whose cells in one column differ in alignment, a
cell holding blocks, a loose list item holding bare inline content, a definition
holding exactly one paragraph, a term without a definition or a definition
without a term, two definition lists in a row, an empty block, footnotes in
another order or place, without content or without a reference, a link in a
link, an attribute value holding `"`, `{`, `}` or `$`, and a front-matter
`extra` key the reader gives a meaning of its own. A contents
list (`toc`) and a table's `number` are losses.

Under `"drop"` the text of most of these is kept:

| Shape | Written as |
| ----- | ---------- |
| a cell holding paragraphs | their text, a space between two; a list, code or table in a cell goes, the cell and its row stay |
| a line break in a cell or an ATX heading | a space |
| a list with paragraphs in some items, or text after a block | a loose list, every item's text a paragraph |
| a definition holding one paragraph | its text |
| a term without a definition | the term with an empty definition |
| two definition lists in a row | an empty comment `<!-- -->` between them |
| footnotes in another order or place | renumbered and moved to the end; a reference to no note goes |

## Not supported

- URL schemes outside [`html.safeUrl`](html.md)'s allowlist, deliberately: such
  a link renders with `href="#"`.
- Destinations are not percent-encoded in the output (`[a](<b c>)` gives
  `href="b c"`).
- Bare URLs in prose are not linkified (GFM's autolink extension); write
  `<https://...>`.
- HTML5's full named-entity table: names outside HTML 4 (`&HilbertSpace;`)
  stay as written.
- A code block's text has no final newline (`<pre><code>x</code></pre>`).
- Tabs inside a line are kept as they are; only the indentation's tabs count as
  4-column stops. Code, maths and raw HTML lines keep the tabs that block
  structure does not consume (CommonMark); a tab the indentation splits
  leaves its remaining columns as spaces.

## PDF output

`toPdf` lays the document out through doctree's PDF renderer:
`PdfOptions` (from `doctree.pdfDefaults()`) sets the page, fonts, backgrounds,
metadata, bookmarks and images, and a lone `<!-- pagebreak -->` comment in the
source forces a page break. [doctree.md](doctree.md#pdf-output) has the options.

```jennifer
import "markdown.j" as markdown;
import "doctree.j" as doctree;

def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.title = "My Report";
$o.bookmarkLevel = 2;
def out as bytes init markdown.toPdf($md, $o);
```

## Limits

| Limit | Value |
| ----- | ----- |
| source size (checked first) | 2,097,152 characters |
| lines | 200,000 |
| block nesting depth (quotes, lists) | 100 levels |
| inline nesting depth (such as `***` runs nested inside each other) | 32 levels |
| nodes (counted while the tree is built; each 64 characters of URL and title a reference link copies count as one) | 100,000, less with `ParseOptions.maxNodes` |
| inline tokens in one paragraph | 100,000 |

Past any of them is a catchable kind `"limit"` error. The limits are fixed
safety bounds of the parser, not options.

Time and memory grow with the source inside these limits. Measured on a desktop
CPU: a 1 MB chapter of ordinary Markdown takes about 7 seconds and 250 MB; the slowest sources
found take about 15 seconds for each 100 KB, and the limits stop them within about
half a minute and 600 MB of memory. A server that reads untrusted documents needs
a smaller size limit of its own, or a task it can cancel.

## See also

- [doctree.md](doctree.md) - the document tree `parse` returns, its accessors
  and renderers.
- [html.md](html.md) - the HTML backend `toHtml` renders through.
- [ansi.md](ansi.md) - the terminal styling `toAnsi` renders through.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Inside a document pipeline: doctree, MyST, reST and fonts](https://academy.jennifer-lang.dev/talks/mplx/doctree/) | Markdown read into a doctree |
| [Your own small blog with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/blog/) | rendering Markdown posts to HTML |

## API reference

Every exported function, struct and constant of `markdown`, with its signature, generated
from the module's doc comments: [the `markdown` API reference](../api/markdown.md).
