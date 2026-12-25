# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# doctree_caps.inc.j - capability tables and loss reports. Included (textual
# splice) into doctree.j; it declares no `use` of its own and relies on the
# includer's imports and helpers (Node, KIND_MODEL, treeFail, checkRender,
# jsonPointerToken). Private to the doctree module.
#
# A capability table says what a writer or renderer expresses of a tree: the
# kinds it writes, and per kind the Node fields and attributes it writes.
# `losses` walks a tree against a table and lists everything the target would
# drop, before anything is written. Each table here was derived from what its
# renderer does, and doctree_test.j checks it by rendering every kind, field
# and attribute on its own: a member the table lists changes the output, any
# other leaves it as it was.

/**
 * What a target expresses of one node kind.
 * @field fields {list of string} the Node fields it writes when set: any of
 *   `"level"`, `"text"`, `"lang"`, `"ordered"`, `"url"`, `"title"`, `"align"`,
 *   and a document's metadata `"meta/title"`, `"meta/subtitle"`,
 *   `"meta/authors"`, `"meta/date"`, `"meta/lang"`, `"meta/keywords"`,
 *   `"meta/extra"` (`kind` and `children` are not fields here, nor the
 *   positions `line` and `col`, which are not content)
 * @field attrs {list of string} the attribute names it writes, matched exactly
 * @field attrPattern {string} a regular expression; an attribute whose name
 *   matches it is written too ("" for none). The HTML renderer's allow-list
 *   (`id`, `class`, `data-*`, ...) is one
 * @field inner {list of string} when not empty, the only kinds a descendant
 *   keeps: any other descendant is written as its plain text, so its kind is
 *   a loss (a PDF heading keeps only `text`)
 * @field unwrapped {bool} the target writes the node's content but not the
 *   node itself: its kind is a loss, its fields, attributes and content are
 *   checked as usual (a terminal's `span`)
 */
export def struct KindCaps {
    fields as list of string,
    attrs as list of string,
    attrPattern as string,
    inner as list of string,
    unwrapped as bool
};

/**
 * A capability table: what a writer or renderer expresses. A kind it lacks is
 * dropped with its content.
 * @field name {string} the target, for messages ("html", "ansi", "pdf", ...)
 * @field kinds {map of string to KindCaps} each kind the target writes (or
 *   unwraps), and what it expresses of it
 * @field extensions {string} what the target makes of an extension node (a
 *   `container` or `span` whose class names an `x-<owner>-<name>`
 *   extension, see `extensionName`): "" (the zero value) a loss, dropped
 *   with its content (the text writers); "kind" written as the container or
 *   span it is (the renderers); "whole" written whole by a hook of the
 *   caller, nothing under it checked (a text writer given one)
 */
export def struct Caps {
    name as string,
    kinds as map of string to KindCaps,
    extensions as string
};

/**
 * One thing a tree has that a target lacks.
 * @field pointer {string} the node's JSON Pointer as `toJson` writes it
 *   (`/root`, `/root/children/3`, ...)
 * @field kind {string} the node's kind
 * @field what {string} what is lost, as a pointer relative to the node:
 *   `"kind"` (the node itself; its content may still be written),
 *   `"extension"` (an extension node, with its content), a field name
 *   (`"url"`, `"title"`, ...), or `"attrs/"` and the attribute's name
 *   (escaped as in a JSON Pointer)
 */
export def struct Loss {
    pointer as string,
    kind as string,
    what as string
};

# The Node fields a table may list, in the order a node's are checked.
def const CAP_FIELDS as list of string init [
    "level",
    "text",
    "lang",
    "ordered",
    "url",
    "title",
    "align",
    "meta/title",
    "meta/subtitle",
    "meta/authors",
    "meta/date",
    "meta/lang",
    "meta/keywords",
    "meta/extra"
];

# The attribute names the HTML renderer writes from a node's `attrs` (see
# mdAttrSafe): a fixed allow-list and the data-* and aria-* families, in any
# case, of the name shape html.attr accepts.
def const HTML_ATTR_PATTERN as string init '^(?i:id|class|title|width|height|align|dir|lang|role|' +
    'target|rel|colspan|rowspan|scope|headers|(data|aria)-[a-z0-9-]*)$';

# kc is a kind written with `fields` and `attrs`, its content kept as is.
func kc(fields as list of string, attrs as list of string) as KindCaps {
    return KindCaps{fields: $fields, attrs: $attrs, attrPattern: "", inner: [], unwrapped: false};
}

# kcHtml is kc plus the attributes of the HTML allow-list.
func kcHtml(fields as list of string, attrs as list of string) as KindCaps {
    return KindCaps{
        fields: $fields,
        attrs: $attrs,
        attrPattern: HTML_ATTR_PATTERN,
        inner: [],
        unwrapped: false
    };
}

# kcInner is kc whose descendants keep only the kinds `inner`.
func kcInner(
    fields as list of string,
    attrs as list of string,
    inner as list of string) as KindCaps {
    return KindCaps{
        fields: $fields,
        attrs: $attrs,
        attrPattern: "",
        inner: $inner,
        unwrapped: false
    };
}

# kcUnwrapped is a kind whose content is written without it.
func kcUnwrapped(fields as list of string, inner as list of string) as KindCaps {
    return KindCaps{fields: $fields, attrs: [], attrPattern: "", inner: $inner, unwrapped: true};
}

/**
 * What `renderHtml` (and `render` with `"html"` or `"xhtml"`) expresses:
 * every kind but `page_break`. A node's attributes on the HTML allow-list
 * (`id`, `class`, `title`, `width`, `height`, `align`, `dir`, `lang`, `role`,
 * `target`, `rel`, `colspan`, `rowspan`, `scope`, `headers`, `data-*`,
 * `aria-*`) are written on every element but `document`, `text`,
 * `line_break`, `html_inline`, `html_block` and the seven styled runs
 * (`strong` to `superscript`, `underline`). Raw HTML counts as written: it is escaped unless
 * `allowRawHtml` is set. XHTML writes the same. A document's metadata, but for
 * `extra`, is written by a standalone page (`HtmlOptions.standalone`); a
 * fragment writes none of it, which `onLoss` "refuse" refuses. A heading's,
 * figure's or table's `number` is printed in front of its text, caption or
 * title, in a `<span class="number">`.
 */
export def const HTML_CAPS as Caps init Caps{
    name: "html",
    extensions: "kind",
    kinds: {
        "document": kc(
            [
                "meta/title",
                "meta/subtitle",
                "meta/authors",
                "meta/date",
                "meta/lang",
                "meta/keywords"
            ],
            []),
        "heading": kcHtml(["level"], ["number"]),
        "paragraph": kcHtml([], []),
        "code": kcHtml(["text", "lang"], []),
        "list": kcHtml(["ordered"], ["start", "enumtype"]),
        "item": kcHtml([], ["task", "checked"]),
        "definition_list": kcHtml([], []),
        "def_term": kcHtml([], []),
        "def_desc": kcHtml([], []),
        "table": kcHtml(["title"], ["headerRows", "number"]),
        "row": kcHtml([], []),
        "cell": kcHtml(["align"], []),
        "quote": kcHtml([], []),
        "admonition": kcHtml(["lang", "title"], []),
        "thematic_break": kcHtml([], []),
        "html_block": kc(["text"], []),
        "line_block": kcHtml([], []),
        "line": kcHtml([], []),
        "footnote": kcHtml([], ["label", "backref"]),
        "citation": kcHtml([], ["label", "backref"]),
        "figure": kcHtml([], ["number"]),
        "caption": kcHtml([], []),
        "legend": kcHtml([], []),
        "topic": kcHtml(["title"], []),
        "rubric": kcHtml([], []),
        "container": kcHtml([], []),
        "text": kc(["text"], []),
        "codespan": kcHtml(["text"], []),
        "strong": kc([], []),
        "emphasis": kc([], []),
        "strikethrough": kc([], []),
        "highlight": kc([], []),
        "subscript": kc([], []),
        "superscript": kc([], []),
        "link": kcHtml(["url", "title"], []),
        "image": kcHtml(["text", "url", "title"], []),
        "line_break": kc([], []),
        "html_inline": kc(["text"], []),
        "footnote_ref": kcHtml(["text", "url"], []),
        "citation_ref": kcHtml(["text", "url"], []),
        "span": kcHtml([], []),
        "cite": kcHtml([], []),
        "abbr": kcHtml(["title"], []),
        "math": kcHtml(["text"], []),
        "toc": kcHtml(["title"], ["depth"]),
        "math_inline": kcHtml(["text"], []),
        "underline": kc([], []),
        "ref": kcHtml(["url"], [])
    }
};

/**
 * What `render` with `"ansi"` expresses. It drops `html_block` and
 * `page_break`, writes the content of `figure`, `topic`, `container`,
 * `legend`, `subscript`, `superscript`, `span`, `abbr`, `html_inline` and
 * `ref` without the node, and writes no attribute but a list's `start` /
 * `enumtype`, a task item's `task` / `checked`, a table's `headerRows`, a
 * cell's spans, a note's `label`, a `toc`'s `depth` and the `number` of a
 * heading, figure or table (printed in front of its text). A heading's level, a code block's
 * language, a link's or image's title, a note reference's URL and a
 * document's metadata are lost.
 */
export def const ANSI_CAPS as Caps init Caps{
    name: "ansi",
    extensions: "kind",
    kinds: {
        "document": kc([], []),
        "heading": kc([], ["number"]),
        "paragraph": kc([], []),
        "code": kc(["text"], []),
        "list": kc(["ordered"], ["start", "enumtype"]),
        "item": kc([], ["task", "checked"]),
        "definition_list": kc([], []),
        "def_term": kc([], []),
        "def_desc": kc([], []),
        "table": kc(["title"], ["headerRows", "number"]),
        "row": kc([], []),
        "cell": kc(["align"], ["colspan", "rowspan"]),
        "quote": kc([], []),
        "admonition": kc(["lang", "title"], []),
        "thematic_break": kc([], []),
        "line_block": kc([], []),
        "line": kc([], []),
        "footnote": kc([], ["label"]),
        "citation": kc([], ["label"]),
        "figure": KindCaps{
            fields: [],
            attrs: ["number"],
            attrPattern: "",
            inner: [],
            unwrapped: true
        },
        "caption": kc([], []),
        "legend": kcUnwrapped([], []),
        "topic": kcUnwrapped(["title"], []),
        "rubric": kc([], []),
        "container": kcUnwrapped([], []),
        "text": kc(["text"], []),
        "codespan": kc(["text"], []),
        "strong": kc([], []),
        "emphasis": kc([], []),
        "strikethrough": kc([], []),
        "highlight": kc([], []),
        "subscript": kcUnwrapped([], []),
        "superscript": kcUnwrapped([], []),
        "link": kc(["url"], []),
        "image": kc(["text", "url"], []),
        "line_break": kc([], []),
        "html_inline": kcUnwrapped(["text"], []),
        "footnote_ref": kc(["text"], []),
        "citation_ref": kc(["text"], []),
        "span": kcUnwrapped([], []),
        "cite": kc([], []),
        "abbr": kcUnwrapped([], []),
        "math": kc(["text"], []),
        "toc": kc(["title"], ["depth"]),
        "math_inline": kc(["text"], []),
        "underline": kc([], []),
        "ref": kcUnwrapped(["url"], [])
    }
};

# The kinds a PDF inline run keeps inside it: its text, its line breaks and the
# links in it.
def const PDF_LINKED as list of string init [
    "text",
    "line_break",
    "ref",
    "footnote_ref",
    "citation_ref"
];

# pdfUnwrapped is a kind the PDF layout writes as its content, with the
# attributes `attrs`, its descendants keeping only the kinds `inner`.
func pdfUnwrapped(attrs as list of string, inner as list of string) as KindCaps {
    return KindCaps{fields: [], attrs: $attrs, attrPattern: "", inner: $inner, unwrapped: true};
}

/**
 * What `layoutPdf`, `renderPdfDoc` and `renderPdf` express. Inline runs are
 * set in one font each (`strong` bold, `emphasis` and `cite` italic,
 * `codespan` and `math_inline` mono) and keep only the text of what they
 * hold, but for line breaks and the links in them (a `link`, a `ref`, a note
 * reference); a heading, a table cell and a link keep only text, a caption, a rubric and a
 * definition term text, links, line breaks (a term), images and note
 * references. A `link` with a safe URL or a `#id` that lands, a `ref` and a
 * note reference are links. `strikethrough`, `highlight`, `subscript`,
 * `superscript`, `span`, `abbr`, `html_inline`, `underline`, `figure` and
 * `container` are written as their content; `html_block` is dropped. An
 * image's `url` counts as written: it names the picture in
 * `PdfOptions.images`, drawn for a paragraph that is that image alone (else
 * its `[alt]` text). Every node's `id` becomes a named destination (but the
 * document's). No other attribute is written but a list's `start` /
 * `enumtype`, a task item's `task` / `checked`, a table's `headerRows`, a
 * cell's spans, a note's `label` and `backref`, a `toc`'s `depth` and the
 * `number` of a heading, figure or table (printed in front of its text). A
 * document's title, subtitle, authors and keywords go into the Info
 * dictionary (Title, Subject, Author, Keywords) where `PdfOptions` leaves
 * them empty; its date, language and `extra` are lost.
 */
export def const PDF_CAPS as Caps init Caps{
    name: "pdf",
    extensions: "kind",
    kinds: {
        "document": kc(["meta/title", "meta/subtitle", "meta/authors", "meta/keywords"], []),
        "heading": kcInner(["level"], ["id", "number"], ["text"]),
        "paragraph": kc([], ["id"]),
        "code": kc(["text"], ["id"]),
        "list": kc(["ordered"], ["id", "start", "enumtype"]),
        "item": kc([], ["id", "task", "checked"]),
        "definition_list": kc([], ["id"]),
        "def_term": kcInner(
            [],
            ["id"],
            ["text", "line_break", "image", "footnote_ref", "citation_ref", "ref"]),
        "def_desc": kc([], ["id"]),
        "table": kc(["title"], ["id", "headerRows", "number"]),
        "row": kc([], ["id"]),
        "cell": kcInner(["align"], ["id", "colspan", "rowspan"], ["text"]),
        "quote": kc([], ["id"]),
        "admonition": kc(["lang", "title"], ["id"]),
        "thematic_break": kc([], ["id"]),
        "page_break": kc([], ["id"]),
        "line_block": kc([], ["id"]),
        "line": kc([], ["id"]),
        "footnote": kc([], ["id", "label", "backref"]),
        "citation": kc([], ["id", "label", "backref"]),
        "figure": pdfUnwrapped(["id", "number"], []),
        "caption": kcInner([], ["id"], PDF_LINKED),
        "legend": kc([], ["id"]),
        "topic": kc(["title"], ["id"]),
        "rubric": kcInner([], ["id"], PDF_LINKED),
        "container": pdfUnwrapped(["id"], []),
        "text": kc(["text"], ["id"]),
        "codespan": kc(["text"], ["id"]),
        "strong": kcInner([], ["id"], PDF_LINKED),
        "emphasis": kcInner([], ["id"], PDF_LINKED),
        "strikethrough": pdfUnwrapped(["id"], PDF_LINKED),
        "highlight": pdfUnwrapped(["id"], PDF_LINKED),
        "subscript": pdfUnwrapped(["id"], PDF_LINKED),
        "superscript": pdfUnwrapped(["id"], PDF_LINKED),
        "link": KindCaps{
            fields: ["url"],
            attrs: ["id"],
            attrPattern: "",
            inner: ["text"],
            unwrapped: true
        },
        "image": kc(["text", "url"], ["id"]),
        "line_break": kc([], ["id"]),
        "html_inline": KindCaps{
            fields: ["text"],
            attrs: ["id"],
            attrPattern: "",
            inner: [],
            unwrapped: true
        },
        "footnote_ref": kc(["text", "url"], ["id"]),
        "citation_ref": kc(["text", "url"], ["id"]),
        "span": pdfUnwrapped(["id"], PDF_LINKED),
        "cite": kcInner([], ["id"], PDF_LINKED),
        "abbr": pdfUnwrapped(["id"], PDF_LINKED),
        "math": kc(["text"], ["id"]),
        "toc": kc(["title"], ["id", "depth"]),
        "math_inline": kc(["text"], ["id"]),
        "underline": pdfUnwrapped(["id"], PDF_LINKED),
        "ref": kcInner(["url"], ["id"], ["text"])
    }
};

# checkCapsTable refuses a table naming a kind or field doctree does not know,
# holding a pattern that is not a regular expression, or an `extensions`
# other than "", "kind" or "whole".
func checkCapsTable(caps as Caps) {
    if (not lists.contains(["", "kind", "whole"], $caps.extensions)) {
        treeFail("doctree: capability table \"" + $caps.name + "\": extensions must be \"\", " +
            "\"kind\" or \"whole\", got \"" + $caps.extensions + "\"");
    }
    for (def kind in $caps.kinds) {
        if (not maps.has(KIND_MODEL, $kind)) {
            treeFail("doctree: capability table \"" + $caps.name + "\": unknown kind \"" + $kind +
                "\"");
        }
        def kcs as KindCaps init $caps.kinds[$kind];
        for (def f in $kcs.fields) {
            if (not lists.contains(CAP_FIELDS, $f)) {
                treeFail("doctree: capability table \"" + $caps.name + "\": \"" + $kind +
                    "\" lists unknown field \"" + $f + "\"");
            }
        }
        for (def k in $kcs.inner) {
            if (not maps.has(KIND_MODEL, $k)) {
                treeFail("doctree: capability table \"" + $caps.name + "\": \"" + $kind +
                    "\" keeps unknown kind \"" + $k + "\"");
            }
        }
        if ($kcs.attrPattern != "") {
            try {
                regex.matches($kcs.attrPattern, "");
            } catch (e) {
                treeFail("doctree: capability table \"" + $caps.name + "\": \"" + $kind +
                    "\" has a bad attrPattern: " + $e.message);
            }
        }
    }
}

# fieldSet reports whether a node's field holds a value: not its zero value,
# and for `align` not "none" (a Markdown column without an alignment).
func fieldSet(n as Node, field as string) as bool {
    match ($field) {
        when "level" { return $n.level != 0; }
        when "text" { return $n.text != ""; }
        when "lang" { return $n.lang != ""; }
        when "ordered" { return $n.ordered; }
        when "url" { return $n.url != ""; }
        when "title" { return $n.title != ""; }
        when "align" { return $n.align != "" and $n.align != "none"; }
        when "meta/title" { return $n.meta.title != ""; }
        when "meta/subtitle" { return $n.meta.subtitle != ""; }
        when "meta/authors" { return len($n.meta.authors) > 0; }
        when "meta/date" { return $n.meta.date != ""; }
        when "meta/lang" { return $n.meta.lang != ""; }
        when "meta/keywords" { return len($n.meta.keywords) > 0; }
        else { return len($n.meta.extra) > 0; }
    }
}

# attrKept reports whether a target writes the attribute `name` of a node.
func attrKept(kcs as KindCaps, name as string) as bool {
    if (lists.contains($kcs.attrs, $name)) {
        return true;
    }
    return $kcs.attrPattern != "" and regex.matches($kcs.attrPattern, $name);
}

# memberLosses lists the fields and attributes of `n` (at `at`) the target
# does not write. A fenced block's `info` equal to its `lang` adds nothing to
# it, so it is not checked.
func memberLosses(n as Node, kcs as KindCaps, at as string) as list of Loss {
    def out as list of Loss init [];
    for (def f in CAP_FIELDS) {
        if (fieldSet($n, $f) and not lists.contains($kcs.fields, $f)) {
            $out[] = Loss{pointer: $at, kind: $n.kind, what: $f};
        }
    }
    for (def name in lists.sort(maps.keys($n.attrs))) {
        if ($name == "info" and $n.attrs[$name] == $n.lang) {
            continue;
        }
        if (not attrKept($kcs, $name)) {
            $out[] = Loss{pointer: $at, kind: $n.kind, what: "attrs/" + jsonPointerToken($name)};
        }
    }
    return $out;
}

# keptInner narrows the kinds a node's descendants keep (`outer`, `limited`
# when there is a limit) by the node's own `inner`.
func keptInner(outer as list of string, limited as bool, own as list of string) as list of string {
    if (not $limited) {
        return $own;
    }
    if (len($own) == 0) {
        return $outer;
    }
    def both as list of string init [];
    for (def k in $outer) {
        if (lists.contains($own, $k)) {
            $both[] = $k;
        }
    }
    return $both;
}

# nodeLosses lists what the target lacks of `n` and its subtree. `n`'s JSON
# Pointer is `parent` + `at`. Under an ancestor that keeps only the kinds
# `keep` (`limited`), any other kind is written as plain text: its kind is the
# loss, and only its subtree is checked further.
func nodeLosses(
    n as Node,
    caps as Caps,
    parent as string,
    at as string,
    keep as list of string,
    limited as bool) as list of Loss {
    def here as string init $parent + $at;
    def out as list of Loss init [];
    def inner as list of string init $keep;
    def narrowed as bool init $limited;
    if ($limited and not lists.contains($keep, $n.kind)) {
        $out[] = Loss{pointer: $here, kind: $n.kind, what: "kind"};
    } elseif ($caps.extensions != "kind" and extensionName($n) != "") {
        if ($caps.extensions != "whole") {
            # Dropped with its content: one loss.
            $out[] = Loss{pointer: $here, kind: $n.kind, what: "extension"};
        }
        return $out;
    } elseif (not maps.has($caps.kinds, $n.kind)) {
        # Dropped with its content: one loss.
        $out[] = Loss{pointer: $here, kind: $n.kind, what: "kind"};
        return $out;
    } else {
        def kcs as KindCaps init $caps.kinds[$n.kind];
        if ($kcs.unwrapped) {
            $out[] = Loss{pointer: $here, kind: $n.kind, what: "kind"};
        }
        for (def l in memberLosses($n, $kcs, $here)) {
            $out[] = $l;
        }
        $inner = keptInner($keep, $limited, $kcs.inner);
        $narrowed = $limited or len($kcs.inner) > 0;
    }
    def i as int init 0;
    for (def c in $n.children) {
        for (def l in nodeLosses($c, $caps, $here, "/children/{$i}", $inner, $narrowed)) {
            $out[] = $l;
        }
        $i = $i + 1;
    }
    return $out;
}

# treeLosses lists the losses of a tree already checked by checkRender.
func treeLosses(tree as Node, caps as Caps) as list of Loss {
    checkCapsTable($caps);
    return nodeLosses($tree, $caps, "", "/root", [], false);
}

/**
 * What a tree has that a target lacks, before anything is written: each node
 * whose kind the target drops or unwraps, each extension node a target
 * drops (`Caps.extensions`), each field it sets that the target does not
 * write, each attribute the target does not write. A dropped node is one
 * loss; an unwrapped node's content is checked as usual. Losses
 * come in document order, a node's own before its descendants', its fields
 * in `Node` order, its attributes sorted by name. A fenced block's `info`
 * equal to its `lang` is not a loss.
 * @param tree {Node} the tree (usually a `document`)
 * @param caps {Caps} the target's table: `HTML_CAPS`, `ANSI_CAPS`, `PDF_CAPS`
 *   or a writer's own
 * @return {list of Loss} the losses, empty when the target writes everything
 * @throws {Error} kind "doctree": a table naming an unknown kind or field, or
 *   a bad `attrPattern`; a heading whose level is not 1-6
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * for (def l in doctree.losses($doc, doctree.ANSI_CAPS)) {
 *     io.printf("%s: %s %s\n", $l.pointer, $l.kind, $l.what);
 * }
 */
export func losses(tree as Node, caps as Caps) as list of Loss {
    checkRender($tree, 1, MAX_JSON_NODES);
    return treeLosses($tree, $caps);
}

# article is "a" or "an" for a kind name.
func article(word as string) as string {
    if ($word != "" and strings.contains("aeiou", $word[..1])) {
        return "an";
    }
    return "a";
}

# lossText says what a loss is, for a message: "html has no page_break",
# "pdf has no url on a link", "ansi has no attribute \"id\" on a strong".
func lossText(l as Loss, target as string) as string {
    def on as string init article($l.kind) + " " + $l.kind;
    if ($l.what == "kind") {
        return $target + " has no " + $l.kind;
    }
    if ($l.what == "extension") {
        return $target + " has no extension " + $l.kind;
    }
    if (strings.startsWith($l.what, "attrs/")) {
        return $target + " has no attribute \"" + $l.what[6..] + "\" on " + $on;
    }
    return $target + " has no " + $l.what + " on " + $on;
}

# applyOnLoss carries out a renderer's `onLoss` option for a tree checked by
# checkRender: "drop" writes what the target can, "refuse" throws kind
# "doctree" naming the first loss, any other value (also "") is kind
# "doctree". `where` names the renderer.
func applyOnLoss(where as string, mode as string, doc as Node, caps as Caps) {
    if ($mode != "drop" and $mode != "refuse") {
        treeFail($where + ": onLoss must be \"drop\" or \"refuse\", got \"" + $mode + "\"");
    }
    if ($mode == "refuse") {
        def found as list of Loss init treeLosses($doc, $caps);
        if (len($found) > 0) {
            def more as string init "";
            def rest as int init len($found) - 1;
            if ($rest > 0) {
                $more = "; {$rest} more";
            }
            treeFail($where + ": " + $found[0].pointer + ": " + lossText($found[0], $caps.name) +
                " (onLoss \"refuse\"" + $more + ")");
        }
    }
}

# --- extensions (M31.9) -------------------------------------------------

# The class that marks an extension node: `x-`, the owner, `-`, the name, in
# lowercase ASCII letters and digits (the name may hold further hyphens).
def const EXTENSION_RE as string init '^x-[a-z0-9]+-[a-z0-9]+(?:-[a-z0-9]+)*$';

/**
 * The extension a node carries, or "". A construct outside the kind list is
 * written as a `container` (a block) or a `span` (inline) whose `class`
 * holds `x-<owner>-<name>` (lowercase letters and digits; the owner is the
 * deck or tool that defines it), its data in `data-*` attributes, which the
 * HTML renderer writes as they are. The renderers treat it as the container
 * or span it is; the text writers refuse it unless their `onLoss` is "drop"
 * or a hook of the caller writes it.
 * @param node {Node} the node
 * @return {string} the `x-...` class of a `container` or `span`, the first if
 *   it has several; "" for any other node
 * @example
 * def callout as doctree.Node init doctree.Node{kind: "container",
 *     attrs: {"class": "x-acme-callout", "data-tone": "warm"}, children: [$para]};
 * doctree.extensionName($callout);   # "x-acme-callout"
 */
export func extensionName(node as Node) as string {
    if (($node.kind != "container" and $node.kind != "span") or
        not maps.has($node.attrs, "class")) {
        return "";
    }
    for (def c in strings.split($node.attrs["class"], " ")) {
        if (regex.matches(EXTENSION_RE, $c)) {
            return $c;
        }
    }
    return "";
}

# --- fitting a tree to a target -----------------------------------------

# zeroField clears one CAP_FIELDS member of `n`.
func zeroField(n as Node, field as string) as Node {
    match ($field) {
        when "level" { $n.level = 0; }
        when "text" { $n.text = ""; }
        when "lang" { $n.lang = ""; }
        when "ordered" { $n.ordered = false; }
        when "url" { $n.url = ""; }
        when "title" { $n.title = ""; }
        when "align" { $n.align = ""; }
        when "meta/title" { $n.meta.title = ""; }
        when "meta/subtitle" { $n.meta.subtitle = ""; }
        when "meta/authors" { $n.meta.authors = []; }
        when "meta/date" { $n.meta.date = ""; }
        when "meta/lang" { $n.meta.lang = ""; }
        when "meta/keywords" { $n.meta.keywords = []; }
        else { $n.meta.extra = {}; }
    }
    return $n;
}

# reducedAt is what the target writes of `n`: no node (a dropped kind or
# extension), its content (an unwrapped kind, when `unwrap`; a leaf's is its
# text), its plain text (under an ancestor that keeps only `keep`), or `n`
# without the fields and attributes the target lacks.
func reducedAt(
    n as Node,
    caps as Caps,
    keep as list of string,
    limited as bool,
    unwrap as bool,
    depth as int) as list of Node {
    checkDepth($depth);
    if ($limited and not lists.contains($keep, $n.kind)) {
        return [textNode(textOf($n))];
    }
    if ($caps.extensions != "kind" and extensionName($n) != "") {
        if ($caps.extensions == "whole") {
            return [$n];
        }
        return [];
    }
    if (not maps.has($caps.kinds, $n.kind)) {
        return [];
    }
    def kcs as KindCaps init $caps.kinds[$n.kind];
    def out as Node init shell($n);
    for (def f in CAP_FIELDS) {
        if (fieldSet($out, $f) and not lists.contains($kcs.fields, $f)) {
            $out = zeroField($out, $f);
        }
    }
    def attrs as map of string to string init {};
    for (def name in $n.attrs) {
        if (($name == "info" and $n.attrs[$name] == $n.lang) or attrKept($kcs, $name)) {
            $attrs[$name] = $n.attrs[$name];
        }
    }
    $out.attrs = $attrs;
    def inner as list of string init keptInner($keep, $limited, $kcs.inner);
    def narrowed as bool init $limited or len($kcs.inner) > 0;
    for (def c in $n.children) {
        for (def k in reducedAt($c, $caps, $inner, $narrowed, $unwrap, $depth + 1)) {
            $out.children[] = $k;
        }
    }
    if (not $kcs.unwrapped or not $unwrap) {
        return [$out];
    }
    if (len($out.children) == 0 and $out.text != "") {
        # A leaf leaves its text.
        return [textNode($out.text)];
    }
    return $out.children;
}

# membersFit reports whether a target writes every field and attribute `n`
# sets: losses' memberLosses finding none, without building them. The common
# fields are compared directly; the metadata only when it holds anything.
func membersFit(n as Node, kcs as KindCaps) as bool {
    if (($n.level != 0 and not lists.contains($kcs.fields, "level")) or
        ($n.text != "" and not lists.contains($kcs.fields, "text")) or
        ($n.lang != "" and not lists.contains($kcs.fields, "lang")) or
        ($n.ordered and not lists.contains($kcs.fields, "ordered")) or
        ($n.url != "" and not lists.contains($kcs.fields, "url")) or
        ($n.title != "" and not lists.contains($kcs.fields, "title")) or
        (fieldSet($n, "align") and not lists.contains($kcs.fields, "align"))) {
        return false;
    }
    if (metaSet($n.meta)) {
        for (def f in CAP_FIELDS[7..]) {
            if (fieldSet($n, $f) and not lists.contains($kcs.fields, $f)) {
                return false;
            }
        }
    }
    for (def name in $n.attrs) {
        if (not (($name == "info" and $n.attrs[$name] == $n.lang) or attrKept($kcs, $name))) {
            return false;
        }
    }
    return true;
}

# fitsWhole reports whether a target writes all of `n`, so fitTo has nothing
# to take out: the cheap pass before reducedAt, which rebuilds every node. A
# kind the target unwraps counts as not fitting, and so does one it limits the
# descendants of (`inner`) unless it holds leaves of those kinds only; the full
# fit handles them.
func fitsWhole(n as Node, caps as Caps) as bool {
    if ($caps.extensions != "kind" and extensionName($n) != "") {
        return $caps.extensions == "whole";
    }
    if (not maps.has($caps.kinds, $n.kind)) {
        return false;
    }
    def kcs as KindCaps init $caps.kinds[$n.kind];
    if ($kcs.unwrapped or not membersFit($n, $kcs)) {
        return false;
    }
    for (def c in $n.children) {
        if (len($kcs.inner) > 0 and
            (len($c.children) > 0 or not lists.contains($kcs.inner, $c.kind))) {
            return false;
        }
        if (not fitsWhole($c, $caps)) {
            return false;
        }
    }
    return true;
}

/**
 * A tree as a writer writes it, for a writer of another module or a deck
 * that has a capability table. The tree is checked as `losses` checks it;
 * with `onLoss` "refuse" a loss is a `"doctree"` error naming the
 * first, and the tree comes back in normal form (`normalize`); with "drop"
 * what the target lacks is taken out first: a dropped kind or extension with
 * its content, an unwrapped kind leaving its content, the fields and
 * attributes the target does not write. The text writers start with it.
 * @param tree {Node} the tree
 * @param caps {Caps} the target's table
 * @param onLoss {string} "refuse" or "drop"
 * @param where {string} the writer, for messages (`markdown.write`)
 * @return {Node} the tree the target writes, in normal form
 * @throws {Error} kind "doctree": an `onLoss` other than "refuse" or "drop";
 *   a loss under "refuse" (`markdown.write: /root/children/2: markdown
 *   has no page_break (onLoss "refuse")`); a tree `losses` refuses
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 */
export func fitTo(tree as Node, caps as Caps, onLoss as string, where as string) as Node {
    checkRender($tree, 1, MAX_JSON_NODES);
    if ($onLoss == "drop" or $onLoss == "refuse") {
        checkCapsTable($caps);
        if (fitsWhole($tree, $caps)) {
            return normalize($tree);
        }
    }
    applyOnLoss($where, $onLoss, $tree, $caps);
    if ($onLoss == "refuse") {
        return normalize($tree);
    }
    def kept as list of Node init reducedAt($tree, $caps, [], false, true, 1);
    if (len($kept) == 1) {
        return normalize($kept[0]);
    }
    def root as Node init shell($tree);
    $root.children = $kept;
    return normalize($root);
}

# metaDifference is the first member of `want`'s metadata `got` holds
# differently ("" for none): a member `want` leaves empty may be set in `got`.
func metaDifference(want as Meta, got as Meta) as string {
    if ($want.title != "" and $want.title != $got.title) {
        return "/meta/title";
    }
    if ($want.subtitle != "" and $want.subtitle != $got.subtitle) {
        return "/meta/subtitle";
    }
    if (len($want.authors) > 0 and $want.authors != $got.authors) {
        return "/meta/authors";
    }
    if ($want.date != "" and $want.date != $got.date) {
        return "/meta/date";
    }
    if ($want.lang != "" and $want.lang != $got.lang) {
        return "/meta/lang";
    }
    if (len($want.keywords) > 0 and $want.keywords != $got.keywords) {
        return "/meta/keywords";
    }
    for (def k in $want.extra) {
        if (not maps.has($got.extra, $k) or $got.extra[$k] != $want.extra[$k]) {
            return "/meta/extra/" + jsonPointerToken($k);
        }
    }
    return "";
}

# memberDifference is the first own member of `want` that `got` holds
# differently, as a pointer relative to the node ("" for none).
func memberDifference(want as Node, got as Node) as string {
    if ($want.kind != $got.kind) {
        return "/kind";
    }
    if ($want.level != $got.level) {
        return "/level";
    }
    if ($want.text != $got.text) {
        return "/text";
    }
    if ($want.lang != $got.lang) {
        return "/lang";
    }
    if ($want.ordered != $got.ordered) {
        return "/ordered";
    }
    if ($want.url != $got.url) {
        return "/url";
    }
    if ($want.title != $got.title) {
        return "/title";
    }
    def wa as string init $want.align;
    def ga as string init $got.align;
    if ($wa == "none") {
        $wa = "";
    }
    if ($ga == "none") {
        $ga = "";
    }
    if ($wa != $ga) {
        return "/align";
    }
    for (def name in lists.sort(maps.keys($want.attrs))) {
        if ($name == "info" and $want.attrs[$name] == $want.lang) {
            # A fenced block's info equal to its language holds nothing more.
            continue;
        }
        if (not maps.has($got.attrs, $name) or $got.attrs[$name] != $want.attrs[$name]) {
            return "/attrs/" + jsonPointerToken($name);
        }
    }
    return metaDifference($want.meta, $got.meta);
}

func differenceAt(want as Node, got as Node, at as string, depth as int) as string {
    checkDepth($depth);
    def own as string init memberDifference($want, $got);
    if ($own != "") {
        return $at + $own;
    }
    def n as int init len($want.children);
    def m as int init len($got.children);
    def k as int init 0;
    while ($k < $n and $k < $m) {
        def d as string init differenceAt(
            $want.children[$k],
            $got.children[$k],
            $at + "/children/{$k}",
            $depth + 1);
        if ($d != "") {
            return $d;
        }
        $k = $k + 1;
    }
    if ($n != $m) {
        return $at + "/children/{$k}";
    }
    return "";
}

/**
 * Where a tree read back from a writer's output differs from the tree
 * written: the JSON Pointer of the first member of `want` (in document
 * order, a node's own members before its children) that `got` lacks or holds
 * differently, or "" when `got` holds all of `want`. What a reader adds of its
 * own is not a difference: an attribute `want` does not have (a heading's
 * `id`, a code block's `info`), a metadata member `want` leaves empty, a
 * cell's `align` "none" where `want` has "". Nor is an `info` of `want` equal
 * to its `lang` (as for `losses`). Positions are ignored; compare
 * normal trees (`normalize`). The text writers check their output with it.
 * @param want {Node} the tree that was written
 * @param got {Node} the tree read back
 * @return {string} the pointer of the first difference (`/root/children/2/text`,
 *   `/root/children/3` for a child one tree lacks), or ""
 * @throws {Error} kind "limit": a tree deeper than 200 nodes
 */
export func difference(want as Node, got as Node) as string {
    return differenceAt($want, $got, "/root", 1);
}

/**
 * The tree without the member a pointer names (as `losses` and `difference`
 * report them): a child, all attributes or one, a metadata field (`title`,
 * `subtitle`, `authors`, `date`, `lang`, `keywords`, `extra` or one key of
 * it), or a node's field (`title`, `align`, `text`, `url`, `lang`, `level`,
 * `ordered`) set to its zero. A `kind` cannot go: the node holding it goes
 * instead. Tokens are unescaped (`~1` is `/`, `~0` is `~`); an index has no
 * leading zero. The text writers drop what they cannot write this way under
 * `onLoss: "drop"`. The result is not normalized.
 * @param tree {Node} the tree
 * @param at {string} a pointer below the root (`/root/children/2/attrs/id`)
 * @return {Node} the tree without that member, or `tree` itself when the
 *   pointer names nothing that can go (an absent child, attribute or key, a
 *   field already at its zero)
 * @throws {Error} kind "value": a pointer that does not start with `/root`
 */
export func dropAt(tree as Node, at as string) as Node {
    if ($at == "/root") {
        return $tree;
    }
    if (not strings.startsWith($at, "/root/")) {
        throw Error{kind: "value", message: "doctree: dropAt: not a pointer below /root: " + $at};
    }
    def segs as list of string init [];
    for (def t in strings.split($at[len("/root/")..], "/")) {
        $segs[] = strings.replace(strings.replace($t, "~1", "/"), "~0", "~");
    }
    return dropPath($tree, $segs, 0);
}

func dropPath(n as Node, segs as list of string, i as int) as Node {
    if ($i >= len($segs)) {
        return $n;
    }
    def seg as string init $segs[$i];
    def last as bool init $i + 1 == len($segs);
    def key as string init "";
    if (not $last) {
        $key = $segs[$i + 1];
    }
    def out as Node init $n;
    match ($seg) {
        when "children" {
            if ($last or not regex.matches('^(?:0|[1-9][0-9]*)$', $key) or len($key) > 9) {
                return $n;
            }
            def k as int init convert.toInt($key);
            if ($k >= len($n.children)) {
                return $n;
            }
            if ($i + 2 == len($segs)) {
                def kids as list of Node init $n.children[..$k];
                for (def c in $n.children[$k + 1..]) {
                    $kids[] = $c;
                }
                $out.children = $kids;
            } elseif ($segs[$i + 2] == "kind" and $i + 3 == len($segs)) {
                # A kind cannot be zeroed: the node goes.
                return dropPath($n, $segs[..$i + 2], $i);
            } else {
                $out.children[$k] = dropPath($n.children[$k], $segs, $i + 2);
            }
        }
        when "attrs" {
            if ($last) {
                $out.attrs = {};
            } elseif ($i + 2 == len($segs) and maps.has($n.attrs, $key)) {
                $out.attrs = maps.delete($out.attrs, $key);
            }
        }
        when "meta" { $out.meta = dropMeta($n.meta, $segs, $i + 1); }
        when "title" { $out.title = ""; }
        when "align" { $out.align = ""; }
        when "text" { $out.text = ""; }
        when "url" { $out.url = ""; }
        when "lang" { $out.lang = ""; }
        when "level" { $out.level = 0; }
        when "ordered" { $out.ordered = false; }
    }
    if (not $last and $seg != "children" and $seg != "attrs" and $seg != "meta") {
        # A field has no members below it.
        return $n;
    }
    return $out;
}

# dropMeta is `m` without the member segs[i..] names (all of it when none).
func dropMeta(m as Meta, segs as list of string, i as int) as Meta {
    def out as Meta;
    if ($i >= len($segs)) {
        return $out;
    }
    $out = $m;
    def deeper as bool init $i + 1 < len($segs);
    if ($deeper and $segs[$i] != "extra") {
        return $m;
    }
    match ($segs[$i]) {
        when "title" { $out.title = ""; }
        when "subtitle" { $out.subtitle = ""; }
        when "authors" { $out.authors = []; }
        when "date" { $out.date = ""; }
        when "lang" { $out.lang = ""; }
        when "keywords" { $out.keywords = []; }
        when "extra" {
            if (not $deeper) {
                $out.extra = {};
            } elseif ($i + 2 == len($segs) and maps.has($m.extra, $segs[$i + 1])) {
                $out.extra = maps.delete($out.extra, $segs[$i + 1]);
            }
        }
    }
    return $out;
}
