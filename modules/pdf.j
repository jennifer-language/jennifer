# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# A hand-rolled PDF writer: its render and PNG-decode functions legitimately run
# past the L201 statement-count limit. Every other lint check stays active.
# lint-disable-file: L201

/**
 * Generate PDF documents - text, lines, rectangles - the way `html` /
 * `label` generate their formats. Build a `Document` of `Page`s with
 * value-semantic builders, then `render()` writes the PDF object / xref structure
 * by hand (no stdlib PDF) as `bytes`. Content streams are FlateDecode-compressed
 * via `compress`. Two font paths: the standard-14 Type1 fonts (Helvetica / Times
 * / Courier families + Symbol / ZapfDingbats) via `text`, and **embedded
 * TrueType fonts** via `loadFont` / `addFont` / `textUnicode` - a Type0 /
 * CIDFontType2 composite (Identity-H) with an embedded `FontFile2` and a
 * ToUnicode map, so any script the font covers (accented Latin, Greek, Cyrillic,
 * CJK, ...) renders and stays selectable. Raster images embed as image XObjects
 * via `loadImage` / `addImage` / `drawImage` - PNG (greyscale / RGB / palette,
 * plus 8-bit alpha as a soft mask), JPEG (DCTDecode), and anything else the
 * `images` library decodes (interlaced or tRNS PNG, 16-bit alpha, GIF); `imageFrom`
 * embeds an `images.Image` directly. Text layout -
 * `measureText` width measurement (standard-14 AFM metrics + embedded-font
 * advances), `wrapText` word-wrap, and `textBlock` wrapped / aligned paragraphs
 * (left / right / center / justify) - flows text into a column. Links open a
 * URI (`link`) or jump to a named destination (`goTo`, `destinations`). A
 * document can be tagged (`structure`, `beginTag` / `endTag`) and claim
 * PDF/UA-1 and PDF/A-2b (`conformance`). Object numbers are assigned
 * dynamically. Pure Jennifer (over the `font` module and the `images`
 * library); both binaries.
 *
 * Coordinates are in PDF points (1/72 inch), origin bottom-left, y upward.
 * Common page sizes: US Letter 612 x 792, A4 595 x 842. Colours are 0-255 RGB.
 * @module pdf
 * @note Points, origin bottom-left; `text` takes the standard-14 fonts, other
 *   scripts `loadFont` + `textUnicode`.
 * @example
 * import "pdf.j" as pdf;
 * def p as pdf.Page init pdf.page(612, 792);
 * $p = pdf.text($p, 72, 720, "Helvetica", 24, "Hello, PDF");
 * def doc as pdf.Document init pdf.addPage(pdf.document(), $p);
 * def out as bytes init pdf.render($doc);   # write to a file with fs.writeBytes
 */
use strings;
use lists;
use maps;
use convert;
use compress;
use binary;
use math;
use time;
use encoding;
use regex;
use images;
use meta;
use hash;
import "./font.j" as font;
include "./pdf_afm.inc.j";
include "./pdf_tags.inc.j";
include "./pdf_srgb.inc.j";

/**
 * A loaded, embeddable font: a resource name (referenced in `textUnicode`) and
 * the parsed `font.Font`. Register it in a document with `addFont`.
 * @field name {string} the resource name (e.g. "Body")
 * @field f {font.Font} the parsed font
 */
export def struct LoadedFont {
    name as string,
    f as font.Font
};

/**
 * A record of one glyph used by embedded text: which font, its glyph id, and the
 * Unicode codepoint it came from - collected so `render` can build the font's
 * width array and ToUnicode map.
 * @field font {string} the font resource name
 * @field gid {int} the glyph id
 * @field cp {int} the source Unicode codepoint
 */
export def struct GlyphUse {
    font as string,
    gid as int,
    cp as int
};

/**
 * A loaded raster image (from `loadImage`), ready to embed as a PDF image
 * XObject and draw with `drawImage`. Register it in a document with `addImage`.
 * @field name {string} the resource name (referenced in `drawImage`)
 * @field width {int} the pixel width
 * @field height {int} the pixel height
 * @field bits {int} bits per colour component
 * @field colorSpace {string} the PDF colour-space token (e.g. "/DeviceRGB")
 * @field filter {string} the stream filter ("DCTDecode" for JPEG, "FlateDecode" for PNG)
 * @field predictor {int} 15 when the FlateDecode stream carries PNG predictors, else 0
 * @field colors {int} colour components per pixel (for the predictor DecodeParms)
 * @field decode {string} an optional /Decode array token (Adobe CMYK JPEG), else ""
 * @field data {bytes} the image stream bytes
 * @field smask {bytes} the soft-mask (alpha) stream, empty when opaque
 * @field hasSmask {bool} whether the image carries an alpha soft mask
 */
export def struct Image {
    name as string,
    width as int,
    height as int,
    bits as int,
    colorSpace as string,
    filter as string,
    predictor as int,
    colors as int,
    decode as string,
    data as bytes,
    smask as bytes,
    hasSmask as bool
};

/**
 * One outline (bookmark) entry: a title that jumps to a position on a page, plus
 * the heading level that nests it under the outline tree. Built with `bookmark`.
 * @field title {string} the bookmark label
 * @field page {int} the 0-based page index the bookmark points at
 * @field y {int} the destination y coordinate in PDF points (origin bottom-left)
 * @field level {int} the nesting level (1 = top; a level-2 entry nests under the last level-1)
 */
export def struct OutlineEntry {
    title as string,
    page as int,
    y as int,
    level as int
};

/**
 * A running header or footer, drawn on every page at render time. Its three text
 * slots are left- / centre- / right-aligned (alignment measured with the font's
 * own metrics), and each may contain the placeholders `%page%` (the 1-based page
 * number) and `%pages%` (the total page count), filled in per page - so a footer
 * `"sample.pdf"` / `""` / `"%page%/%pages%"` reads `sample.pdf ... 13/108`. The
 * placeholders are percent-delimited (not braces) so they do not collide with
 * Jennifer's own `{expr}` string interpolation. `margin` is the distance from the
 * page edge to the text on every side. With `border` on, a thin rule is drawn under
 * a header / over a footer.
 * @field left {string} left-aligned slot (may use %page% / %pages%)
 * @field center {string} centre-aligned slot
 * @field right {string} right-aligned slot
 * @field font {string} a standard-14 font name, or the resource name of an
 *   embedded font registered on the document (`addFont`), which a document
 *   claiming PDF/UA or PDF/A needs
 * @field size {int} the point size
 * @field margin {int} distance from the page edge, in points
 * @field border {bool} draw a separating rule
 * @field red {int} text / rule colour red 0-255
 * @field green {int} text / rule colour green 0-255
 * @field blue {int} text / rule colour blue 0-255
 * @field leftUri {string} if set, makes the left slot a link to this URI ("" = none)
 * @field centerUri {string} if set, makes the centre slot a link to this URI ("" = none)
 * @field rightUri {string} if set, makes the right slot a link to this URI ("" = none)
 */
export def struct PageLabel {
    left as string,
    center as string,
    right as string,
    font as string,
    size as int,
    margin as int,
    border as bool,
    red as int,
    green as int,
    blue as int,
    leftUri as string,
    centerUri as string,
    rightUri as string
};

/**
 * A PDF document: an ordered list of pages, the document metadata (the PDF Info
 * dictionary, keyed by PDF key name - "Title", "Author", ...), any embedded
 * fonts registered with `addFont`, any outline (bookmark) entries, and an optional
 * running header / footer drawn on every page at render time.
 * @field pages {list of Page} the document's pages
 * @field info {map of string to string} the Info-dictionary metadata
 * @field embedded {list of LoadedFont} the embedded fonts
 * @field images {list of Image} the embedded raster images
 * @field outline {list of OutlineEntry} the outline / bookmark entries, in document order
 * @field header {PageLabel} the running header (drawn when headerOn)
 * @field footer {PageLabel} the running footer (drawn when footerOn)
 * @field headerOn {bool} whether a header has been set
 * @field footerOn {bool} whether a footer has been set
 * @field dests {list of NamedDest} the named destinations a `GoTo` link
 *   jumps to, added with `destinations`
 * @field structure {list of StructElem} the structure tree's elements (set
 *   with `structure`; empty: an untagged document)
 * @field structKids {list of StructKid} the elements' children, in reading
 *   order
 * @field lang {string} the document's language, a BCP 47 tag ("" for none;
 *   `setLang`)
 * @field pdfua {bool} whether the document claims PDF/UA-1 (`conformance`)
 * @field pdfa {string} the PDF/A level it claims: "2b", or "" for none
 *   (`conformance`)
 */
export def struct Document {
    pages as list of Page,
    info as map of string to string,
    embedded as list of LoadedFont,
    images as list of Image,
    outline as list of OutlineEntry,
    header as PageLabel,
    footer as PageLabel,
    headerOn as bool,
    footerOn as bool,
    dests as list of NamedDest,
    structure as list of StructElem,
    structKids as list of StructKid,
    lang as string,
    pdfua as bool,
    pdfa as string
};

/**
 * A named destination: a position on a page that an internal link (`goTo`)
 * jumps to by name, and a viewer opens for `file.pdf#name`. Added with
 * `destinations`.
 * @field name {string} the destination's name (any text, 1-32767 bytes of
 *   UTF-8)
 * @field page {int} the 0-based page index
 * @field y {int} the y coordinate brought to the top of the view, in PDF
 *   points (origin bottom-left)
 */
export def struct NamedDest {
    name as string,
    page as int,
    y as int
};

# The longest destination name, in bytes of UTF-8: the longest string a PDF
# reader has to accept (ISO 32000-1, Annex C).
def const MAX_DEST_NAME as int init 32767;

/**
 * A link annotation: a clickable rectangle on a page that opens a URI or, with
 * `dest` set, jumps to a named destination of the document. The rect is given
 * in PDF points by its lower-left corner and its size; the border is drawn
 * invisibly, so only the underlying text (or graphic) shows.
 * @field x {int} lower-left x of the clickable rectangle
 * @field y {int} lower-left y of the clickable rectangle
 * @field width {int} rectangle width in points
 * @field height {int} rectangle height in points
 * @field uri {string} the URI the link opens ("" with `dest` set)
 * @field dest {string} the named destination the link jumps to ("" = a URI
 *   link)
 */
export def struct LinkAnnot {
    x as int,
    y as int,
    width as int,
    height as int,
    uri as string,
    dest as string
};

/**
 * A single page: its size (points), its accumulated content-stream operators, and
 * its link annotations.
 * @field width {int} the page width in points
 * @field height {int} the page height in points
 * @field content {string} the content-stream operators built so far
 * @field fonts {list of string} the distinct standard-14 fonts referenced on this page
 * @field glyphUses {list of GlyphUse} embedded-font glyphs drawn on this page
 * @field glyphSeen {map of string to bool} the font and glyph id pairs in
 *   `glyphUses`, kept by the drawing functions so a `Glyphs` op records each
 *   glyph once without rebuilding the set
 * @field annots {list of LinkAnnot} the page's link annotations
 * @field openTags {int} the marked-content sequences and artifacts begun and
 *   not yet ended; `endTag` refuses to end one more than were begun, and
 *   `render` a page that leaves any open
 * @field images {map of string to bool} the resource names of the images drawn
 *   on this page, which `render` lists as its resources
 */
export def struct Page {
    width as int,
    height as int,
    content as string,
    fonts as list of string,
    glyphUses as list of GlyphUse,
    glyphSeen as map of string to bool,
    annots as list of LinkAnnot,
    openTags as int,
    images as map of string to bool init {}
};

/**
 * One drawing operation for the batch `draw`, mirroring the per-op functions:
 * `Text` (a standard-font string, like `text`), `TextUnicode` (an embedded-font
 * string, like `textUnicode`), `Line`, `Rect` (stroked or filled), `Color` (sets
 * the stroke + fill colour for subsequent ops), `Image` (draws a loaded image,
 * like `drawImage`), `Link` (a URI rectangle, like `link`), `GoTo` (a
 * rectangle jumping to a named destination, like `goTo`), `BeginTag`,
 * `BeginArtifact` and `EndTag` (marked content, like `beginTag`,
 * `beginArtifact` and `endTag`) and `Glyphs`
 * (glyph ids already mapped in an embedded font, like `textGlyphs`). Build a list of
 * these and apply them in order with `draw`, which builds the content stream
 * once instead of once per op - so drawing N elements is O(N) rather than
 * O(N^2).
 */
export def enum DrawOp {
    Text{x as int, y as int, font as string, size as int, str as string},
    TextUnicode{x as int, y as int, lf as LoadedFont, size as int, str as string},
    Glyphs{
        x as int,
        y as int,
        font as string,
        size as int,
        gids as list of int,
        cps as list of int
    },
    Line{fromX as int, fromY as int, toX as int, toY as int},
    Rect{x as int, y as int, width as int, height as int, filled as bool},
    Color{red as int, green as int, blue as int},
    Image{img as Image, x as int, y as int, width as int, height as int},
    Link{x as int, y as int, width as int, height as int, uri as string},
    GoTo{x as int, y as int, width as int, height as int, dest as string},
    BeginTag{tag as string, mcid as int},
    BeginArtifact,
    EndTag
};

# GlyphRun is the shared result of laying out a unicode string: the hex glyph ids
# for the content stream, and the per-glyph GlyphUse records for font subsetting.
def struct GlyphRun {
    hex as string,
    uses as list of GlyphUse
};

# fail throws a "pdf" error, naming its source once: `pdf.fn: ...` when the
# message starts with the function's name, `pdf: ...` otherwise.
func fail(msg as string) {
    def at as int init strings.indexOf($msg, ": ");
    if ($at > 0 and not strings.contains($msg[..$at], " ")) {
        throw Error{kind: "pdf", message: "pdf." + $msg};
    }
    throw Error{kind: "pdf", message: "pdf: " + $msg};
}

# checkWidth rejects a wrap / fold width that is not positive: no line fits a
# box of zero or negative width, so the result would be one fragment per word or
# character rather than a layout.
func checkWidth(fn as string, maxWidth as int) {
    if ($maxWidth <= 0) {
        fail($fn + ": width must be > 0, got {$maxWidth}");
    }
}

# winAnsi transcodes text for a standard-14 font (windows-1252, the fonts'
# /WinAnsiEncoding). A character the encoding lacks is the caller's input, so it
# throws the module's kind "pdf" naming the first such character, not the raw
# "runtime" of encoding.encode; any other kind passes through unchanged.
func winAnsi(s as string) {
    def raw as bytes;
    try {
        $raw = encoding.encode("windows-1252", $s);
    } catch (e) {
        if ($e.kind != "runtime") {
            throw $e;
        }
        fail(winAnsiMiss($s));
    }
    return $raw;
}

# codepointName writes a code point as U+XXXX.
func codepointName(cp as int) {
    def b as bytes;
    $b[] = ($cp >> 16) & 0xff;
    $b[] = ($cp >> 8) & 0xff;
    $b[] = $cp & 0xff;
    def digits as string init strings.upper(encoding.toText("hex", $b));
    while (len($digits) > 4 and strings.startsWith($digits, "0")) {
        $digits = $digits[1..];
    }
    return "U+" + $digits;
}

# winAnsiMiss is the message for text that does not encode: the first character
# windows-1252 lacks, as U+XXXX, and the two ways out.
func winAnsiMiss(s as string) {
    for (def ch in strings.chars($s)) {
        try {
            encoding.encode("windows-1252", $ch);
        } catch (e) {
            def cp as int init convert.toCodepoint($ch);
            return "character " + codepointName($cp) +
                " is outside WinAnsi, which the standard-14 " +
                "fonts encode (use toWinAnsi or an embedded font)";
        }
    }
    return "text is outside WinAnsi, which the standard-14 fonts encode";
}

# throwPdfImage re-raises an image-parse failure with the module's own kind "pdf"
# (the documented contract). parseJpeg / parsePng walk attacker-shaped bytes, so a
# truncated segment or an oversized declared dimension surfaces from deep in the
# reader as kind "runtime" (an index-out-of-bounds or an integer overflow); a
# kind "pdf" error (from fail) is already correct and passes through unchanged.
# So do the generic kinds: a reached cap (images.decode's pixel cap is "limit"),
# a timeout, a closed source or a cancelled task mean the same here as anywhere,
# and a caller dispatching on them must still see them.
func throwPdfImage(e as Error, name as string) {
    if (lists.contains(["pdf", "limit", "timeout", "closed", "cancelled"], $e.kind)) {
        throw $e;
    }
    throw Error{
        kind: "pdf",
        message: "loadImage: '" + $name + "' is a malformed image: " + $e.message
    };
}

# checkName validates a font / image resource name: a letter, then letters or
# digits (the documented contract). Resource names are written into the PDF
# content stream and the /Font / /XObject resource dictionaries UNESCAPED, so
# this is the injection guard - an unchecked name like `X>> /OpenAction <<...`
# would otherwise break out of the dictionary and inject PDF structure.
func checkName(name as string, what as string) {
    if (not regex.matches('^[A-Za-z][A-Za-z0-9]*$', $name)) {
        fail($what + " name must be a letter then letters/digits (e.g. \"Body\"), got: " + $name);
    }
}

# STANDARD_FONTS is the set of the 14 base fonts every PDF viewer provides.
def const STANDARD_FONTS as map of string to bool init {
    "Helvetica": true,
    "Helvetica-Oblique": true,
    "Helvetica-Bold": true,
    "Helvetica-BoldOblique": true,
    "Times-Roman": true,
    "Times-Bold": true,
    "Times-Italic": true,
    "Times-BoldItalic": true,
    "Courier": true,
    "Courier-Bold": true,
    "Courier-Oblique": true,
    "Courier-BoldOblique": true,
    "Symbol": true,
    "ZapfDingbats": true
};

# isStandardFont reports whether a name is one of the 14 base fonts: one lookup
# in STANDARD_FONTS, as this is the hot path of every text draw and measurement.
func isStandardFont(font as string) {
    return maps.has(STANDARD_FONTS, $font);
}

# --- builders (exported) ----------------------------------------------------

/**
 * An empty document. The `Producer` metadata defaults to "Jennifer pdf";
 * everything else is unset (no `CreationDate` is stamped, so output stays
 * deterministic - set one explicitly with `info` + `pdfDate` if you want it).
 * @return {Document} the document
 */
export func document() as Document {
    def meta as map of string to string init {"Producer": "Jennifer pdf"};
    def noFonts as list of LoadedFont init [];
    def noImages as list of Image init [];
    def noOutline as list of OutlineEntry init [];
    def noDests as list of NamedDest init [];
    def blank as PageLabel init pageLabel();
    return Document{
        pages: [],
        info: $meta,
        embedded: $noFonts,
        images: $noImages,
        outline: $noOutline,
        header: $blank,
        footer: $blank,
        headerOn: false,
        footerOn: false,
        dests: $noDests,
        structure: [],
        structKids: [],
        lang: "",
        pdfua: false,
        pdfa: ""
    };
}

/**
 * A blank page label (empty slots, Helvetica 9pt, 36-point margin, no border,
 * black). Copy it and set slots / options, then attach with `setHeader` /
 * `setFooter`.
 * @return {PageLabel} the default label
 */
export func pageLabel() as PageLabel {
    return PageLabel{
        left: "",
        center: "",
        right: "",
        font: "Helvetica",
        size: 9,
        margin: 36,
        border: false,
        red: 0,
        green: 0,
        blue: 0,
        leftUri: "",
        centerUri: "",
        rightUri: ""
    };
}

/**
 * Attach a running header, drawn on every page when the document renders.
 * @param doc {Document} the document
 * @param label {PageLabel} the header spec
 * @return {Document} the document with the header set
 */
export func setHeader(doc as Document, label as PageLabel) as Document {
    def d as Document init $doc;
    $d.header = $label;
    $d.headerOn = true;
    return $d;
}

/**
 * Attach a running footer, drawn on every page when the document renders.
 * @param doc {Document} the document
 * @param label {PageLabel} the footer spec
 * @return {Document} the document with the footer set
 */
export func setFooter(doc as Document, label as PageLabel) as Document {
    def d as Document init $doc;
    $d.footer = $label;
    $d.footerOn = true;
    return $d;
}

/**
 * The total number of pages added to the document (the value `%pages%` expands to).
 * @param doc {Document} the document
 * @return {int} the page count
 */
export func getTotalPages(doc as Document) as int {
    return len($doc.pages);
}

/**
 * The 1-based number of the page currently being built - the next page to be
 * added, i.e. `getTotalPages(doc) + 1`. Use it while filling a page (before
 * `addPage`) to label it.
 * @param doc {Document} the document
 * @return {int} the current page number
 */
export func getCurrentPageNr(doc as Document) as int {
    return len($doc.pages) + 1;
}

/**
 * A copy of the document with one outline (bookmark) entry appended
 * (value-semantic). Entries are nested by `level` in the order added: a level-2
 * entry becomes a child of the most recent level-1, and so on. The destination
 * scrolls page `page` (0-based) so that `y` (PDF points, origin bottom-left) is
 * at the top of the view. With any outline present, the viewer opens showing the
 * bookmark panel.
 * @param doc {Document} the document
 * @param page {int} the 0-based index of the destination page
 * @param y {int} the destination y in PDF points
 * @param title {string} the bookmark label
 * @param level {int} the nesting level (>= 1)
 * @return {Document} a copy with the entry appended
 * @throws {Error} kind "pdf" for a level below 1 or a negative page; `render`
 *   throws "pdf" for a page index past the document's last page
 */
export func bookmark(
    doc as Document,
    page as int,
    y as int,
    title as string,
    level as int) as Document {
    if ($level < 1) {
        fail("bookmark: level must be >= 1");
    }
    if ($page < 0) {
        fail("bookmark: page must be >= 0, got {$page}");
    }
    $doc.outline[] = OutlineEntry{title: $title, page: $page, y: $y, level: $level};
    return $doc;
}

/**
 * Append several outline (bookmark) entries at once, in order: the batch form of
 * `bookmark`, with the same nesting and checks. Each `bookmark` call copies the
 * whole document (its pages, images and the outline so far) to cross into the
 * module, so a long outline added one entry at a time costs O(entries^2); collect
 * the entries into a `list of OutlineEntry` and add them with one call.
 * @param doc {Document} the document
 * @param entries {list of OutlineEntry} the entries, in document order
 * @return {Document} a copy with the entries appended
 * @throws {Error} kind "pdf" for an entry with a level below 1 or a negative
 *   page (nothing is appended); `render` throws "pdf" for a page index past the
 *   document's last page
 */
export func bookmarks(doc as Document, entries as list of OutlineEntry) as Document {
    for (def e in $entries) {
        if ($e.level < 1) {
            fail("bookmarks: level must be >= 1, got {$e.level} for '" + $e.title + "'");
        }
        if ($e.page < 0) {
            fail("bookmarks: page must be >= 0, got {$e.page} for '" + $e.title + "'");
        }
    }
    for (def e in $entries) {
        $doc.outline[] = $e;
    }
    return $doc;
}

/**
 * A copy of the document with one metadata field set (value-semantic). `key` is
 * a PDF Info key - "Title", "Author", "Subject", "Keywords", "Creator",
 * "Producer", "CreationDate", "ModDate" (or any custom key).
 * @param doc {Document} the document
 * @param key {string} the Info-dictionary key
 * @param value {string} the value
 * @return {Document} a fresh document with the metadata set
 * @throws {Error} kind "pdf" for an empty key or one holding U+0000
 */
export func info(doc as Document, key as string, value as string) as Document {
    checkInfoKey($key);
    $doc.info[$key] = $value;
    return $doc;
}

# checkInfoKey refuses an Info key that is not a PDF name: a name cannot hold
# U+0000, escaped or not, and an empty one names nothing.
func checkInfoKey(key as string) {
    if ($key == "") {
        fail("info: the key is empty");
    }
    if (strings.contains($key, "\u0000")) {
        fail("info: the key holds U+0000, which a PDF name cannot");
    }
}

/**
 * Format an instant as a PDF date string (`D:YYYYMMDDHHmmSS+HH'mm'`), for use as
 * a `CreationDate` / `ModDate` value. Passing a time is explicit, so it does not
 * make `render` non-deterministic on its own.
 * @param t {time.Time} the instant
 * @return {string} the PDF date string
 */
export func pdfDate(t as time.Time) as string {
    def base as string init time.format($t, "%Y%m%d%H%M%S");
    def z as string init time.format($t, "%z");
    return "D:{$base}{$z[..3]}'{$z[3..5]}'";
}

/**
 * A blank page of the given size in points (e.g. `page(612, 792)` for Letter,
 * `page(595, 842)` for A4).
 * @param width {int} the page width in points
 * @param height {int} the page height in points
 * @return {Page} the page
 * @throws {Error} kind "pdf" for a width or height that is not positive
 */
export func page(width as int, height as int) as Page {
    if ($width <= 0 or $height <= 0) {
        fail("page: width and height must be > 0, got {$width} x {$height}");
    }
    def noGlyphs as list of GlyphUse init [];
    def noAnnots as list of LinkAnnot init [];
    return Page{
        width: $width,
        height: $height,
        content: "",
        fonts: [],
        glyphUses: $noGlyphs,
        glyphSeen: {},
        annots: $noAnnots,
        openTags: 0,
        images: {}
    };
}

/**
 * Add a link annotation: a clickable rectangle (lower-left `x`, `y`, plus `width`
 * / `height`, in PDF points) that opens `uri`. The border is invisible, so place
 * it over text drawn with `text` (measure the text width with `measureText`) to
 * make that text a hyperlink - a footer backlink, a citation, a URL in prose.
 * @param pg {Page} the page
 * @param x {int} lower-left x of the clickable rectangle
 * @param y {int} lower-left y of the clickable rectangle
 * @param width {int} rectangle width in points
 * @param height {int} rectangle height in points
 * @param uri {string} the URI the link opens; `render` percent-encodes the UTF-8
 *   bytes of a character outside printable ASCII (a space, `é`, `例`), as a PDF
 *   URI is 7-bit ASCII
 * @return {Page} the page with the link recorded
 */
export func link(
    pg as Page,
    x as int,
    y as int,
    width as int,
    height as int,
    uri as string) as Page {
    $pg.annots[] = LinkAnnot{x: $x, y: $y, width: $width, height: $height, uri: $uri, dest: ""};
    return $pg;
}

/**
 * Add an internal link: a clickable rectangle (lower-left `x`, `y`, plus
 * `width` / `height`, in PDF points) that jumps to the named destination
 * `dest`, added to the document with `destinations`. `render` refuses a link
 * to a name the document does not define.
 * @param pg {Page} the page
 * @param x {int} lower-left x of the clickable rectangle
 * @param y {int} lower-left y of the clickable rectangle
 * @param width {int} rectangle width in points
 * @param height {int} rectangle height in points
 * @param dest {string} the destination's name
 * @return {Page} the page with the link recorded
 * @throws {Error} kind "pdf" for an empty `dest`
 */
export func goTo(
    pg as Page,
    x as int,
    y as int,
    width as int,
    height as int,
    dest as string) as Page {
    if ($dest == "") {
        fail("goTo: the destination name is empty");
    }
    $pg.annots[] = LinkAnnot{x: $x, y: $y, width: $width, height: $height, uri: "", dest: $dest};
    return $pg;
}

/**
 * Add named destinations to the document, in order: the positions `goTo`
 * links jump to by name (and a viewer opens for `file.pdf#name`).
 * @param doc {Document} the document
 * @param dests {list of NamedDest} the destinations
 * @return {Document} a copy with the destinations added
 * @throws {Error} kind "pdf" for an empty name or one over 32767 bytes, a
 *   name the document (or the list) already holds, or a negative page;
 *   `render` throws "pdf" for a page index past the document's last page
 */
export func destinations(doc as Document, dests as list of NamedDest) as Document {
    def seen as map of string to bool init {};
    for (def d in $doc.dests) {
        $seen[$d.name] = true;
    }
    for (def d in $dests) {
        if ($d.name == "") {
            fail("destinations: a destination name is empty");
        }
        if (len(encoding.encode("utf-8", $d.name)) > MAX_DEST_NAME) {
            fail("destinations: a destination name is over " + convert.toString(MAX_DEST_NAME) +
                " bytes");
        }
        if (maps.has($seen, $d.name)) {
            fail("destinations: two destinations are named '" + $d.name + "'");
        }
        if ($d.page < 0) {
            fail("destinations: page must be >= 0, got {$d.page} for '" + $d.name + "'");
        }
        $seen[$d.name] = true;
    }
    for (def d in $dests) {
        $doc.dests[] = $d;
    }
    return $doc;
}

/**
 * Apply a list of `DrawOp`s to a page in order, returning the updated page. This
 * is the batch form of the per-op draw functions (`text` / `textUnicode` /
 * `line` / `rect` / `color` / `drawImage` / `link`) and produces byte-identical
 * output to calling them one after another. Prefer it when emitting many
 * elements (table cells, a long run of lines or text): each per-op call extends
 * the page's content stream by string concatenation, which copies it, so a loop
 * of them is O(ops^2) (and, outside a function or inside a `try`, copies the
 * whole page as well), whereas `draw` collects every op's content and joins it
 * once, which is O(ops).
 * A `Color` op sets the colour for the ops after it, exactly as a `color` call
 * would. `Image` ops reference an image you have already registered on the
 * document with `addImage`.
 * @param pg {Page} the page to draw onto
 * @param ops {list of DrawOp} the operations to apply, in order
 * @return {Page} a copy of the page with every op applied
 * @throws {Error} kind "pdf" for a `Text` op whose font is not a standard-14 name
 * @throws {Error} kind "pdf" for a character outside WinAnsi
 */
export func draw(pg as Page, ops as list of DrawOp) as Page {
    # Accumulate every op's content fragment in a list joined once, and append
    # font / glyph / annotation records to the page in place, so the whole batch
    # costs at most one page copy instead of one per op.
    def parts as list of string init [$pg.content];
    for (def op in $ops) {
        def o as DrawOp init $op;
        match ($o) {
            when Text(t) {
                if (not isStandardFont($t.font)) {
                    fail("unknown font '" + $t.font + "' (use a standard-14 base font)");
                }
                if (not lists.contains($pg.fonts, $t.font)) {
                    $pg.fonts[] = $t.font;
                }
                $parts[] = textChunk($t.x, $t.y, $t.font, $t.size, $t.str);
            }
            when TextUnicode(u) {
                def gr as GlyphRun init glyphRun($u.lf, $u.str);
                for (def gu in $gr.uses) {
                    $pg.glyphUses[] = $gu;
                    $pg.glyphSeen[glyphKey($gu)] = true;
                }
                $parts[] = textUnicodeChunk($u.x, $u.y, $u.lf.name, $u.size, $gr.hex);
            }
            when Glyphs(g) {
                def gr as GlyphRun init glyphRunOf($g.font, $g.gids, $g.cps);
                for (def gu in $gr.uses) {
                    def k as string init glyphKey($gu);
                    if (not maps.has($pg.glyphSeen, $k)) {
                        $pg.glyphSeen[$k] = true;
                        $pg.glyphUses[] = $gu;
                    }
                }
                $parts[] = textUnicodeChunk($g.x, $g.y, $g.font, $g.size, $gr.hex);
            }
            when Line(l) { $parts[] = lineChunk($l.fromX, $l.fromY, $l.toX, $l.toY); }
            when Rect(r) { $parts[] = rectChunk($r.x, $r.y, $r.width, $r.height, $r.filled); }
            when Color(c) { $parts[] = colorChunk($c.red, $c.green, $c.blue); }
            when Image(im) {
                $pg.images[$im.img.name] = true;
                $parts[] = imageChunk($im.img, $im.x, $im.y, $im.width, $im.height);
            }
            when Link(lk) {
                $pg.annots[] = LinkAnnot{
                    x: $lk.x,
                    y: $lk.y,
                    width: $lk.width,
                    height: $lk.height,
                    uri: $lk.uri,
                    dest: ""
                };
            }
            when GoTo(gt) {
                if ($gt.dest == "") {
                    fail("draw: a GoTo destination name is empty");
                }
                $pg.annots[] = LinkAnnot{
                    x: $gt.x,
                    y: $gt.y,
                    width: $gt.width,
                    height: $gt.height,
                    uri: "",
                    dest: $gt.dest
                };
            }
            when BeginTag(bt) {
                $parts[] = tagChunk($bt.tag, $bt.mcid);
                $pg.openTags = $pg.openTags + 1;
            }
            when BeginArtifact {
                $parts[] = ARTIFACT_CHUNK;
                $pg.openTags = $pg.openTags + 1;
            }
            when EndTag {
                checkEndTag($pg, "draw");
                $parts[] = END_CHUNK;
                $pg.openTags = $pg.openTags - 1;
            }
        }
    }
    $pg.content = strings.join($parts, "");
    return $pg;
}

# glyphKey is a glyph record's entry in `Page.glyphSeen`. A page's glyph records
# come with the set of the (font, glyph) pairs they hold, so pre-mapped glyphs
# are recorded once per page: `render` needs each glyph once (for the widths and
# the ToUnicode map), and a page carrying one record per drawn glyph would make
# every later call that takes the page copy them all.
func glyphKey(gu as GlyphUse) {
    return $gu.font + " {$gu.gid}";
}

# hexByte renders a byte as two uppercase hex digits.
func hexByte(b as int) {
    def one as bytes;
    $one[] = $b;
    return strings.upper(encoding.toText("hex", $one));
}

# pdfName escapes a dictionary key as a PDF name token: any byte outside the
# regular-character set (whitespace, delimiters, `#`) becomes `#xx`, so a key
# with a space / `/` / `(` can't produce a malformed dictionary.
func pdfName(key as string) {
    def raw as bytes init encoding.encode("utf-8", $key);
    def out as list of string init [];
    def i as int init 0;
    while ($i < len($raw)) {
        def b as int init $raw[$i];
        if ($b <= 32 or $b >= 127 or $b == 35 or $b == 47 or $b == 40 or $b == 41 or $b == 60 or
            $b == 62 or $b == 91 or $b == 93 or $b == 123 or $b == 125 or $b == 37) {
            $out[] = "#" + hexByte($b);
        } else {
            $out[] = convert.fromCodepoint($b);
        }
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# utfSixteenBe encodes a string as UTF-16BE with a leading BOM (surrogate pairs
# for supplementary code points) - the PDF text-string form for non-Latin text.
func utfSixteenBe(s as string) {
    def out as bytes;
    $out[] = 0xFE;
    $out[] = 0xFF;
    for (def ch in strings.chars($s)) {
        def cp as int init convert.toCodepoint($ch);
        if ($cp < 0x10000) {
            $out[] = ($cp >> 8) & 0xff;
            $out[] = $cp & 0xff;
        } else {
            def v as int init $cp - 0x10000;
            def hi as int init 0xD800 + (($v >> 10) & 0x3FF);
            def lo as int init 0xDC00 + ($v & 0x3FF);
            $out[] = ($hi >> 8) & 0xff;
            $out[] = $hi & 0xff;
            $out[] = ($lo >> 8) & 0xff;
            $out[] = $lo & 0xff;
        }
    }
    return $out;
}

# textString renders a PDF *text string* (PDF 32000-1 7.9.2.2): a WinAnsi literal
# `(...)` for ASCII text, else a UTF-16BE hex string `<FEFF...>`.
#
# The two forms are not a style choice. A literal string carries no encoding of
# its own, so a viewer reads it as PDFDocEncoding - one byte, one character -
# and raw UTF-8 in it comes out as mojibake: an o-umlaut arrives as two Latin-1
# characters. The BOM-prefixed UTF-16BE form is how the format says to write
# anything else, and it covers every script rather than the 224 characters a
# WinAnsi round-trip would keep.
#
# Every string a *reader* sees outside the page content goes through here: the
# Info dictionary and the outline (bookmark) titles. Text drawn on a page does
# not - that is `escapeString`, which has to match the font's /WinAnsiEncoding
# because a glyph the font cannot carry cannot be drawn at all.
func textString(v as string) {
    if (encoding.isAscii(encoding.encode("utf-8", $v))) {
        return "(" + escapeString($v) + ")";
    }
    return "<" + encoding.toText("hex", utfSixteenBe($v)) + ">";
}

# octalTriple renders a byte as three octal digits for a PDF `\ddd` escape.
func octalTriple(b as int) {
    return "{($b >> 6) & 7}{($b >> 3) & 7}{$b & 7}";
}

# escapeString transcodes text to WinAnsi (windows-1252) bytes to match the
# font's /WinAnsiEncoding, then PDF-escapes it: `\`, `(` and `)` take a
# backslash, and high / control bytes become octal `\ddd` runs (a raw UTF-8
# emission would render as mojibake). A character outside WinAnsi throws kind
# "pdf" (from winAnsi). The work is whole-string replaces: one per escaped
# ASCII character, and one per distinct character outside printable ASCII.
func escapeString(s as string) {
    def out as string init $s;
    if (strings.contains($out, "\\")) {
        $out = strings.replace($out, "\\", "\\\\");
    }
    if (strings.contains($out, "(")) {
        $out = strings.replace($out, "(", "\\(");
    }
    if (strings.contains($out, ")")) {
        $out = strings.replace($out, ")", "\\)");
    }
    if (regex.matches("^[ -~]*$", $out)) {
        return $out;
    }
    winAnsi($s);
    # Each pass replaces every occurrence of the first character left outside
    # printable ASCII, so the passes are as many as the distinct characters.
    def m as regex.Match init regex.find("[^ -~]", $out);
    while ($m.start >= 0) {
        def b as int init encoding.encode("windows-1252", $m.text)[0];
        def esc as string init "\\" + octalTriple($b);
        if ($b == 13) {
            $esc = "\\r";
        } elseif ($b == 10) {
            $esc = "\\n";
        }
        $out = strings.replace($out, $m.text, $esc);
        $m = regex.find("[^ -~]", $out);
    }
    return $out;
}

/**
 * Draw a line of text at (x, y) in the given standard-14 font and point size.
 * @param pg {Page} the page
 * @param x {int} the x position (points from the left)
 * @param y {int} the y position (points from the bottom)
 * @param font {string} a standard-14 base font name (e.g. "Helvetica")
 * @param size {int} the font size in points
 * @param str {string} the text to draw
 * @return {Page} a fresh page with the text added
 * @throws {Error} kind "pdf" if the font is not a standard-14 name
 * @throws {Error} kind "pdf" for a character outside WinAnsi
 */
export func text(
    pg as Page,
    x as int,
    y as int,
    font as string,
    size as int,
    str as string) as Page {
    if (not isStandardFont($font)) {
        fail("unknown font '" + $font + "' (use a standard-14 base font)");
    }
    if (not lists.contains($pg.fonts, $font)) {
        $pg.fonts[] = $font;
    }
    $pg.content = $pg.content + textChunk($x, $y, $font, $size, $str);
    return $pg;
}

# textChunk is the content-stream fragment for one standard-font string draw.
# Shared by `text` and the `DrawOp.Text` arm of `draw` so both emit identical
# bytes.
func textChunk(x as int, y as int, font as string, size as int, str as string) {
    return "BT\n/" + $font + " {$size} Tf\n" +
        "{$x} {$y} Td\n(" + escapeString($str) +
        ") Tj\nET\n";
}

/**
 * Load an embeddable font from its bytes, under a resource name used to select it
 * in `textUnicode`. The font is embedded (and its Unicode text made selectable)
 * when the document renders.
 * @param name {string} the resource name (e.g. "Body"; letters / digits)
 * @param data {bytes} the TrueType (.ttf) font file
 * @return {LoadedFont} the loaded font
 * @throws {Error} kind "pdf" for a malformed name, a standard-14 font name or a
 *   CFF font
 */
export func loadFont(name as string, data as bytes) as LoadedFont {
    checkName($name, "font");
    if (isStandardFont($name)) {
        fail("loadFont: '" + $name + "' is a standard-14 font name; give the embedded font " +
            "a name of its own");
    }
    def parsed as font.Font init font.parse($data);
    if (font.isCff($parsed)) {
        fail("loadFont: only a TrueType (glyf) font can be embedded; '" + $name +
            "' is a CFF / OpenType-PostScript font");
    }
    return LoadedFont{name: $name, f: $parsed};
}

/**
 * A copy of the document with an embedded font registered, so `render` writes its
 * font program and dictionaries.
 * @param doc {Document} the document
 * @param lf {LoadedFont} the loaded font (from `loadFont`)
 * @return {Document} a fresh document with the font registered
 */
export func addFont(doc as Document, lf as LoadedFont) as Document {
    $doc.embedded[] = $lf;
    return $doc;
}

/**
 * Register several embedded fonts at once, in order: the batch form of `addFont`,
 * one crossing for the whole list.
 * @param doc {Document} the document
 * @param lfs {list of LoadedFont} the loaded fonts (from `loadFont`)
 * @return {Document} a fresh document with the fonts registered
 */
export func addFonts(doc as Document, lfs as list of LoadedFont) as Document {
    for (def lf in $lfs) {
        $doc.embedded[] = $lf;
    }
    return $doc;
}

# hexGid renders a glyph id as four uppercase hex digits (a 2-byte Identity-H
# character code). A glyph id past 0xFFFF cannot be represented in the 2-byte
# code and must not silently truncate, so it is rejected.
func hexGid(gid as int) {
    if ($gid < 0 or $gid > 0xFFFF) {
        fail("glyph id {$gid}" +
            " is outside the 2-byte Identity-H range (font has too many glyphs to embed this way)");
    }
    def b as bytes;
    $b[] = ($gid >> 8) & 0xff;
    $b[] = $gid & 0xff;
    return strings.upper(encoding.toText("hex", $b));
}

/**
 * Draw Unicode text at (x, y) in an embedded font (from `loadFont` + `addFont`)
 * at the given point size. Each character maps through the font's cmap to a
 * glyph, so any script the font covers - including CJK - renders and stays
 * selectable / copyable in a viewer. A character the font lacks is drawn as its
 * missing-glyph box (glyph 0) and has no text to copy; test for it with
 * `font.glyphId`, which is 0 for one. A document claiming PDF/UA or PDF/A may
 * not hold one (`conformance`).
 * @param pg {Page} the page
 * @param x {int} the x position (points from the left)
 * @param y {int} the y position (points from the bottom)
 * @param lf {LoadedFont} the embedded font
 * @param size {int} the font size in points
 * @param str {string} the text to draw
 * @return {Page} a fresh page with the text added
 */
export func textUnicode(
    pg as Page,
    x as int,
    y as int,
    lf as LoadedFont,
    size as int,
    str as string) as Page {
    def gr as GlyphRun init glyphRun($lf, $str);
    for (def gu in $gr.uses) {
        $pg.glyphUses[] = $gu;
        $pg.glyphSeen[glyphKey($gu)] = true;
    }
    $pg.content = $pg.content + textUnicodeChunk($x, $y, $lf.name, $size, $gr.hex);
    return $pg;
}

# glyphRun lays out a unicode string against an embedded font: the hex glyph ids
# for the content stream and the GlyphUse records for subsetting. Shared by
# `textUnicode` and the `DrawOp.TextUnicode` arm of `draw`.
func glyphRun(lf as LoadedFont, str as string) {
    def cps as list of int init [];
    for (def ch in strings.chars($str)) {
        $cps[] = convert.toCodepoint($ch);
    }
    def gids as list of int init font.glyphIds($lf.f, $cps); # one font copy, not one per char
    def hex as list of string init [];
    def uses as list of GlyphUse init [];
    def i as int init 0;
    while ($i < len($cps)) {
        $hex[] = hexGid($gids[$i]);
        $uses[] = GlyphUse{font: $lf.name, gid: $gids[$i], cp: $cps[$i]};
        $i = $i + 1;
    }
    return GlyphRun{hex: strings.join($hex, ""), uses: $uses};
}

/**
 * Draw glyphs of an embedded font at (x, y) by glyph id, for a caller that has
 * already mapped its text through the font's cmap (with `font.glyphIds`) and
 * measured it (with `font.advances`), and so need not hand the whole font over
 * on every call. `font` is the resource name the font was loaded under
 * (`loadFont`) and registered with (`addFont`); `cps` gives each glyph's source
 * code point, for the font's ToUnicode map (copy and paste, search). The page
 * records each distinct glyph once (`textUnicode` records every one drawn); the
 * rendered PDF is the same bytes as with `textUnicode` for the same glyphs.
 * @param pg {Page} the page
 * @param x {int} the x position (points from the left)
 * @param y {int} the y position (points from the bottom)
 * @param font {string} the embedded font's resource name
 * @param size {int} the font size in points
 * @param gids {list of int} the glyph ids, in drawing order
 * @param cps {list of int} the code point each glyph stands for, one per glyph
 * @return {Page} a fresh page with the glyphs added
 * @throws {Error} kind "pdf" for a malformed resource name, a glyph id outside
 *   0..65535, `cps` not the same length as `gids`, or an entry of `cps` that
 *   is no Unicode code point (a surrogate included)
 */
export func textGlyphs(
    pg as Page,
    x as int,
    y as int,
    font as string,
    size as int,
    gids as list of int,
    cps as list of int) as Page {
    def gr as GlyphRun init glyphRunOf($font, $gids, $cps);
    for (def gu in $gr.uses) {
        def k as string init glyphKey($gu);
        if (not maps.has($pg.glyphSeen, $k)) {
            $pg.glyphSeen[$k] = true;
            $pg.glyphUses[] = $gu;
        }
    }
    $pg.content = $pg.content + textUnicodeChunk($x, $y, $font, $size, $gr.hex);
    return $pg;
}

# glyphRunOf is glyphRun for glyph ids the caller mapped itself: the font is
# named, not handed over, so the name is checked here (it goes into the content
# stream unescaped) along with the pairing of ids and code points.
func glyphRunOf(font as string, gids as list of int, cps as list of int) {
    checkName($font, "font");
    if (len($gids) != len($cps)) {
        fail("textGlyphs: {len($gids)} glyph ids but {len($cps)} code points");
    }
    for (def cp in $cps) {
        if ($cp < 0 or $cp > 0x10FFFF or ($cp >= 0xD800 and $cp <= 0xDFFF)) {
            fail("textGlyphs: {$cp} is not a Unicode code point");
        }
    }
    def hex as list of string init [];
    def uses as list of GlyphUse init [];
    def i as int init 0;
    while ($i < len($gids)) {
        $hex[] = hexGid($gids[$i]);
        $uses[] = GlyphUse{font: $font, gid: $gids[$i], cp: $cps[$i]};
        $i = $i + 1;
    }
    return GlyphRun{hex: strings.join($hex, ""), uses: $uses};
}

# textUnicodeChunk is the content-stream fragment for one embedded-font string.
func textUnicodeChunk(x as int, y as int, name as string, size as int, hex as string) {
    return "BT\n/" + $name + " {$size} Tf\n" +
        "{$x} {$y} Td\n<" + $hex +
        "> Tj\nET\n";
}

/**
 * Draw a straight line from (fromX, fromY) to (toX, toY).
 * @param pg {Page} the page
 * @param fromX {int} the start x
 * @param fromY {int} the start y
 * @param toX {int} the end x
 * @param toY {int} the end y
 * @return {Page} a fresh page with the line added
 */
export func line(pg as Page, fromX as int, fromY as int, toX as int, toY as int) as Page {
    $pg.content = $pg.content + lineChunk($fromX, $fromY, $toX, $toY);
    return $pg;
}

func lineChunk(fromX as int, fromY as int, toX as int, toY as int) {
    return "{$fromX} {$fromY} m\n" +
        "{$toX} {$toY} l\nS\n";
}

/**
 * Draw a rectangle at (x, y) of the given size. `filled` fills it; otherwise it
 * is stroked (outline only).
 * @param pg {Page} the page
 * @param x {int} the lower-left x
 * @param y {int} the lower-left y
 * @param width {int} the width in points
 * @param height {int} the height in points
 * @param filled {bool} true to fill, false to stroke
 * @return {Page} a fresh page with the rectangle added
 */
export func rect(
    pg as Page,
    x as int,
    y as int,
    width as int,
    height as int,
    filled as bool) as Page {
    $pg.content = $pg.content + rectChunk($x, $y, $width, $height, $filled);
    return $pg;
}

func rectChunk(x as int, y as int, width as int, height as int, filled as bool) {
    def op as string init "S";
    if ($filled) {
        $op = "f";
    }
    return "{$x} {$y} {$width} {$height} re\n" + $op + "\n";
}

# colorComp formats a 0-255 component as a PDF 0..1 number.
func colorComp(v as int) {
    def s as string init convert.toString($v / 255);
    if (strings.contains($s, ".")) {
        # drop trailing fraction zeros, and the dot with them ("1.0" -> "1")
        return regex.replace('\.?0+$', $s, "");
    }
    return $s;
}

/**
 * Set the fill and stroke colour (0-255 RGB) for subsequent drawing on the page.
 * @param pg {Page} the page
 * @param red {int} the red component 0-255
 * @param green {int} the green component 0-255
 * @param blue {int} the blue component 0-255
 * @return {Page} a fresh page with the colour set
 * @throws {Error} kind "pdf" for a component outside 0-255
 */
export func color(pg as Page, red as int, green as int, blue as int) as Page {
    $pg.content = $pg.content + colorChunk($red, $green, $blue);
    return $pg;
}

func colorChunk(red as int, green as int, blue as int) {
    if ($red < 0 or $red > 255 or $green < 0 or $green > 255 or $blue < 0 or $blue > 255) {
        fail("color: components must be 0-255, got {$red}, {$green}, {$blue}");
    }
    def r as string init colorComp($red);
    def g as string init colorComp($green);
    def b as string init colorComp($blue);
    return $r + " " + $g + " " + $b + " rg\n" + $r + " " + $g + " " + $b +
        " RG\n";
}

# beU16 reads a big-endian unsigned 16-bit integer at off.
func beU16(b as bytes, off as int) {
    return binary.readUint("be", $b, $off, 2);
}

# beU32 reads a big-endian unsigned 32-bit integer at off.
func beU32(b as bytes, off as int) {
    return binary.readUint("be", $b, $off, 4);
}

# PNG chunk types, as the big-endian numbers their four letters make: compared
# as one read instead of four characters joined per chunk.
def const PNG_IHDR as int init 0x49484452;
def const PNG_PLTE as int init 0x504C5445;
def const PNG_IDAT as int init 0x49444154;
def const PNG_TRNS as int init 0x74524E53;
def const PNG_IEND as int init 0x49454E44;

# A real JPEG has a handful of segments before its frame header and a real PNG a
# handful of chunks besides its image data; past these bounds the file is a
# flood meant to keep the parser busy.
def const MAX_JPEG_SEGMENTS as int init 4096;
def const MAX_PNG_CHUNKS as int init 4096;
def const JPEG_MARK as bytes init binary.make(1, 0xFF);

# parseJpeg reads a JPEG's frame header for dimensions and component count, and
# wraps the file bytes as a DCTDecode image. The frame must be one DCTDecode
# takes (baseline, extended sequential or progressive Huffman, 8 bits a
# component), its header whole, and a scan must follow it.
func parseJpeg(name as string, data as bytes) {
    def n as int init len($data);
    def i as int init 2;
    def width as int init 0;
    def height as int init 0;
    def comps as int init 0;
    def adobe as bool init false;
    def scan as bool init false;
    def segments as int init 0;
    while (not $scan and $i + 1 < $n) {
        if ($data[$i] != 0xFF) {
            # skip to the next marker in one native search
            $i = binary.indexOf($data, JPEG_MARK, $i);
            if ($i < 0) {
                $i = $n;
            }
            continue;
        }
        $segments = $segments + 1;
        if ($segments > MAX_JPEG_SEGMENTS) {
            throw Error{
                kind: "limit",
                message: "loadImage: '" + $name +
                    "' has more than {MAX_JPEG_SEGMENTS} JPEG markers before its image data"
            };
        }
        def marker as int init $data[$i + 1];
        if ($marker == 0xFF) {
            $i = $i + 1; # a fill byte: the marker is still to come
        } elseif ($marker == 0xD8 or ($marker >= 0xD0 and $marker <= 0xD7) or $marker == 0x01) {
            $i = $i + 2;
        } elseif ($marker == 0xD9) {
            $i = $n; # the end of the image
        } elseif ($marker == 0xDA) {
            $scan = true;
        } else {
            def seg as int init beU16($data, $i + 2);
            if ($i + 2 + $seg > $n) {
                fail("loadImage: '" + $name + "' is a truncated JPEG");
            }
            if ($marker >= 0xC0 and $marker <= 0xCF and $marker != 0xC4 and $marker != 0xC8 and
                $marker != 0xCC) {
                if ($comps > 0) {
                    fail("loadImage: '" + $name + "' has two JPEG frame headers");
                }
                checkJpegFrame($name, $data, $i, $seg);
                $height = beU16($data, $i + 5);
                $width = beU16($data, $i + 7);
                $comps = $data[$i + 9];
            } elseif ($marker == 0xEE) {
                $adobe = true;
            }
            $i = $i + 2 + $seg;
        }
    }
    if ($width == 0 or $height == 0 or $comps == 0) {
        fail("loadImage: '" + $name + "' is not a supported JPEG (no frame header found)");
    }
    if (not $scan) {
        fail("loadImage: '" + $name + "' is a truncated JPEG (no image data)");
    }
    def cs as string init "/DeviceRGB";
    def dec as string init "";
    if ($comps == 1) {
        $cs = "/DeviceGray";
    } elseif ($comps == 3) {
        $cs = "/DeviceRGB";
    } elseif ($comps == 4) {
        $cs = "/DeviceCMYK";
        if ($adobe) {
            $dec = CMYK_INVERT_DECODE;
        }
    } else {
        fail("loadImage: '" + $name + "' JPEG has unsupported component count " +
            convert.toString($comps));
    }
    def none as bytes;
    return Image{
        name: $name,
        width: $width,
        height: $height,
        bits: 8,
        colorSpace: $cs,
        filter: "DCTDecode",
        predictor: 0,
        colors: $comps,
        decode: $dec,
        data: $data,
        smask: $none,
        hasSmask: false
    };
}

# checkJpegFrame refuses a frame header at `at`, `seg` bytes long, that
# DCTDecode cannot show: a lossless, hierarchical or arithmetic-coded frame,
# a precision other than 8 bits, or a header not as long as its components need.
func checkJpegFrame(name as string, data as bytes, at as int, seg as int) {
    def marker as int init $data[$at + 1];
    if ($marker > 0xC2) {
        fail("loadImage: '" + $name + "' is a lossless, hierarchical or arithmetic-coded JPEG " +
            "(only baseline, extended sequential and progressive Huffman are supported)");
    }
    if ($seg < 8 or $seg != 8 + 3 * $data[$at + 9]) {
        fail("loadImage: '" + $name + "' has a malformed JPEG frame header");
    }
    if ($data[$at + 4] != 8) {
        fail("loadImage: '" + $name + "' has {$data[$at + 4]} bits a component; " +
            "a JPEG must have 8");
    }
}

# parsePng reads a PNG. Opaque colour types (grey / RGB / palette) embed the raw
# zlib IDAT with a FlateDecode PNG predictor (no pixel decode). Everything else -
# an alpha colour type, an interlaced (Adam7) PNG, tRNS transparency - is decoded
# natively by the images library and split into a colour stream plus a soft mask
# (decodedImage); a loop here would touch every byte in the interpreter.
func parsePng(name as string, data as bytes) {
    def n as int init len($data);
    def i as int init 8;
    def width as int init 0;
    def height as int init 0;
    def bitDepth as int init 0;
    def colorType as int init 0;
    def interlace as int init 0;
    def haveIhdr as bool init false;
    def idatParts as list of bytes; # IDAT bodies, joined once after the scan
    def plte as bytes;
    def haveTrns as bool init false;
    def others as int init 0;
    def idatBytes as int init 0;
    while ($i + 8 <= $n) {
        def clen as int init beU32($data, $i);
        def ctype as int init beU32($data, $i + 4);
        def body as int init $i + 8;
        if ($ctype != PNG_IDAT or $clen == 0) {
            $others = $others + 1;
            if ($others > MAX_PNG_CHUNKS) {
                throw Error{
                    kind: "limit",
                    message: "loadImage: '" + $name +
                        "' has more than {MAX_PNG_CHUNKS} PNG chunks without image data"
                };
            }
        }
        # a chunk whose declared length runs past the buffer is truncated / hostile
        if ($clen < 0 or $body + $clen > $n) {
            fail("loadImage: '" + $name + "' has a truncated or oversized PNG chunk");
        }
        if ($ctype == PNG_IHDR and $clen < 13) {
            fail("loadImage: '" + $name + "' has a malformed PNG IHDR chunk");
        }
        if ($ctype == PNG_IHDR) {
            $width = beU32($data, $body);
            $height = beU32($data, $body + 4);
            $bitDepth = $data[$body + 8];
            $colorType = $data[$body + 9];
            $interlace = $data[$body + 12];
            $haveIhdr = true;
        } elseif ($ctype == PNG_PLTE) {
            $plte = $data[$body..$body + $clen];
        } elseif ($ctype == PNG_IDAT) {
            $idatParts[] = $data[$body..$body + $clen];
            $idatBytes = $idatBytes + $clen;
            # encoders write image data in chunks of kilobytes
            if (len($idatParts) > MAX_PNG_CHUNKS and $idatBytes < len($idatParts) * 256) {
                throw Error{
                    kind: "limit",
                    message: "loadImage: '" + $name +
                        "' splits its PNG image data into too many small chunks"
                };
            }
        } elseif ($ctype == PNG_TRNS) {
            $haveTrns = true;
        } elseif ($ctype == PNG_IEND) {
            $i = $n;
        }
        if ($i < $n) {
            $i = $body + $clen + 4;
        }
    }
    def idat as bytes init binary.join($idatParts);
    if (not $haveIhdr) {
        fail("loadImage: '" + $name + "' has no PNG IHDR chunk");
    }
    checkPngHeader($name, $width, $height, $bitDepth, $colorType);
    if ($colorType == 4 or $colorType == 6 or $interlace != 0 or $haveTrns) {
        return decodedImage($name, $data);
    }
    if (len($idat) == 0) {
        fail("loadImage: '" + $name + "' has no PNG image data");
    }
    # The IDAT goes into the PDF as it is, so check here what a viewer would
    # find: a zlib stream holding exactly the filtered rows the header implies.
    def channels as int init 1;
    if ($colorType == 2) {
        $channels = 3;
    }
    def expected as int init (($width * $channels * $bitDepth + 7) // 8 + 1) * $height;
    def inflated as int init 0;
    try {
        $inflated = len(compress.unpack(
            "zlib",
            $idat,
            compress.UnpackOptions{maxBytes: $expected + 1}));
    } catch (e) {
        if ($e.kind == "limit") {
            $inflated = $expected + 1;
        } elseif ($e.kind == "compress") {
            fail("loadImage: '" + $name + "' has PNG image data that is not a zlib stream: " +
                $e.message);
        } else {
            throw $e;
        }
    }
    if ($inflated != $expected) {
        fail("loadImage: '" + $name + "' has PNG image data of the wrong size for " +
            "{$width}x{$height} pixels (" + convert.toString($inflated) +
            " bytes where {$expected} are needed)");
    }
    def none as bytes;
    if ($colorType == 0) {
        return Image{
            name: $name,
            width: $width,
            height: $height,
            bits: $bitDepth,
            colorSpace: "/DeviceGray",
            filter: "FlateDecode",
            predictor: 15,
            colors: 1,
            decode: "",
            data: $idat,
            smask: $none,
            hasSmask: false
        };
    }
    if ($colorType == 2) {
        return Image{
            name: $name,
            width: $width,
            height: $height,
            bits: $bitDepth,
            colorSpace: "/DeviceRGB",
            filter: "FlateDecode",
            predictor: 15,
            colors: 3,
            decode: "",
            data: $idat,
            smask: $none,
            hasSmask: false
        };
    }
    if ($colorType == 3) {
        if (len($plte) < 3) {
            fail("loadImage: '" + $name + "' is a palette PNG with no usable PLTE chunk");
        }
        if (len($plte) % 3 != 0 or len($plte) > 768) {
            fail("loadImage: '" + $name + "' has a malformed PNG PLTE chunk");
        }
        def hival as int init (len($plte) // 3) - 1;
        def cs as string init "[/Indexed /DeviceRGB {$hival} <" +
            encoding.toText("hex", $plte) + ">]";
        return Image{
            name: $name,
            width: $width,
            height: $height,
            bits: $bitDepth,
            colorSpace: $cs,
            filter: "FlateDecode",
            predictor: 15,
            colors: 1,
            decode: "",
            data: $idat,
            smask: $none,
            hasSmask: false
        };
    }
    fail("loadImage: '" + $name + "' has an unsupported PNG colour type " +
        convert.toString($colorType));
}

# The largest PNG loadImage takes, in pixels: images.decode's default cap, so a
# PNG embedded without decoding is held to the same size as one decoded.
def const MAX_PNG_PIXELS as int init 67108864;
def const MAX_PNG_PIXELS_TINY as int init 8388608;

# checkPngHeader validates an IHDR: a width and height of 1 to 2^31 - 1, at most
# the pixel cap in all (kind "limit"), and a bit depth the colour type allows
# (PNG 11.2.2).
func checkPngHeader(
    name as string,
    width as int,
    height as int,
    bitDepth as int,
    colorType as int) {
    if ($width <= 0 or $height <= 0) {
        fail("loadImage: '" + $name + "' is a PNG with no pixels (zero width or height)");
    }
    if ($width > 0x7FFFFFFF or $height > 0x7FFFFFFF) {
        fail("loadImage: '" + $name + "' has a PNG width or height past 2^31 - 1");
    }
    def cap as int init MAX_PNG_PIXELS;
    if (meta.BUILD == "tinygo") {
        $cap = MAX_PNG_PIXELS_TINY;
    }
    if ($width > $cap or $height > $cap or $width * $height > $cap) {
        throw Error{
            kind: "limit",
            message: "loadImage: '" + $name + "' is {$width}x{$height} pixels, over the " +
                "{$cap}-pixel cap"
        };
    }
    def depths as list of int init [];
    match ($colorType) {
        when 0 { $depths = [1, 2, 4, 8, 16]; }
        when 3 { $depths = [1, 2, 4, 8]; }
        when 2, 4, 6 { $depths = [8, 16]; }
        else {
            fail("loadImage: '" + $name + "' has an unsupported PNG colour type " +
                convert.toString($colorType));
        }
    }
    if (not lists.contains($depths, $bitDepth)) {
        fail("loadImage: '" + $name + "' has bit depth {$bitDepth}, which PNG colour type " +
            "{$colorType} does not allow");
    }
}

# decodedImage embeds a file the direct paths cannot carry by decoding it with the
# images library (a decode failure, or a size past its pixel cap, surfaces through
# loadImage's throwPdfImage as kind "pdf").
func decodedImage(name as string, data as bytes) {
    return rasterImage($name, images.decode($data));
}

# rasterImage embeds decoded pixels: an RGB colour stream, plus an 8-bit alpha soft
# mask when any pixel is not fully opaque.
func rasterImage(name as string, img as images.Image) {
    def alpha as bytes init images.alphaPixels($img);
    def opaque as bool init $alpha == binary.make(len($alpha), 255);
    def smask as bytes;
    if (not $opaque) {
        $smask = compress.pack("zlib", $alpha);
    }
    return Image{
        name: $name,
        width: images.width($img),
        height: images.height($img),
        bits: 8,
        colorSpace: "/DeviceRGB",
        filter: "FlateDecode",
        predictor: 0,
        colors: 3,
        decode: "",
        data: compress.pack("zlib", images.colorPixels($img)),
        smask: $smask,
        hasSmask: not $opaque
    };
}

/**
 * Load a raster image (PNG, JPEG or GIF) from its bytes, under a resource name
 * used to select it in `drawImage`. The format is detected from the file
 * signature. PNG greyscale / RGB / palette embeds directly with a FlateDecode
 * predictor, and 8-bit greyscale+alpha / RGBA is split into a colour stream plus
 * an alpha soft mask. JPEG (baseline / progressive greyscale / RGB / CMYK)
 * embeds as-is via DCTDecode. Everything else - an interlaced PNG, a PNG with
 * tRNS transparency or 16-bit alpha, a GIF (its first frame) - is decoded with
 * the `images` library and embedded as RGB pixels, with a soft mask when any
 * pixel is translucent.
 * @param name {string} the resource name (e.g. "Logo"; letters / digits)
 * @param data {bytes} the PNG, JPEG or GIF file
 * @return {Image} the loaded image
 * @throws {Error} kind "pdf" if the data is not a supported image
 * @throws {Error} kind "limit" if it is larger than `images.decode`'s pixel cap
 */
export func loadImage(name as string, data as bytes) as Image {
    checkName($name, "image");
    if (len($data) < 12) {
        fail("loadImage: '" + $name + "' is too short to be an image");
    }
    if ($data[0] == 0xFF and $data[1] == 0xD8 and $data[2] == 0xFF) {
        try {
            return parseJpeg($name, $data);
        } catch (e) {
            throwPdfImage($e, $name);
        }
    }
    if ($data[0] == 0x89 and $data[1] == 0x50 and $data[2] == 0x4E and $data[3] == 0x47 and
        $data[4] == 0x0D and $data[5] == 0x0A and $data[6] == 0x1A and $data[7] == 0x0A) {
        try {
            return parsePng($name, $data);
        } catch (e) {
            throwPdfImage($e, $name);
        }
    }
    if ($data[0] == 0x47 and $data[1] == 0x49 and $data[2] == 0x46 and $data[3] == 0x38) {
        try {
            return decodedImage($name, $data);
        } catch (e) {
            throwPdfImage($e, $name);
        }
    }
    fail("loadImage: '" + $name + "' is not a PNG, JPEG or GIF");
}

/**
 * Turn an `images.Image` into an embeddable image under a resource name, so a
 * picture built or edited with the `images` library (cropped, resized, composited)
 * goes into the PDF without being encoded to PNG and parsed again. The pixels
 * embed as an RGB colour stream, plus an alpha soft mask when any pixel is not
 * fully opaque. Register it with `addImage`, then `drawImage` it.
 * @param name {string} the resource name (e.g. "Chart"; letters / digits)
 * @param img {images.Image} the image
 * @return {Image} the embeddable image
 */
export func imageFrom(name as string, img as images.Image) as Image {
    checkName($name, "image");
    return rasterImage($name, $img);
}

/**
 * A copy of the document with an embedded image registered, so `render` writes its
 * image XObject. Draw it on a page with `drawImage`.
 * @param doc {Document} the document
 * @param img {Image} the loaded image (from `loadImage`)
 * @return {Document} a fresh document with the image registered
 */
export func addImage(doc as Document, img as Image) as Document {
    $doc.images[] = $img;
    return $doc;
}

/**
 * Register several images at once, in order: the batch form of `addImage`.
 * `addImage` copies the whole document, every image registered before included,
 * on each call, so registering N images one call at a time is O(N^2); collect
 * them into a `list of Image` and register them with one call.
 * @param doc {Document} the document
 * @param imgs {list of Image} the loaded images (from `loadImage` / `imageFrom`)
 * @return {Document} a fresh document with the images registered
 */
export func addImages(doc as Document, imgs as list of Image) as Document {
    for (def img in $imgs) {
        $doc.images[] = $img;
    }
    return $doc;
}

/**
 * Draw a registered image scaled into the rectangle at (x, y) of the given width
 * and height (points). The image keeps no aspect ratio of its own - it fills the
 * box - so pass a width / height in the image's own proportion to avoid stretching.
 * `addImage` the image into the document too: `render` refuses a page that draws
 * an image the document does not hold.
 * @param pg {Page} the page
 * @param img {Image} the image (from `loadImage`)
 * @param x {int} the lower-left x in points
 * @param y {int} the lower-left y in points
 * @param width {int} the drawn width in points
 * @param height {int} the drawn height in points
 * @return {Page} a fresh page with the image drawn
 */
export func drawImage(
    pg as Page,
    img as Image,
    x as int,
    y as int,
    width as int,
    height as int) as Page {
    $pg.images[$img.name] = true;
    $pg.content = $pg.content + imageChunk($img, $x, $y, $width, $height);
    return $pg;
}

func imageChunk(img as Image, x as int, y as int, width as int, height as int) {
    return "q\n{$width} 0 0 {$height} {$x} {$y} cm\n/" + $img.name + " Do\nQ\n";
}

/**
 * A copy of the document with a page appended.
 * @param doc {Document} the document
 * @param pg {Page} the page to add
 * @return {Document} a fresh document with the page appended
 */
export func addPage(doc as Document, pg as Page) as Document {
    $doc.pages[] = $pg;
    return $doc;
}

/**
 * Append several pages at once, returning the updated document. `addPage` copies
 * the whole document (every prior page's content streams included) on each call,
 * so building an N-page document with `addPage` in a loop is O(N^2); collect the
 * pages into a `list of Page` and attach them with one `addPages` call to stay
 * linear.
 * @param doc {Document} the document to extend
 * @param pgs {list of Page} the pages to append, in order
 * @return {Document} a new document with the pages appended
 */
export func addPages(doc as Document, pgs as list of Page) as Document {
    def d as Document init $doc;
    def all as list of Page init $d.pages;
    for (def pg in $pgs) {
        $all[] = $pg;
    }
    $d.pages = $all;
    return $d;
}

# --- text layout (exported) -------------------------------------------------

# measureEm sums a standard-14 font's glyph advances (1000-em units) over a
# WinAnsi-encoded string. Courier is monospaced (600 per byte); Symbol /
# ZapfDingbats have no layout metrics and throw.
func measureEm(font as string, str as string) {
    if (not isStandardFont($font)) {
        fail("measureText: unknown font '" + $font + "' (use a standard-14 base font)");
    }
    def raw as bytes init winAnsi($str);
    if (strings.startsWith($font, "Courier")) {
        return len($raw) * 600;
    }
    # afmSum indexes the font's advance-table const directly, so no 256-entry
    # table is copied per measurement (the hot path). A negative result means the
    # font has no proportional metrics (Symbol / ZapfDingbats).
    def total as int init afmSum($font, $raw);
    if ($total < 0) {
        fail("measureText: font '" + $font + "' has no layout metrics (Symbol / ZapfDingbats)");
    }
    return $total;
}

/**
 * Measure the rendered width (in points) of a string in a standard-14 font at a
 * point size, using the Adobe Core-14 AFM metrics. A character outside WinAnsi,
 * or a Symbol / ZapfDingbats font, throws.
 * @param font {string} a standard-14 base font name
 * @param size {int} the font size in points
 * @param str {string} the text to measure
 * @return {float} the width in points
 * @throws {Error} kind "pdf" for an unknown / metric-less font
 * @throws {Error} kind "pdf" for a character outside WinAnsi
 */
export func measureText(font as string, size as int, str as string) as float {
    return (measureEm($font, $str) * $size) / 1000;
}

# emCum returns the cumulative 1000-em advances of the WinAnsi bytes `raw` for a
# standard-14 font: emCum[i] is the advance sum for raw[0..i) (i in 0..len(raw)),
# so a single character's width is a difference and any substring's a
# subtraction. One measurement pass serves a whole line of text instead of one
# pass per character - the hot path of hard folding.
func emCum(font as string, raw as bytes) {
    if (not isStandardFont($font)) {
        fail("measureText: unknown font '" + $font + "' (use a standard-14 base font)");
    }
    if (strings.startsWith($font, "Courier")) {
        return lists.range(0, (len($raw) + 1) * 600, 600); # 0, 600, ... len*600
    }
    def cum as list of int init afmCum($font, $raw);
    if (len($cum) == 0) {
        fail("measureText: font '" + $font + "' has no layout metrics (Symbol / ZapfDingbats)");
    }
    return $cum;
}

/**
 * Measure the rendered width (in points) of a string in an embedded font at a
 * point size, using the font's own glyph advances.
 * @param lf {LoadedFont} the embedded font
 * @param size {int} the font size in points
 * @param str {string} the text to measure
 * @return {float} the width in points
 */
export func measureTextUnicode(lf as LoadedFont, size as int, str as string) as float {
    def upem as int init font.unitsPerEm($lf.f);
    def cps as list of int init [];
    for (def ch in strings.chars($str)) {
        $cps[] = convert.toCodepoint($ch);
    }
    # two whole-font copies for the batch, not two per character
    def advs as list of int init font.advances($lf.f, font.glyphIds($lf.f, $cps));
    def total as int init 0;
    for (def a in $advs) {
        $total = $total + $a;
    }
    return ($total * $size) / $upem;
}

# nonEmptySplit splits on spaces, dropping empty tokens (collapsing whitespace).
func nonEmptySplit(seg as string) {
    def out as list of string init [];
    for (def w in strings.split($seg, " ")) {
        if ($w != "") {
            $out[] = $w;
        }
    }
    return $out;
}

# packStarts greedily packs words (by their point widths and the space width)
# into lines no wider than maxWidth and returns the index of each line's first
# word. A word wider than maxWidth lands alone on its line (overflow). `wordW`
# holds at least one width.
func packStarts(wordW as list of float, spaceW as float, maxWidth as int) {
    def starts as list of int init [0];
    def curW as float init $wordW[0];
    def i as int init 1;
    while ($i < len($wordW)) {
        def withSpace as float init $curW + $spaceW + $wordW[$i];
        if ($withSpace <= $maxWidth) {
            $curW = $withSpace;
        } else {
            $starts[] = $i;
            $curW = $wordW[$i];
        }
        $i = $i + 1;
    }
    return $starts;
}

# packSegment packs words into lines (see packStarts), returning the lines
# single-spaced.
func packSegment(
    words as list of string,
    wordW as list of float,
    spaceW as float,
    maxWidth as int) {
    def starts as list of int init packStarts($wordW, $spaceW, $maxWidth);
    $starts[] = len($words);
    def lines as list of string init [];
    for (def li in 0..len($starts) - 1) {
        $lines[] = strings.join($words[$starts[$li]..$starts[$li + 1]], " ");
    }
    return $lines;
}

# wrapSegment wraps one paragraph (no newlines) of standard-14 text to maxWidth,
# always returning at least one line ([""] for an empty paragraph).
func wrapSegment(font as string, size as int, seg as string, maxWidth as int) {
    def words as list of string init nonEmptySplit($seg);
    if (len($words) == 0) {
        return [""];
    }
    def wordW as list of float init [];
    for (def w in $words) {
        $wordW[] = measureText($font, $size, $w);
    }
    return packSegment($words, $wordW, measureText($font, $size, " "), $maxWidth);
}

# UniWords is a paragraph's words mapped through an embedded font in one batch:
# each word's code points, glyph ids and advance (font units), and the space's.
def struct UniWords {
    words as list of string,
    cps as list of list of int,
    gids as list of list of int,
    adv as list of int,
    spaceGid as int,
    spaceAdv as int
};

# uniWords maps a paragraph's words through `lf` with one glyphIds and one
# advances call for the whole paragraph, rather than two whole-font copies per
# word.
func uniWords(lf as LoadedFont, seg as string) {
    def words as list of string init nonEmptySplit($seg);
    def all as list of int init [];
    def wcps as list of list of int init [];
    for (def w in $words) {
        def cps as list of int init [];
        for (def ch in strings.chars($w)) {
            $cps[] = convert.toCodepoint($ch);
        }
        $wcps[] = $cps;
        for (def c in $cps) {
            $all[] = $c;
        }
    }
    $all[] = 32;
    def gids as list of int init font.glyphIds($lf.f, $all);
    def advs as list of int init font.advances($lf.f, $gids);
    def out as UniWords init UniWords{
        words: $words,
        cps: $wcps,
        gids: [],
        adv: [],
        spaceGid: $gids[len($gids) - 1],
        spaceAdv: $advs[len($advs) - 1]
    };
    def at as int init 0;
    for (def cps in $wcps) {
        def n as int init len($cps);
        $out.gids[] = $gids[$at..$at + $n];
        def total as int init 0;
        for (def a in $advs[$at..$at + $n]) {
            $total = $total + $a;
        }
        $out.adv[] = $total;
        $at = $at + $n;
    }
    return $out;
}

# uniWidth is the width in points of `units` font units at `size`, computed as
# measureTextUnicode does.
func uniWidth(units as int, size as int, upem as int) {
    return ($units * $size) / $upem;
}

# wrapSegmentUnicode is wrapSegment for an embedded font.
func wrapSegmentUnicode(lf as LoadedFont, size as int, seg as string, maxWidth as int) {
    def uw as UniWords init uniWords($lf, $seg);
    if (len($uw.words) == 0) {
        return [""];
    }
    def upem as int init font.unitsPerEm($lf.f);
    def wordW as list of float init [];
    for (def a in $uw.adv) {
        $wordW[] = uniWidth($a, $size, $upem);
    }
    return packSegment($uw.words, $wordW, uniWidth($uw.spaceAdv, $size, $upem), $maxWidth);
}

# isBreakChar reports whether a hard fold may break right after this character:
# a space or an identifier / URL seam, so a forced break lands at a readable spot.
func isBreakChar(c as string) {
    return $c == " " or $c == "/" or $c == "." or $c == "-" or $c == "_";
}

/**
 * Hard-fold one line so every piece fits `maxWidth` (points). Breaks at the last
 * space or seam punctuation before the overflow, or mid-token when there is none
 * (a bare URL, a slash-joined identifier). Unlike `wrapText`, it does not reflow
 * on every space - it only breaks where a line would otherwise run past the box -
 * so it is the right tool for a code line or an unbreakable token that must stay
 * on the page. A single character wider than `maxWidth` is emitted alone.
 * @param font {string} the standard-14 font
 * @param size {int} the point size
 * @param text {string} the line to fold (no embedded newlines)
 * @param maxWidth {int} the target width in points
 * @return {list of string} the fitted pieces (at least one)
 * @throws {Error} kind "pdf" for a width that is not positive
 */
export func foldLine(
    font as string,
    size as int,
    text as string,
    maxWidth as int) as list of string {
    checkWidth("foldLine", $maxWidth);
    def chars as list of string init strings.chars($text);
    def n as int init len($chars);
    # Measure the whole line in one encode + one cumulative advance pass: a
    # character's width is a cumulative difference and the folded remainder's a
    # cumulative subtraction, so folding a line measures nothing per character
    # and re-measures nothing after a break.
    def raw as bytes init winAnsi($text);
    def cum as list of int init emCum($font, $raw);
    def scale as float init convert.toFloat($size);
    def out as list of string init [];
    def cur as string init "";
    def curW as float init 0.0;
    def brk as int init -1;
    def limit as float init convert.toFloat($maxWidth);
    def i as int init 0;
    while ($i < $n) {
        def cw as float init convert.toFloat($cum[$i + 1] - $cum[$i]) * $scale / 1000;
        if ($cur != "" and $curW + $cw > $limit) {
            if ($brk >= 0) {
                $out[] = $cur[..$brk + 1];
                # The remainder is the chars from (i - len(cur)) to i: its width
                # is the cumulative difference over that run, no re-measure.
                $cur = $cur[$brk + 1..];
                $curW = convert.toFloat($cum[$i] - $cum[$i - len($cur)]) * $scale / 1000;
            } else {
                $out[] = $cur;
                $cur = "";
                $curW = 0.0;
            }
            $brk = -1;
        }
        $cur = $cur + $chars[$i];
        $curW = $curW + $cw;
        if (isBreakChar($chars[$i])) {
            $brk = len($cur) - 1;
        }
        $i = $i + 1;
    }
    if ($cur != "") {
        $out[] = $cur;
    }
    if (len($out) == 0) {
        $out[] = "";
    }
    return $out;
}

/**
 * Return `s` with every character the standard-14 fonts cannot encode (outside
 * WinAnsi / windows-1252) replaced by `replacement` ("" drops it). A clean string
 * (the common case) is returned unchanged after a single whole-string check, so
 * the per-character path runs only when there is something to replace. This lets
 * a caller keep one out-of-range glyph from aborting a whole render.
 * @param s {string} the text
 * @param replacement {string} the substitute for an un-encodable character
 * @return {string} the WinAnsi-safe text
 */
export func toWinAnsi(s as string, replacement as string) as string {
    def clean as bool init true;
    try {
        encoding.encode("windows-1252", $s);
    } catch (e) {
        $clean = false;
    }
    if ($clean) {
        return $s;
    }
    def out as list of string init [];
    for (def ch in strings.chars($s)) {
        def ok as bool init true;
        try {
            encoding.encode("windows-1252", $ch);
        } catch (e) {
            $ok = false;
        }
        if ($ok) {
            $out[] = $ch;
        } else {
            $out[] = $replacement;
        }
    }
    return strings.join($out, "");
}

/**
 * Word-wrap a standard-14 string to a maximum line width (points), returning the
 * lines. Existing newlines are honoured as hard breaks; runs of spaces collapse.
 * A word-wrapped line still wider than the box (an unbreakable token) is
 * hard-folded with `foldLine`, so no output line runs past `maxWidth`.
 * @param font {string} a standard-14 base font name
 * @param size {int} the font size in points
 * @param str {string} the text to wrap
 * @param maxWidth {int} the maximum line width in points
 * @return {list of string} the wrapped lines
 * @throws {Error} kind "pdf" for an unknown / metric-less font
 * @throws {Error} kind "pdf" for a character outside WinAnsi
 * @throws {Error} kind "pdf" for a width that is not positive
 */
export func wrapText(
    font as string,
    size as int,
    str as string,
    maxWidth as int) as list of string {
    checkWidth("wrapText", $maxWidth);
    def out as list of string init [];
    for (def seg in strings.split($str, "\n")) {
        for (def ln in wrapSegment($font, $size, $seg, $maxWidth)) {
            # A word-wrapped line still wider than the box holds an unbreakable
            # token (no space to break on); hard-fold it so it cannot run off the
            # page (fixes over-wide table cells and any other wrapText caller).
            if (measureText($font, $size, $ln) > convert.toFloat($maxWidth)) {
                for (def piece in foldLine($font, $size, $ln, $maxWidth)) {
                    $out[] = $piece;
                }
            } else {
                $out[] = $ln;
            }
        }
    }
    return $out;
}

/**
 * Word-wrap an embedded-font string to a maximum line width (points).
 * @param lf {LoadedFont} the embedded font
 * @param size {int} the font size in points
 * @param str {string} the text to wrap
 * @param maxWidth {int} the maximum line width in points
 * @return {list of string} the wrapped lines
 * @throws {Error} kind "pdf" for a width that is not positive
 */
export func wrapTextUnicode(
    lf as LoadedFont,
    size as int,
    str as string,
    maxWidth as int) as list of string {
    checkWidth("wrapTextUnicode", $maxWidth);
    def out as list of string init [];
    for (def seg in strings.split($str, "\n")) {
        for (def ln in wrapSegmentUnicode($lf, $size, $seg, $maxWidth)) {
            $out[] = $ln;
        }
    }
    return $out;
}

func validAlign(align as string) {
    return $align == "left" or $align == "right" or $align == "center" or $align == "justify";
}

# alignStart returns the left x of a line of width lineW inside an x..x+width box.
func alignStart(x as int, width as int, lineW as float, align as string) {
    if ($align == "right") {
        return $x + math.round($width - $lineW);
    }
    if ($align == "center") {
        return $x + math.round(($width - $lineW) / 2);
    }
    return $x;
}

/**
 * Flow standard-14 text into a column: word-wrap `str` to `width` points and draw
 * each line, the first line's baseline at (x, y) and each subsequent line
 * `leading` points lower. `align` is "left" / "right" / "center" / "justify"
 * (justify pads inter-word gaps on every line but the last of each paragraph).
 * The drawn block is `len(wrapText(...)) * leading` points tall.
 * @param pg {Page} the page
 * @param x {int} the column's left x in points
 * @param y {int} the first line's baseline y in points
 * @param width {int} the column width in points
 * @param font {string} a standard-14 base font name
 * @param size {int} the font size in points
 * @param leading {int} the line-to-line spacing in points
 * @param str {string} the text (newlines are hard breaks)
 * @param align {string} "left" / "right" / "center" / "justify"
 * @return {Page} a fresh page with the text block drawn
 * @throws {Error} kind "pdf" for an unknown align or font
 * @throws {Error} kind "pdf" for a character outside WinAnsi
 * @throws {Error} kind "pdf" for a width that is not positive
 */
export func textBlock(
    pg as Page,
    x as int,
    y as int,
    width as int,
    font as string,
    size as int,
    leading as int,
    str as string,
    align as string) as Page {
    if (not validAlign($align)) {
        fail("textBlock: unknown alignment '" + $align + "' (left / right / center / justify)");
    }
    checkWidth("textBlock", $width);
    # Each word is measured once; the lines are drawn as one batch of ops.
    def ops as list of DrawOp init [];
    def lineIdx as int init 0;
    for (def seg in strings.split($str, "\n")) {
        def part as BlockOps init stdParagraph(
            $x,
            $y - $lineIdx * $leading,
            $width,
            $font,
            $size,
            $leading,
            $seg,
            $align);
        for (def op in $part.ops) {
            $ops[] = $op;
        }
        $lineIdx = $lineIdx + $part.lines;
    }
    return draw($pg, $ops);
}

# BlockOps is one paragraph of a text block: the ops that draw it and the
# number of lines it takes (an empty paragraph takes one).
def struct BlockOps {
    ops as list of DrawOp,
    lines as int
};

# stdParagraph lays out one paragraph of textBlock, its first baseline at `y`.
# A justified line places each word by the widths the packing measured; a word
# wider than the column is hard-folded, as wrapText does.
func stdParagraph(
    x as int,
    y as int,
    width as int,
    font as string,
    size as int,
    leading as int,
    seg as string,
    align as string) {
    def out as BlockOps init BlockOps{ops: [], lines: 0};
    def words as list of string init nonEmptySplit($seg);
    if (len($words) == 0) {
        $out.lines = 1;
        return $out;
    }
    def spaceEm as int init measureEm($font, " ");
    def spaceW as float init ($spaceEm * $size) / 1000;
    def wordEm as list of int init [];
    def wordW as list of float init [];
    for (def w in $words) {
        def em as int init measureEm($font, $w);
        $wordEm[] = $em;
        $wordW[] = ($em * $size) / 1000;
    }
    def starts as list of int init packStarts($wordW, $spaceW, $width);
    $starts[] = len($words);
    for (def li in 0..len($starts) - 1) {
        def first as int init $starts[$li];
        def end as int init $starts[$li + 1];
        def em as int init ($end - $first - 1) * $spaceEm;
        for (def k in $first..$end) {
            $em = $em + $wordEm[$k];
        }
        def natural as float init ($em * $size) / 1000;
        def baseline as int init $y - $out.lines * $leading;
        if ($align == "justify" and $end < len($words) and $end - $first > 1) {
            # pad the inter-word gaps evenly
            def gap as float init ($width - $natural) / (0 + $end - $first - 1);
            def cx as float init convert.toFloat($x);
            for (def k in $first..$end) {
                $out.ops[] = DrawOp.Text{
                    x: math.round($cx),
                    y: $baseline,
                    font: $font,
                    size: $size,
                    str: $words[$k]
                };
                $cx = $cx + $wordW[$k] + $spaceW + $gap;
            }
            $out.lines = $out.lines + 1;
        } elseif ($natural > convert.toFloat($width)) {
            for (def piece in foldLine($font, $size, $words[$first], $width)) {
                $out.ops[] = DrawOp.Text{
                    x: alignStart($x, $width, measureText($font, $size, $piece), $align),
                    y: $y - $out.lines * $leading,
                    font: $font,
                    size: $size,
                    str: $piece
                };
                $out.lines = $out.lines + 1;
            }
        } else {
            $out.ops[] = DrawOp.Text{
                x: alignStart($x, $width, $natural, $align),
                y: $baseline,
                font: $font,
                size: $size,
                str: strings.join($words[$first..$end], " ")
            };
            $out.lines = $out.lines + 1;
        }
    }
    return $out;
}

/**
 * Flow embedded-font (Unicode) text into a column - `textBlock` for a font from
 * `loadFont` / `addFont`. Same wrapping / alignment / leading behaviour.
 * @param pg {Page} the page
 * @param x {int} the column's left x in points
 * @param y {int} the first line's baseline y in points
 * @param width {int} the column width in points
 * @param lf {LoadedFont} the embedded font
 * @param size {int} the font size in points
 * @param leading {int} the line-to-line spacing in points
 * @param str {string} the text (newlines are hard breaks)
 * @param align {string} "left" / "right" / "center" / "justify"
 * @return {Page} a fresh page with the text block drawn
 * @throws {Error} kind "pdf" for an unknown align
 * @throws {Error} kind "pdf" for a width that is not positive
 */
export func textBlockUnicode(
    pg as Page,
    x as int,
    y as int,
    width as int,
    lf as LoadedFont,
    size as int,
    leading as int,
    str as string,
    align as string) as Page {
    if (not validAlign($align)) {
        fail("textBlockUnicode: unknown alignment '" + $align +
            "' (left / right / center / justify)");
    }
    checkWidth("textBlockUnicode", $width);
    # The words are mapped and measured once per paragraph; the lines are drawn
    # as one batch of glyph ops.
    def upem as int init font.unitsPerEm($lf.f);
    def ops as list of DrawOp init [];
    def lineIdx as int init 0;
    for (def seg in strings.split($str, "\n")) {
        def part as BlockOps init uniParagraph(
            $x,
            $y - $lineIdx * $leading,
            $width,
            uniWords($lf, $seg),
            $lf.name,
            $upem,
            $size,
            $leading,
            $align);
        for (def op in $part.ops) {
            $ops[] = $op;
        }
        $lineIdx = $lineIdx + $part.lines;
    }
    return draw($pg, $ops);
}

# uniParagraph lays out one paragraph of textBlockUnicode (its words mapped by
# uniWords), its first baseline at `y`.
func uniParagraph(
    x as int,
    y as int,
    width as int,
    uw as UniWords,
    name as string,
    upem as int,
    size as int,
    leading as int,
    align as string) {
    def out as BlockOps init BlockOps{ops: [], lines: 0};
    def n as int init len($uw.words);
    if ($n == 0) {
        $out.lines = 1;
        return $out;
    }
    def spaceW as float init uniWidth($uw.spaceAdv, $size, $upem);
    def wordW as list of float init [];
    for (def a in $uw.adv) {
        $wordW[] = uniWidth($a, $size, $upem);
    }
    def starts as list of int init packStarts($wordW, $spaceW, $width);
    $starts[] = $n;
    for (def li in 0..len($starts) - 1) {
        def first as int init $starts[$li];
        def end as int init $starts[$li + 1];
        def baseline as int init $y - $out.lines * $leading;
        def units as int init ($end - $first - 1) * $uw.spaceAdv;
        for (def k in $first..$end) {
            $units = $units + $uw.adv[$k];
        }
        def natural as float init uniWidth($units, $size, $upem);
        if ($align == "justify" and $end < $n and $end - $first > 1) {
            # pad the inter-word gaps evenly
            def gap as float init ($width - $natural) / (0 + $end - $first - 1);
            def cx as float init convert.toFloat($x);
            for (def k in $first..$end) {
                $out.ops[] = DrawOp.Glyphs{
                    x: math.round($cx),
                    y: $baseline,
                    font: $name,
                    size: $size,
                    gids: $uw.gids[$k],
                    cps: $uw.cps[$k]
                };
                $cx = $cx + $wordW[$k] + $spaceW + $gap;
            }
        } else {
            $out.ops[] = uniLine(
                $x,
                $baseline,
                $width,
                $uw,
                $first,
                $end,
                $name,
                $size,
                $natural,
                $align);
        }
        $out.lines = $out.lines + 1;
    }
    return $out;
}

# uniLine is the glyph op drawing words first..end-1 of a paragraph as one
# single-spaced, aligned line.
func uniLine(
    x as int,
    baseline as int,
    width as int,
    uw as UniWords,
    first as int,
    end as int,
    name as string,
    size as int,
    natural as float,
    align as string) {
    def gids as list of int init [];
    def cps as list of int init [];
    for (def k in $first..$end) {
        if ($k > $first) {
            $gids[] = $uw.spaceGid;
            $cps[] = 32;
        }
        for (def g in $uw.gids[$k]) {
            $gids[] = $g;
        }
        for (def c in $uw.cps[$k]) {
            $cps[] = $c;
        }
    }
    return DrawOp.Glyphs{
        x: alignStart($x, $width, $natural, $align),
        y: $baseline,
        font: $name,
        size: $size,
        gids: $gids,
        cps: $cps
    };
}

# --- render (exported) ------------------------------------------------------

# strChunk builds one output byte segment from a string's UTF-8 bytes. render()
# collects segments in a list and joins them once (joinBytes); it never passes a
# growing buffer through a helper, because value semantics would deep-copy the
# whole buffer on every call and make render O(objects * output-size).
func strChunk(s as string) {
    return encoding.encode("utf-8", $s);
}

# zeroPad left-pads a number with zeros to a fixed width (for xref offsets).
func zeroPad(value as int, width as int) {
    def s as string init convert.toString($value);
    if (len($s) >= $width) {
        return $s;
    }
    return strings.replicate("0", $width - len($s)) + $s;
}

# collectFonts returns the distinct fonts used across all pages, in first-use order.
func collectFonts(doc as Document) {
    def names as list of string init [];
    for (def pg in $doc.pages) {
        for (def f in $pg.fonts) {
            if (not lists.contains($names, $f)) {
                $names[] = $f;
            }
        }
    }
    return $names;
}

# fontObjNum maps a font name to its object number.
func fontObjNum(fontNames as list of string, name as string, base as int) {
    def i as int init lists.indexOf($fontNames, $name);
    if ($i < 0) {
        return $base;
    }
    return $base + $i;
}

# --- embedded-font helpers (private) ----------------------------------------

# scaleMetric converts a value in font units to the 1000-unit em PDF text space.
func scaleMetric(v as int, upem as int) {
    def q as int init $v * 1000;
    if ($q >= 0) {
        return ($q + $upem // 2) // $upem;
    }
    return 0 - ((0 - $q + $upem // 2) // $upem);
}

# aggregateGlyphs collects every glyph an embedded font drew across all pages,
# returning a map from glyph id to a representative source codepoint. It takes the
# pages (not the whole Document) so it does not copy every embedded font's bytes
# on each call.
func aggregateGlyphs(pages as list of Page, fontName as string) {
    def m as map of int to int init {};
    for (def pg in $pages) {
        for (def gu in $pg.glyphUses) {
            if ($gu.font == $fontName and not maps.has($m, $gu.gid)) {
                $m[$gu.gid] = $gu.cp;
            }
        }
    }
    return $m;
}

# sortedGids returns a glyph-map's ids in ascending order.
func sortedGids(m as map of int to int) {
    return lists.sort(maps.keys($m));
}

# buildW renders a CIDFontType2 `W` widths array for the used glyphs (each in
# 1000-unit em space).
func buildW(fe as font.Font, gids as list of int, upem as int) {
    def advs as list of int init font.advances($fe, $gids); # one font copy, not one per glyph
    def parts as list of string init [];
    def i as int init 0;
    while ($i < len($gids)) {
        def w as int init scaleMetric($advs[$i], $upem);
        $parts[] = "{$gids[$i]} [{$w}]";
        $i = $i + 1;
    }
    return strings.join($parts, " ");
}

# toUnicodeHex renders a codepoint as UTF-16BE hex (a surrogate pair above the BMP).
func toUnicodeHex(cp as int) {
    def b as bytes;
    if ($cp < 0x10000) {
        $b[] = ($cp >> 8) & 0xff;
        $b[] = $cp & 0xff;
    } else {
        def v as int init $cp - 0x10000;
        def hi as int init 0xD800 + (($v >> 10) & 0x3FF);
        def lo as int init 0xDC00 + ($v & 0x3FF);
        $b[] = ($hi >> 8) & 0xff;
        $b[] = $hi & 0xff;
        $b[] = ($lo >> 8) & 0xff;
        $b[] = $lo & 0xff;
    }
    return strings.upper(encoding.toText("hex", $b));
}

# buildToUnicode builds the ToUnicode CMap stream body mapping each glyph id to
# its Unicode value, so a viewer can extract / copy the embedded text. Glyph 0
# stands for every character the font lacks, so it gets no value.
func buildToUnicode(used as list of int, m as map of int to int) {
    def gids as list of int init $used; # ascending
    if (len($gids) > 0 and $gids[0] == 0) {
        $gids = $gids[1..];
    }
    # Chars (each mapping line) collect and join once: growing `out` with `+`
    # per mapping is O(N^2) over the glyph count of a long document.
    def lines as list of string init [
        "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n",
        "/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n",
        "/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n",
        "1 begincodespacerange <0000> <FFFF> endcodespacerange\n"
    ];
    def i as int init 0;
    def n as int init len($gids);
    while ($i < $n) {
        def cnt as int init $n - $i;
        if ($cnt > 100) {
            $cnt = 100;
        }
        $lines[] = "{$cnt} beginbfchar\n";
        def j as int init 0;
        while ($j < $cnt) {
            def gid as int init $gids[$i + $j];
            $lines[] = "<" + hexGid($gid) + "> <" + toUnicodeHex($m[$gid]) + ">\n";
            $j = $j + 1;
        }
        $lines[] = "endbfchar\n";
        $i = $i + $cnt;
    }
    $lines[] = "endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n";
    return strings.join($lines, "");
}

# outlineField renders `/Key N 0 R` when N is a real object number, else "".
func outlineField(key as string, obj as int) {
    if ($obj > 0) {
        return " /" + $key + " {$obj} 0 R";
    }
    return "";
}

# buildOutlineObjects turns the flat, level-ordered outline entries into the PDF
# object bodies (the /Outlines root first, then one item per entry, in object-
# number order). Nesting is derived from `level`: an entry's parent is the nearest
# preceding entry of a smaller level; siblings share a parent; /Count is the run of
# following deeper entries (the entry's descendants). One pass over the entries
# with a stack of open ancestors (strictly increasing levels) finds every parent,
# sibling link and descendant count, so the outline costs O(entries). render has
# checked every page index. Returns the object strings ready to emit.
func buildOutlineObjects(
    outline as list of OutlineEntry,
    rootNum as int,
    itemNums as list of int,
    pageNum as list of int) {
    def n as int init len($outline);
    # Per entry: parent index (-1 = the root), next sibling, first / last child
    # and descendant count. Slot n of firstCh / lastCh stands for the root.
    def parentIdx as list of int init [];
    def prevSib as list of int init [];
    def nextSib as list of int init [];
    def firstCh as list of int init [];
    def lastCh as list of int init [];
    def cnt as list of int init [];
    def i as int init 0;
    while ($i <= $n) {
        $nextSib[] = -1;
        $firstCh[] = -1;
        $lastCh[] = -1;
        $cnt[] = 0;
        $i = $i + 1;
    }
    # stack[0..depth] holds the open ancestors; depth is its live height, so a
    # pop is a decrement, not a list copy
    def stack as list of int init [];
    def depth as int init 0;
    $i = 0;
    while ($i < $n) {
        def lvl as int init $outline[$i].level;
        # close every open entry at this level or deeper: its descendants are the
        # entries between it and this one
        while ($depth > 0 and $outline[$stack[$depth - 1]].level >= $lvl) {
            def top as int init $stack[$depth - 1];
            $cnt[$top] = $i - $top - 1;
            $depth = $depth - 1;
        }
        def par as int init -1;
        def slot as int init $n;
        if ($depth > 0) {
            $par = $stack[$depth - 1];
            $slot = $par;
        }
        $parentIdx[] = $par;
        $prevSib[] = $lastCh[$slot];
        if ($lastCh[$slot] == -1) {
            $firstCh[$slot] = $i;
        } else {
            $nextSib[$lastCh[$slot]] = $i;
        }
        $lastCh[$slot] = $i;
        if ($depth < len($stack)) {
            $stack[$depth] = $i;
        } else {
            $stack[] = $i;
        }
        $depth = $depth + 1;
        $i = $i + 1;
    }
    def d as int init 0;
    while ($d < $depth) {
        $cnt[$stack[$d]] = $n - $stack[$d] - 1;
        $d = $d + 1;
    }
    def objs as list of string init [];
    $objs[] = "{$rootNum} 0 obj\n<< /Type /Outlines" +
        outlineField("First", itemNum($itemNums, $firstCh[$n])) +
        outlineField("Last", itemNum($itemNums, $lastCh[$n])) +
        " /Count {$n} >>\nendobj\n";
    $i = 0;
    while ($i < $n) {
        def par as int init $rootNum;
        if ($parentIdx[$i] != -1) {
            $par = $itemNums[$parentIdx[$i]];
        }
        def countField as string init "";
        if ($cnt[$i] > 0) {
            $countField = " /Count " + convert.toString($cnt[$i]);
        }
        $objs[] = "{$itemNums[$i]} 0 obj\n<< /Title " +
            textString($outline[$i].title) +
            " /Parent {$par} 0 R" +
            outlineField("Prev", itemNum($itemNums, $prevSib[$i])) +
            outlineField("Next", itemNum($itemNums, $nextSib[$i])) +
            outlineField("First", itemNum($itemNums, $firstCh[$i])) +
            outlineField("Last", itemNum($itemNums, $lastCh[$i])) + $countField +
            " /Dest [" + convert.toString($pageNum[$outline[$i].page]) +
            " 0 R /XYZ null {$outline[$i].y} null] >>\nendobj\n";
        $i = $i + 1;
    }
    return $objs;
}

# itemNum maps an outline entry index to its object number (-1, no entry, to 0).
func itemNum(itemNums as list of int, idx as int) {
    if ($idx < 0) {
        return 0;
    }
    return $itemNums[$idx];
}

# annotsArray builds the ` /Annots [ ... ]` fragment for a page's link
# annotations (inline annotation dictionaries), or "" when the page has none.
# Each is a /Link with a URI action and an invisible border.
# uriAscii percent-encodes the UTF-8 bytes of every character of a URI outside
# printable ASCII (spaces and controls too): a PDF URI action holds 7-bit ASCII,
# and the WinAnsi string escape would refuse a non-Latin character or write a
# Latin-1 byte the viewer does not read as UTF-8. Text that is already ASCII,
# percent escapes included, is unchanged.
func uriAscii(uri as string) {
    if (regex.matches("^[!-~]*$", $uri)) {
        return $uri;
    }
    def out as list of string init [];
    for (def b in encoding.encode("utf-8", $uri)) {
        if ($b > 32 and $b < 127) {
            $out[] = convert.fromCodepoint($b);
        } else {
            $out[] = "%" + strings.upper(encoding.toText("hex", binary.make(1, $b)));
        }
    }
    return strings.join($out, "");
}

func annotsArray(pg as Page, printFlag as bool) {
    if (len($pg.annots) == 0) {
        return "";
    }
    def flag as string init "";
    if ($printFlag) {
        $flag = " /F 4";
    }
    def parts as list of string init [];
    for (def a in $pg.annots) {
        $parts[] = "<< /Type /Annot /Subtype /Link /Rect [{$a.x} {$a.y} " +
            "{$a.x + $a.width} {$a.y + $a.height}" +
            "] /Border [0 0 0]" + $flag + " /A " + annotAction($a) + " >>";
    }
    return " /Annots [" + strings.join($parts, " ") + "]";
}

# annotObj is the body of a tagged document's link annotation object: printed
# (/F 4), tied to its Link element (/StructParent) and described by the
# element's alternative text, else by its target (/Contents).
func annotObj(a as LinkAnnot, key as int, alt as string) {
    def contents as string init $alt;
    if ($contents == "") {
        $contents = $a.uri + $a.dest;
    }
    return "<< /Type /Annot /Subtype /Link /Rect [{$a.x} {$a.y} " +
        "{$a.x + $a.width} {$a.y + $a.height}] /Border [0 0 0] /F 4 /StructParent {$key}" +
        " /Contents " + textString($contents) + " /A " + annotAction($a) + " >>";
}

# annotAction is a link annotation's action dictionary: a GoTo to its named
# destination, else a URI action.
func annotAction(a as LinkAnnot) {
    if ($a.dest != "") {
        return "<< /Type /Action /S /GoTo /D " + destHex($a.dest) + " >>";
    }
    return "<< /Type /Action /S /URI /URI (" + escapeString(uriAscii($a.uri)) + ") >>";
}

# destHex is a destination name as a PDF hex string of its UTF-8 bytes, the
# form a name tree key and a GoTo action's /D take whatever the name holds.
func destHex(name as string) {
    return "<" + destKey($name) + ">";
}

# destKey is a destination name's UTF-8 bytes in lowercase hex, without the
# delimiters: these digits sort as the bytes they stand for (a prefix first),
# which the name tree's keys must.
func destKey(name as string) {
    return encoding.toText("hex", encoding.encode("utf-8", $name));
}

# checkDests vets the named destinations and the links to them, since a
# caller can edit a Document's fields after `destinations` checked them: each
# name is set, at most MAX_DEST_NAME bytes and unique, each page exists, each
# GoTo link names a destination the document holds and no link is both a URI
# and a GoTo.
func checkDests(doc as Document) {
    def names as map of string to bool init {};
    for (def d in $doc.dests) {
        if ($d.name == "" or len(encoding.encode("utf-8", $d.name)) > MAX_DEST_NAME) {
            fail("render: a destination name is empty or over " +
                convert.toString(MAX_DEST_NAME) + " bytes");
        }
        if (maps.has($names, $d.name)) {
            fail("render: two destinations are named '" + $d.name + "'");
        }
        if ($d.page < 0 or $d.page >= len($doc.pages)) {
            fail("render: destination '" + $d.name + "' points at page {$d.page}, " +
                "the document has " + convert.toString(len($doc.pages)) + " pages");
        }
        $names[$d.name] = true;
    }
    def p as int init 0;
    for (def pg in $doc.pages) {
        for (def a in $pg.annots) {
            if ($a.dest != "" and $a.uri != "") {
                fail("render: a link on page {$p + 1} has both a URI and a destination");
            }
            if ($a.dest != "" and not maps.has($names, $a.dest)) {
                fail("render: a link on page {$p + 1} jumps to '" + $a.dest +
                    "', which the document has no destination for");
            }
        }
        $p = $p + 1;
    }
}

# destTree is the body of the name tree of the named destinations: one leaf
# holding every name, sorted by its bytes, with its explicit destination.
func destTree(dests as list of NamedDest, pageNum as list of int) {
    def byKey as map of string to string init {};
    for (def d in $dests) {
        $byKey[destKey($d.name)] = "[{$pageNum[$d.page]} 0 R /XYZ null {$d.y} null]";
    }
    def parts as list of string init [];
    for (def k in lists.sort(maps.keys($byKey))) {
        $parts[] = "<" + $k + "> " + $byKey[$k];
    }
    return "<< /Names [" + strings.join($parts, " ") + "] >>";
}

# substPage fills the %page% / %pages% placeholders of a header / footer slot.
# The tokens are percent-delimited (like `intl`), not brace-delimited, so they do
# not collide with Jennifer's own `{expr}` string interpolation.
func substPage(s as string, pageNr as int, total as int) {
    def out as string init strings.replace($s, "%page%", convert.toString($pageNr));
    return strings.replace($out, "%pages%", convert.toString($total));
}

# drawLabel draws one header (isHeader) or footer onto a page: the left / centre /
# right slots (alignment measured with the font metrics), the colour, and an
# optional separating rule. Placeholders are already resolved for (pageNr, total).
# slotLink adds a link annotation over a header / footer slot drawn at (x, baseline)
# with width `w`, so the slot's text becomes a clickable link to `uri`. The rect
# covers the text's descenders and ascenders. A "" uri is a no-op.
func slotLink(pg as Page, x as int, w as int, baseline as int, size as int, uri as string) {
    if ($uri == "") {
        return $pg;
    }
    return link($pg, $x, $baseline - $size // 4, $w, $size + $size // 4, $uri);
}

func drawLabel(
    pg as Page,
    label as PageLabel,
    pageNr as int,
    total as int,
    isHeader as bool,
    fonts as list of LoadedFont) {
    def baseline as int init $label.margin;
    if ($isHeader) {
        $baseline = $pg.height - $label.margin;
    }
    def left as string init substPage($label.left, $pageNr, $total);
    def center as string init substPage($label.center, $pageNr, $total);
    def right as string init substPage($label.right, $pageNr, $total);
    # The label's font: a standard-14 one, or an embedded font by its name.
    def face as LoadedFont;
    def embedded as bool init not isStandardFont($label.font);
    if ($embedded) {
        def found as bool init false;
        for (def lf in $fonts) {
            if ($lf.name == $label.font) {
                $face = $lf;
                $found = true;
            }
        }
        if (not $found) {
            fail("render: the running header or footer font '" + $label.font +
                "' is neither a standard-14 font nor an embedded font of the document");
        }
    }
    # Set the label colour explicitly (the body content may have left a different
    # fill / stroke colour), then restore black afterwards.
    $pg = color($pg, $label.red, $label.green, $label.blue);
    if (len($left) > 0) {
        $pg = labelText($pg, $label, $embedded, $face, $label.margin, $baseline, $left);
        if ($label.leftUri != "") {
            def lw as int init labelWidth($label, $embedded, $face, $left);
            $pg = slotLink($pg, $label.margin, $lw, $baseline, $label.size, $label.leftUri);
        }
    }
    if (len($center) > 0) {
        def cw as int init labelWidth($label, $embedded, $face, $center);
        def cx as int init ($pg.width - $cw) // 2;
        $pg = labelText($pg, $label, $embedded, $face, $cx, $baseline, $center);
        $pg = slotLink($pg, $cx, $cw, $baseline, $label.size, $label.centerUri);
    }
    if (len($right) > 0) {
        def rw as int init labelWidth($label, $embedded, $face, $right);
        def rx as int init $pg.width - $label.margin - $rw;
        $pg = labelText($pg, $label, $embedded, $face, $rx, $baseline, $right);
        $pg = slotLink($pg, $rx, $rw, $baseline, $label.size, $label.rightUri);
    }
    if ($label.border) {
        # A rule below a header, above a footer.
        def ly as int init $baseline + $label.size;
        if ($isHeader) {
            $ly = $baseline - $label.size // 2;
        }
        $pg = line($pg, $label.margin, $ly, $pg.width - $label.margin, $ly);
    }
    $pg = color($pg, 0, 0, 0);
    return $pg;
}

# labelText draws one slot of a label in its standard-14 or embedded font.
func labelText(
    pg as Page,
    label as PageLabel,
    embedded as bool,
    face as LoadedFont,
    x as int,
    baseline as int,
    str as string) {
    if ($embedded) {
        return textUnicode($pg, $x, $baseline, $face, $label.size, $str);
    }
    return text($pg, $x, $baseline, $label.font, $label.size, $str);
}

# labelWidth is the width of one slot's text in the label's font, in whole
# points.
func labelWidth(label as PageLabel, embedded as bool, face as LoadedFont, str as string) {
    if ($embedded) {
        return math.round(measureTextUnicode($face, $label.size, $str));
    }
    return math.round(measureText($label.font, $label.size, $str));
}

# applyHeadersFooters bakes the running header / footer onto every page just before
# serialization, once the total page count is known. Drawing through `text` / `line`
# registers the label font in each page's resources, so the later font collection
# sees it. A no-op when neither is set. In a tagged document each label is a
# pagination artifact, and a label link (which no structure element could
# claim) is refused.
func applyHeadersFooters(doc as Document) {
    if (not $doc.headerOn and not $doc.footerOn) {
        return $doc;
    }
    def tagged as bool init len($doc.structure) > 0;
    if ($tagged) {
        for (def lbl in [$doc.header, $doc.footer]) {
            if ($lbl.leftUri != "" or $lbl.centerUri != "" or $lbl.rightUri != "") {
                fail("render: a running header or footer link cannot be tagged; a tagged " +
                    "document has no link outside its structure");
            }
        }
    }
    def total as int init len($doc.pages);
    def out as list of Page init [];
    def p as int init 0;
    while ($p < $total) {
        def pg as Page init $doc.pages[$p];
        if ($doc.headerOn) {
            if ($tagged) {
                $pg.content = $pg.content + "/Artifact <</Type /Pagination /Subtype " +
                    "/Header>> BDC\n";
            }
            $pg = drawLabel($pg, $doc.header, $p + 1, $total, true, $doc.embedded);
            if ($tagged) {
                $pg.content = $pg.content + END_CHUNK;
            }
        }
        if ($doc.footerOn) {
            if ($tagged) {
                $pg.content = $pg.content + "/Artifact <</Type /Pagination /Subtype " +
                    "/Footer>> BDC\n";
            }
            $pg = drawLabel($pg, $doc.footer, $p + 1, $total, false, $doc.embedded);
            if ($tagged) {
                $pg.content = $pg.content + END_CHUNK;
            }
        }
        $out[] = $pg;
        $p = $p + 1;
    }
    $doc.pages = $out;
    return $doc;
}

# checkResources vets every value render writes into a PDF dictionary from a
# caller-reachable field, since Page, LoadedFont and Image are plain structs a
# caller can edit after the builders checked them: the standard-14 fonts, the
# embedded fonts and the images the pages drew with (checkDrawn), each embedded
# font's and image's resource name (unique, a letter then letters / digits, a
# font's not a standard-14 name), and each image's colour space, filter and
# decode array, which must be ones loadImage / imageFrom produce.
func checkResources(doc as Document) {
    for (def pg in $doc.pages) {
        for (def fn in $pg.fonts) {
            if (not isStandardFont($fn)) {
                fail("render: page font '" + $fn + "' is not a standard-14 font");
            }
        }
    }
    def seen as map of string to bool init {};
    def glyphCount as map of string to int init {};
    for (def lf in $doc.embedded) {
        checkName($lf.name, "render: embedded font");
        if (isStandardFont($lf.name)) {
            fail("render: embedded font '" + $lf.name + "' is named like a standard-14 font");
        }
        if (maps.has($seen, $lf.name)) {
            fail("render: two embedded fonts are named '" + $lf.name + "'");
        }
        $seen[$lf.name] = true;
        $glyphCount[$lf.name] = $lf.f.numGlyphs;
    }
    def seenImg as map of string to bool init {};
    for (def img in $doc.images) {
        checkName($img.name, "render: image");
        if (maps.has($seenImg, $img.name)) {
            fail("render: two images are named '" + $img.name + "'");
        }
        $seenImg[$img.name] = true;
        if (not validColorSpace($img.colorSpace)) {
            fail("render: image '" + $img.name + "' has an unknown colour space");
        }
        if ($img.filter != "FlateDecode" and $img.filter != "DCTDecode") {
            fail("render: image '" + $img.name + "' has an unknown filter");
        }
        if ($img.decode != "" and $img.decode != CMYK_INVERT_DECODE) {
            fail("render: image '" + $img.name + "' has an unknown decode array");
        }
    }
    def p as int init 1;
    for (def pg in $doc.pages) {
        checkDrawn($pg, $p, $glyphCount, $seenImg);
        $p = $p + 1;
    }
}

# checkDrawn refuses a page that draws in an embedded font or an image the
# document does not hold, or a glyph its font does not have.
func checkDrawn(
    pg as Page,
    p as int,
    glyphCount as map of string to int,
    images as map of string to bool) {
    for (def gu in $pg.glyphUses) {
        if (not maps.has($glyphCount, $gu.font)) {
            fail("render: page {$p} draws in the font '" + $gu.font +
                "', which is not registered (addFont)");
        }
        if ($gu.gid < 0 or $gu.gid >= $glyphCount[$gu.font]) {
            fail("render: page {$p} draws glyph {$gu.gid} of the font '" + $gu.font +
                "', which has {$glyphCount[$gu.font]} glyphs");
        }
    }
    for (def name in $pg.images) {
        if (not maps.has($images, $name)) {
            fail("render: page {$p} draws the image '" + $name +
                "', which is not registered (addImage)");
        }
    }
}

# The decode array of an inverted (Adobe) CMYK JPEG.
def const CMYK_INVERT_DECODE as string init " /Decode [1 0 1 0 1 0 1 0]";

# validColorSpace reports whether `cs` is a colour space loadImage / imageFrom
# write: a device space, or an RGB palette of 1-256 entries as hex.
func validColorSpace(cs as string) {
    if ($cs == "/DeviceGray" or $cs == "/DeviceRGB" or $cs == "/DeviceCMYK") {
        return true;
    }
    return len($cs) <= 1600 and
        regex.matches('^\[/Indexed /DeviceRGB [0-9]{1,3} <([0-9a-f]{6})+>\]$', $cs);
}

/**
 * Render the document to PDF bytes (PDF 1.7). Any running header / footer is drawn
 * onto every page first. Content streams are FlateDecode-compressed; standard-14
 * fonts become shared Type1 objects and each embedded font a Type0 / CIDFontType2
 * with an embedded FontFile2 and a ToUnicode map. Registered images become image
 * XObjects (with a soft-mask XObject when they carry alpha). An outline (bookmarks)
 * is emitted when the document has any, with the catalog set to open the bookmark
 * panel, and the named destinations as the catalog's `/Dests` name tree. Objects are numbered
 * dynamically, so any mix of pages, fonts, images, and resources references correctly.
 * @param doc {Document} the document to render
 * @return {bytes} the PDF file contents
 * @throws {Error} kind "pdf" for a header / footer character outside WinAnsi
 * @throws {Error} kind "pdf" for a document with no pages, or a bookmark whose page
 *   index is past the last page
 * @throws {Error} kind "pdf" for a page font that is not standard-14, an embedded
 *   font or image name that is malformed or repeated, an embedded font named like
 *   a standard-14 font, or an image colour space, filter or decode array that
 *   loadImage / imageFrom do not write
 * @throws {Error} kind "pdf" for a page that draws in an embedded font or an
 *   image the document does not hold, or a glyph id its font does not have
 * @throws {Error} kind "pdf" for a claimed conformance the document breaks
 *   (`conformance`)
 * @throws {Error} kind "pdf" for a destination name that is empty, over 32767
 *   bytes or repeated, a destination past the last page, a link to a name the
 *   document has no destination for, or a link with both a URI and a
 *   destination
 * @throws {Error} kind "pdf" for a page that leaves a marked-content sequence
 *   or artifact open
 */
export func render(doc as Document) as bytes {
    if (len($doc.pages) == 0) {
        fail("render: the document has no pages (a PDF needs at least one)");
    }
    for (def ent in $doc.outline) {
        if ($ent.page < 0 or $ent.page >= len($doc.pages)) {
            fail("render: bookmark '" + $ent.title + "' points at page {$ent.page}, " +
                "the document has " + convert.toString(len($doc.pages)) + " pages");
        }
    }
    def open as int init 0;
    while ($open < len($doc.pages)) {
        if ($doc.pages[$open].openTags != 0) {
            fail("render: page {$open} leaves " + convert.toString($doc.pages[$open].openTags) +
                " marked-content sequence(s) open (end each with endTag)");
        }
        $open = $open + 1;
    }
    $doc = applyHeadersFooters($doc);
    checkResources($doc);
    checkDests($doc);
    checkLang($doc.lang, "render");
    checkClaims($doc);
    def tagged as bool init len($doc.structure) > 0;
    def plan as TagPlan;
    if ($tagged) {
        $plan = tagPlan($doc);
    }
    def claims as bool init $doc.pdfua or $doc.pdfa != "";
    def numPages as int init len($doc.pages);
    def fontNames as list of string init collectFonts($doc);
    def numFonts as int init len($fontNames);
    def numEmbed as int init len($doc.embedded);
    def numImages as int init len($doc.images);
    def hasInfo as bool init len($doc.info) > 0;

    # --- assign object numbers: catalog, pages, per-page (dict + content),
    # standard-14 fonts, embedded fonts (5 objects each), info ---
    def next as int init 3;
    def pageNum as list of int init [];
    def contentNum as list of int init [];
    def p as int init 0;
    while ($p < $numPages) {
        $pageNum[] = $next;
        $next = $next + 1;
        $contentNum[] = $next;
        $next = $next + 1;
        $p = $p + 1;
    }
    def std14Base as int init $next;
    $next = $next + $numFonts;
    # per embedded font, in emission order: FontFile2, FontDescriptor,
    # CIDFontType2, Type0, ToUnicode.
    def embFile as list of int init [];
    def embDesc as list of int init [];
    def embCid as list of int init [];
    def embType0 as list of int init [];
    def embToUni as list of int init [];
    def e as int init 0;
    while ($e < $numEmbed) {
        $embFile[] = $next;
        $next = $next + 1;
        $embDesc[] = $next;
        $next = $next + 1;
        $embCid[] = $next;
        $next = $next + 1;
        $embType0[] = $next;
        $next = $next + 1;
        $embToUni[] = $next;
        $next = $next + 1;
        $e = $e + 1;
    }
    # per image: the image XObject, plus a soft-mask XObject when it has alpha.
    def imgNum as list of int init [];
    def smaskNum as list of int init [];
    def imgIndex as map of string to int init {};
    def im as int init 0;
    while ($im < $numImages) {
        $imgIndex[$doc.images[$im].name] = $im;
        $imgNum[] = $next;
        $next = $next + 1;
        if ($doc.images[$im].hasSmask) {
            $smaskNum[] = $next;
            $next = $next + 1;
        } else {
            $smaskNum[] = 0;
        }
        $im = $im + 1;
    }
    def infoNum as int init 0;
    if ($hasInfo) {
        $infoNum = $next;
        $next = $next + 1;
    }
    # outline: the /Outlines root, then one object per entry (emitted last)
    def hasOutline as bool init len($doc.outline) > 0;
    def outlineRoot as int init 0;
    def outlineItems as list of int init [];
    if ($hasOutline) {
        $outlineRoot = $next;
        $next = $next + 1;
        def oi as int init 0;
        while ($oi < len($doc.outline)) {
            $outlineItems[] = $next;
            $next = $next + 1;
            $oi = $oi + 1;
        }
    }
    # the named destinations: one name tree leaf
    def destsNum as int init 0;
    if (len($doc.dests) > 0) {
        $destsNum = $next;
        $next = $next + 1;
    }
    # a tagged document: the StructTreeRoot, the ParentTree, one object per
    # element, one per link annotation (per page, in order)
    def structRoot as int init 0;
    def parentTreeNum as int init 0;
    def elemNum as list of int init [];
    def annotNum as list of list of int init [];
    def annotCount as int init 0;
    if ($tagged) {
        $structRoot = $next;
        $parentTreeNum = $next + 1;
        $next = $next + 2;
        for (def se in $doc.structure) {
            $elemNum[] = $next;
            $next = $next + 1;
        }
        for (def pg in $doc.pages) {
            def nums as list of int init [];
            for (def a in $pg.annots) {
                $nums[] = $next;
                $next = $next + 1;
            }
            $annotNum[] = $nums;
            $annotCount = $annotCount + len($nums);
        }
    }
    # a conformance claim: the XMP metadata, and PDF/A's output profile
    def metaNum as int init 0;
    def iccNum as int init 0;
    if ($claims) {
        $metaNum = $next;
        $next = $next + 1;
    }
    if ($doc.pdfa != "") {
        $iccNum = $next;
        $next = $next + 1;
    }
    def totalObjs as int init $next - 1;

    # Output is assembled as a list of byte segments joined once at the end
    # (joinBytes), not appended into a single growing buffer: passing a growing
    # `bytes` through an append helper deep-copies the whole buffer per object
    # (value semantics), which made render O(objects * output-size). Each object
    # pushes O(1) segments; `offsets` records each object's SEGMENT index, resolved
    # to a byte offset by one prefix-sum pass before the xref table is written.
    def segs as list of bytes init [];
    def offsets as list of int init [];

    # header + binary marker comment (four high bytes)
    $segs[] = strChunk("%PDF-1.7\n");
    def marker as bytes;
    $marker[] = 0x25;
    $marker[] = 0xE2;
    $marker[] = 0xE3;
    $marker[] = 0xCF;
    $marker[] = 0xD3;
    $marker[] = 0x0A;
    $segs[] = $marker;

    # obj 1: catalog
    $offsets[] = len($segs);
    def catExtra as string init "";
    if ($hasOutline) {
        $catExtra = " /Outlines {$outlineRoot} 0 R /PageMode /UseOutlines";
    }
    if ($destsNum > 0) {
        $catExtra = $catExtra + " /Names << /Dests {$destsNum} 0 R >>";
    }
    if ($tagged) {
        $catExtra = $catExtra + " /StructTreeRoot {$structRoot} 0 R /MarkInfo << /Marked true >>" +
            " /ViewerPreferences << /DisplayDocTitle true >>";
    }
    if ($doc.lang != "") {
        $catExtra = $catExtra + " /Lang " + textString($doc.lang);
    }
    if ($claims) {
        $catExtra = $catExtra + " /Metadata {$metaNum} 0 R";
    }
    if ($iccNum > 0) {
        $catExtra = $catExtra + outputIntent($iccNum);
    }
    $segs[] = strChunk("1 0 obj\n<< /Type /Catalog /Pages 2 0 R" + $catExtra + " >>\nendobj\n");

    # obj 2: page tree
    def kids as string init "";
    $p = 0;
    while ($p < $numPages) {
        if ($p > 0) {
            $kids = $kids + " ";
        }
        $kids = $kids + "{$pageNum[$p]} 0 R";
        $p = $p + 1;
    }
    $offsets[] = len($segs);
    $segs[] = strChunk("2 0 obj\n<< /Type /Pages /Kids [" + $kids + "] /Count " +
        convert.toString($numPages) +
        " >>\nendobj\n");

    # per page: the page dict and its (compressed) content stream
    $p = 0;
    while ($p < $numPages) {
        def pg as Page init $doc.pages[$p];
        def fontDict as string init "";
        for (def fn in $pg.fonts) {
            $fontDict = $fontDict + "/" + $fn + " " +
                convert.toString(fontObjNum($fontNames, $fn, $std14Base)) + " 0 R ";
        }
        # every embedded font is listed on every page (harmless if unused there)
        def ei as int init 0;
        while ($ei < $numEmbed) {
            $fontDict = $fontDict + "/" + $doc.embedded[$ei].name + " {$embType0[$ei]} 0 R ";
            $ei = $ei + 1;
        }
        def res as string init "/Font << " + $fontDict + ">>";
        # only the images the page draws, in registration order: every image on
        # every page would grow as pages x images
        def drawn as list of int init [];
        for (def name in $pg.images) {
            $drawn[] = $imgIndex[$name];
        }
        if (len($drawn) == 0 and strings.contains($pg.content, " Do")) {
            for (def xi in 0..$numImages) { # content the caller wrote: any image may be in it
                $drawn[] = $xi;
            }
        }
        if (len($drawn) > 0) {
            def xobjDict as string init "";
            for (def xi in lists.sort($drawn)) {
                $xobjDict = $xobjDict + "/" + $doc.images[$xi].name + " {$imgNum[$xi]} 0 R ";
            }
            $res = $res + " /XObject << " + $xobjDict + ">>";
        }
        def annots as string init annotsArray($pg, $doc.pdfa != "");
        if ($tagged) {
            $annots = " /StructParents {$p} /Tabs /S";
            if (len($pg.annots) > 0) {
                def refs as list of string init [];
                for (def an in $annotNum[$p]) {
                    $refs[] = "{$an} 0 R";
                }
                $annots = $annots + " /Annots [" + strings.join($refs, " ") + "]";
            }
        }
        $offsets[] = len($segs);
        $segs[] = strChunk(convert.toString($pageNum[$p]) +
            " 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 {$pg.width} {$pg.height}" +
            "] /Resources << " + $res + " >> /Contents {$contentNum[$p]} 0 R" + $annots +
            " >>\nendobj\n");

        def comp as bytes init compress.pack("zlib", encoding.encode("utf-8", $pg.content));
        $offsets[] = len($segs);
        $segs[] = strChunk("{$contentNum[$p]} 0 obj\n<< /Length " +
            convert.toString(len($comp)) +
            " /Filter /FlateDecode >>\nstream\n");
        $segs[] = $comp;
        $segs[] = strChunk("\nendstream\nendobj\n");
        $p = $p + 1;
    }

    # standard-14 font objects (shared)
    def f as int init 0;
    while ($f < $numFonts) {
        $offsets[] = len($segs);
        # Symbol and ZapfDingbats carry their own built-in encodings; forcing
        # /WinAnsiEncoding on them remaps their glyphs, so omit /Encoding there.
        def enc as string init " /Encoding /WinAnsiEncoding";
        if ($fontNames[$f] == "Symbol" or $fontNames[$f] == "ZapfDingbats") {
            $enc = "";
        }
        $segs[] = strChunk(convert.toString($std14Base + $f) +
            " 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /" +
            $fontNames[$f] + $enc + " >>\nendobj\n");
        $f = $f + 1;
    }

    # embedded fonts: FontFile2, FontDescriptor, CIDFontType2, Type0, ToUnicode
    $e = 0;
    while ($e < $numEmbed) {
        def lf as LoadedFont init $doc.embedded[$e];
        def fe as font.Font init $lf.f;
        def upem as int init font.unitsPerEm($fe);
        def base as string init pdfName(font.name($fe));
        if ($base == "") {
            $base = $lf.name; # the font has no family name
        }
        def gmap as map of int to int init aggregateGlyphs($doc.pages, $lf.name);
        def gids as list of int init sortedGids($gmap);

        # FontFile2 (the raw font program, FlateDecode-compressed)
        def raw as bytes init font.data($fe);
        def fcomp as bytes init compress.pack("zlib", $raw);
        $offsets[] = len($segs);
        $segs[] = strChunk("{$embFile[$e]} 0 obj\n<< /Length " +
            convert.toString(len($fcomp)) +
            " /Length1 " + convert.toString(len($raw)) + " /Filter /FlateDecode >>\nstream\n");
        $segs[] = $fcomp;
        $segs[] = strChunk("\nendstream\nendobj\n");

        # FontDescriptor
        def bb as list of int init font.bbox($fe);
        def cap as int init font.capHeight($fe);
        if ($cap == 0) {
            $cap = font.ascender($fe);
        }
        $offsets[] = len($segs);
        $segs[] = strChunk(convert.toString($embDesc[$e]) +
            " 0 obj\n<< /Type /FontDescriptor /FontName /" + $base +
            " /Flags 4 /FontBBox [" + convert.toString(scaleMetric($bb[0], $upem)) + " " +
            convert.toString(scaleMetric($bb[1], $upem)) + " " +
            convert.toString(scaleMetric($bb[2], $upem)) + " " +
            convert.toString(scaleMetric($bb[3], $upem)) +
            "] /ItalicAngle 0 /Ascent " + convert.toString(scaleMetric(font.ascender($fe), $upem)) +
            " /Descent " + convert.toString(scaleMetric(font.descender($fe), $upem)) +
            " /CapHeight " + convert.toString(scaleMetric($cap, $upem)) +
            " /StemV 80 /FontFile2 {$embFile[$e]} 0 R >>\nendobj\n");

        # CIDFontType2 (descendant)
        $offsets[] = len($segs);
        $segs[] = strChunk(convert.toString($embCid[$e]) +
            " 0 obj\n<< /Type /Font /Subtype /CIDFontType2 /BaseFont /" + $base +
            " /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>" +
            " /FontDescriptor {$embDesc[$e]} 0 R /CIDToGIDMap /Identity /DW 1000 /W [" +
            buildW($fe, $gids, $upem) +
            "] >>\nendobj\n");

        # Type0 (composite)
        $offsets[] = len($segs);
        $segs[] = strChunk(convert.toString($embType0[$e]) +
            " 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /" + $base +
            " /Encoding /Identity-H /DescendantFonts [{$embCid[$e]}" +
            " 0 R] /ToUnicode {$embToUni[$e]} 0 R >>\nendobj\n");

        # ToUnicode CMap
        def cmap as bytes init encoding.encode("utf-8", buildToUnicode($gids, $gmap));
        $offsets[] = len($segs);
        $segs[] = strChunk("{$embToUni[$e]} 0 obj\n<< /Length " +
            convert.toString(len($cmap)) +
            " >>\nstream\n");
        $segs[] = $cmap;
        $segs[] = strChunk("\nendstream\nendobj\n");
        $e = $e + 1;
    }

    # image XObjects: each image, plus a soft-mask XObject when it has alpha
    $im = 0;
    while ($im < $numImages) {
        def img as Image init $doc.images[$im];
        def smaskRef as string init "";
        if ($img.hasSmask) {
            $smaskRef = " /SMask {$smaskNum[$im]} 0 R";
        }
        def dp as string init "";
        if ($img.predictor == 15) {
            $dp = " /DecodeParms << /Predictor 15 /Colors {$img.colors}" +
                " /BitsPerComponent {$img.bits} /Columns {$img.width} >>";
        }
        $offsets[] = len($segs);
        $segs[] = strChunk(convert.toString($imgNum[$im]) +
            " 0 obj\n<< /Type /XObject /Subtype /Image /Width {$img.width}" +
            " /Height {$img.height} /ColorSpace " + $img.colorSpace +
            " /BitsPerComponent {$img.bits} /Filter /" + $img.filter +
            $dp + $img.decode + $smaskRef + " /Length " + convert.toString(len($img.data)) +
            " >>\nstream\n");
        $segs[] = $img.data;
        $segs[] = strChunk("\nendstream\nendobj\n");

        if ($img.hasSmask) {
            $offsets[] = len($segs);
            $segs[] = strChunk(convert.toString($smaskNum[$im]) +
                " 0 obj\n<< /Type /XObject /Subtype /Image /Width " +
                "{$img.width} /Height {$img.height}" +
                " /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode /Length " +
                convert.toString(len($img.smask)) + " >>\nstream\n");
            $segs[] = $img.smask;
            $segs[] = strChunk("\nendstream\nendobj\n");
        }
        $im = $im + 1;
    }

    # info dictionary (document metadata), when any field is set
    if ($hasInfo) {
        def dict as string init "";
        for (def key in $doc.info) {
            checkInfoKey($key);
            $dict = $dict + "/" + pdfName($key) + " " + textString($doc.info[$key]) + " ";
        }
        $offsets[] = len($segs);
        $segs[] = strChunk("{$infoNum} 0 obj\n<< " + $dict + ">>\nendobj\n");
    }

    # outline (bookmark) objects: the /Outlines root, then one per entry, in
    # object-number order (so the offsets stay in step).
    if ($hasOutline) {
        def outObjs as list of string init buildOutlineObjects(
            $doc.outline,
            $outlineRoot,
            $outlineItems,
            $pageNum);
        for (def obj in $outObjs) {
            $offsets[] = len($segs);
            $segs[] = strChunk($obj);
        }
    }

    # the named destinations' name tree
    if ($destsNum > 0) {
        $offsets[] = len($segs);
        $segs[] = strChunk("{$destsNum} 0 obj\n" + destTree($doc.dests, $pageNum) +
            "\nendobj\n");
    }

    # the structure tree: its root, the ParentTree, the elements, then the
    # link annotations, in object-number order
    if ($tagged) {
        def rootRefs as list of string init [];
        for (def r in $plan.roots) {
            $rootRefs[] = "{$elemNum[$r]} 0 R";
        }
        $offsets[] = len($segs);
        $segs[] = strChunk("{$structRoot} 0 obj\n<< /Type /StructTreeRoot /K [" +
            strings.join($rootRefs, " ") + "] /ParentTree {$parentTreeNum} 0 R" +
            " /ParentTreeNextKey {$numPages + $annotCount} >>\nendobj\n");
        $offsets[] = len($segs);
        $segs[] = strChunk("{$parentTreeNum} 0 obj\n" + parentTreeObj($plan, $elemNum) +
            "\nendobj\n");
        def ei2 as int init 0;
        while ($ei2 < len($doc.structure)) {
            $offsets[] = len($segs);
            $segs[] = strChunk("{$elemNum[$ei2]} 0 obj\n" +
                structElemObj($doc, $plan, $ei2, $elemNum, $structRoot, $pageNum, $annotNum) +
                "\nendobj\n");
            $ei2 = $ei2 + 1;
        }
        def key as int init $numPages;
        def ap as int init 0;
        for (def pg in $doc.pages) {
            def ai as int init 0;
            for (def a in $pg.annots) {
                def owner as int init $plan.annots[$ap][$ai];
                $offsets[] = len($segs);
                $segs[] = strChunk("{$annotNum[$ap][$ai]} 0 obj\n" +
                    annotObj($a, $key, $doc.structure[$owner].alt) + "\nendobj\n");
                $key = $key + 1;
                $ai = $ai + 1;
            }
            $ap = $ap + 1;
        }
    }

    # the XMP metadata (uncompressed, as PDF/A requires) and the output profile
    if ($claims) {
        def xmp as bytes init encoding.encode("utf-8", xmpPacket($doc));
        $offsets[] = len($segs);
        $segs[] = strChunk("{$metaNum} 0 obj\n<< /Type /Metadata /Subtype /XML /Length " +
            convert.toString(len($xmp)) + " >>\nstream\n");
        $segs[] = $xmp;
        $segs[] = strChunk("\nendstream\nendobj\n");
    }
    if ($iccNum > 0) {
        def icc as bytes init compress.pack("zlib", srgbProfile());
        $offsets[] = len($segs);
        $segs[] = strChunk("{$iccNum} 0 obj\n<< /N 3 /Length " + convert.toString(len($icc)) +
            " /Filter /FlateDecode >>\nstream\n");
        $segs[] = $icc;
        $segs[] = strChunk("\nendstream\nendobj\n");
    }

    # Resolve each object's recorded SEGMENT index to a byte offset. segOff[i] is
    # the byte offset of segment i (prefix sum of segment lengths); segOff[len] is
    # the total content length, which is where the xref table starts. All content
    # segments are in place now, so this single pass replaces what a running
    # len($buf) gave before - without the per-object whole-buffer copy.
    def segOff as list of int init [];
    def acc as int init 0;
    def si as int init 0;
    def nseg as int init len($segs);
    while ($si < $nseg) {
        $segOff[] = $acc;
        $acc = $acc + len($segs[$si]);
        $si = $si + 1;
    }
    $segOff[] = $acc;
    def oi as int init 0;
    while ($oi < len($offsets)) {
        $offsets[$oi] = $segOff[$offsets[$oi]];
        $oi = $oi + 1;
    }
    def xrefOffset as int init $segOff[$nseg];

    # cross-reference table
    $segs[] = strChunk("xref\n0 {$totalObjs + 1}\n");
    $segs[] = strChunk("0000000000 65535 f \n");
    def k as int init 0;
    while ($k < len($offsets)) {
        $segs[] = strChunk(zeroPad($offsets[$k], 10) + " 00000 n \n");
        $k = $k + 1;
    }

    # trailer
    def trailerInfo as string init "";
    if ($hasInfo) {
        $trailerInfo = " /Info {$infoNum} 0 R";
    }
    # A conformance claim carries the file identifier, here a digest of the
    # body, so the output stays the same bytes run to run.
    if ($claims) {
        def digest as bytes init hash.compute("sha256", binary.join($segs));
        def id as string init encoding.toText("hex", $digest[..16]);
        $trailerInfo = $trailerInfo + " /ID [<" + $id + "> <" + $id + ">]";
    }
    $segs[] = strChunk("trailer\n<< /Size {$totalObjs + 1} /Root 1 0 R" +
        $trailerInfo +
        " >>\nstartxref\n{$xrefOffset}\n%%EOF\n");
    return binary.join($segs);
}
