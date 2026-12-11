# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# doctree_links.inc.j - link and anchor checking (`checkLinks`,
# `externalLinks`, M31.26). Included (textual splice) into doctree.j; it
# declares no `use` of its own and relies on the includer's imports (maps,
# regex, encoding, lists) and helpers (Node, checkRender, MAX_JSON_NODES).
# Private to the doctree module but for its exported names.

/**
 * One broken link or anchor `checkLinks` found.
 * @field pointer {string} the node's JSON Pointer as `toJson` writes it
 *   (`/root/children/3/children/1`)
 * @field line {int} the node's source line, else its nearest ancestor's with
 *   one (the readers position blocks only); 0: unknown
 * @field col {int} the column of that position; 0: unknown
 * @field kind {string} the node's kind
 * @field id {string} the id concerned: the target a reference names (its
 *   `#` removed, percent-escapes decoded) or the node's own `id`
 * @field what {string} the issue: `"missing"` (a `link` to `#id`, a `ref`,
 *   a `footnote_ref` / `citation_ref` or a note's `backref` whose id no node
 *   holds), `"duplicate"` (an `id` an earlier node holds too; the first is
 *   the target), `"fragment"` (an `id` that is not a valid URL fragment)
 */
export def struct LinkIssue {
    pointer as string,
    line as int,
    col as int,
    kind as string,
    id as string,
    what as string
};

/**
 * One URL of a `link` or `image` that leaves the document, for a caller to
 * fetch or look up.
 * @field pointer {string} the node's JSON Pointer as `toJson` writes it
 * @field line {int} the node's source line, else its nearest ancestor's with
 *   one; 0: unknown
 * @field col {int} the column of that position; 0: unknown
 * @field kind {string} `"link"` or `"image"`
 * @field url {string} the URL as written
 */
export def struct ExternalLink {
    pointer as string,
    line as int,
    col as int,
    kind as string,
    url as string
};

# The characters an `id` may not hold to be a URL fragment as it is: white
# space and controls, the characters RFC 3986 does not allow in a fragment
# that browsers do not take either, and `#` and `%` (a `%` would be read as
# an escape).
def const BAD_FRAGMENT as string init '[\s\x00-\x1f\x7f"#%<>\[\\\]^`{|}]';

# Where the walk is: a node's pointer and the position it reports.
def struct LinkAt {
    pointer as string,
    line as int,
    col as int
};

# What the walk gathers: each `id` and where it first is, the references in
# document order, and the issues so far.
def struct LinkScan {
    ids as map of string to bool,
    refs as list of LinkIssue,
    issues as list of LinkIssue,
    external as list of ExternalLink
};

# linkHere is the position `n` reports under `parent`: its own when it has
# one, else its parent's.
func linkHere(n as Node, parent as LinkAt, pointer as string) as LinkAt {
    if ($n.line > 0) {
        return LinkAt{pointer: $pointer, line: $n.line, col: $n.col};
    }
    return LinkAt{pointer: $pointer, line: $parent.line, col: $parent.col};
}

func linkIssue(at as LinkAt, kind as string, id as string, what as string) as LinkIssue {
    return LinkIssue{
        pointer: $at.pointer,
        line: $at.line,
        col: $at.col,
        kind: $kind,
        id: $id,
        what: $what
    };
}

# fragmentId is the id a `#fragment` names: percent-escapes decoded when they
# decode to UTF-8, else the fragment as written (no id holds a `%`).
func fragmentId(fragment as string) as string {
    if (not strings.contains($fragment, "%")) {
        return $fragment;
    }
    for (def esc in regex.findAll('%[^%]{0,2}', $fragment)) {
        if (not regex.matches('^%[0-9A-Fa-f]{2}$', $esc.text)) {
            return $fragment;
        }
    }
    try {
        return encoding.decode("utf-8", encoding.fromText("uri-percent", $fragment));
    } catch (e) {
        if (lists.contains(["limit", "timeout", "closed", "cancelled"], $e.kind)) {
            throw $e;
        }
        return $fragment;
    }
}

# linkTarget is the id a node refers to, or "" for none: a `#id` link, a
# `ref`, a note reference, a note's `backref`.
func linkTarget(n as Node) as string {
    match ($n.kind) {
        when "link", "ref", "footnote_ref", "citation_ref" {
            if (len($n.url) > 1 and strings.startsWith($n.url, "#")) {
                return fragmentId($n.url[1..]);
            }
        }
        when "footnote", "citation" {
            if (maps.has($n.attrs, "backref")) {
                return $n.attrs["backref"];
            }
        }
    }
    return "";
}

# linkExternal reports whether `n` is a link or image whose URL leaves the
# document: not empty and not a `#fragment`.
func linkExternal(n as Node) as bool {
    return ($n.kind == "link" or $n.kind == "image") and $n.url != "" and
        not strings.startsWith($n.url, "#");
}

# scanLinks adds the ids, references and external URLs of `n` and its subtree
# to `scan`; `parent` is where its parent is.
func scanLinks(scan as LinkScan, n as Node, parent as LinkAt, pointer as string) as LinkScan {
    def at as LinkAt init linkHere($n, $parent, $pointer);
    if (maps.has($n.attrs, "id")) {
        def id as string init $n.attrs["id"];
        if ($id == "" or regex.matches(BAD_FRAGMENT, $id)) {
            $scan.issues[] = linkIssue($at, $n.kind, $id, "fragment");
        }
        if (maps.has($scan.ids, $id)) {
            $scan.issues[] = linkIssue($at, $n.kind, $id, "duplicate");
        } else {
            $scan.ids[$id] = true;
        }
    }
    def target as string init linkTarget($n);
    if ($target != "") {
        $scan.refs[] = linkIssue($at, $n.kind, $target, "missing");
    }
    if (linkExternal($n)) {
        $scan.external[] = ExternalLink{
            pointer: $at.pointer,
            line: $at.line,
            col: $at.col,
            kind: $n.kind,
            url: $n.url
        };
    }
    def i as int init 0;
    for (def c in $n.children) {
        $scan = scanLinks($scan, $c, $at, $pointer + "/children/{$i}");
        $i = $i + 1;
    }
    return $scan;
}

# linkScan walks a whole tree, checked as the renderers check it.
func linkScan(tree as Node) as LinkScan {
    checkRender($tree, 1, MAX_JSON_NODES);
    def scan as LinkScan init LinkScan{ids: {}, refs: [], issues: [], external: []};
    $scan = scanLinks($scan, $tree, LinkAt{pointer: "/root", line: 0, col: 0}, "/root");
    return $scan;
}

/**
 * Check a tree's internal links and anchors, without fetching anything: a
 * `link` to `#id`, a `ref`, a `footnote_ref` / `citation_ref` or a note's
 * `backref` whose id no node holds (`"missing"`), an `id` an earlier node
 * holds too (`"duplicate"`), and an `id` that is not a valid URL fragment
 * (`"fragment"`: empty, or holding white space, a control character, a
 * backtick or one of `"#%<>[\]^{|}`). A link's fragment is compared with
 * percent-escapes decoded (`#caf%C3%A9` reaches `café`); a bare `#` is not
 * checked. Each issue
 * carries the node's JSON Pointer and the source position of the node or its
 * nearest positioned ancestor, so a tool reports `file:line:col`.
 * @param tree {Node} the document (or a subtree)
 * @return {list of LinkIssue} the issues: the ids' (`"fragment"`,
 *   `"duplicate"`) in document order, then the references' (`"missing"`) in
 *   document order; empty for a clean tree
 * @throws {Error} kind "doctree": a tree the renderers refuse (a `ref` whose
 *   `url` is not `#` and an id, a heading level outside 1-6, ...)
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * for (def i in doctree.checkLinks(markdown.parse($src))) {
 *     io.printf("%s:%d:%d: %s #%s\n", $file, $i.line, $i.col, $i.what, $i.id);
 * }
 */
export func checkLinks(tree as Node) as list of LinkIssue {
    def scan as LinkScan init linkScan($tree);
    def out as list of LinkIssue init $scan.issues;
    for (def r in $scan.refs) {
        if (not maps.has($scan.ids, $r.id)) {
            $out[] = $r;
        }
    }
    return $out;
}

/**
 * The URLs of a tree's links and images that leave the document (every URL
 * but an empty one and a `#fragment`, relative paths included), in document
 * order, for a caller to check: nothing is fetched.
 * @param tree {Node} the document (or a subtree)
 * @return {list of ExternalLink} the URLs with their nodes' pointers and
 *   positions
 * @throws {Error} kind "doctree": a tree the renderers refuse
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * for (def l in doctree.externalLinks($doc)) {
 *     if (strings.startsWith($l.url, "https://")) {
 *         io.printf("%d:%d %s\n", $l.line, $l.col, $l.url);
 *     }
 * }
 */
export func externalLinks(tree as Node) as list of ExternalLink {
    return linkScan($tree).external;
}
