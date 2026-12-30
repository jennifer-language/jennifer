# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
#
# doctree_text.inc.j - the plain-text writer (`renderText`, M31.5). Included
# (textual splice) into doctree.j; it declares no `use` of its own and relies
# on the includer's imports and helpers (Node, Caps, fitTo, blockify,
# resolveGenerated, gridTable, displayWidth, padCell, enumMarker, ...). Private
# to the doctree module but for its exported names.

/**
 * What `renderText` expresses. Headings keep their level in the line under
 * them (`TextOptions.headingStyle` "plain" loses it); lists, task items,
 * definition lists, tables (with spans and header rows), quotes,
 * admonitions, rules, line blocks, notes, code, maths and contents lists
 * keep their shape; an image writes its alt text and URL. A heading's,
 * figure's or table's `number` is written in front of its text, caption or
 * title ("1.2 Title", "Figure 3: ...", "Table 2: ..."). These keep their
 * content (and the fields listed) but lose their kind: the styled runs
 * (`strong` to `underline`, `cite`, `span`), `codespan`, `math_inline` and
 * raw inline HTML (their text), `link` (its URL in angle brackets after its
 * text), `abbr` (its expansion in parentheses after it), `ref` (the text it
 * shows), `caption` and `rubric` (paragraphs), `topic` (its title a
 * paragraph), `figure`, `legend` and `container`. Raw HTML blocks, page
 * breaks, a code block's language, titles of links and images, every
 * attribute but the ones listed and a document's metadata are lost.
 */
export def const TEXT_CAPS as Caps init Caps{
    name: "text",
    extensions: "",
    kinds: {
        "document": kc([], []),
        "heading": kc(["level"], ["number"]),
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
        "caption": kcUnwrapped([], []),
        "legend": kcUnwrapped([], []),
        "topic": kcUnwrapped(["title"], []),
        "rubric": kcUnwrapped([], []),
        "container": kcUnwrapped([], []),
        "math": kc(["text"], []),
        "toc": kc(["title"], ["depth"]),
        "text": kc(["text"], []),
        "codespan": kcUnwrapped(["text"], []),
        "strong": kcUnwrapped([], []),
        "emphasis": kcUnwrapped([], []),
        "strikethrough": kcUnwrapped([], []),
        "highlight": kcUnwrapped([], []),
        "subscript": kcUnwrapped([], []),
        "superscript": kcUnwrapped([], []),
        "link": kcUnwrapped(["url"], []),
        "image": kc(["text", "url"], []),
        "line_break": kc([], []),
        "html_inline": kcUnwrapped(["text"], []),
        "footnote_ref": kc(["text"], []),
        "citation_ref": kc(["text"], []),
        "span": kcUnwrapped([], []),
        "cite": kcUnwrapped([], []),
        "abbr": kcUnwrapped(["title"], []),
        "math_inline": kcUnwrapped(["text"], []),
        "underline": kcUnwrapped([], []),
        "ref": kcUnwrapped(["url"], [])
    }
};

/**
 * Options for `renderText`. `TextOptions{}` is the default.
 * @field width {int} the line width paragraphs, items, notes and quotes are
 *   wrapped to, at spaces (0, the default: no wrapping); a word longer than
 *   the line stays whole. Code, maths, tables and line blocks are not wrapped
 * @field bullet {string} an unordered list's bullet: "-" (the default),
 *   "*", "+" or "•"
 * @field headingStyle {string} "underline" (the default): the heading
 *   over a line of `=` (level 1), `-`, `~`, `^`, `"` or `'` (level 6) as wide
 *   as its text; "plain": the text alone, its level lost
 * @field onLoss {string} what to do with what plain text cannot write
 *   (`TEXT_CAPS`): "refuse" (the default) throws before writing, "drop" leaves
 *   it out
 */
export def struct TextOptions {
    width as int,
    bullet as string init "-",
    headingStyle as string init "underline",
    onLoss as string init "refuse"
};

# The underline of each heading level.
def const TEXT_UNDERLINES as list of string init ["=", "-", "~", "^", "\"", "'"];
# The narrowest column wrapping goes down to: nested blocks never squeeze text
# into less.
def const TEXT_MIN_WIDTH as int init 20;

func textFail(msg as string) {
    treeFail("renderText: " + $msg);
}

# textCaps is TEXT_CAPS for the options: a plain heading has no level.
func textCaps(opts as TextOptions) as Caps {
    def caps as Caps init TEXT_CAPS;
    if ($opts.headingStyle == "plain") {
        $caps.kinds["heading"].fields = [];
    }
    return $caps;
}

func checkTextOptions(opts as TextOptions) {
    if ($opts.width < 0) {
        textFail("width must not be negative, got {$opts.width}");
    }
    if (not lists.contains(["-", "*", "+", "•"], $opts.bullet)) {
        textFail("bullet must be -, *, + or •, got \"" + $opts.bullet + "\"");
    }
    if (not lists.contains(["underline", "plain"], $opts.headingStyle)) {
        textFail("headingStyle must be underline or plain, got \"" + $opts.headingStyle + "\"");
    }
}

/**
 * Write a document tree (or a single block) as plain text: blocks separated
 * by a blank line, lists with their bullets and numbers, nested content
 * indented under its marker, tables as aligned columns. What plain text
 * cannot show is refused unless `onLoss` is "drop" (`TEXT_CAPS` lists what
 * it shows). There is no reader for the result: it is for people. A control
 * character other than a tab or a line end becomes U+FFFD, as in `render`'s
 * "ansi", so the text of an untrusted document is safe to print.
 * @param doc {Node} the document (or block) node to write
 * @param opts? {TextOptions} the options (`TextOptions{}` when left out)
 * @return {string} the text, ending in a newline (empty for an empty document)
 * @throws {Error} kind "doctree": a bad option, a loss under "refuse" (the
 *   first, by its JSON Pointer), a tree `losses` refuses
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * def o as doctree.TextOptions;
 * $o.width = 72;
 * $o.onLoss = "drop";
 * io.printf("%s", doctree.renderText(markdown.parse("# Hi\n\nSome *text*.\n"), $o));
 * # Hi
 * # ==
 * #
 * # Some text.
 */
export func renderText(doc as Node, opts? as TextOptions) as string {
    checkTextOptions($opts);
    checkRender($doc, 1, MAX_JSON_NODES);
    def caps as Caps init textCaps($opts);
    applyOnLoss("renderText", $opts.onLoss, $doc, $caps);
    def blocks as list of Node init [$doc];
    if ($doc.kind == "document") {
        $blocks = $doc.children;
    }
    if (hasTerminalUnsafe($doc)) {
        $doc = terminalSafe($doc);
        if ($doc.kind == "document") {
            $blocks = $doc.children;
        } else {
            $blocks = [$doc];
        }
    }
    if (blocksHaveGenerated($blocks)) {
        # A `ref` shows its target's text and a `toc` its list: resolved
        # before what plain text lacks is taken out.
        def resolved as Node init shell($doc);
        $resolved.children = resolveGenerated($blocks, false);
        if ($doc.kind != "document") {
            $resolved = $resolved.children[0];
        }
        $doc = $resolved;
    }
    def t as Node init $doc;
    if ($opts.onLoss == "drop") {
        def kept as list of Node init reducedAt($doc, $caps, [], false, false, 1);
        if (len($kept) == 1) {
            $t = $kept[0];
        } else {
            $t = shell($doc);
            $t.children = $kept;
        }
    }
    $t = normalize($t);
    def out as string init "";
    if ($t.kind == "document") {
        $out = textBlocks($t.children, $opts, $opts.width);
    } else {
        $out = textBlocks([$t], $opts, $opts.width);
    }
    if ($out == "") {
        return "";
    }
    return $out + "\n";
}

# textWidthIn is the width left inside an indent of `used` columns (0: no
# wrapping), never under TEXT_MIN_WIDTH.
func textWidthIn(width as int, used as int) as int {
    if ($width == 0) {
        return 0;
    }
    if ($width - $used < TEXT_MIN_WIDTH) {
        return TEXT_MIN_WIDTH;
    }
    return $width - $used;
}

# textWrap wraps each line of `s` to `width` columns at single spaces.
func textWrap(s as string, width as int) as string {
    if ($width == 0) {
        return $s;
    }
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if (displayWidth($line) <= $width) {
            $out[] = $line;
            continue;
        }
        def cur as string init "";
        def curW as int init 0;
        for (def word in strings.split($line, " ")) {
            def w as int init displayWidth($word);
            if ($curW > 0 and $curW + 1 + $w > $width) {
                $out[] = $cur;
                $cur = $word;
                $curW = $w;
            } elseif ($curW == 0 and $cur == "") {
                $cur = $word;
                $curW = $w;
            } else {
                $cur = $cur + " " + $word;
                $curW = $curW + 1 + $w;
            }
        }
        $out[] = $cur;
    }
    return strings.join($out, "\n");
}

# textHang indents `s` under a marker: the first line after `first`, the rest
# after as many spaces as `first` is wide.
func textHang(s as string, first as string) as string {
    def pad as string init strings.replicate(" ", displayWidth($first));
    def lines as list of string init strings.split($s, "\n");
    def out as list of string init [];
    for (def k in 0..len($lines)) {
        def lead as string init $pad;
        if ($k == 0) {
            $lead = $first;
        }
        if ($lines[$k] == "") {
            $out[] = strings.trimRight($lead);
        } else {
            $out[] = $lead + $lines[$k];
        }
    }
    return strings.join($out, "\n");
}

# textInline writes inline nodes: a line break is a newline.
func textInline(ns as list of Node) as string {
    def out as list of string init [];
    for (def n in $ns) {
        match ($n.kind) {
            when "text", "codespan", "math_inline", "html_inline" { $out[] = $n.text; }
            when "line_break" { $out[] = "\n"; }
            when "link" {
                def shown as string init textInline($n.children);
                if ($n.url == "" or $n.url == $shown) {
                    $out[] = $shown;
                } else {
                    $out[] = $shown + " <" + $n.url + ">";
                }
            }
            when "image" {
                def alt as string init "[" + $n.text + "]";
                if ($n.url != "") {
                    $alt = $alt + " <" + $n.url + ">";
                }
                $out[] = $alt;
            }
            when "footnote_ref", "citation_ref" { $out[] = "[" + $n.text + "]"; }
            when "abbr" {
                def shown as string init textInline($n.children);
                if ($n.title != "") {
                    $shown = $shown + " (" + $n.title + ")";
                }
                $out[] = $shown;
            }
            else { $out[] = textInline($n.children); }
        }
    }
    return strings.join($out, "");
}

# textBlocks writes blocks (a run of inline nodes as a paragraph) separated
# by blank lines.
func textBlocks(ns as list of Node, opts as TextOptions, width as int) as string {
    def parts as list of string init [];
    for (def b in blockify($ns)) {
        def s as string init textBlock($b, $opts, $width);
        if ($s != "") {
            $parts[] = $s;
        }
    }
    return strings.join($parts, "\n\n");
}

# textNote writes a footnote or citation: the label hangs in front of it.
func textNote(n as Node, opts as TextOptions, width as int) as string {
    def label as string init "[" + attr($n, "label") + "] ";
    return textHang(textBlocks($n.children, $opts, textWidthIn($width, len($label))), $label);
}

func textBlock(n as Node, opts as TextOptions, width as int) as string {
    match ($n.kind) {
        when "paragraph", "caption", "rubric" { return textWrap(textInline($n.children), $width); }
        when "heading" {
            def t as string init numberedText(numberOf($n), textInline($n.children));
            if ($opts.headingStyle == "plain") {
                return $t;
            }
            def widest as int init 1;
            for (def line in strings.split($t, "\n")) {
                if (displayWidth($line) > $widest) {
                    $widest = displayWidth($line);
                }
            }
            return $t + "\n" + strings.replicate(TEXT_UNDERLINES[$n.level - 1], $widest);
        }
        when "code", "math" { return indentLines($n.text, "    "); }
        when "list" { return textList($n, $opts, $width); }
        when "definition_list" {
            def parts as list of string init [];
            for (def c in $n.children) {
                if ($c.kind == "def_term") {
                    $parts[] = textWrap(textInline($c.children), $width);
                } else {
                    $parts[] = indentLines(
                        textBlocks($c.children, $opts, textWidthIn($width, 4)),
                        "    ");
                }
            }
            return strings.join($parts, "\n");
        }
        when "table" { return textTable($n); }
        when "quote" { return textQuote(textBlocks($n.children, $opts, textWidthIn($width, 2))); }
        when "admonition" {
            def body as string init textBlocks($n.children, $opts, textWidthIn($width, 2));
            def label as string init alertLabel($n);
            if ($body == "") {
                return textQuote($label);
            }
            return textQuote($label + "\n\n" + $body);
        }
        when "thematic_break" { return "* * *"; }
        when "line_block" { return textLineBlock($n); }
        when "footnote", "citation" { return textNote($n, $opts, $width); }
        when "topic" {
            def body as string init textBlocks($n.children, $opts, $width);
            if ($n.title == "") {
                return $body;
            }
            return $n.title + "\n\n" + $body;
        }
        when "figure" {
            # The number's label opens the first caption, or is a paragraph of
            # its own after the figure.
            def parts as list of string init [];
            def label as string init captionLabel($n, hasCaption($n));
            for (def c in $n.children) {
                if ($c.kind == "legend") {
                    $parts[] = textBlocks($c.children, $opts, $width);
                } elseif ($c.kind == "caption" and $label != "") {
                    $c.children = numberedInline($label, $c.children);
                    $label = "";
                    $parts[] = textBlocks([$c], $opts, $width);
                } else {
                    $parts[] = textBlocks([$c], $opts, $width);
                }
            }
            if ($label != "") {
                $parts[] = $label;
            }
            return strings.join($parts, "\n\n");
        }
        when "toc" {
            def parts as list of string init [];
            if ($n.title != "") {
                $parts[] = $n.title;
            }
            for (def c in $n.children) {
                $parts[] = textBlock($c, $opts, $width);
            }
            return strings.join($parts, "\n\n");
        }
        else { return textBlocks($n.children, $opts, $width); }
    }
}

# textQuote prefixes each line with "> " (">" alone on an empty line).
func textQuote(s as string) as string {
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if ($line == "") {
            $out[] = ">";
        } else {
            $out[] = "> " + $line;
        }
    }
    return strings.join($out, "\n");
}

func textLineBlock(n as Node) as string {
    def lines as list of string init [];
    for (def c in $n.children) {
        if ($c.kind == "line_block") {
            $lines[] = indentLines(textLineBlock($c), "    ");
        } else {
            $lines[] = textInline($c.children);
        }
    }
    return strings.join($lines, "\n");
}

# textCompact reports whether a list item holds no paragraph-like block, so
# its parts go on consecutive lines.
func textCompact(item as Node) as bool {
    for (def c in $item.children) {
        if ($c.kind != "list" and isBlockKind($c.kind)) {
            return false;
        }
    }
    return true;
}

func textList(n as Node, opts as TextOptions, width as int) as string {
    def bullet as string init $opts.bullet;
    def idx as int init smallIntAttr($n, "start", 1);
    def et as string init listEnumType($n);
    def items as list of string init [];
    def tight as bool init true;
    for (def item in $n.children) {
        def marker as string init $bullet + " ";
        if ($n.ordered) {
            $marker = enumMarker($et, $idx) + ". ";
        }
        if (attr($item, "task") == "true") {
            if (attr($item, "checked") == "true") {
                $marker = $marker + "[x] ";
            } else {
                $marker = $marker + "[ ] ";
            }
        }
        def inner as int init textWidthIn($width, displayWidth($marker));
        def body as string init "";
        if (textCompact($item)) {
            def parts as list of string init [];
            for (def b in blockify($item.children)) {
                $parts[] = textBlock($b, $opts, $inner);
            }
            $body = strings.join($parts, "\n");
        } else {
            $tight = false;
            $body = textBlocks($item.children, $opts, $inner);
        }
        $items[] = textHang($body, $marker);
        $idx = $idx + 1;
    }
    if ($tight) {
        return strings.join($items, "\n");
    }
    return strings.join($items, "\n\n");
}

# textCell is a cell's text on one line: blocks joined by a space, line breaks
# as spaces.
func textCell(cell as Node) as string {
    def parts as list of string init [];
    for (def b in blockify($cell.children)) {
        if ($b.kind == "paragraph") {
            $parts[] = textInline($b.children);
        } else {
            $parts[] = plainText($b);
        }
    }
    return strings.replace(strings.join($parts, " "), "\n", " ");
}

# textTable draws a table as ` | `-separated columns, a `-+-` rule under its
# header rows and its title above it; spanning cells are laid out on a grid
# first, a span keeping its text in its first slot.
func textTable(n as Node) as string {
    def title as string init numberedText(captionLabel($n, $n.title != ""), $n.title);
    if (len($n.children) == 0) {
        return $title;
    }
    gridWidth($n);
    def t as Node init $n;
    if (hasSpans($n)) {
        $t = gridTable($n);
    }
    def widths as list of int init [];
    for (def row in $t.children) {
        def c as int init 0;
        for (def cell in $row.children) {
            def w as int init displayWidth(textCell($cell));
            if ($c == len($widths)) {
                $widths[] = $w;
            } elseif ($w > $widths[$c]) {
                $widths[$c] = $w;
            }
            $c = $c + 1;
        }
    }
    def lines as list of string init [];
    if ($title != "") {
        $lines[] = $title;
    }
    def heads as int init headerRowCount($n);
    def r as int init 0;
    for (def row in $t.children) {
        def cells as list of string init [];
        for (def i in 0..len($widths)) {
            def s as string init "";
            def align as string init "";
            if ($i < len($row.children)) {
                $s = textCell($row.children[$i]);
                $align = $row.children[$i].align;
            }
            $cells[] = padCell($s, displayWidth($s), $widths[$i], $align);
        }
        $lines[] = strings.trimRight(strings.join($cells, " | "));
        if ($r == $heads - 1) {
            def rule as list of string init [];
            for (def w in $widths) {
                $rule[] = strings.replicate("-", $w);
            }
            $lines[] = strings.join($rule, "-+-");
        }
        $r = $r + 1;
    }
    return strings.join($lines, "\n");
}
