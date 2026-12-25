# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# pdf_tags.inc.j - tagged PDF, PDF/UA-1 and PDF/A-2b (M31.24). Included
# (textual splice) into pdf.j; it declares no `use` of its own and relies on
# the includer's imports and helpers (Document, Page, fail, textString,
# escapeString, isStandardFont). Its exported names are pdf's.
#
# A tagged document carries its structure tree as two flat lists: the
# elements (`StructElem`), and their children in reading order
# (`StructKid`), each naming the element it belongs to and what it is:
# another element, a marked-content sequence of a page (`beginTag` ...
# `endTag` around the content, with its MCID), or a link annotation. `render`
# checks the lists against the pages and writes StructTreeRoot, the elements,
# the ParentTree, MarkInfo and the per-page StructParents and tab order.

/**
 * One element of a tagged document's structure tree (`structure`). Its
 * children are the `StructKid`s naming it.
 * @field tag {string} the standard structure type, one of `STRUCT_TAGS`
 *   (`"P"`, `"H1"`, `"Table"`, `"Link"`, ...)
 * @field alt {string} the alternative text (`/Alt`; "" for none); a `Link`'s
 *   is also its annotations' `/Contents`
 * @field id {string} the element's `/ID` ("" for none); PDF/UA needs a
 *   unique one on each `Note`
 * @field lang {string} the element's language, a BCP 47 tag ("" inherits the
 *   document's)
 * @field attrs {map of string to string} standard attributes: `Scope`
 *   (`Row`, `Column`, `Both`), `RowSpan` and `ColSpan` (1-1000) of a table
 *   cell, `ListNumbering` (`None`, `Disc`, `Circle`, `Square`, `Decimal`,
 *   `UpperRoman`, `LowerRoman`, `UpperAlpha`, `LowerAlpha`) of a list
 */
export def struct StructElem {
    tag as string,
    alt as string,
    id as string,
    lang as string,
    attrs as map of string to string
};

/**
 * One child of a structure element, in reading order. The list of them
 * (`structure`) gives each element its children in the order they appear.
 * @field elem {int} the index of the element it belongs to
 * @field kind {string} `"elem"` (another element), `"mcid"` (a
 *   marked-content sequence of a page) or `"annot"` (a link annotation)
 * @field ref {int} the child element's index (after `elem`'s in the list),
 *   the sequence's MCID, or the annotation's index in its page's `annots`
 * @field page {int} the 0-based page of an `"mcid"` or `"annot"` (0 for an
 *   `"elem"`)
 */
export def struct StructKid {
    elem as int,
    kind as string,
    ref as int,
    page as int
};

/**
 * The standard structure types (ISO 32000-1, 14.8.4) a `StructElem` may
 * have; a tagged document needs no role map.
 */
export def const STRUCT_TAGS as list of string init [
    "Document",
    "Part",
    "Art",
    "Sect",
    "Div",
    "BlockQuote",
    "Caption",
    "TOC",
    "TOCI",
    "Index",
    "NonStruct",
    "Private",
    "P",
    "H",
    "H1",
    "H2",
    "H3",
    "H4",
    "H5",
    "H6",
    "L",
    "LI",
    "Lbl",
    "LBody",
    "Table",
    "TR",
    "TH",
    "TD",
    "THead",
    "TBody",
    "TFoot",
    "Span",
    "Quote",
    "Note",
    "Reference",
    "BibEntry",
    "Code",
    "Link",
    "Annot",
    "Ruby",
    "RB",
    "RT",
    "RP",
    "Warichu",
    "WT",
    "WP",
    "Figure",
    "Formula",
    "Form"
];

# The attributes a StructElem may carry, and the pattern of their values.
def const STRUCT_ATTRS as map of string to string init {
    "Scope": '^(Row|Column|Both)$',
    "RowSpan": '^([1-9][0-9]{0,2}|1000)$',
    "ColSpan": '^([1-9][0-9]{0,2}|1000)$',
    "ListNumbering": '^(None|Disc|Circle|Square|Decimal|UpperRoman|LowerRoman|UpperAlpha|' +
        'LowerAlpha)$'
};

# A language tag as BCP 47 shapes it: letters, then subtags of letters and
# digits.
def const LANG_TAG as string init '^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$';

# The longest list of structure elements or children `structure` takes.
def const MAX_STRUCT as int init 4000000;

# The PDF/A parts and conformance levels `conformance` takes.
def const PDFA_LEVELS as list of string init ["", "2b"];

/**
 * Set the document's structure tree: its elements and their children in
 * reading order. A document with one is tagged: `render` writes the
 * StructTreeRoot, the elements, the ParentTree, `MarkInfo`, each page's
 * `StructParents` and tab order (`/Tabs /S`), and the viewer preference
 * `DisplayDocTitle`; its link annotations become objects of their own, each
 * tied to the element that claims it. `render` refuses a tree whose
 * marked-content ids or annotations do not match the pages (below).
 * @param doc {Document} the document
 * @param elems {list of StructElem} the elements
 * @param kids {list of StructKid} their children, in reading order
 * @return {Document} a copy with the structure set (replacing any before)
 * @throws {Error} kind "pdf" for a tag outside `STRUCT_TAGS`, an unknown
 *   attribute or value, a malformed language tag, a child naming an element
 *   out of range or not after its parent, an element with two parents, a kind
 *   other than "elem", "mcid" or "annot", a negative MCID, page or index, or
 *   an "annot" child of an element other than a `Link`
 * @throws {Error} kind "limit" for more than 4,000,000 elements or children
 */
export func structure(
    doc as Document,
    elems as list of StructElem,
    kids as list of StructKid) as Document {
    checkStructLists($elems, $kids);
    $doc.structure = $elems;
    $doc.structKids = $kids;
    return $doc;
}

/**
 * Set the document's natural language: the catalog's `/Lang`, which a
 * screen reader speaks the text in.
 * @param doc {Document} the document
 * @param lang {string} a BCP 47 language tag (`"en"`, `"de-AT"`), or "" for
 *   none
 * @return {Document} a copy with the language set
 * @throws {Error} kind "pdf" for a malformed tag
 */
export func setLang(doc as Document, lang as string) as Document {
    checkLang($lang, "setLang");
    $doc.lang = $lang;
    return $doc;
}

/**
 * Claim conformance to PDF/UA-1 (`ua`) and / or a PDF/A level (`a`: "2b",
 * or "" for none). `render` then writes the XMP metadata that identifies it
 * and refuses a document that breaks a requirement this writer can check:
 * PDF/UA needs a structure tree, a `Title`, a language and a unique ID on each
 * `Note`; both need every font embedded (a standard-14 font is refused, in a
 * running header or footer too) and a glyph for every character drawn. PDF/A
 * adds the sRGB output intent and the file identifier, and refuses a CMYK
 * image.
 * @param doc {Document} the document
 * @param ua {bool} claim PDF/UA-1
 * @param a {string} the PDF/A level: "2b", or ""
 * @return {Document} a copy with the claims set
 * @throws {Error} kind "pdf" for a PDF/A level other than "" or "2b"
 */
export func conformance(doc as Document, ua as bool, a as string) as Document {
    if (not lists.contains(PDFA_LEVELS, $a)) {
        fail("conformance: the PDF/A level must be \"\" or \"2b\", got \"" + $a + "\"");
    }
    $doc.pdfua = $ua;
    $doc.pdfa = $a;
    return $doc;
}

/**
 * Begin a marked-content sequence of structure type `tag` with the id
 * `mcid` (`/Tag <</MCID n>> BDC`), the content a structure element claims
 * with a `StructKid` of kind "mcid". End it with `endTag`. MCIDs on a page
 * run 0, 1, 2, ... (each once).
 * @param pg {Page} the page
 * @param tag {string} the structure type, one of `STRUCT_TAGS`
 * @param mcid {int} the marked-content id, unique on the page
 * @return {Page} the page with the sequence begun
 * @throws {Error} kind "pdf" for a tag outside `STRUCT_TAGS` or a negative
 *   MCID
 */
export func beginTag(pg as Page, tag as string, mcid as int) as Page {
    $pg.content = $pg.content + tagChunk($tag, $mcid);
    $pg.openTags = $pg.openTags + 1;
    return $pg;
}

/**
 * Begin an artifact (`/Artifact BMC`): content that is not part of the
 * document's structure (a rule, a background, a page number). End it with
 * `endTag`.
 * @param pg {Page} the page
 * @return {Page} the page with the artifact begun
 */
export func beginArtifact(pg as Page) as Page {
    $pg.content = $pg.content + ARTIFACT_CHUNK;
    $pg.openTags = $pg.openTags + 1;
    return $pg;
}

/**
 * End the marked-content sequence or artifact last begun (`EMC`).
 * @param pg {Page} the page
 * @return {Page} the page with the sequence ended
 * @throws {Error} kind "pdf" when no sequence or artifact is open
 */
export func endTag(pg as Page) as Page {
    checkEndTag($pg, "endTag");
    $pg.content = $pg.content + END_CHUNK;
    $pg.openTags = $pg.openTags - 1;
    return $pg;
}

# checkEndTag refuses an `EMC` with nothing open: the content stream would
# be malformed.
func checkEndTag(pg as Page, where as string) {
    if ($pg.openTags <= 0) {
        fail($where + ": no marked-content sequence or artifact is open");
    }
}

def const ARTIFACT_CHUNK as string init "/Artifact BMC\n";
def const END_CHUNK as string init "EMC\n";

# tagChunk is the content-stream fragment that begins a marked-content
# sequence: the tag is written unescaped, so it must be a standard type.
func tagChunk(tag as string, mcid as int) {
    if (not lists.contains(STRUCT_TAGS, $tag)) {
        fail("beginTag: '" + $tag + "' is not a standard structure type");
    }
    if ($mcid < 0) {
        fail("beginTag: the MCID must be >= 0, got {$mcid}");
    }
    return "/" + $tag + " <</MCID {$mcid}>> BDC\n";
}

func checkLang(lang as string, where as string) {
    if ($lang != "" and not regex.matches(LANG_TAG, $lang)) {
        fail($where + ": '" + $lang + "' is not a language tag (BCP 47, like en or de-AT)");
    }
}

# checkStructLists checks what `structure` can without the pages: the tags,
# attributes and languages, that every child names an element in range and
# that every element has at most one parent, which comes before it (so the
# tree has no cycle).
func checkStructLists(elems as list of StructElem, kids as list of StructKid) {
    if (len($elems) > MAX_STRUCT or len($kids) > MAX_STRUCT) {
        throw Error{
            kind: "limit",
            message: "pdf.structure: more than " + convert.toString(MAX_STRUCT) +
                " elements or children"
        };
    }
    def i as int init 0;
    for (def e in $elems) {
        if (not lists.contains(STRUCT_TAGS, $e.tag)) {
            fail("structure: element {$i} has the tag '" + $e.tag +
                "', not a standard structure type");
        }
        for (def k in $e.attrs) {
            if (not maps.has(STRUCT_ATTRS, $k)) {
                fail("structure: element {$i} has the unknown attribute '" + $k + "'");
            }
            if (not regex.matches(STRUCT_ATTRS[$k], $e.attrs[$k])) {
                fail("structure: element {$i} has " + $k + " '" + $e.attrs[$k] + "'");
            }
        }
        checkLang($e.lang, "structure");
        $i = $i + 1;
    }
    def hasParent as list of bool init [];
    for (def e in $elems) {
        $hasParent[] = false;
    }
    for (def k in $kids) {
        if ($k.elem < 0 or $k.elem >= len($elems)) {
            fail("structure: a child names element {$k.elem}, there are " +
                convert.toString(len($elems)));
        }
        match ($k.kind) {
            when "elem" {
                if ($k.ref <= $k.elem or $k.ref >= len($elems)) {
                    fail("structure: element {$k.elem} has child element {$k.ref}, which " +
                        "must come after it in the list");
                }
                if ($hasParent[$k.ref]) {
                    fail("structure: element {$k.ref} has two parents");
                }
                $hasParent[$k.ref] = true;
            }
            when "mcid", "annot" {
                if ($k.ref < 0 or $k.page < 0) {
                    fail("structure: element {$k.elem} has a " + $k.kind + " child with a " +
                        "negative page or number");
                }
                if ($k.kind == "annot" and $elems[$k.elem].tag != "Link") {
                    fail("structure: element {$k.elem} claims a link annotation, but is a '" +
                        $elems[$k.elem].tag + "', not a 'Link'");
                }
            }
            else {
                fail("structure: a child's kind must be \"elem\", \"mcid\" or \"annot\", got \"" +
                    $k.kind + "\"");
            }
        }
    }
}

# What render needs of a checked structure tree: each element's children (as
# indexes into Document.structKids) and parent (-1: under the root), the
# elements at the top, and per page the element each MCID and each
# annotation belongs to.
def struct TagPlan {
    kidsOf as list of list of int,
    parent as list of int,
    roots as list of int,
    mcids as list of list of int,
    annots as list of list of int
};

# MCID_CHUNK finds the beginning of a marked-content sequence tagChunk
# wrote, at the start of a line (a drawn string holds no raw line break).
def const MCID_CHUNK as string init '(?m)^/[A-Za-z0-9]+ <</MCID ([0-9]+)>> BDC$';

# pageMcids is the MCIDs a page's content begins, each once, as a list
# indexed by MCID holding -1 (none claimed yet): they must run 0, 1, 2, ...
func pageMcids(pg as Page, p as int) as list of int {
    def out as list of int init [];
    def seen as map of int to bool init {};
    for (def m in regex.findAll(MCID_CHUNK, $pg.content)) {
        def at as int init strings.indexOf($m.text, "<</MCID ") + 8;
        def id as int init convert.toInt($m.text[$at..strings.indexOf($m.text, ">>")]);
        if (maps.has($seen, $id)) {
            fail("render: page {$p + 1} begins MCID {$id} twice");
        }
        $seen[$id] = true;
    }
    for (def k in 0..len($seen)) {
        if (not maps.has($seen, $k)) {
            fail("render: the MCIDs of page {$p + 1} must run 0 to " +
                convert.toString(len($seen) - 1) + "; {$k} is missing");
        }
        $out[] = -1;
    }
    return $out;
}

# tagPlan checks the structure tree against the pages (every MCID a page
# begins claimed by exactly one element and no other, every annotation
# claimed by exactly one element) and plans what render writes.
func tagPlan(doc as Document) as TagPlan {
    checkStructLists($doc.structure, $doc.structKids);
    def n as int init len($doc.structure);
    def plan as TagPlan init TagPlan{kidsOf: [], parent: [], roots: [], mcids: [], annots: []};
    for (def i in 0..$n) {
        $plan.kidsOf[] = [];
        $plan.parent[] = -1;
    }
    def p as int init 0;
    for (def pg in $doc.pages) {
        $plan.mcids[] = pageMcids($pg, $p);
        def owners as list of int init [];
        for (def a in $pg.annots) {
            $owners[] = -1;
        }
        $plan.annots[] = $owners;
        $p = $p + 1;
    }
    def at as int init 0;
    for (def k in $doc.structKids) {
        if ($k.kind == "elem") {
            $plan.parent[$k.ref] = $k.elem;
        } else {
            if ($k.page >= len($doc.pages)) {
                fail("render: element {$k.elem} claims " + $k.kind + " {$k.ref} of page " +
                    "{$k.page + 1}, the document has " + convert.toString(len($doc.pages)) +
                    " pages");
            }
            if ($k.kind == "mcid") {
                if ($k.ref >= len($plan.mcids[$k.page])) {
                    fail("render: element {$k.elem} claims MCID {$k.ref} of page " +
                        "{$k.page + 1}, which the page does not begin");
                }
                if ($plan.mcids[$k.page][$k.ref] >= 0) {
                    fail("render: MCID {$k.ref} of page {$k.page + 1} is claimed twice");
                }
                $plan.mcids[$k.page][$k.ref] = $k.elem;
            } else {
                if ($k.ref >= len($plan.annots[$k.page])) {
                    fail("render: element {$k.elem} claims annotation {$k.ref} of page " +
                        "{$k.page + 1}, which has " +
                        convert.toString(len($plan.annots[$k.page])));
                }
                if ($plan.annots[$k.page][$k.ref] >= 0) {
                    fail("render: annotation {$k.ref} of page {$k.page + 1} is claimed twice");
                }
                $plan.annots[$k.page][$k.ref] = $k.elem;
            }
        }
        $plan.kidsOf[$k.elem][] = $at;
        $at = $at + 1;
    }
    $p = 0;
    for (def ms in $plan.mcids) {
        def m as int init 0;
        for (def owner in $ms) {
            if ($owner < 0) {
                fail("render: no element claims MCID {$m} of page {$p + 1}");
            }
            $m = $m + 1;
        }
        def a as int init 0;
        for (def owner in $plan.annots[$p]) {
            if ($owner < 0) {
                fail("render: no element claims link annotation {$a} of page {$p + 1}; " +
                    "in a tagged document every link belongs to a Link element");
            }
            $a = $a + 1;
        }
        $p = $p + 1;
    }
    for (def i in 0..$n) {
        if ($plan.parent[$i] < 0) {
            $plan.roots[] = $i;
        }
    }
    return $plan;
}

# structAttrs is an element's attribute objects (`/A`): the table attributes
# and the list attributes, each under its owner ("" for none).
func structAttrs(e as StructElem) as string {
    def table as list of string init [];
    def lst as list of string init [];
    for (def k in lists.sort(maps.keys($e.attrs))) {
        def v as string init $e.attrs[$k];
        def tok as string init "/" + $v;
        if ($k == "RowSpan" or $k == "ColSpan") {
            $tok = $v;
        }
        if ($k == "ListNumbering") {
            $lst[] = "/" + $k + " " + $tok;
        } else {
            $table[] = "/" + $k + " " + $tok;
        }
    }
    def dicts as list of string init [];
    if (len($table) > 0) {
        $dicts[] = "<< /O /Table " + strings.join($table, " ") + " >>";
    }
    if (len($lst) > 0) {
        $dicts[] = "<< /O /List " + strings.join($lst, " ") + " >>";
    }
    if (len($dicts) == 0) {
        return "";
    }
    if (len($dicts) == 1) {
        return " /A " + $dicts[0];
    }
    return " /A [" + strings.join($dicts, " ") + "]";
}

# structElemObj is the body of one element's object.
func structElemObj(
    doc as Document,
    plan as TagPlan,
    i as int,
    elemNum as list of int,
    rootNum as int,
    pageNum as list of int,
    annotNum as list of list of int) as string {
    def e as StructElem init $doc.structure[$i];
    def parentRef as int init $rootNum;
    if ($plan.parent[$i] >= 0) {
        $parentRef = $elemNum[$plan.parent[$i]];
    }
    def kids as list of string init [];
    for (def ki in $plan.kidsOf[$i]) {
        def k as StructKid init $doc.structKids[$ki];
        match ($k.kind) {
            when "elem" { $kids[] = "{$elemNum[$k.ref]} 0 R"; }
            when "mcid" { $kids[] = "<< /Type /MCR /Pg {$pageNum[$k.page]} 0 R /MCID {$k.ref} >>"; }
            else {
                $kids[] = "<< /Type /OBJR /Pg {$pageNum[$k.page]} 0 R /Obj " +
                    "{$annotNum[$k.page][$k.ref]} 0 R >>";
            }
        }
    }
    def extra as string init "";
    if ($e.alt != "") {
        $extra = $extra + " /Alt " + textString($e.alt);
    }
    if ($e.id != "") {
        $extra = $extra + " /ID " + textString($e.id);
    }
    if ($e.lang != "") {
        $extra = $extra + " /Lang " + textString($e.lang);
    }
    return "<< /Type /StructElem /S /" + $e.tag + " /P {$parentRef} 0 R /K [" +
        strings.join($kids, " ") + "]" + $extra + structAttrs($e) + " >>";
}

# parentTreeObj is the ParentTree number tree, one leaf: key p (a page's
# StructParents) maps to the elements of its MCIDs in order, and each
# annotation's StructParent key to its element.
func parentTreeObj(plan as TagPlan, elemNum as list of int) as string {
    def nums as list of string init [];
    def p as int init 0;
    for (def ms in $plan.mcids) {
        def refs as list of string init [];
        for (def owner in $ms) {
            $refs[] = "{$elemNum[$owner]} 0 R";
        }
        $nums[] = "{$p} [" + strings.join($refs, " ") + "]";
        $p = $p + 1;
    }
    def key as int init len($plan.mcids);
    for (def owners in $plan.annots) {
        for (def owner in $owners) {
            $nums[] = "{$key} {$elemNum[$owner]} 0 R";
            $key = $key + 1;
        }
    }
    return "<< /Nums [" + strings.join($nums, " ") + "] >>";
}

# --- PDF/UA and PDF/A ---

# checkClaims refuses a document that breaks a requirement of what it claims
# that render can check: PDF/UA needs structure, a title, a language and IDs on
# its notes; both need every font embedded and holding each character; PDF/A
# has no CMYK image (its output intent is sRGB).
func checkClaims(doc as Document) {
    if (not $doc.pdfua and $doc.pdfa == "") {
        return;
    }
    if (not lists.contains(PDFA_LEVELS, $doc.pdfa)) {
        fail("render: the PDF/A level must be \"\" or \"2b\", got \"" + $doc.pdfa + "\"");
    }
    def claim as string init "PDF/A-2b";
    if ($doc.pdfua) {
        $claim = "PDF/UA-1";
        if (len($doc.structure) == 0) {
            fail("render: PDF/UA-1 needs a structure tree (pdf.structure)");
        }
        if (not maps.has($doc.info, "Title") or $doc.info["Title"] == "") {
            fail("render: PDF/UA-1 needs a Title (pdf.info)");
        }
        if ($doc.lang == "") {
            fail("render: PDF/UA-1 needs the document's language (pdf.setLang)");
        }
        checkNoteIds($doc.structure);
    }
    def p as int init 1;
    for (def pg in $doc.pages) {
        for (def f in $pg.fonts) {
            fail("render: " + $claim + " needs every font embedded; page {$p} draws in the " +
                "standard-14 font " + $f + " (draw with an embedded font, loadFont)");
        }
        for (def gu in $pg.glyphUses) {
            if ($gu.gid == 0) {
                fail("render: " + $claim + " needs a glyph for every character; page {$p} draws " +
                    codepointName($gu.cp) + ", which the font '" + $gu.font + "' does not have");
            }
        }
        $p = $p + 1;
    }
    if ($doc.pdfa != "") {
        for (def img in $doc.images) {
            if ($img.colorSpace == "/DeviceCMYK") {
                fail("render: PDF/A-2b with the sRGB output intent takes no CMYK image; '" +
                    $img.name + "' is CMYK");
            }
        }
    }
}

# checkNoteIds refuses a Note without an ID, or with one another element has.
func checkNoteIds(elems as list of StructElem) {
    def uses as map of string to int init {};
    for (def e in $elems) {
        if ($e.id != "") {
            $uses[$e.id] = maps.get($uses, $e.id, 0) + 1;
        }
    }
    def i as int init 0;
    for (def e in $elems) {
        if ($e.tag == "Note" and maps.get($uses, $e.id, 0) != 1) {
            fail("render: PDF/UA-1 needs a unique id on each Note; element {$i} has '" +
                $e.id + "'");
        }
        $i = $i + 1;
    }
}

# xmlText escapes text for the XMP packet; a character XML 1.0 cannot hold
# is refused.
func xmlText(s as string, key as string) as string {
    if (regex.matches('[\x00-\x08\x0b\x0c\x0e-\x1f\x{fffe}\x{ffff}]', $s)) {
        fail("render: the " + $key + " holds a character XML cannot carry, which the XMP " +
            "metadata a conformance claim needs must");
    }
    def out as string init strings.replace($s, "&", "&amp;");
    $out = strings.replace($out, "<", "&lt;");
    $out = strings.replace($out, ">", "&gt;");
    return strings.replace($out, "\"", "&quot;");
}

# xmpDate is a PDF date (D:YYYYMMDDHHmmSS+HH'mm', the trailing fields
# optional) as an XMP date; a malformed one is refused, since PDF/A needs
# the two to agree.
func xmpDate(d as string, key as string) as string {
    def m as string init '^D:([0-9]{4})([0-9]{2})?([0-9]{2})?([0-9]{2})?([0-9]{2})?([0-9]{2})?' +
        '(Z|[+-][0-9]{2}' + "'" + '[0-9]{2}' + "'" + '?|[+-][0-9]{2})?$';
    if (not regex.matches($m, $d)) {
        fail("render: the " + $key + " '" + $d + "' is not a PDF date (D:YYYYMMDDHHmmSS+HH'mm')");
    }
    def out as string init $d[2..6];
    def rest as string init $d[6..];
    def seps as list of string init ["-", "-", "T", ":", ":"];
    def i as int init 0;
    while (len($rest) >= 2 and regex.matches('^[0-9]{2}', $rest) and $i < len($seps)) {
        $out = $out + $seps[$i] + $rest[..2];
        $rest = $rest[2..];
        $i = $i + 1;
    }
    if ($i == 3) {
        # An hour needs its minutes in XMP.
        $out = $out + ":00";
    }
    if ($rest == "Z") {
        return $out + "Z";
    }
    if ($rest != "" and $i >= 3) {
        def tz as string init strings.replace($rest, "'", "");
        if (len($tz) == 3) {
            $tz = $tz + "00";
        }
        return $out + $tz[..3] + ":" + $tz[3..5];
    }
    return $out;
}

# xmpPacket is the XMP metadata a conformance claim writes: the Info
# dictionary's values (each the same as in Info, as PDF/A requires), the
# PDF/A identification, and the PDF/UA one (with its extension schema, which
# PDF/A needs to accept a property outside its predefined schemas).
func xmpPacket(doc as Document) as string {
    def props as list of string init [];
    def info as map of string to string init $doc.info;
    if (maps.has($info, "Title")) {
        $props[] = "<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">" +
            xmlText($info["Title"], "Title") + "</rdf:li></rdf:Alt></dc:title>";
    }
    if (maps.has($info, "Author")) {
        $props[] = "<dc:creator><rdf:Seq><rdf:li>" + xmlText($info["Author"], "Author") +
            "</rdf:li></rdf:Seq></dc:creator>";
    }
    if (maps.has($info, "Subject")) {
        $props[] = "<dc:description><rdf:Alt><rdf:li xml:lang=\"x-default\">" +
            xmlText($info["Subject"], "Subject") + "</rdf:li></rdf:Alt></dc:description>";
    }
    if (maps.has($info, "Keywords")) {
        $props[] = "<pdf:Keywords>" + xmlText($info["Keywords"], "Keywords") + "</pdf:Keywords>";
    }
    if (maps.has($info, "Producer")) {
        $props[] = "<pdf:Producer>" + xmlText($info["Producer"], "Producer") + "</pdf:Producer>";
    }
    if (maps.has($info, "Creator")) {
        $props[] = "<xmp:CreatorTool>" + xmlText($info["Creator"], "Creator") +
            "</xmp:CreatorTool>";
    }
    if (maps.has($info, "CreationDate")) {
        $props[] = "<xmp:CreateDate>" + xmpDate($info["CreationDate"], "CreationDate") +
            "</xmp:CreateDate>";
    }
    if (maps.has($info, "ModDate")) {
        $props[] = "<xmp:ModifyDate>" + xmpDate($info["ModDate"], "ModDate") +
            "</xmp:ModifyDate>";
    }
    if ($doc.pdfa == "2b") {
        $props[] = "<pdfaid:part>2</pdfaid:part><pdfaid:conformance>B</pdfaid:conformance>";
    }
    if ($doc.pdfua) {
        $props[] = "<pdfuaid:part>1</pdfuaid:part>";
    }
    def ns as string init "";
    if ($doc.pdfa != "") {
        $ns = " xmlns:pdfaid=\"http://www.aiim.org/pdfa/ns/id/\"";
    }
    if ($doc.pdfua) {
        $ns = $ns + " xmlns:pdfuaid=\"http://www.aiim.org/pdfua/ns/id/\"";
    }
    def ext as string init "";
    if ($doc.pdfua and $doc.pdfa != "") {
        $ext = "<rdf:Description rdf:about=\"\"" +
            " xmlns:pdfaExtension=\"http://www.aiim.org/pdfa/ns/extension/\"" +
            " xmlns:pdfaSchema=\"http://www.aiim.org/pdfa/ns/schema#\"" +
            " xmlns:pdfaProperty=\"http://www.aiim.org/pdfa/ns/property#\">\n" +
            "<pdfaExtension:schemas><rdf:Bag><rdf:li rdf:parseType=\"Resource\">" +
            "<pdfaSchema:namespaceURI>http://www.aiim.org/pdfua/ns/id/</pdfaSchema:namespaceURI>" +
            "<pdfaSchema:prefix>pdfuaid</pdfaSchema:prefix>" +
            "<pdfaSchema:schema>PDF/UA identification schema</pdfaSchema:schema>" +
            "<pdfaSchema:property><rdf:Seq><rdf:li rdf:parseType=\"Resource\">" +
            "<pdfaProperty:category>internal</pdfaProperty:category>" +
            "<pdfaProperty:description>PDF/UA version identifier</pdfaProperty:description>" +
            "<pdfaProperty:name>part</pdfaProperty:name>" +
            "<pdfaProperty:valueType>Integer</pdfaProperty:valueType>" +
            "</rdf:li></rdf:Seq></pdfaSchema:property>" +
            "</rdf:li></rdf:Bag></pdfaExtension:schemas>\n</rdf:Description>\n";
    }
    return "<?xpacket begin=\"" + convert.fromCodepoint(0xFEFF) +
        "\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" +
        "<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n" +
        "<rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n" +
        "<rdf:Description rdf:about=\"\"" +
        " xmlns:dc=\"http://purl.org/dc/elements/1.1/\"" +
        " xmlns:pdf=\"http://ns.adobe.com/pdf/1.3/\"" +
        " xmlns:xmp=\"http://ns.adobe.com/xap/1.0/\"" + $ns + ">\n" +
        strings.join($props, "\n") + "\n</rdf:Description>\n" + $ext +
        "</rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>";
}

# outputIntent is the catalog's sRGB output intent for PDF/A, its profile in
# object `iccNum`.
func outputIntent(iccNum as int) as string {
    return " /OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1" +
        " /OutputConditionIdentifier (sRGB IEC61966-2.1) /RegistryName (http://www.color.org)" +
        " /Info (sRGB IEC61966-2.1) /DestOutputProfile {$iccNum} 0 R >>]";
}
