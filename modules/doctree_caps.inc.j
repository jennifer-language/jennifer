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
 */
export def struct Caps {
    name as string,
    kinds as map of string to KindCaps
};

/**
 * One thing a tree has that a target lacks.
 * @field pointer {string} the node's JSON Pointer as `toJson` writes it
 *   (`/root`, `/root/children/3`, ...)
 * @field kind {string} the node's kind
 * @field what {string} what is lost, as a pointer relative to the node:
 *   `"kind"` (the node itself; its content may still be written), a field
 *   name (`"url"`, `"title"`, ...), or `"attrs/"` and the attribute's name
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
 * fragment writes none of it, which `onLoss` "refuse" refuses.
 */
export def const HTML_CAPS as Caps init Caps{
    name: "html",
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
        "heading": kcHtml(["level"], []),
        "paragraph": kcHtml([], []),
        "code": kcHtml(["text", "lang"], []),
        "list": kcHtml(["ordered"], ["start", "enumtype"]),
        "item": kcHtml([], ["task", "checked"]),
        "definition_list": kcHtml([], []),
        "def_term": kcHtml([], []),
        "def_desc": kcHtml([], []),
        "table": kcHtml(["title"], ["headerRows"]),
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
        "figure": kcHtml([], []),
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
 * cell's spans, a note's `label` and a `toc`'s `depth`. A heading's level, a code block's
 * language, a link's or image's title, a note reference's URL and a
 * document's metadata are lost.
 */
export def const ANSI_CAPS as Caps init Caps{
    name: "ansi",
    kinds: {
        "document": kc([], []),
        "heading": kc([], []),
        "paragraph": kc([], []),
        "code": kc(["text"], []),
        "list": kc(["ordered"], ["start", "enumtype"]),
        "item": kc([], ["task", "checked"]),
        "definition_list": kc([], []),
        "def_term": kc([], []),
        "def_desc": kc([], []),
        "table": kc(["title"], ["headerRows"]),
        "row": kc([], []),
        "cell": kc(["align"], ["colspan", "rowspan"]),
        "quote": kc([], []),
        "admonition": kc(["lang", "title"], []),
        "thematic_break": kc([], []),
        "line_block": kc([], []),
        "line": kc([], []),
        "footnote": kc([], ["label"]),
        "citation": kc([], ["label"]),
        "figure": kcUnwrapped([], []),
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

/**
 * What `layoutPdf`, `renderPdfDoc` and `renderPdf` express. Inline runs are
 * set in one font each (`strong` bold, `emphasis` and `cite` italic,
 * `codespan` and `math_inline` mono) and keep only the text of what they
 * hold; a heading, a
 * table cell, a caption and a rubric keep only text, a definition term text,
 * line breaks, images and note references. `link`, `strikethrough`,
 * `highlight`, `subscript`, `superscript`, `span`, `abbr`, `html_inline`,
 * `underline`, `ref`, `figure` and `container` are written as their content; `html_block` is
 * dropped. An image's `url` counts as written: it names the picture in
 * `PdfOptions.images`, drawn for a paragraph that is that image alone (else
 * its `[alt]` text). No attribute is written but a list's `start` /
 * `enumtype`, a task item's `task` / `checked`, a table's `headerRows`, a
 * cell's spans, a note's `label` and a `toc`'s `depth`. A document's title,
 * subtitle, authors
 * and keywords go into the Info dictionary (Title, Subject, Author,
 * Keywords) where `PdfOptions` leaves them empty; its date, language and
 * `extra` are lost.
 */
export def const PDF_CAPS as Caps init Caps{
    name: "pdf",
    kinds: {
        "document": kc(["meta/title", "meta/subtitle", "meta/authors", "meta/keywords"], []),
        "heading": kcInner(["level"], [], ["text"]),
        "paragraph": kc([], []),
        "code": kc(["text"], []),
        "list": kc(["ordered"], ["start", "enumtype"]),
        "item": kc([], ["task", "checked"]),
        "definition_list": kc([], []),
        "def_term": kcInner(
            [],
            [],
            ["text", "line_break", "image", "footnote_ref", "citation_ref"]),
        "def_desc": kc([], []),
        "table": kc(["title"], ["headerRows"]),
        "row": kc([], []),
        "cell": kcInner(["align"], ["colspan", "rowspan"], ["text"]),
        "quote": kc([], []),
        "admonition": kc(["lang", "title"], []),
        "thematic_break": kc([], []),
        "page_break": kc([], []),
        "line_block": kc([], []),
        "line": kc([], []),
        "footnote": kc([], ["label"]),
        "citation": kc([], ["label"]),
        "figure": kcUnwrapped([], []),
        "caption": kcInner([], [], ["text"]),
        "legend": kc([], []),
        "topic": kc(["title"], []),
        "rubric": kcInner([], [], ["text"]),
        "container": kcUnwrapped([], []),
        "text": kc(["text"], []),
        "codespan": kc(["text"], []),
        "strong": kcInner([], [], ["text"]),
        "emphasis": kcInner([], [], ["text"]),
        "strikethrough": kcUnwrapped([], ["text"]),
        "highlight": kcUnwrapped([], ["text"]),
        "subscript": kcUnwrapped([], ["text"]),
        "superscript": kcUnwrapped([], ["text"]),
        "link": kcUnwrapped([], ["text"]),
        "image": kc(["text", "url"], []),
        "line_break": kc([], []),
        "html_inline": kcUnwrapped(["text"], []),
        "footnote_ref": kc(["text"], []),
        "citation_ref": kc(["text"], []),
        "span": kcUnwrapped([], ["text"]),
        "cite": kcInner([], [], ["text"]),
        "abbr": kcUnwrapped([], ["text"]),
        "math": kc(["text"], []),
        "toc": kc(["title"], ["depth"]),
        "math_inline": kc(["text"], []),
        "underline": kcUnwrapped([], ["text"]),
        "ref": kcUnwrapped(["url"], ["text"])
    }
};

# checkCapsTable refuses a table naming a kind or field doctree does not know,
# or holding a pattern that is not a regular expression.
func checkCapsTable(caps as Caps) {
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
 * whose kind the target drops or unwraps, each field it sets that the
 * target does not write, each attribute the target does not write. A dropped
 * node is one loss; an unwrapped node's content is checked as usual. Losses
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
    if (strings.startsWith($l.what, "attrs/")) {
        return $target + " has no attribute \"" + $l.what[6..] + "\" on " + $on;
    }
    return $target + " has no " + $l.what + " on " + $on;
}

# applyOnLoss carries out a renderer's `onLoss` option for a tree checked by
# checkRender: "" and "drop" write what the target can, "refuse" throws kind
# "doctree" naming the first loss, any other value is kind "doctree". `where`
# names the renderer.
func applyOnLoss(where as string, mode as string, doc as Node, caps as Caps) {
    if ($mode != "" and $mode != "drop" and $mode != "refuse") {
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
