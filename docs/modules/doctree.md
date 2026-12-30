# `doctree` - a document tree, rendered to HTML, XHTML, ANSI and PDF

Import with `import "doctree.j" as doctree;`. A `doctree.Node` is one element of
a document (a heading, a paragraph, a list, a table, a link, a run of text)
with its children. Readers build these trees ([`markdown.parse`](markdown.md),
[`rst.parse`](rst.md), [`myst.parse`](myst.md)); a program can also build one
by hand. Either way the same renderers turn it into HTML (through [`html`](html.md), which handles
escaping), XHTML, styled terminal text (through [`ansi`](ansi.md)) or a
paginated PDF (through [`pdf`](pdf.md)), and the same accessors walk it. Pure
Jennifer; runs on either binary.

```jennifer
use io;
import "markdown.j" as markdown;
import "doctree.j" as doctree;

def doc as doctree.Node init markdown.parse("# Hi\n\nA **bold** word.");
io.printf("%s\n", doctree.render("html", $doc));
# <h1>Hi</h1><p>A <strong>bold</strong> word.</p>
io.printf("%s\n", doctree.render("ansi", $doc));   # styled on a TTY
```

Runnable: [`examples/modules/doctree_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/doctree_demo.j).

## Surface

Rendering:

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.render(format, doc)` | `string` | `format` is `"html"` / `"xhtml"` / `"ansi"`. A `"document"` node renders its children; any other node renders as one block (an inline node as a paragraph in `"ansi"`). An unknown format is a catchable `"doctree"` error; see [Limits](#limits) for the rest. |
| `doctree.renderHtml(doc, opts?)` | `string` | HTML with an `HtmlOptions`: `allowRawHtml` passes `html_block` nodes through (trusted input only), `xhtml` writes XHTML, `standalone` a complete page with the document's `meta` in its head ([Standalone pages](#standalone-pages)). |
| `doctree.renderPdf(doc, opts?)` | `bytes` | Lay the tree out to a paginated PDF. A `"document"` lays out its children; any other node is laid out as one block. |
| `doctree.renderPdfDoc(doc, opts?)` | `pdf.Document` | Lay the tree out to a `pdf.Document` (not yet serialized), so document-level work (a running header / footer, extra metadata) can happen before `pdf.render`. |
| `doctree.layoutPdf(doc, opts?)` | `PdfResult` | `renderPdfDoc` plus the list of characters that could not be drawn (`missing`, a `list of MissingGlyph`; see [Fonts](#fonts-standard-14-and-embedded-truetype)) and of the internal links that lead nowhere (`unresolved`, a `list of LinkIssue`; see [Links](#links-in-pdf-output)). |
| `doctree.pdfDefaults()` | `PdfOptions` | US Letter, 54-pt margins, Helvetica / Courier: `PdfOptions{}`, the field defaults; copy it and tweak the fields. |
| `doctree.gray(level)` / `doctree.rgb(r, g, b)` / `doctree.noFill()` | `Fill` | A background colour (or none) for headings, table headers, code and quotes. |
| `doctree.headingStyle(fill)` | `HeadingStyle` | One heading level's style, for `PdfOptions.headingStyles`. |
| `doctree.pageBreak()` | `Node` | A page-break node; `renderPdf` starts the next content on a fresh page, HTML and ANSI ignore it. |
| `doctree.renderText(doc, opts?)` | `string` | Plain text with a `TextOptions` ([Plain text](#plain-text)). Refuses what plain text cannot show unless `onLoss` is `"drop"`. |

`opts?` is optional; left out it is the options struct made without fields
(`HtmlOptions{}`, `PdfOptions{}`, ...).

Writing other markup (see [Writing Markdown, reST and MyST](#writing-markdown-rest-and-myst)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| [`markdown.write(tree, opts?)`](markdown.md) | `string` | CommonMark that `markdown.parse` reads back as the tree. |
| [`rst.write(tree, opts?)`](rst.md) | `string` | reStructuredText that `rst.parse` reads back as the tree. |
| [`myst.write(tree, opts?)`](myst.md) | `string` | MyST that `myst.parse` reads back as the tree. |

Reading (walked like [`xml`](../libraries/xml.md) / [`html`](html.md)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.typeOf(node)` | `string` | The node kind (`"heading"`, `"link"`, `"text"`, ...). |
| `doctree.children(node)` | `list of Node` | The node's direct children. |
| `doctree.text(node)` | `string` | A leaf's text, else its descendants' text concatenated. |
| `doctree.level(node)` | `int` | A heading's level (1-6); 0 otherwise. |
| `doctree.attr(node, name)` | `string` | `"href"` (or `"url"`) / `"title"` / `"lang"` (or `"language"`) / `"kind"` (an admonition's) / `"align"` / `"ordered"` / `"level"`; a code block's `"info"`; a task item's `"task"` / `"checked"`; any key in `attrs` (`"id"`, `"class"`, ...); else `""`. |
| `doctree.get(node, sel)` | `Node` | First node matching a `/`-separated selector, or an empty node. |
| `doctree.findAll(node, sel)` | `list of Node` | Every node matching the selector. |
| `doctree.has(node, sel)` | `bool` | Whether any node matches. |
| `doctree.textOf(node)` | `string` | The plain text, blocks on their own lines, cells tab-separated (see [Transforms](#transforms-and-the-normal-form)). |

Transforming (see [Transforms](#transforms-and-the-normal-form)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.transform(tree, fn)` | `Node` | Every node replaced by `fn(node)`, children first. |
| `doctree.transformKinds(tree, fn, kinds)` | `Node` | As `transform`, but `fn` runs only on nodes of the `kinds` (a `list of string`); the rest of the tree is kept as it is. |
| `doctree.normalize(tree)` | `Node` | Adjacent text joined, empty inline nodes removed, so equal content compares with `==`. |
| `doctree.number(tree, opts?)` | `Node` | Headings, captioned figures and titled tables numbered in `attrs["number"]`, with a `NumberOptions` ([Numbering](#numbering)). |

Checking links (see [Link checking](#link-checking)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.checkLinks(tree)` | `list of LinkIssue` | Internal references with no target, duplicate ids, ids that are not URL fragments, with positions. |
| `doctree.externalLinks(tree)` | `list of ExternalLink` | Every link and image URL that leaves the document, for the caller to check; nothing is fetched. |

Checking what a target writes (see [Capabilities and losses](#capabilities-and-losses)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.losses(tree, caps)` | `list of Loss` | What `tree` has that the target of `caps` lacks (`HTML_CAPS`, `ANSI_CAPS`, `PDF_CAPS`, `TEXT_CAPS`, a writer's own), before anything is written. |
| `doctree.fitTo(tree, caps, onLoss, where)` | `Node` | The tree a writer writes: `"refuse"` throws on the first loss, `"drop"` takes out what `caps` lacks, anything else (`""` too) is a `"doctree"` error; normal form either way. |
| `doctree.difference(want, got)` | `string` | The JSON Pointer of the first member of `want` that `got` lacks or holds differently, `""` for none; what a reader adds is not a difference. |
| `doctree.dropAt(tree, at)` | `Node` | The tree without the member a pointer names: a child, all attributes or one, a metadata field or `extra` key, or a node's field (`title`, `align`, `text`, `url`, `lang`, `level`, `ordered`) set to its zero; for a `kind`, the node holding it. Tokens are unescaped (`~1`, `~0`), an index has no leading zero. `tree` itself when the pointer names nothing that can go (an absent child, attribute or key, a field already at its zero). Not normalized. Throws `"value"` for a pointer not below `/root`. |
| `doctree.extensionName(node)` | `string` | The `x-<owner>-<name>` class of an extension `container` or `span`, else `""` ([Extensions](#extensions)). |

Saving and loading (see [The JSON form](#the-json-form)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.toJson(doc)` | `json.Value` | The tree as JSON (`json.encode` gives one line of text). Refuses a tree `fromJson` would refuse. |
| `doctree.fromJson(v as json.Value)` | `Node` | The tree back, checked strictly. Decode text with `json.decode` first. |

Reading HTML (see [Reading HTML](#reading-html)):

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `doctree.fromHtml(node as html.Node, opts? as HtmlReadOptions)` | `Node` | A document in normal form from an `html.parse` tree or one of its elements. `HtmlReadOptions{strict}`. |

## The `Node`

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `kind` | `string` | the node kind |
| `level` | `int` | a heading's level (1-6) |
| `text` | `string` | a leaf's text; an image's alt |
| `lang` | `string` | a code block's language; an admonition's kind |
| `ordered` | `bool` | an ordered list |
| `url` | `string` | a link / image target |
| `title` | `string` | a link / image title; a topic's or admonition's title |
| `align` | `string` | a table cell's alignment |
| `attrs` | `map of string to string` | `id`, `class` and kind-specific attributes |
| `children` | `list of Node` | the child nodes |
| `line` / `col` | `int` | where the node starts in the source, 1-based (0: unknown); see [Source positions](#source-positions) |
| `meta` | `Meta` | the document's metadata; only a `document` root sets it ([Document metadata](#document-metadata)) |

Block kinds: `"document"`, `"heading"`, `"paragraph"`, `"code"`, `"list"` /
`"item"`, `"table"` / `"row"` / `"cell"`, `"quote"`, `"admonition"`,
`"definition_list"` / `"def_term"` / `"def_desc"`, `"thematic_break"`,
`"html_block"`, `"page_break"`. Inline kinds: `"text"`, `"codespan"`,
`"strong"`, `"emphasis"`, `"strikethrough"`, `"highlight"`, `"subscript"`,
`"superscript"`, `"link"`, `"image"`, `"line_break"` (a hard break: `<br>`, a
newline in ANSI, a line end in PDF), `"html_inline"` (raw inline HTML in
`text`). A literal of the struct may leave fields out (it is a module that
ships with Jennifer), so a hand-built node names only what it uses:

```jennifer
def para as doctree.Node init doctree.Node{
    kind: "paragraph",
    children: [doctree.Node{kind: "text", text: "Built by hand."}]
};
def doc as doctree.Node init doctree.Node{kind: "document", children: [$para]};
```

### More kinds

Beyond the kinds `markdown.parse` builds, the renderers take these, which
[`rst`](rst.md) builds and a hand-built tree may use:

| Kind | Holds | HTML |
| ---- | ----- | ---- |
| `line_block` | `line` nodes (inline children) and nested `line_block`s | `<div class="line-block">` of `<div class="line">`, an empty line a `<br>` |
| `footnote` / `citation` | blocks; `attr "label"`, optional `attr "backref"` | `<aside class="footnote" role="doc-footnote">` with a `[label]` that links back |
| `figure` | an `image`, a `caption` (inline), a `legend` (blocks) | `<figure>` + `<figcaption>` |
| `topic` | blocks; the `title` field | `<aside class="topic">` with a `topic-title` paragraph |
| `rubric` | inline | `<p class="rubric">` |
| `container` | blocks | `<div>` |
| `footnote_ref` / `citation_ref` | the label as `text`, the target as `url` (`#id`) | `<a class="footnote-reference">[1]</a>` |
| `span` / `cite` / `abbr` | inline (`abbr`'s expansion in `title`) | `<span>` / `<cite>` / `<abbr title>` |
| `math` / `math_inline` | nothing; the TeX source in `text` | `<div class="math">\[...\]</div>` / `<span class="math">\(...\)</span>`, the source escaped |
| `underline` | inline | `<u>` |
| `toc` | nothing; optional `title`, `attr "depth"` (1-6, default 6) | `<nav class="toc" role="doc-toc">`, a `toc-title` paragraph, nested `<ul>` of links |
| `ref` | inline (optional); the target as `url` (`#id`) | `<a href="#id">` |

**Maths.** A block (`math`) or inline (`math_inline`) formula holds its TeX
source, unrendered. HTML writes it escaped between the `\[` `\]` / `\(` `\)`
delimiters that KaTeX's auto-render and MathJax find (the markup docutils
writes for MathJax); ANSI and PDF write the source in the code face (a code
block's indent and colour, a code span's; the PDF mono font). The readers
build them from `$x$` and `$$...$$` (myst; markdown with
`ParseOptions.math`), the `math` role and directive (myst, rst).

**Contents and cross-references.** A `toc` lists every heading of the
rendered tree whose level is at most its `depth`, nested by level (a deeper
heading under the one before it, whatever levels it skips): HTML links each
to its heading's `id` (a heading without one is listed as text), ANSI writes
the titles indented two columns per level, PDF writes the list without links.
An entry of a numbered heading starts with its number (`1.2 Title`, see
[Numbering](#numbering)).
A `ref` links to the node whose `id` its `url` names: its children, or, with
none, the target's label when it is numbered (`Section 1.2`, `Figure 3`,
`Table 2`), else its text (a heading's title, a figure's caption, a table's
`title`, else the `#id`). A target not in the tree is written as the `#id`,
plain. ANSI and PDF write the text without a link. Both are filled in from the
whole tree passed to the renderer, in one walk; rendering one block of a
document on its own sees only that block.

**Blocks inside containers.** An `item`, `def_desc`, `cell` or footnote may hold
blocks (paragraphs, code, nested lists, tables) as well as inline nodes. HTML
renders each child as what it is. ANSI and PDF lay the blocks out one under
another in the item's column, and a run of inline children becomes a paragraph.

**Attributes on any node.** In a hand-built tree, `attrs` `id` / `class` (and the
other names the attribute-list allowlist admits) reach the HTML of every block
and of `codespan`, a `class` merged with the renderer's own
(`class="admonition admonition-note extra"`). Event handlers and `style` are
dropped, as for an attribute list.

**Lists and tables.** An ordered `list` takes `attr "start"` (a number) and
`attr "enumtype"` (`1`, `a`, `A`, `i`, `I`): HTML emits `<ol start type>`, and
ANSI / PDF number the items that way (`iii.`, `iv.`). A `table`'s
`attr "headerRows"` sets how many leading rows are the header (default 1, `0`
for none, which drops the `<thead>`). A table's `title` is its caption: a
`<caption>` in HTML, a bold line above the table in ANSI and PDF. A `cell`'s
`colspan` / `rowspan` reach the HTML as written; ANSI and PDF draw fixed
columns, so they keep a spanning cell's text in its first slot and leave the
slots it covers empty. ANSI and PDF give a table as many columns as its widest
row (spans counted) and pad a shorter row with empty cells. The values these
attributes take are listed under [The JSON form](#the-json-form); a renderer
reads a malformed one as absent (a span as 1, `start` as 1) and a span past
1000 as 1000.

### Extensions

A construct outside the kind list (a callout, a slide note, a form field) is
a `container` (a block) or a `span` (inline) whose `class` holds
`x-<owner>-<name>`, its data in `data-*` attributes. The kinds stay closed:
an unknown kind is still refused.

| Part | Rule |
| ---- | ---- |
| class | `x-`, the owner (the deck or tool defining it), `-`, the name: lowercase letters and digits, the name may hold more hyphens (`x-acme-callout`, `x-slides-speaker-note`); other classes may sit beside it |
| data | `data-*` attributes, which HTML writes as they are; any other attribute is lost to HTML like on any node |
| JSON | written and read like any `container` or `span` |
| renderers | write it as the container or span it is, class and data with it (`Caps.extensions` `"kind"`) |
| text writers | refuse it (`markdown.write: /root/children/0: markdown has no extension container`) unless `onLoss` is `"drop"` (left out with its content) or the options' `extension` hook writes it (`Caps.extensions` `"whole"`; the output is then not read back) |

```jennifer
def callout as doctree.Node init doctree.Node{
    kind: "container",
    attrs: {"class": "x-acme-callout", "data-tone": "warm"},
    children: [$para]
};
io.printf("%s\n", doctree.render("html", $callout));
# <div class="x-acme-callout" data-tone="warm"><p>Built by hand.</p></div>
```

### Source positions

The readers record where each block starts, so a tool that checks a parsed
document (a link checker, a linter) can name the line. `line` and `col` are
1-based; 0 means unknown, as in a hand-built node.

| Reader | Sets them on | Column |
| ------ | ------------ | ------ |
| `markdown` | every block and placed node (`item`, `row`, `def_term`, `def_desc`, a footnote); a `cell`'s `line` only | the first non-blank character of its first line, tabs in the indentation counted to 4-column stops; a paragraph after link reference definitions starts on the line after them |
| `rst` | every block and placed node; a field's or option's body where its text starts, a table row and cell at the cell's first column, a `line` at its bar, a section title at its overline when it has one | tabs expanded to 8-column stops; a `csv-table` cell has a line but no column |
| `myst` | as `markdown`, in source lines and columns: front matter, `%` comments and the lines a `$$` block adds do not move them; a directive's own node starts at its fence, its body (an `eval-rst` body too) where it sits | as `markdown` |

Inline nodes have no position. Positions are not content: `normalize` sets
them to 0, `losses` never reports them, and a renderer ignores them. The JSON
form keeps them (version 2).

### Document metadata

A `document` root's `meta` holds what a reader found about the document as
a whole. It is a `Meta`; every field may be empty:

| Field | Type | From `myst` / `markdown` front matter | From `rst` |
| ----- | ---- | -------------------------------------- | ---------- |
| `title` | `string` | `title` | the promoted document title |
| `subtitle` | `string` | `subtitle` | the promoted subtitle |
| `authors` | `list of string` | `author` or `authors` (a name, a list of names, or maps with a `name`) | the docinfo `Author` field, `Authors` (a list, or text split at `;`, else `,`) |
| `date` | `string` | `date`, as YAML writes it | `Date` |
| `lang` | `string` | `lang` or `language` | - |
| `keywords` | `list of string` | `keywords` (a list, or one string split at commas) | `Keywords`, split as `Authors` |
| `extra` | `map of string to string` | any other key with a scalar value, as text | any other docinfo field, under its lowercased name |

`markdown` reads front matter only with `ParseOptions.frontMatter`, since `---`
is a thematic break in CommonMark; `markdown.frontMatterMeta(yaml)` is the
mapping on its own. A front-matter value that is a list or a map, other than
those above, is left out: read `myst.frontMatter(src)` with `yaml` for it. A
known key of the wrong shape is kind `"markdown"` (a `myst` diagnostic on
line 1). `rst.docinfo` still returns every field as text.

`renderHtml` with `standalone` writes it into the page's head
([Standalone pages](#standalone-pages)), `layoutPdf` into the PDF Info
dictionary ([PDF output](#pdf-output)); ANSI writes none of it.

## Reading and transforming a tree

`markdown.parse(md)` and `rst.parse(src)` return the document as a tree of
`Node`s, walked with the same accessors as [`xml`](../libraries/xml.md) /
[`html`](html.md), so a document can be inspected or transformed (pull the
headings for a table of contents, rewrite links, lint) and then rendered. A
node's `typeOf` is one of the kinds [above](#the-node). `get` / `findAll` /
`has` take a `/`-separated selector whose steps are kind names, `*` (any kind), or `name[k]` (the k-th such child, 1-based),
matching direct children. Any other bracket in a step (`paragraph[0]`,
`paragraph[x]`, `paragraph[1`) is a kind `"doctree"` error.

```jennifer
use io;
import "markdown.j" as markdown;
import "doctree.j" as doctree;

def doc as doctree.Node init markdown.parse("# Title\n\nSee [docs](https://example.com).\n");

# Walk the headings for an outline.
for (def h in doctree.findAll($doc, "heading")) {
    io.printf("H{doctree.level($h)}: {doctree.text($h)}\n");   # H1: Title
}

# Pull a link's target.
def a as doctree.Node init doctree.get($doc, "paragraph/link");
io.printf("{doctree.text($a)} -> {doctree.attr($a, 'href')}\n");   # docs -> https://example.com

# Render straight from the (possibly transformed) tree.
io.printf("{doctree.render('html', $doc)}\n");
```

`attr` reads a node's string attributes: `"href"` / `"title"` (a link or image),
`"lang"` (a fenced code block's language), `"align"` (a table cell), `"ordered"`
(`"true"` / `"false"`, a list), and `"level"` (a heading). `render(format, doc)`
renders a `"document"` node's children (or any single node as one block).

### Transforms and the normal form

`transform(tree, fn)` rebuilds a tree bottom-up: `fn`, a
`func(Node) as Node`, gets every node once, after its children, and returns
its replacement. The node it gets already holds its children's replacements,
so a rewrite never walks the tree itself:

```jennifer
import "markdown.j" as markdown;
import "doctree.j" as doctree;

# Every heading one level down.
func demote(n as doctree.Node) as doctree.Node {
    if ($n.kind == "heading" and $n.level < 6) {
        $n.level = $n.level + 1;
    }
    return $n;
}

def doc as doctree.Node init doctree.transform(markdown.parse("# A\n\nText.\n"), demote);
```

A rewrite that changes one or two kinds names them:
`transformKinds(tree, fn, kinds)` calls `fn` on those nodes only, in the same
order, and keeps every subtree that holds none of them as it is instead of
rebuilding it, so a rewrite that touches a few nodes of a large tree is much
cheaper than `transform`. An empty `kinds` or an unknown kind name throws kind
`"value"`.

```jennifer
def doc as doctree.Node init doctree.transformKinds($tree, demote, ["heading"]);
```

| Call | What it does |
| ---- | ------------ |
| `transform` | post-order; the result is not checked until it is written (`toJson`, a renderer) |
| `transformKinds` | as `transform` for the named kinds; a node `fn` returns is not passed to it again, whatever its kind |
| `normalize` | joins adjacent plain `text` nodes; removes a `text` of `""` and an inline container (`strong`, `span`, ...) with no children, attributes, `url` or `title`; sets `line` and `col` to 0, as the normal form compares content. Text is kept as written. Idempotent |
| `textOf` | the text of `text`, `codespan`, `code`, `math`, `math_inline` and an image's alt; `\n` for a `line_break` and between blocks, a tab between cells; nothing for raw HTML, note references, breaks, rules and a `toc`; a `ref`'s children. `text` joins every leaf with nothing between |

The markdown, reST and MyST readers produce trees in normal form but for
their positions, so two trees read from the same text, or one read back from
its JSON form, compare equal with `==`; the same content read from different
text compares equal once both are normalized. A hand-built or transformed
tree may not be normal: normalize both sides before comparing. All four walks refuse a tree deeper than 200 nodes (kind
`"limit"`).

### Numbering

`number(tree, NumberOptions{firstLevel, lastLevel, perChapter})` sets
`attrs["number"]` on headings, figures and tables; every renderer prints it,
and a `toc` and a `ref` show it.

```jennifer
def o as doctree.NumberOptions;
$o.perChapter = true;
def book as doctree.Node init doctree.number(rst.parse($src), $o);
# Headings "1", "1.1", ...; figures and tables "1.1", "1.2", "2.1", ...
```

| Option | Default | Meaning |
| ------ | ------- | ------- |
| `firstLevel` | 0: the shallowest heading level but a document title | the level whose numbers have one part (1-6); headings above it are not numbered and do not restart the numbers under them |
| `lastLevel` | 6 | the deepest level numbered (1-6; 0 is refused); deeper headings are counted, not numbered. Above every heading, with `firstLevel` 0, it numbers none; above a `firstLevel` given it is refused |
| `perChapter` | false: 1, 2, ... through the document | figures and tables restart at each heading of `firstLevel`, numbered `chapter.n` (`0.n` before the first chapter) |

| Node | Numbered when | Number |
| ---- | ------------- | ------ |
| `heading` | its level is `firstLevel` to `lastLevel` and it is not a document title (class `title`, as rst marks it) | dotted, one part per level from `firstLevel`: `1`, `1.2`, `1.2.3`; a skipped level counts as 0 (`1.0.1`) |
| `figure` | it holds a `caption` | `3`, or `2.3` per chapter |
| `table` | it has a `title` | `2`, or `2.1` per chapter |

The walk is in document order, nested blocks included (a figure in a quote
counts). Any other `number` on a heading, figure or table is removed, so
numbering a numbered tree gives the same tree; one on another kind is left
alone. A bad option is kind `"doctree"`; a tree the renderers refuse is
refused (kind `"doctree"` or `"limit"`).

How the renderers print a number N:

| Node | Plain text (ANSI, `renderText`) | HTML |
| ---- | ------------------------------------ | ---- |
| heading | `N Title` | `<h2><span class="number">N</span> Title</h2>` |
| figure | `Figure N: Caption`; no caption: `Figure N` | `<figcaption><p><span class="number">Figure N:</span> Caption</p>` |
| table | `Table N: Title`; no title: `Table N` | `<caption><span class="number">Table N:</span> Title</caption>` |
| `toc` entry | `N Title` | `<a href="#id"><span class="number">N</span> Title</a>` |
| `ref` without children | `Section N`, `Figure N`, `Table N` | the same text in the `<a>` |

A `number` may be set by hand (`## Appendix {number="A"}` in Markdown); it
is printed as written. The text writers keep a heading's number where their
format can: `markdown.write` and `myst.write` write it in the heading's
attribute list (`# One {number="1"}`), which reads back; `rst.write` cannot,
and a figure's or table's number is a loss in all three (refused, or dropped
with `onLoss: "drop"`).

### Link checking

`checkLinks(tree)` finds broken internal links and anchors without fetching
anything; `externalLinks(tree)` lists the URLs that leave the document for the
caller to check.

```jennifer
for (def i in doctree.checkLinks(markdown.parse($src))) {
    io.printf("%s:%d:%d: %s %s #%s\n", $file, $i.line, $i.col, $i.kind, $i.what, $i.id);
}
```

| `what` | Reported for |
| ------ | ------------ |
| `"missing"` | a `link` to `#id`, a `ref`, a `footnote_ref` / `citation_ref`, or a footnote's / citation's `backref` whose id no node holds |
| `"duplicate"` | an `id` an earlier node holds too (the first is the target) |
| `"fragment"` | an `id` that is not a URL fragment as written: empty, or holding white space, a control character, a backtick or one of `"#%<>[\]^{|}` |

| Struct | Field | Meaning |
| ------ | ----- | ------- |
| `LinkIssue` | `pointer` | the node's JSON Pointer as `toJson` writes it |
| | `line`, `col` | the node's source position, else its nearest positioned ancestor's (the readers position blocks, so a link reports its paragraph's); 0 for unknown |
| | `kind` | the node's kind |
| | `id` | the id concerned: the one a reference names (its `#` removed, percent-escapes decoded) or the node's own |
| | `what` | `"missing"`, `"duplicate"` or `"fragment"` |
| `ExternalLink` | `pointer`, `line`, `col` | as for `LinkIssue` |
| | `kind` | `"link"` or `"image"` |
| | `url` | the URL as written: any but `""` and a `#fragment`, relative paths included |

A link's fragment is compared with its escapes decoded (`#caf%C3%A9` reaches
the id `café`); a bare `#` is not checked. The issues come in document order,
the ids' first, then the references'. Both walks refuse what the renderers
refuse: kind `"limit"` past 200 levels or 500,000 nodes, `"doctree"` for a
malformed tree.

### Reading HTML

`doctree.fromHtml(html.parse(src))` reads a page as
a document in normal form. What `renderHtml` writes reads back as the node it
came from, so rendering the result writes the same HTML (an escaped
`html_block` is the exception: it is text between blocks and reads back as a
paragraph).

| HTML | Kind |
| ---- | ---- |
| `h1`-`h6`, `p`, `p.rubric` | `heading`, `paragraph`, `rubric` |
| `ul` / `menu`, `ol` (`start`, `type`), `li` (a leading checkbox: a task item) | `list`, `item` |
| `dl`, `dt`, `dd` | `definition_list`, `def_term`, `def_desc` |
| `table` (`caption`, `thead` / `tbody` / `tfoot`), `tr`, `td` / `th` (`align`, `colspan`, `rowspan`) | `table` (`headerRows`: the `thead` rows, or the leading rows of `th` alone), `row`, `cell` |
| `blockquote`, `pre` (`code.language-*`), `hr` | `quote`, `code`, `thematic_break` |
| `figure`, `figcaption` | `figure`, `caption` (its first `p` or its inline content), `legend` |
| a first `<span class="number">` as [Numbering](#numbering) writes it: `N ` in an `h1`-`h6`, `Figure N: ` / `Figure N` in a caption, `Table N: ` / `Table N` in a `<caption>` | the node's `number`, the label and its space taken out of the content; a label alone is no caption or title. Any other shape stays a `span` |
| `em` / `i`, `strong` / `b`, `s` / `del` / `strike`, `mark`, `sub`, `sup`, `u`, `code`, `cite`, `abbr`, `br` | the inline kinds |
| `a` (href through `html.safeUrl`; none: a `span`), `img` (src through `safeUrl`) | `link`, `image` |
| `div.math`, `span.math`, `nav.toc`, `aside.footnote` / `.citation`, `a.footnote-reference` / `.citation-reference`, `div.admonition`, `aside.topic`, `div.line-block` | `math`, `math_inline`, `toc`, `footnote` / `citation`, `footnote_ref` / `citation_ref`, `admonition`, `topic`, `line_block` |
| `div`, `section`, `article`, `main`, `header`, `footer`, `address`, `aside`, `nav`; `span` | `container`; `span` (class kept, so an [extension](#extensions) survives) |
| `script`, `style`, `template`, `iframe`, `object`, `embed`, `svg`, `video`, `audio`, `canvas`, form controls, `head` | left out with their content |
| `html`, `body`, `form`, any other element | unwrapped (content kept); any other element is refused under `strict` |
| an `li`, `dt`, `dd`, `td`, `th`, `caption`, ... outside its parent, `details`, `summary` | its content, text as a paragraph of its own; refused under `strict` |
| a block in inline content (`<b><p>`) | unwrapped, a space between it and its neighbours |

Each node keeps the attributes the HTML renderer writes (`id`, `class`,
`lang`, `title`, `data-*`, `aria-*`, ...). A standalone page's `<html lang>`,
`<title>` and `author` / `description` / `dcterms.date` / `keywords` `<meta>`
elements become `meta`. `fromHtml` lives in doctree, not `html`, because
doctree's renderer is built on `html`.

| Error | Kind |
| ----- | ---- |
| with `strict`: an unknown element, one outside its parent, a block in inline content | `"doctree"` |
| an `ol` `start` that is not a number, a `type` other than 1 / a / A / i / I, a `colspan` / `rowspan` that is not a number, a `colspan` of 0 | `"doctree"` |
| HTML deeper than 200 levels, of more than 500,000 nodes or 4 MiB of text; a span over 1000; a `start` of more than 9 digits | `"limit"` |

### Limits

The readers cap the trees they build (see each reader's page). The renderers
check a tree before they walk it, so a hand-built tree cannot run them out of
stack or memory:

| Check | Applies to | Kind |
| ----- | ---------- | ---- |
| more than 200 nodes deep (the root is depth 1) or more than 500,000 nodes, the caps of the JSON form | `render`, `renderHtml`, `layoutPdf` / `renderPdfDoc` / `renderPdf` | `"limit"` |
| a `heading` whose `level` is not 1-6 | the same | `"doctree"` |
| a `toc` whose `depth` is not 1-6, a `ref` whose `url` is not `#` and an id | the same | `"doctree"` |
| `toc` nodes listing more than 50,000 headings together; these and `ref` nodes without children repeating more than 16,777,216 characters | the same, `renderText` | `"limit"` |
| a table whose fixed-column grid needs more than 50,000 empty cells (the slots spans cover plus the padding of rows shorter than the widest) | `render("ansi")`, the PDF entry points | `"limit"` |
| a table with more columns than the text column fits at 12 pt each (plus `tablePad`), checked before any cell is measured | the PDF entry points | `"limit"` |
| a table row taller than a page (a row is never split across pages) | the PDF entry points | `"limit"` |
| nesting that leaves the text column under 72 pt | the PDF entry points | `"limit"` |
| `PdfOptions` with a `bodySize` or `imageDpi` under 1, a negative `margin` or `tablePad`, or a page whose area inside the margins is under 72 pt wide or high or lower than one body line | the PDF entry points | `"doctree"` |

## HTML output and safety

`render("html", doc)` builds an [`html`](html.md) node tree and renders it, so
all text and every link target are escaped (`&`, `<`, `>` in text and code,
`&`/`"` in an `href`) and the markup is always well-formed:

```jennifer
doctree.render("html", markdown.parse("[t](http://x/?a=1&b=2) and <b> & `x<y`"));
# <p><a href="http://x/?a=1&amp;b=2">t</a> and &lt;b&gt; &amp; <code>x&lt;y</code></p>
```

**Safe by default for untrusted input.** An `html_block` or `html_inline` node
(raw HTML from the source: Markdown's raw HTML, rST's `raw` directive) is
escaped, so rendering a README, a comment, or any publisher-supplied document cannot inject a
`<script>` or an event-handler attribute (`<img onerror=...>`, a stored-XSS
vector); it renders as visible text. Link and image URLs go through an
allow-list (`javascript:` and other unsafe schemes become `#`), and attribute
names outside a small allow-list (`id`, `class`, `title`, `width`, `data-*`,
`aria-*`, ...) are dropped, so event handlers and `style` never reach the page.
An `align` (a cell's field or an `attrs` entry) is written only when it is
`left`, `right`, `center` or `justify`, so XHTML's `text-align` rule never
carries other CSS.

Each attribute is written once. Names from `attrs` are matched without case and
written in lower case:

| Attribute | Comes from |
| --------- | ---------- |
| `id` | `attrs` |
| `class` | the renderer's own (`admonition admonition-note`, `footnote-reference`, ...) then `attrs`, merged into one value |
| a name the renderer sets from a field or the kind (`href`, `src`, `alt`, `title`, `role`, `align`, `start`, `type`) | the field; the same name in `attrs` is dropped |
| any other allow-listed name | `attrs`; of two keys that differ only in case, the first |

For trusted input where raw HTML is intended, opt back in to verbatim passthrough
(of both kinds):

```jennifer
doctree.renderHtml($doc, doctree.HtmlOptions{allowRawHtml: true});
```

`HtmlOptions{xhtml: true}` writes XHTML, as `render("xhtml", doc)` does. XHTML
writes a table cell's alignment as `style="text-align: ..."` (EPUB 3 has no
`align` on `th` / `td`); HTML keeps `align`. A character XML 1.0 does not
allow (C0 controls other than tab, newline and carriage return; U+FFFE,
U+FFFF) becomes U+FFFD in XHTML text, attribute values and passed-through raw
HTML, so the output always parses as XML.

Output is compact (no newlines between block elements), which diffs and
round-trips predictably; wrap it in your own formatter if you need indented
source. A code block's content is escaped but never interpreted.

### Standalone pages

`render` and `renderHtml` write a fragment: the blocks, no `<html>` or
`<head>`. With `HtmlOptions.standalone` set, `renderHtml` writes a complete
page, its head built from the document's `meta`, every value escaped:

```jennifer
def o as doctree.HtmlOptions;
$o.standalone = true;
io.printf("%s", doctree.renderHtml(myst.parse("---\ntitle: Notes\nauthor: Ada\nlang: en\n---\nText.\n"), $o));
# <!DOCTYPE html>
# <html lang="en">
# <head><meta charset="utf-8"><title>Notes</title><meta name="author" content="Ada"></head>
# <body>
# <p>Text.</p>
# </body>
# </html>
```

| `meta` field | In the page |
| ------------ | ----------- |
| `lang` | `<html lang>` (XHTML: also `xml:lang`); left out when empty |
| `title` | `<title>`, empty when there is none |
| `authors` | a `<meta name="author">` each |
| `subtitle` | `<meta name="description">` |
| `date` | `<meta name="dcterms.date">` |
| `keywords` | `<meta name="keywords">`, joined with `, ` |
| `extra` | not written |

With `xhtml` as well, the page starts with an XML declaration and `<html>`
declares the XHTML namespace, as an EPUB content document needs.

## ANSI output

`render("ansi", doc)` renders for a terminal: headings and `**bold**` in bold, `*italic*`
in italic, inline code in cyan, links underlined with their URL in
parentheses, list items with `- ` / `N. ` markers, and code indented and
dimmed. Styling comes from the `ansi` module, which suppresses itself when
stdout is not a terminal (or `NO_COLOR` is set) and is forced on by
`FORCE_COLOR`, so piped output is plain text. Control characters
in the source text (all C0 but tab and newline, DEL, C1) become U+FFFD, so
untrusted Markdown cannot emit its own escape sequences;
`ansi.strip(doctree.render("ansi", $doc))` removes the styling.

## PDF output

`renderPdf(doc, opts)` lays a tree out to a paginated PDF over [`pdf`](pdf.md)'s
layout primitives (`pdf` pulls in `font`, so importing `doctree`, and with it
`markdown` or `rst`, carries that weight even for an HTML-only program; see
[design-decisions.md](../technical/design-decisions.md)). `markdown.toPdf(md, opts?)`
is the Markdown-text shortcut. Text a font
cannot draw (outside WinAnsi for a standard-14 font, missing from an embedded
face) is replaced per the `unencodable` option (below) rather than aborting the
render, and `layoutPdf` lists every replaced character. `PdfOptions` declares
the defaults `doctree.pdfDefaults()` returns (US Letter 612 x 792 pt, 54-pt
margins, Helvetica 11 pt / Courier, `tablePad` 4, `unencodable` `?`,
`imageDpi` 96), so `doctree.PdfOptions{}` and a literal naming only the fields
that differ start from them; or copy it and tweak the fields (`pageWidth` /
`pageHeight` / `margin` / `bodyFont` / `boldFont` / `italicFont` / `monoFont` /
`headingFont` / `bodySize` / `tablePad`). A level-1 heading starts a new page,
and `tablePad` tunes cell density. Each quote, list or description
level indents the text column; nesting deep enough to leave it under 72 pt is a
kind `"limit"` error rather than text drawn past the page edge. Table columns
are sized to their widest words; when those do not fit, every column keeps at
least 12 pt of text width (plus its padding) and a longer word is folded inside
its cell, and a table with too many columns for even that is a `"limit"` error,
as is a row taller than a page ([Limits](#limits)). A word wider than a
paragraph's line (a long URL, a hash) is folded onto the next lines, after a
`/`, `.`, `-` or `_` where one fits, else between characters.

**Backgrounds.** `tableHeaderFill` (a `Fill`) shades a table's header row, and
`headingStyles` (a `list of HeadingStyle`, index 0 = h1, 1 = h2, ...) shades each
heading level. Build a colour with `doctree.gray(level)` / `doctree.rgb(r, g, b)`
(or `doctree.noFill()` for none) and a heading style with
`doctree.headingStyle(fill)`:

```jennifer
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.tableHeaderFill = doctree.gray(232);
$o.headingStyles = [doctree.headingStyle(doctree.gray(205)), doctree.headingStyle(doctree.gray(225))];
def out as bytes init markdown.toPdf($md, $o);
```

**Admonition labels.** `admonitionLabels` (a `map of string to string`) names
each admonition kind for a book in another language (`{"note": "Hinweis",
...}`). A kind missing from it is called by its own name; an admonition that
carries its own title shows that title.

**Document metadata + bookmarks.** Set `title` / `author` / `subject` /
`keywords` on `PdfOptions` to write the PDF Info dictionary (shown in a viewer's
Document Properties). Each one left empty is taken from the document's `meta`:
the title, the authors joined with `, `, the subtitle as the subject, the
keywords joined with `, `. Set `bookmarkLevel` to add a navigation outline: every
heading up to that level becomes a bookmark, nested by heading level:
`bookmarkLevel = 2` bookmarks all `#` and `##` headings, `1` only `#`, `0` (the
default) none.

```jennifer
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.title = "My Report";
$o.author = "Ada Lovelace";
$o.bookmarkLevel = 2;
def out as bytes init markdown.toPdf($md, $o);
```

**Block panels + un-encodable text.** `codeFill` / `codeBorder` (each a `Fill`,
off by default) draw a background and / or border behind every code block (one
taller than a page starts on a new page, and its panel ends with that page), and
`quoteFill` / `quoteRule` do the same behind a blockquote on one page
(`quoteRule` is the vertical bar down its left edge), the way `tableHeaderFill`
shades a table header. A long code line or an unbreakable table token is folded to the column
instead of running off the page. A character the role's font cannot draw (outside
WinAnsi for a standard-14 font, missing from every embedded face of the role) is
replaced by `unencodable` (default `"?"`, `""` drops it) so one stray glyph
never fails the whole document; `layoutPdf` reports each one. The substitution is for what is *drawn*: a
bookmark is read by the viewer rather than set in a font, so it keeps the
heading whole in every script, and the Info dictionary keeps its values whole
too.

**More document metadata.** Alongside `title` / `author` / `subject` /
`keywords`, set `creator` (the application that produced the document) and
`producer` on `PdfOptions`; each is written to the PDF Info dictionary when
non-empty (an empty `producer` keeps `pdf`'s own `"Jennifer pdf"` default).

**Page breaks.** A level-1 heading starts a fresh page, but a document can force
a break anywhere with `doctree.pageBreak()`, a node placed in a tree handed to
`doctree.renderPdf`, or, in Markdown source, a lone `<!-- pagebreak -->` comment.
`toHtml` / `toAnsi` ignore it.

```jennifer
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.codeFill = doctree.gray(240);
$o.codeBorder = doctree.gray(150);
$o.quoteFill = doctree.gray(244);
$o.quoteRule = doctree.gray(150);
$o.creator = "Grimoire";
def out as bytes init markdown.toPdf($md, $o);
```

**Images.** By default `![alt](url)` renders as its `[alt]` text in the PDF (the
same fallback `toAnsi` uses), so nothing is lost when no picture is supplied. To
draw the actual picture, load its bytes with [`pdf.loadImage`](pdf.md) and put it
in `PdfOptions.images`, a `map of string to pdf.Image` keyed by the image URL
exactly as it appears in the node (the URL as written in the source). `doctree`
never touches the filesystem: the caller loads the bytes (and so resolves relative paths).

```jennifer
import "markdown.j" as markdown;
import "doctree.j" as doctree;
import "pdf.j" as pdf;
use fs;
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.images["figure.png"] = pdf.loadImage("Figure", fs.readBytes("figure.png"));
def out as bytes init markdown.toPdf("# Report\n\n![a diagram](figure.png)\n", $o);
```

Only a paragraph that is a single image (a picture on its own line) is drawn;
an image inline in a sentence keeps its `[alt]` run, and an image in a list item,
quote, or table cell keeps the fallback too. A drawn picture is scaled to keep its
aspect ratio, never wider than the text column and never taller than one page;
`imageDpi` (default 96) sets the pixel-to-point scale, so a screenshot wider than
the column shrinks to fit; an `imageDpi` of 0 or below is a kind `"doctree"`
error, not the default. Each image's resource `name` (the first `loadImage`
argument) must be unique across the map; a duplicate is a kind `"doctree"`
error. Registration order follows the map's insertion order (a language
guarantee), so output stays byte-identical run to run.

### Links in PDF output

Links are clickable, and every `id` is a place to jump to:

| In the tree | In the PDF |
| ----------- | ---------- |
| a `link` to a URL that passes `html.safeUrl` (as `renderHtml` takes it: `http`, `https`, `mailto`, relative) | a URI link annotation over its words, one rectangle per line it is on |
| a `link` to `#id`, a `ref`, a `footnote_ref` / `citation_ref` | a GoTo link annotation to the named destination `id` (percent-escapes decoded) |
| a footnote's or citation's `backref` | a GoTo from the note's label back to the reference |
| a `toc` | its entries, each a GoTo to its heading |
| any node with an `id` (but the document) | a named destination `id`: the page and the top of the first line the node places; a viewer opens `file.pdf#id` there |

A link inside `strong`, `emphasis` or another inline run is a link too, drawn
in the run's font; one inside a heading or a table cell, which draw plain
text, is not. A URL `safeUrl` refuses gets no annotation. Of two nodes with
one `id` the first is the target. A `#id` whose id is on no node the layout
placed (none in the tree, or one inside a dropped `html_block`) is laid out
as plain text and reported in `PdfResult.unresolved`, one `LinkIssue` per
reference as `checkLinks` reports it (`what` `"missing"`, with the node's
pointer and source position):

```jennifer
def res as doctree.PdfResult init doctree.layoutPdf($tree);
for (def u in $res.unresolved) {
    io.printf("%d:%d: no target #%s\n", $u.line, $u.col, $u.id);
}
```

The link text keeps the colour of the text around it. A heading's, figure's
or table's `number` attribute ([Numbering](#numbering)) is printed as HTML
prints it: `1.2 Title`, `Figure 3: caption` (or `Figure 3` after a figure
without a caption), `Table 2: title`.

**Running headers / footers (page numbers).** `toPdf` / `renderPdf` return
`bytes`, but `pdf`'s running header / footer take a `pdf.Document`. Use
`doctree.renderPdfDoc` to get the laid-out document, attach the footer with
[`pdf.setFooter`](pdf.md) (its `%page%` / `%pages%` placeholders fill in per page,
which needs the total, known only once the whole book is laid out), then
serialize with `pdf.render`:

```jennifer
import "markdown.j" as markdown;
import "doctree.j" as doctree;
import "pdf.j" as pdf;
def doc as pdf.Document init doctree.renderPdfDoc(markdown.parse($md));
def lbl as pdf.PageLabel init pdf.pageLabel();
$lbl.right = "%page%/%pages%";
def out as bytes init pdf.render(pdf.setFooter($doc, $lbl));
```

### Fonts: standard-14 and embedded TrueType

Each of the five font roles (body, bold, italic, mono, heading) draws in one of
three ways:

| The role has | It draws | It measures with |
| ------------ | -------- | ---------------- |
| nothing set (the default) | its standard-14 font (`bodyFont`, ...), WinAnsi only; output is byte-identical to a render without the face fields | the Adobe AFM metrics |
| a face (`bodyFace`, `boldFace`, `italicFace`, `monoFace`, `headingFace`) | that face, then each face of its fallback list for a character the face lacks | each face's own advance widths |
| only fallbacks (`bodyFallbacks`, ...) | its standard-14 font for what WinAnsi covers, the fallbacks for the rest | the AFM metrics and the fallbacks' advances |

A face is a `pdf.LoadedFont` from `pdf.loadFont(name, ttfBytes)`: a TrueType
(`glyf`) font, which `pdf` embeds whole as a Type0 font with a ToUnicode map, so
the text stays selectable. `doctree` ships no font; the caller reads the
`.ttf` bytes. The tested choice is DejaVu (Sans, Sans Bold, Sans Oblique, Sans
Mono), which covers Latin, Greek, Cyrillic, arrows and many symbols but no CJK;
add a CJK TrueType face as a fallback for that. Line breaking, code folding and
table columns use the drawing font's widths, so they stay exact, and in a face a
run of CJK ideographs may break between any two of them. The same face may serve
several roles (it is embedded once), and only faces some page drew from are
embedded. Each face needs its own resource name, not a standard-14 font's
(`Helvetica`, `Courier`, `Symbol`, `ZapfDingbats`); two different fonts under
one name are a kind `"doctree"` error.

```jennifer
import "markdown.j" as markdown;
import "doctree.j" as doctree;
import "pdf.j" as pdf;
use fs;
use io;
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.bodyFace = pdf.loadFont("Sans", fs.readBytes("/usr/share/fonts/TTF/DejaVuSans.ttf"));
$o.boldFace = pdf.loadFont("SansBold", fs.readBytes("/usr/share/fonts/TTF/DejaVuSans-Bold.ttf"));
$o.italicFace = pdf.loadFont("SansIt", fs.readBytes("/usr/share/fonts/TTF/DejaVuSans-Oblique.ttf"));
$o.monoFace = pdf.loadFont("Mono", fs.readBytes("/usr/share/fonts/TTF/DejaVuSansMono.ttf"));
$o.headingFace = $o.boldFace;
def res as doctree.PdfResult init doctree.layoutPdf(markdown.parse($md), $o);
for (def m in $res.missing) {
    io.printf("page %d: cannot draw %s in '%s'\n", $m.pageNr, $m.char, $m.context);
}
fs.writeBytes("book.pdf", pdf.render($res.doc));
```

**What could not be drawn.** A character no font of its role has is drawn as
`unencodable` (default `"?"`; only the part of it the role can draw) and
reported, never dropped silently. `layoutPdf` returns a `PdfResult`: `doc`, the
`pdf.Document`, `unresolved` ([Links](#links-in-pdf-output)) and `missing`, one
`MissingGlyph` per such character in layout order:

| Field | Meaning |
| ----- | ------- |
| `char` / `codepoint` | the character and its code point |
| `role` | `"body"`, `"bold"`, `"italic"`, `"mono"` or `"heading"` |
| `pageNr` | the 1-based page it falls on |
| `y` | the baseline of its line (a table row's first line), in points from the page bottom |
| `context` | the word, code line, heading or table cell it sits in, as written |

With `unencodable = ""` a word made only of such characters is dropped from the
line but still reported: its `context` joins it to the next word drawn in the
paragraph (else the last one), and `pageNr` / `y` are that word's line; a
paragraph with nothing drawable keeps one empty line for its report.

The report is a list in the result rather than a callback in `PdfOptions`: the
options stay plain data, the caller decides whether a missing glyph is a warning
or a failure (and can group the entries by page), and no function value is
called from inside the layout, where it would make every layout call copy its
arguments for a program with a mutable top-level variable. `renderPdf` and
`renderPdfDoc` lay out the same way and drop the list. Bookmarks and the
metadata fields are PDF text strings, written as UTF-16 when not ASCII, so they
keep every script whatever font the page uses.

### Tagged PDF (PDF/UA) and PDF/A

`PdfOptions.tagged` (off by default) writes tagged PDF claiming PDF/UA-1: a
structure tree of the document that a screen reader and text extraction
follow, with the reading order of the tree.

| In the tree | Structure element |
| ----------- | ----------------- |
| `document` | `Document` (the root) |
| `heading` | `H1` to `H6` |
| `paragraph`, `rubric`, a `line`, a definition term | `P` |
| `list`, `item` | `L` (`ListNumbering` `Decimal`, `LowerAlpha`, ... or `Disc`), `LI` holding `Lbl` (the marker) and `LBody` |
| `table`, `row`, `cell` | `Table`, `TR`, `TH` (header rows, `Scope` `Column`) / `TD` with `RowSpan` / `ColSpan`; a slot a span covers is no cell; the title is a `Caption` |
| `quote` | `BlockQuote` |
| `code` / `math` | `Code` / `Formula` (alt text: the TeX source) |
| `figure`, its `caption`, its `legend` | `Div` holding the picture, a `Caption` and a `Div` |
| a drawn `image` | `Figure` with the image's alt text |
| a `link` that is a link, a `ref`, a note reference | `Link`, holding its text and its annotation (one per line), with the text (its first 300 characters or so) as alt text and the annotation's `/Contents` |
| `footnote`, `citation` | `Note` (with an `/ID`) holding its label as `Lbl` (a `Link` when it leads back) and its content |
| `definition_list`, `toc`, `admonition`, `topic`, `line_block`, `container` | `Div` |
| `thematic_break`, fills, borders, the table grid, a decorative picture | artifacts |

The document also gets `MarkInfo`, its language (`meta.lang`) as the catalog's
`/Lang`, the viewer preference `DisplayDocTitle`, a tab order following the
structure on every page, and XMP metadata carrying the title and the PDF/UA
identification. A running header or footer added with `pdf.setHeader` /
`pdf.setFooter` is a pagination artifact; a header or footer link is refused,
as a tagged document has no link outside its structure.

`PdfOptions.pdfa` `"2b"` claims PDF/A-2b, tagged or not: the XMP metadata
mirrors the Info dictionary, the sRGB output intent embeds an ICC profile, the
trailer carries a file identifier (a digest of the file, so the output stays
the same bytes), and a CMYK image is refused.

| Refused (kind `"doctree"`) | When |
| -------------------------- | ---- |
| an `image` with empty alt text that is not marked decorative (`attrs` `decorative` `"true"`), a decorative one with alt text, a `decorative` other than `"true"` / `"false"` | `tagged` |
| a first heading of a level other than 1, a heading more than one level below the one before | `tagged` (PDF/UA does not allow a skipped level) |
| no title (`PdfOptions.title` and `meta.title` empty), no `meta.lang` or one that is not a BCP 47 tag | `tagged` |
| text drawn in a standard-14 font | `tagged` or `pdfa`: both embed every font, so every role the document uses needs an embedded face ([Fonts](#fonts-standard-14-and-embedded-truetype)), and a running header or footer an embedded font (`PageLabel.font` naming it) |
| a `pdfa` other than `""` or `"2b"` | always |

A picture that is decoration rather than content carries the attribute
`decorative` `"true"` and no alt text: in Markdown `![](rule.png){decorative="true"}`,
or set by the caller:

```jennifer
func decorate(n as doctree.Node) as doctree.Node {
    if ($n.kind == "image" and $n.url == "rule.png") {
        def m as doctree.Node init $n;
        $m.text = "";
        $m.attrs["decorative"] = "true";
        return $m;
    }
    return $n;
}
def o as doctree.PdfOptions init doctree.pdfDefaults();
$o.bodyFace = pdf.loadFont("Body", fs.readBytes("DejaVuSans.ttf"));
$o.boldFace = pdf.loadFont("Bold", fs.readBytes("DejaVuSans-Bold.ttf"));
$o.italicFace = pdf.loadFont("Italic", fs.readBytes("DejaVuSans-Oblique.ttf"));
$o.monoFace = pdf.loadFont("Mono", fs.readBytes("DejaVuSansMono.ttf"));
$o.headingFace = $o.boldFace;
$o.tagged = true;
$o.pdfa = "2b";
def tree as doctree.Node init doctree.transform(markdown.parse($md), decorate);
$tree.meta.title = "Report";
$tree.meta.lang = "en";
def out as bytes init doctree.renderPdf($tree, $o);
```

The rendered files pass veraPDF's PDF/UA-1 and PDF/A-2b profiles for the
reader samples and this repository's documentation.

## Plain text

`renderText(doc, opts)` writes a tree for people to read: blocks separated by
a blank line, headings over a line of `=` (level 1), `-`, `~`, `^`, `"` or
`'`, list markers and task boxes, nested content indented under its marker,
quotes and admonitions after `> `, code and maths indented four columns,
tables as ` | `-separated columns, a link's URL in angle brackets after it.
`TEXT_CAPS` lists what it shows; anything else is refused unless `onLoss` is
`"drop"`. There is no reader for the result. A control character other than a tab
or a line end becomes U+FFFD, as in `render("ansi", ...)`, so the text of an
untrusted document is safe to print to a terminal.

| `TextOptions` field | Default | Meaning |
| ------------------- | ------- | ------- |
| `width` | 0 | wrap paragraphs, items, notes and quotes at spaces to this many columns; 0 does not wrap |
| `bullet` | `"-"` | an unordered list's bullet: `-`, `*`, `+` or `•`; `""` is refused |
| `headingStyle` | `"underline"` | `"plain"` writes the heading text alone (its level is lost); `""` is refused |
| `onLoss` | `"refuse"` | `"drop"` leaves out what plain text cannot show; `""` is refused |

```jennifer
def o as doctree.TextOptions;
$o.width = 72;
$o.onLoss = "drop";
io.printf("%s", doctree.renderText(markdown.parse("# Hi\n\nSome *text*.\n"), $o));
# Hi
# ==
#
# Some text.
```

## Writing Markdown, reST and MyST

`markdown.write`, `rst.write` and `myst.write` turn a tree back into source
that their module's reader reads as the same tree: a tree a reader built
writes back as itself (`normalize(parse(write(t))) == normalize(t)`), or the
write is refused; it is never written differently. Each has
a `WriteOptions` (line width, bullet, the delimiters or heading characters,
`onLoss`, an `extension` hook) and a `WRITE_CAPS` table.

| Step | What happens |
| ---- | ------------ |
| fit | `fitTo` with the writer's table: under `onLoss` `"refuse"` (the default) a loss is a `"doctree"` error naming the first, under `"drop"` it is left out |
| write | text is escaped wherever markup could take it; a shape the table cannot say (an emphasis no delimiter opens where it stands, inline reST markup with a space at an end, a section title below the top level) is refused naming the node, or left out under `"drop"`, its text kept where the format can hold it |
| check | the output is read back and compared with `difference`: a member that does not come back is refused (`rst.write: /root/children/1/attrs/backref: does not read back as written`). Under `"drop"` too, after leaving out what they report (`dropAt`; a field already at its zero takes its node with it); a member that still reads back differently goes too and the tree is written again, 32 times at most |

Pointers name nodes of the tree's normal form. A reader may add what it
derives (a heading's `id` in reST, a code block's `info` in Markdown, the
metadata a lone reST title becomes); that is not a loss. Nor is what every
reader derives of a footnote from its label: a reference's `id` and its `url` when
it is that of the note, a note's `id` and `backref`. Conversions between
formats often need `"drop"`: Markdown has no line block, reST no
strikethrough or nested inline markup.

## Capabilities and losses

Every target drops something: HTML has no page break, a terminal no picture,
PDF no subscript. Each renderer publishes a capability table, a `Caps`, saying what
it writes, and `losses` lists what a tree has that the target lacks, before
anything is written:

```jennifer
def doc as doctree.Node init markdown.parse(
    "# Notes\n\nSee [the site](https://example.org) for H~2~O.\n\n<!-- pagebreak -->\n");
for (def l in doctree.losses($doc, doctree.PDF_CAPS)) {
    io.printf("%s: %s %s\n", $l.pointer, $l.kind, $l.what);
}
# /root/children/1/children/1: link kind
# /root/children/1/children/3: subscript kind
```

| Table | Renderer | What it loses |
| ----- | -------- | ------------- |
| `HTML_CAPS` | `renderHtml`, `render("html")`, `render("xhtml")` | `page_break`; an attribute off the allow-list (`id`, `class`, `title`, `width`, `height`, `align`, `dir`, `lang`, `role`, `target`, `rel`, `colspan`, `rowspan`, `scope`, `headers`, `data-*`, `aria-*`, any case); every attribute of `document`, `text`, `line_break`, `html_inline`, `html_block`, `strong` to `superscript` and `underline`; a document's `meta/extra`, and all of its `meta` in a fragment (written only by `standalone`) |
| `ANSI_CAPS` | `render("ansi")` | `html_block` and `page_break` with their content; the node, not its content, of `figure`, `legend`, `topic`, `container`, `subscript`, `superscript`, `span`, `abbr`, `html_inline`, `ref`; a heading's level, a code block's language, a link's or image's title, a note reference's URL, a note's `backref`, a document's `meta`; every attribute but those below |
| `TEXT_CAPS` | `renderText` | `html_block`, `page_break` and extensions with their content; the node, not its content, of the styled runs, `codespan`, `math_inline`, `html_inline`, `link`, `abbr`, `ref`, `caption`, `rubric`, `topic`, `figure`, `legend`, `container`; a heading's level with `headingStyle` `"plain"`, a code block's language, a link's or image's title, a document's `meta`; every attribute but those below |
| `PDF_CAPS` | `layoutPdf`, `renderPdfDoc`, `renderPdf` | `html_block` with its content; the node of `figure`, `container`, `link` (its URL is written as a link annotation), `strikethrough`, `highlight`, `subscript`, `superscript`, `span`, `abbr`, `html_inline`, `underline`; any inline node inside a heading, a table cell or a link, and inside an inline run, a caption or a rubric any but a line break, a `ref` or a note reference (a definition term also keeps images); a code block's language, an image's title, a document's `meta/date`, `meta/lang` and `meta/extra`; every attribute but those below and `id` (a named destination) |

The ANSI, PDF and text renderers write only these attributes: a list's `start` and
`enumtype`, a task item's `task` and `checked`, a table's `headerRows`, a
cell's `colspan` and `rowspan`, a footnote's or citation's `label`, a `toc`'s
`depth`, and a heading's, figure's or table's `number`,
which HTML writes too though it is off the allow-list: it is printed as text
([Numbering](#numbering)). PDF also writes every node's `id` and a note's
`backref` ([Links](#links-in-pdf-output)). A `ref`'s `url` counts as written everywhere: it picks the text
shown, and a missing target shows it. XHTML
writes what HTML does, so `HTML_CAPS` is its table. Raw HTML counts as written
by HTML: escaped unless `allowRawHtml` is set. A PDF image's `url` counts as
written: it names the picture in `PdfOptions.images`, drawn for a paragraph
that is that image alone.

| Struct | Field | Meaning |
| ------ | ----- | ------- |
| `Caps` | `name` | the target, for messages (`"html"`, `"ansi"`, `"pdf"`) |
| | `kinds` | `map of string to KindCaps`: each kind the target writes or unwraps; a kind not in it is dropped with its content |
| | `extensions` | what the target makes of an [extension](#extensions): `""` a loss, dropped with its content (the text writers); `"kind"` written as the container or span it is (the renderers); `"whole"` written whole by a hook, nothing under it checked |
| `KindCaps` | `fields` | the `Node` fields written when set: `level`, `text`, `lang`, `ordered`, `url`, `title`, `align`, and a document's `meta/title`, `meta/subtitle`, `meta/authors`, `meta/date`, `meta/lang`, `meta/keywords`, `meta/extra` (never `line` and `col`, which are not content) |
| | `attrs` | attribute names written, matched exactly |
| | `attrPattern` | a regular expression; a matching attribute name is written too (`""` for none) |
| | `inner` | when not empty, the only kinds a descendant keeps; any other is written as its text, so its kind is lost |
| | `unwrapped` | the content is written, the node is not: its kind is a loss |
| `Loss` | `pointer` | the node's JSON Pointer, as `toJson` writes it (`/root/children/3`) |
| | `kind` | the node's kind |
| | `what` | `"kind"` (the node), `"extension"` (an extension node, with its content), a field name, or `"attrs/"` and the attribute name (JSON Pointer escaped); `pointer + "/" + what` is the member in the JSON form |

A field counts when it is not its zero value; an `align` of `"none"` and a
fenced block's `info` equal to its `lang` hold nothing more and are not losses.
Losses come in document order, a node's fields before its attributes (sorted),
then its descendants. A dropped node is one loss; under an `inner` limit, a
node that loses its kind reports only that. A table naming an unknown kind or
field, or with a bad `attrPattern`, is a `"doctree"` error. The tables are
checked by rendering every kind, field and attribute on its own: what a table
lists changes the output, anything else does not.

`HtmlOptions.onLoss` and `PdfOptions.onLoss` decide what a render does with
the losses of its table:

| `onLoss` | Effect |
| -------- | ------ |
| `"drop"` | write what the target can (the declared default of both) |
| `"refuse"` | a `"doctree"` error naming the first loss, before anything is written: `renderHtml: /root/children/2: html has no page_break (onLoss "refuse")`; `; N more` when there are others |
| anything else | a `"doctree"` error: `renderHtml: onLoss must be "drop" or "refuse", got ""` |

`render` always drops. For ANSI, check `losses($doc, doctree.ANSI_CAPS)` first.
A writer in a deck publishes its own `Caps` the same way and starts from
`fitTo`. The text writers' `onLoss` defaults to `"refuse"`.

Some losses depend on two members together and are not reported: an
admonition with a `title` shows it in place of its kind on ANSI and PDF; on
HTML, an attribute in `attrs` that the renderer also sets from a field
(`title` on a link with a title, `align` on a cell with an alignment, `role`
on a note reference) or that differs from another only in case is dropped;
`start` and `enumtype` on an unordered list and `checked` without `task` are
ignored everywhere; a PDF image without a picture in `images`, or not alone in
its paragraph, is drawn as its `[alt]` text.

## The JSON form

`toJson` turns a tree into a `json.Value`, keeping every field. Markdown is no
substitute: a transformed or hand-built tree's attributes, `page_break` nodes,
cell spans and list numbering do not survive a trip through it. `fromJson`
reads the value back to an equal tree (`==`). Text is `json.encode` /
`json.decode`'s; neither call touches the filesystem:

```jennifer
use fs;
use json;
import "markdown.j" as markdown;
import "doctree.j" as doctree;

def doc as doctree.Node init markdown.parse("# Title\n\nText.\n");
fs.writeString("doc.json", json.encode(doctree.toJson($doc)));
def back as doctree.Node init doctree.fromJson(json.decode(fs.readString("doc.json")));
```

The form is an object with the format version and the root node:

```json
{"doctree":2,"root":{"kind":"document","children":[{"kind":"heading","line":1,"col":1,"level":1,"children":[{"kind":"text","text":"Title"}]},{"kind":"paragraph","line":3,"col":1,"children":[{"kind":"text","text":"Text."}]}]}}
```

A node is an object with its `kind` and the `Node` fields it sets, under the
field names. `toJson` leaves out a field at its zero value and sorts `attrs`
keys, so `json.encode` of the same tree is always the same text.

`fromJson` is strict. A value that breaks a rule is a kind `"doctree"` error
whose message names the node by its JSON Pointer
(`doctree JSON: /root/children/3: a "list" node cannot hold a "paragraph"`):

| Rule | Detail |
| ---- | ------ |
| Format | an object of `doctree` (the format version, an integer 1-2) and `root`, nothing else; malformed text is `json.decode`'s error, kind `"json"` |
| Version | a kind or member newer than the document's version is refused, so a version 1 document holds version 1 kinds only |
| Members | only the `Node` field names, each of its JSON type (`level`, `line` and `col` integers, `ordered` a boolean, `attrs` an object of strings, `children` an array, `meta` an object); `kind` required; a member at its zero value may be written or left out |
| Metadata | `meta` only on a `document`; only the `Meta` field names, each of its type (`authors` and `keywords` arrays of strings, `extra` an object of strings with no empty key, the rest strings); `toJson` leaves out a field at its zero value and sorts `extra`'s keys |
| Kinds | the kinds [above](#the-node) and in [More kinds](#more-kinds); any other is refused |
| Children | `list` holds `item`s, `table` `row`s, `row` `cell`s, `definition_list` `def_term` / `def_desc`, `line_block` `line`s and `line_block`s, `figure` blocks and inline nodes plus `caption` / `legend`. `heading`, `paragraph`, `rubric`, `def_term`, `caption`, `line` and the inline kinds hold inline nodes only; `text`, `codespan`, `code`, `math`, `math_inline`, `toc`, `image`, `line_break`, `html_inline`, `html_block`, `thematic_break`, `page_break` and the note references hold none. `document`, `quote`, `admonition` and `topic` hold blocks only (ANSI and PDF lay them out block by block). `item`, `def_desc`, `cell`, footnotes, `container` and `legend` hold blocks and inline nodes |
| Placement | `item`, `row`, `cell`, `def_term`, `def_desc`, `line`, `caption` and `legend` appear only in their parent kind; `document` only as the root. Any other node may be the root |
| Fields | a `heading`'s `level` is 1-6; another kind's is 0 from version 2 on (a version 1 document may hold a non-negative one, where 0.29.0's rst kept a source line); `line` and `col` are not negative; an integer past 64 bits is refused; `align` is `left`, `right`, `center`, `none` or empty; a `ref`'s `url` is `#` and an id |
| Attributes | an `align` in `attrs` (any case) is `left`, `right`, `center` or `justify`; on the kind that reads it, `start` (`list`) and `headerRows` (`table`) are 1-9 digits, `enumtype` (`list`) is `1`, `a`, `A`, `i` or `I`, `colspan` / `rowspan` (`cell`) are 1-1000, `task` / `checked` (`item`) are `true` or `false`, `depth` (`toc`) is 1-6 |
| Size | at most 200 nodes deep and 500,000 nodes (kind `"limit"`), within `json.decode`'s own caps |

`toJson` checks the tree by the same rules before building, and refuses (kind
`"limit"`) a tree whose JSON form passes a cap `json.decode` holds its text
to: 2,097,152 values or 1000 levels of nesting on `jennifer`, 262,144 and 64
on `jennifer-tiny`. A node takes two values (its object and `kind`) plus one
per field it writes, one for `attrs` plus one per attribute, one for
`children`, one for `meta` plus one per field, author, keyword and `extra`
entry it writes; it sits two levels below its parent. So `toJson`'s value, as text,
always decodes and reads back on the same binary (on `jennifer-tiny` a tree nests at most
32 nodes), and a hand-built tree that breaks the rules is refused when it is
written rather than when it is read.

### Format versions

| Version | Since | Adds |
| ------- | ----- | ---- |
| 1 | 0.29.0 | the kinds and members above |
| 2 | 0.30.0 | the `math`, `math_inline`, `underline`, `toc` and `ref` kinds; the `line`, `col` and `meta` members; a `level` only on a heading |

`fromJson` reads every version up to the newest it knows and refuses a newer
one. `toJson` writes the oldest version that holds the tree, so a tree using
nothing newer still reads on an older interpreter. A new kind or member is a
new version; a version never changes once released. A value rule added for an
attribute applies to documents of its version and later: an older document
whose attribute predates the rule still reads, and `toJson` checks a tree by
the rules of the version it writes.

## See also

- [markdown.md](markdown.md) - the Markdown reader (and `toHtml` / `toAnsi` /
  `toPdf` shortcuts from Markdown text).
- [rst.md](rst.md) - the reStructuredText reader.
- [html.md](html.md), [ansi.md](ansi.md), [pdf.md](pdf.md) - the backends.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A basic introduction to doctree](https://academy.jennifer-lang.dev/talks/mplx/doctree-basics/) | parse, walk, search, change, render and save a tree (beginner) |
| [Inside a document pipeline: doctree, MyST, reST and fonts](https://academy.jennifer-lang.dev/talks/mplx/doctree/) | the document tree, selectors and transforms |
| [One tree between formats: doctree as a conversion hub](https://academy.jennifer-lang.dev/talks/mplx/doctree-hub/) | one tree between every reader and writer: the content model, validation, loss, writing readers and writers |

## API reference

Every exported function, struct and constant of `doctree`, with its signature, generated
from the module's doc comments: [the `doctree` API reference](../api/doctree.md).
