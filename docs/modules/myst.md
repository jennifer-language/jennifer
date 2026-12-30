# `myst` - read and render MyST Markdown

Import with `import "myst.j" as myst;`. Reads [MyST](https://mystmd.org)
(Markedly Structured Text) - CommonMark plus the directives and roles of
reStructuredText, as Sphinx and Jupyter Book write it - into a
[`doctree`](doctree.md) document, the same tree [`markdown`](markdown.md) and
[`rst`](rst.md) build, so one set of renderers serves all three: HTML, XHTML,
styled terminal text and PDF. Parsing is lenient: an unknown directive or role
is kept and reported by `check`. Pure Jennifer, no file I/O. Runs on either
binary.

````jennifer
use io;
import "myst.j" as myst;

def src as string init '(intro)=
# Introduction

```{note}
Water is H{sub}`2`O; see {ref}`intro`.
```
';
io.printf("%s\n", myst.toHtml($src));
for (def d in myst.check($src)) {
    io.printf("%s line %d: %s\n", $d.severity, $d.line, $d.message);
}
````

Write MyST in a `.j` string as a raw `'...'` literal: a cooked `"..."` reads
`{note}` and `{sub}` as interpolation. Import `doctree` too only when your code
names `doctree.` itself (to type a tree or walk / render it).

## Surface

| Call | Returns | Notes |
| --- | --- | --- |
| `myst.parse(src, opts?)` | `doctree.Node` | Parse to the document root (`typeOf` `"document"`), with an `Options` when given. |
| `myst.check(src)` | `list of Diagnostic` | The problems in the document, in source order; empty when it is clean. |
| `myst.toHtml(src, opts?)` | `string` | HTML; raw HTML is escaped (unless `Options.allowRawHtml`) and link targets filtered. |
| `myst.toXhtml(src)` / `myst.toAnsi(src)` | `string` | XHTML; styled terminal text. |
| `myst.frontMatter(src)` | `string` | The YAML between the opening `---` lines, or `""`; decode it with `yaml`. |
| `myst.write(tree, opts?)` | `string` | Write a `doctree` tree as MyST that `parse` reads back as the tree, with a `WriteOptions` (left out: `WriteOptions{}`; see [Writing a tree](#writing-a-tree)). |

For PDF, render the tree: `doctree.renderPdf(myst.parse(src))`.

Every block node's `line` and `col` give its place in the source, as in
[markdown](markdown.md#source-positions): front matter, comments and `$$`
blocks do not move them, a directive's node starts at its fence and the nodes
of its body (and of an `eval-rst` body) where they sit.

`Options` (the zero value is the default):

| Field | Meaning |
| --- | --- |
| `strict` | Throw the first problem as a `"myst"` error instead of recovering. |
| `allowRawHtml` | Pass raw HTML (and `{raw} html`) through (trusted input only). |
| `noDollarMath` | Read `$...$` / `$$...$$` as text, not math. |
| `noColonFence` | Read `:::` lines as text, not directive fences. |

A `Diagnostic` has `severity` (`"warning"` or `"error"`), `line` (1-based; 0
when not known) and `message`.

## Syntax

Everything [`markdown`](markdown.md) reads - CommonMark, GFM tables, task
lists, strikethrough and footnotes, definition lists, alerts, attribute lists -
plus:

| Syntax | Meaning |
| --- | --- |
| ```` ```{name} argument ```` ... ```` ``` ```` | A directive. Options follow as `:key: value` lines, or as a `---` block of `key: value` lines; then the content. |
| `:::{name} argument` ... `:::` | The same, in a colon fence (nest with more colons outside: `::::{note}` around `:::{tip}`). |
| ``{name}`content` `` | A role. |
| `(label)=` | A target: the next block (a heading, a paragraph, a figure, ...) gets the id `label`. A label used twice is a warning: references find the first, and the second gets the id `label-2`, as does one whose id an earlier label has. |
| ``{ref}`label` ``, ``{ref}`text <label>` `` | A [`ref`](doctree.md#more-kinds) to a target, showing the target's title (a heading's text, a figure's caption, a table's title, else the label) unless text is given. `{numref}` and `{eq}` are `link`s that work alike (`{eq}` shows `(label)`); `[text](#label)` works too. |
| ``{doc}`path` `` | A link to another document, as written. |
| `% comment` | A comment line, dropped. |
| `+++` | A block break: a thematic break. |
| `---` ... `---` at the top | Front matter, kept out of the document (see `frontMatter`); its `title`, `subtitle`, `author` / `authors`, `date`, `lang` / `language`, `keywords` and other scalar keys fill the root's [`meta`](doctree.md#document-metadata). A list or map value under another key stays only in `frontMatter`'s YAML; a known key of the wrong shape is an error diagnostic on line 1. |
| `$x^2$`, `$$ ... $$ (label)` | Dollar math: inline math and a math block (label optional). |

Inline `$...$` follows the dollarmath rules, so prices stay text: an opening
`$` may not be followed by a space, nor a closing one preceded by a space or
followed by a digit (`$5 and $10` is not math). It is read by
[`markdown`](markdown.md#maths): code, raw HTML and URLs keep their `$`.

## Directives

| Directive | Becomes |
| --- | --- |
| `note`, `tip`, `hint`, `important`, `warning`, `caution`, `attention`, `danger`, `error`, `seealso` | an `admonition` (a first-line argument starts the content) |
| `admonition` `Title` | an admonition with that title (class `admonition-<slug>`) |
| `code`, `code-block`, `sourcecode`, `code-cell` `[lang]` | a `code` block; Sphinx's options (`linenos`, `emphasize-lines`, `caption`, ...) are accepted and ignored |
| `math` | each blank-line-separated block a [`math`](doctree.md#more-kinds) node; `:label:` makes it a target for `{eq}` |
| `image` `uri` | a paragraph holding the image (`alt`, `width`, `height`, `scale`, `align`, `target`); `width`, `height`, `scale` and `align` are checked (`scale` is not applied and is reported) as in [rst](rst.md#supported-restructuredtext) (`align`: left, center or right), and an invalid value keeps the directive as code and is reported |
| `figure` `uri` | a `figure`: the image, the first paragraph as `caption`, the rest as `legend` (the image options, `figclass`, `figwidth`) |
| `topic` / `sidebar` `Title` | a `topic` |
| `rubric` `text` | a `rubric` |
| `epigraph`, `highlights`, `pull-quote` | a quote classed by the name |
| `container` `[classes]` | a `container` |
| `table` `[Caption]` | the Markdown table in its content, with the caption |
| `list-table` `[Caption]` | a table from a two-level bullet list (`header-rows`) |
| `csv-table` `[Caption]` | a table from inline CSV (`header`, `header-rows`, `delim`) |
| `raw` `html` | an `html_block`, escaped unless `allowRawHtml`; other formats are dropped |
| `contents` / `toc` `[Title]` | a [`toc`](doctree.md#more-kinds) of the whole document, titled "Contents" by default, `depth` (a whole number) counted from the first heading's level; with `local`, a `topic` of links to the current section's subsections. Top level only |
| `eval-rst` | its content read as reStructuredText by [`rst`](rst.md); rST's problems are reported at their lines |

Every directive takes `:class:` and `:name:` (a target, as `(label)=`). An
unknown option, or a line of a `---` option block that is not `key: value`, is
reported and ignored; a directive missing its argument or
content, an unknown directive, `include` and `literalinclude` are kept as a
literal block of their source and reported.

## Roles

| Role | Becomes |
| --- | --- |
| `emphasis`, `strong` | emphasis / strong |
| `sub` / `subscript`, `sup` / `superscript` | sub / superscript |
| `literal`, `code`, `samp`, `file`, `command` | a code span |
| `kbd` | a code span with class `kbd` |
| `math` | a `math_inline` node (as `$...$`) |
| `abbr` | `` `CSS (Cascading Style Sheets)` `` -> `<abbr title>` |
| `guilabel`, `menuselection` | a `span` with that class |
| `pep`, `rfc` | a link to the PEP / RFC, checked as rST's `:pep:` / `:rfc:` (`rst.roleLink`); an invalid number is an error and the role stays as text |
| `ref`, `numref`, `eq`, `doc`, `download`, `term` | a cross-reference (see Syntax) |

An unknown role is kept as its source text and reported.

## Writing a tree

`write(tree, opts)` turns a tree into MyST that `parse` reads back as the same
tree: CommonMark as [`markdown.write`](markdown.md#writing-a-tree) writes it
(`myst.WriteOptions` has the fields and defaults of `markdown.WriteOptions`; the same
refusals), and directives and roles for what CommonMark
lacks. `$`, a `%` or `+++` opening a line and a colon fence are escaped.

| Construct | Written as |
| --------- | ---------- |
| an `id` on a block | a `(label)=` target line before it |
| admonition | a GitHub alert for the five alert kinds (unless it holds footnotes of its own), else `{note}` and the other kinds, or `{admonition}` with the title |
| figure (its image's link as `:target:`), topic, sidebar, rubric, container, contents, epigraph | the directive of that name |
| a contents list `parse` made of a `:local:` `{contents}` | `{contents}` again when it has no title (the reader makes its links again), else a `{topic}` of class `contents` |
| a table with a `title` | `{table}` around the pipe table |
| raw HTML that Markdown would not read as one block | `{raw} html` |
| code | `{code-block}` for a lowercase language and text it keeps, else a plain fence |
| maths | `{math}` role and directive |
| subscript, superscript, abbreviation, `kbd` code, `guilabel` / `menuselection` span, `ref` | `{sub}`, `{sup}`, `{abbr}`, `{kbd}`, `{guilabel}`, `{menuselection}`, `{ref}` |
| metadata | YAML front matter |
| a heading's [`number`](doctree.md#numbering) | in its attribute list, as Markdown writes it; a figure's or table's is a loss |

Refused besides what `WRITE_CAPS` lacks: text ending in `{name}` before a code
span, and `(label)=` opening a paragraph (the reader takes both as markup
whatever their escaping), an id that is not a valid label, a directive class
the reader would rewrite.

## Not supported

- Sphinx's project-level features: `toctree`, `autodoc`, cross-document
  references (a `{ref}` reaches labels in the same document), substitutions,
  numbered figures and equations (`{numref}` shows the title, `{eq}` the label).
- Reading files of any kind, by design.
- A directive's content does not see the document's link reference definitions
  or footnote definitions outside it; footnotes inside a directive are numbered
  on their own, with ids of their own (`fn-d1-1` in the first such directive).
- `amsmath` environments outside `{math}`.

## Limits

| Limit | Value |
| ----- | ----- |
| source size | 2,097,152 characters |
| content of all directives together, counted again at each nesting level | 4,194,304 characters |
| directive nesting depth | 50 levels |
| cells in one `csv-table` (short rows count as padded to the widest) | 20,000 |
| nodes of the whole document, directive content included; a contents entry counts 3, each 64 characters of a URL or a title copied from a target 1 | 100,000 |
| lines, block and inline nesting ([markdown](markdown.md#limits)) | 200,000 lines, 100 and 32 levels |
| `eval-rst` content ([rst](rst.md#limits)) | the rst limits |

Past any of them is a catchable kind `"limit"` error. The limits are fixed
safety bounds of the parser, not options. An unclosed `:::{name}` takes the rest
of the source as its content, which is read again for each directive in it.
[markdown.md](markdown.md#limits) has measured times.

## See also

- [doctree.md](doctree.md) - the document tree `parse` returns, its accessors and
  renderers (including PDF).
- [markdown.md](markdown.md) - the CommonMark reader underneath.
- [rst.md](rst.md) - the reStructuredText reader `eval-rst` uses.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Inside a document pipeline: doctree, MyST, reST and fonts](https://academy.jennifer-lang.dev/talks/mplx/doctree/) | MyST directives, roles and targets read into a doctree |

## API reference

Every exported function, struct and constant of `myst`, with its signature, generated
from the module's doc comments: [the `myst` API reference](../api/myst.md).
