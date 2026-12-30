# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

# A hand-rolled SFNT font parser: its glyph decoder legitimately runs past the
# L201 statement-count limit. Every other lint check stays active.
# lint-disable-file: L201

/**
 * A pure-Jennifer TrueType / OpenType (SFNT) font parser: read a `.ttf` / `.otf`
 * from `bytes` and expose its metrics, character map, and glyph outlines. No Go,
 * no dependency - just the `bytes` type and the bitwise operators for the
 * big-endian tables - so it runs on **both binaries**.
 *
 * Both outline backends ship: the **TrueType `glyf`** backend (simple and
 * composite glyphs, quadratic curves) and the **CFF / PostScript** backend for
 * OpenType `OTTO` fonts (a Type2 charstring interpreter with global / local
 * subroutines and CID-keyed FDArray / FDSelect, so CJK fonts outline too),
 * detected on parse; a CFF glyph's cubic curves render as native `C` segments in
 * `glyphPath` and are approximated as quadratics in the `Glyph` struct. It parses
 * the core tables - `head`, `cmap` (formats 4 and 12), `maxp` / `hhea` / `hmtx`,
 * `OS/2` (vertical metrics), the legacy `kern` table, `loca` / `glyf` or `CFF `,
 * and `name`.
 *
 * @module font
 * @note No shaping, CFF2, variable axes or hinting.
 * @example
 * use io;
 * import "font.j" as font;
 * def f as font.Font init font.open("/usr/share/fonts/TTF/DejaVuSans.ttf");
 * io.printf("family %s, %d upem\n", font.name($f), font.unitsPerEm($f));
 * io.printf("<path d=\"%s\"/>\n", font.glyphPath($f, 65));   # the letter 'A'
 */
use encoding;
use fs;
use convert;
use strings;
use maps;
use math;
use binary;
include "./font_cff.inc.j";

# ---- big-endian byte readers ----
#
# Two unsigned bytes read faster by indexing than through binary.readUint
# (measured: 1.10 vs 1.27 us per read); four bytes and signed values read
# faster through binary.

func ubyte(b as bytes, o as int) {
    return $b[$o];
}
func ushort(b as bytes, o as int) {
    return ($b[$o] << 8) | $b[$o + 1];
}
func ulong(b as bytes, o as int) {
    return binary.readUint("be", $b, $o, 4);
}
func sshort(b as bytes, o as int) {
    return binary.readInt("be", $b, $o, 2);
}
func sbyte(b as bytes, o as int) {
    return binary.readInt("be", $b, $o, 1);
}
func tag(b as bytes, o as int) {
    return encoding.decode("utf-8", $b[$o..$o + 4]);
}

# ---- data ----

/**
 * A point in a glyph contour, in font-unit coordinates.
 * @field x {int} the x coordinate
 * @field y {int} the y coordinate
 * @field onCurve {bool} whether the point is on the curve (else a quadratic control point)
 */
export def struct Point {
    x as int,
    y as int,
    onCurve as bool
};

/**
 * One closed contour of a glyph: its ordered points.
 * @field points {list of Point} the contour points
 */
export def struct Contour {
    points as list of Point
};

/**
 * A glyph outline: its contours, advance width, and bounding box, all in font
 * units. An empty glyph (e.g. a space) has no contours.
 * @field advance {int} the horizontal advance width
 * @field xMin {int} the bounding-box minimum x
 * @field yMin {int} the bounding-box minimum y
 * @field xMax {int} the bounding-box maximum x
 * @field yMax {int} the bounding-box maximum y
 * @field contours {list of Contour} the glyph contours
 */
export def struct Glyph {
    advance as int,
    xMin as int,
    yMin as int,
    xMax as int,
    yMax as int,
    contours as list of Contour
};

/**
 * A parsed font. Holds the raw bytes plus the table offsets and header values
 * needed to answer metric / cmap / outline queries; glyph outlines are decoded
 * on demand.
 * @field data {bytes} the raw font file
 * @field unitsPerEm {int} the em square size (the coordinate scale)
 * @field numGlyphs {int} the number of glyphs
 * @field longLoca {bool} whether the loca table uses 32-bit offsets
 * @field numHMetrics {int} the number of long horizontal metrics
 * @field loca {int} the loca table offset
 * @field glyf {int} the glyf table offset
 * @field glyfLen {int} the glyf table length in bytes
 * @field hmtx {int} the hmtx table offset
 * @field cmapSub {int} the chosen cmap subtable offset
 * @field cmapFmt {int} the chosen cmap subtable format (4 or 12)
 * @field family {string} the font family name
 * @field ascender {int} the typographic ascender (OS/2 sTypoAscender, else hhea)
 * @field descender {int} the typographic descender (negative; OS/2 sTypoDescender, else hhea)
 * @field lineGap {int} the typographic line gap (OS/2 sTypoLineGap, else hhea)
 * @field capHeight {int} the capital height (OS/2 sCapHeight; 0 when unavailable)
 * @field xHeight {int} the x-height (OS/2 sxHeight; 0 when unavailable)
 * @field kern {int} the kern-table offset (0 when the font has no kern table)
 * @field cff {int} the CFF-table offset (0 for a TrueType/glyf font)
 * @field cffEnd {int} the offset just past the CFF table (0 for a TrueType/glyf font, as
 *   the other cff fields)
 * @field cffCharStrings {int} the CFF CharStrings INDEX offset
 * @field cffGlobalSubrs {int} the CFF global subroutine INDEX offset
 * @field cffLocalSubrs {int} the CFF local subroutine INDEX offset (0 when there is none)
 * @field cffFdSelect {int} the FDSelect offset of a CID-keyed CFF font (else 0)
 * @field cffFdArray {int} the FDArray INDEX offset of a CID-keyed CFF font (else 0)
 * @field xMin {int} the font bounding-box minimum x (head xMin)
 * @field yMin {int} the font bounding-box minimum y (head yMin)
 * @field xMax {int} the font bounding-box maximum x (head xMax)
 * @field yMax {int} the font bounding-box maximum y (head yMax)
 */
export def struct Font {
    data as bytes,
    unitsPerEm as int,
    numGlyphs as int,
    longLoca as bool,
    numHMetrics as int,
    loca as int,
    glyf as int,
    glyfLen as int,
    hmtx as int,
    cmapSub as int,
    cmapFmt as int,
    family as string,
    ascender as int,
    descender as int,
    lineGap as int,
    capHeight as int,
    xHeight as int,
    kern as int,
    cff as int,
    cffEnd as int,
    cffCharStrings as int,
    cffGlobalSubrs as int,
    cffLocalSubrs as int,
    cffFdSelect as int,
    cffFdArray as int,
    xMin as int,
    yMin as int,
    xMax as int,
    yMax as int
};

# ---- parse ----

/**
 * Parse a TrueType / OpenType (SFNT) font from its bytes - a `glyf` (TrueType)
 * or `CFF ` (OpenType/PostScript) outline font.
 * @param b {bytes} the font file contents
 * @return {Font} the parsed font
 * @throws {Error} kind "font" on a malformed font: an unrecognised container,
 *   a missing, repeated, truncated or out-of-file table, unitsPerEm outside
 *   16..16384, numHMetrics outside 1..numGlyphs, an indexToLocFormat other than
 *   0 / 1, no Unicode cmap subtable in format 4 or 12, a malformed kern table
 *   or family name
 */
export func parse(b as bytes) as Font {
    # parse walks attacker-shaped bytes: a bogus table count or offset can index
    # past the buffer deep in a reader (cmap, name, metrics, loca / glyf) and
    # surface as kind "runtime" (a bytes-index fault or an invalid-UTF-8 decode).
    # Wrap the whole parse so a malformed font fails with the module's own kind
    # "font" (the documented contract); see malformed for what passes through.
    try {
        return parseFont($b);
    } catch (e) {
        malformed($e, "font.parse");
    }
}

# passesThrough reports whether an error kind is one a reader's catch must pass
# on unchanged: the module's own "font", and the generic kinds - "limit" (a
# reached budget: subroutine or composite depth, operations, components),
# "cancelled" (the task running the read was cancelled), "timeout", "closed",
# "value" and "net". Only a raw fault ("runtime") means a malformed font.
func passesThrough(kind as string) {
    return $kind == "font" or $kind == "limit" or $kind == "cancelled" or $kind == "timeout" or
        $kind == "closed" or $kind == "value" or $kind == "net";
}

# malformed re-throws an error raised while reading a font's bytes as kind
# "font": a bogus offset or count deep in a table reader otherwise surfaces as a
# generic "runtime" index fault. A kind passesThrough accepts is re-thrown as it
# is.
func malformed(e as Error, where as string) {
    if (passesThrough($e.kind)) {
        throw $e;
    }
    throw Error{kind: "font", message: $where + ": malformed font: " + $e.message};
}

func parseFont(b as bytes) {
    if (len($b) < 12) {
        throw Error{kind: "font", message: "font.parse: too short to be a font"};
    }
    def version as int init ulong($b, 0);
    # 0x00010000 / "true" are TrueType-outline SFNTs; "OTTO" carries CFF
    # (PostScript) outlines. A collection ("ttcf") is not read.
    def isCff as bool init $version == 1330926671; # "OTTO"
    if (not ($isCff or $version == 65536 or $version == 1953658213)) {
        throw Error{kind: "font", message: "font.parse: unrecognised sfnt version"};
    }
    def numTables as int init ushort($b, 4);
    if (12 + $numTables * 16 > len($b)) {
        throw Error{kind: "font", message: "font.parse: the table directory runs past the end"};
    }
    # Offsets and lengths of every table; a table must lie inside the file and
    # appear once.
    def tables as map of string to int init {};
    def lengths as map of string to int init {};
    for (def i in 0..$numTables) {
        def rec as int init 12 + $i * 16;
        def name as string init tag($b, $rec);
        if (maps.has($tables, $name)) {
            throw Error{kind: "font", message: "font.parse: table '" + $name + "' appears twice"};
        }
        def off as int init ulong($b, $rec + 8);
        def length as int init ulong($b, $rec + 12);
        if ($off + $length > len($b)) {
            throw Error{
                kind: "font",
                message: "font.parse: table '" + $name + "' runs past the end of the file"
            };
        }
        $tables[$name] = $off;
        $lengths[$name] = $length;
    }
    requireTable($tables, "head");
    requireTable($tables, "maxp");
    requireTable($tables, "hhea");
    requireTable($tables, "hmtx");
    requireTable($tables, "cmap");
    def cffOff as int init 0;
    def cffTables as Cff;
    def locaOff as int init 0;
    def glyfOff as int init 0;
    if ($isCff) {
        requireTable($tables, "CFF ");
        $cffOff = $tables["CFF "];
        $cffTables = cffContext($b, $cffOff, $cffOff + $lengths["CFF "]);
    } else {
        requireTable($tables, "loca");
        requireTable($tables, "glyf");
        $locaOff = $tables["loca"];
        $glyfOff = $tables["glyf"];
    }

    requireLength($lengths, "head", 54);
    requireLength($lengths, "maxp", 6);
    requireLength($lengths, "hhea", 36);
    def head as int init $tables["head"];
    def upem as int init ushort($b, $head + 18);
    def locFormat as int init sshort($b, $head + 50);
    if ($locFormat != 0 and $locFormat != 1) {
        throw Error{
            kind: "font",
            message: "font.parse: indexToLocFormat " + convert.toString($locFormat) +
                " is neither 0 nor 1"
        };
    }
    def longLoca as bool init $locFormat == 1;
    def numGlyphs as int init ushort($b, $tables["maxp"] + 4);
    def numHMetrics as int init ushort($b, $tables["hhea"] + 34);
    # The OpenType spec allows unitsPerEm 16..16384; 0 would divide every
    # scaled metric by zero.
    if ($upem < 16 or $upem > 16384) {
        throw Error{
            kind: "font",
            message: "font.parse: unitsPerEm " + convert.toString($upem) + " outside 16..16384"
        };
    }
    # hmtx holds numHMetrics long metrics, at least one (the advance of every
    # later glyph repeats the last), and never more than there are glyphs.
    if ($numHMetrics < 1 or $numHMetrics > $numGlyphs) {
        throw Error{
            kind: "font",
            message: "font.parse: numHMetrics " + convert.toString($numHMetrics) + " outside 1.." +
                convert.toString($numGlyphs) + " (numGlyphs)"
        };
    }

    requireLength($lengths, "hmtx", $numHMetrics * 4 + ($numGlyphs - $numHMetrics) * 2);
    def glyfLen as int init 0;
    if (not $isCff) {
        def locaEntry as int init 2;
        if ($longLoca) {
            $locaEntry = 4;
        }
        requireLength($lengths, "loca", ($numGlyphs + 1) * $locaEntry);
        $glyfLen = $lengths["glyf"];
    }

    def chosen as list of int init pickCmap($b, $tables["cmap"], $lengths["cmap"]);
    def vm as list of int init verticalMetrics($b, $tables, $lengths);
    def kernOff as int init 0;
    if (maps.has($tables, "kern")) {
        $kernOff = $tables["kern"];
        checkKern($b, $kernOff, $lengths["kern"]);
    }

    return Font{
        data: $b,
        unitsPerEm: $upem,
        numGlyphs: $numGlyphs,
        longLoca: $longLoca,
        numHMetrics: $numHMetrics,
        loca: $locaOff,
        glyf: $glyfOff,
        glyfLen: $glyfLen,
        hmtx: $tables["hmtx"],
        cmapSub: $chosen[0],
        cmapFmt: $chosen[1],
        family: readFamily($b, $tables, $lengths),
        ascender: $vm[0],
        descender: $vm[1],
        lineGap: $vm[2],
        capHeight: $vm[3],
        xHeight: $vm[4],
        kern: $kernOff,
        cff: $cffOff,
        cffEnd: $cffTables.end,
        cffCharStrings: $cffTables.charStrings,
        cffGlobalSubrs: $cffTables.gsubr,
        cffLocalSubrs: $cffTables.lsubr,
        cffFdSelect: $cffTables.fdselect,
        cffFdArray: $cffTables.fdarray,
        xMin: sshort($b, $head + 36),
        yMin: sshort($b, $head + 38),
        xMax: sshort($b, $head + 40),
        yMax: sshort($b, $head + 42)
    };
}

# verticalMetrics returns [ascender, descender, lineGap, capHeight, xHeight]. The
# ascender / descender / lineGap come from OS/2 sTypo* when the OS/2 table is
# present (else the hhea values); capHeight / xHeight need OS/2 version 2+.
func verticalMetrics(b as bytes, tables as map of string to int, lengths as map of string to int) {
    def hhea as int init $tables["hhea"];
    def asc as int init sshort($b, $hhea + 4);
    def desc as int init sshort($b, $hhea + 6);
    def gap as int init sshort($b, $hhea + 8);
    def cap as int init 0;
    def xh as int init 0;
    if (maps.has($tables, "OS/2")) {
        def os2 as int init $tables["OS/2"];
        requireLength($lengths, "OS/2", 78);
        def ver as int init ushort($b, $os2);
        if ($ver >= 2) {
            requireLength($lengths, "OS/2", 96);
        }
        $asc = sshort($b, $os2 + 68);
        $desc = sshort($b, $os2 + 70);
        $gap = sshort($b, $os2 + 72);
        if ($ver >= 2) {
            $xh = sshort($b, $os2 + 86);
            $cap = sshort($b, $os2 + 88);
        }
    }
    return [$asc, $desc, $gap, $cap, $xh];
}

func requireTable(tables as map of string to int, name as string) {
    if (not maps.has($tables, $name)) {
        throw Error{kind: "font", message: "font.parse: missing required table '" + $name + "'"};
    }
}

# requireLength throws kind "font" when table `name` is shorter than `need`
# bytes: its fields would be read from the next table.
func requireLength(lengths as map of string to int, name as string, need as int) {
    if ($lengths[$name] < $need) {
        throw Error{
            kind: "font",
            message: "font.parse: table '" + $name + "' is " + convert.toString($lengths[$name]) +
                " bytes, shorter than the " + convert.toString($need) + " it needs"
        };
    }
}

/**
 * Load and parse a font from a file path.
 * @param path {string} the .ttf / .otf file path
 * @return {Font} the parsed font
 * @throws {Error} on a read or parse error
 */
export func open(path as string) as Font {
    return parse(fs.readBytes($path));
}

# ---- cmap ----

# pickCmap chooses the best Unicode subtable and returns [absOffset, format].
# Only formats 4 and 12 are read, on the Unicode platform (0) or Windows Unicode
# (3,1 / 3,10). Format 12 covers more than the BMP, so it wins over format 4;
# between equals, Windows wins over the Unicode platform. Other subtables (a
# format-14 variation table, Mac encodings) are skipped; a font with no readable
# one is refused rather than mapping every codepoint to .notdef.
func pickCmap(b as bytes, cmap as int, cmapLen as int) {
    if ($cmapLen < 4) {
        throw Error{kind: "font", message: "font.parse: cmap table too short"};
    }
    def n as int init ushort($b, $cmap + 2);
    if (4 + $n * 8 > $cmapLen) {
        throw Error{kind: "font", message: "font.parse: cmap encoding records run past the table"};
    }
    def best as int init -1;
    def bestScore as int init -1;
    for (def i in 0..$n) {
        def rec as int init $cmap + 4 + $i * 8;
        def plat as int init ushort($b, $rec);
        def enc as int init ushort($b, $rec + 2);
        def rel as int init ulong($b, $rec + 4);
        if ($rel + 2 > $cmapLen) {
            throw Error{
                kind: "font",
                message: "font.parse: a cmap subtable lies outside the table"
            };
        }
        def fmt as int init ushort($b, $cmap + $rel);
        def unicode as bool init $plat == 0 or ($plat == 3 and ($enc == 1 or $enc == 10));
        if ($unicode and ($fmt == 4 or $fmt == 12)) {
            def score as int init 0;
            if ($fmt == 12) {
                $score = 2;
            }
            if ($plat == 3) {
                $score = $score + 1;
            }
            if ($score > $bestScore) {
                $bestScore = $score;
                $best = $cmap + $rel;
            }
        }
    }
    if ($best < 0) {
        throw Error{
            kind: "font",
            message: "font.parse: no Unicode cmap subtable in format 4 or 12"
        };
    }
    def fmt as int init ushort($b, $best);
    def end as int init $cmap + $cmapLen;
    if ($fmt == 4) {
        def segBytes as int init ushort($b, $best + 6);
        def length as int init ushort($b, $best + 2);
        if ($segBytes == 0 or ($segBytes % 2) != 0 or $length < 16 + 4 * $segBytes or
            $best + $length > $end) {
            throw Error{kind: "font", message: "font.parse: malformed format-4 cmap subtable"};
        }
    } else {
        if ($best + 16 > $end or $best + 16 + 12 * ulong($b, $best + 12) > $end) {
            throw Error{kind: "font", message: "font.parse: malformed format-12 cmap subtable"};
        }
    }
    return [$best, $fmt];
}

# glyphIndex maps a codepoint to a glyph id via the chosen cmap subtable.
func glyphIndex(f as Font, cp as int) {
    def gid as int init 0;
    if ($f.cmapFmt == 12) {
        $gid = coverageLookup($f.data, $f.cmapSub, $cp);
    } elseif ($f.cmapFmt == 4) {
        $gid = segmentLookup($f.data, $f.cmapSub, $cp);
    }
    checkGid($gid, $f.numGlyphs, $cp);
    return $gid;
}

# checkGid throws kind "font" for a glyph id the cmap gives a codepoint that is
# past the font's last glyph: a malformed cmap, whose outline, advance and PDF
# glyph would otherwise be read from unrelated bytes.
func checkGid(gid as int, numGlyphs as int, cp as int) {
    if ($gid >= $numGlyphs) {
        throw Error{
            kind: "font",
            message: "font: cmap maps codepoint " + convert.toString($cp) + " to glyph " +
                convert.toString($gid) + ", past the font's " + convert.toString($numGlyphs) +
                " glyphs"
        };
    }
}

# firstSegment returns the index of the first format-4 segment whose end code is
# >= cp (segCount when none): the end codes are sorted, so binary-search them.
func firstSegment(b as bytes, endCodes as int, segCount as int, cp as int) {
    def lo as int init 0;
    def hi as int init $segCount;
    while ($lo < $hi) {
        def mid as int init ($lo + $hi) // 2;
        def eo as int init $endCodes + $mid * 2;
        if ((($b[$eo] << 8) | $b[$eo + 1]) < $cp) {
            $lo = $mid + 1;
        } else {
            $hi = $mid;
        }
    }
    return $lo;
}

# throwCmapOverrun refuses a format-4 range offset pointing past its subtable,
# where the glyph id would be read from unrelated bytes.
func throwCmapOverrun(cp as int) {
    throw Error{
        kind: "font",
        message: "font: the cmap entry of codepoint " + convert.toString($cp) +
            " lies outside its subtable"
    };
}

# segmentLookup is the segment-mapping (BMP) lookup.
func segmentLookup(b as bytes, sub as int, cp as int) {
    if ($cp > 65535) {
        return 0;
    }
    def segBytes as int init ushort($b, $sub + 6);
    def segCount as int init $segBytes // 2;
    def endCodes as int init $sub + 14;
    def startCodes as int init $endCodes + $segBytes + 2;
    def idDeltas as int init $startCodes + $segBytes;
    def idRangeOffsets as int init $idDeltas + $segBytes;
    def i as int init firstSegment($b, $endCodes, $segCount, $cp);
    if ($i >= $segCount) {
        return 0;
    }
    def startc as int init ushort($b, $startCodes + $i * 2);
    if ($cp < $startc) {
        return 0;
    }
    def ro as int init ushort($b, $idRangeOffsets + $i * 2);
    if ($ro == 0) {
        return ($cp + sshort($b, $idDeltas + $i * 2)) % 65536;
    }
    # idRangeOffset indexes into the glyphIdArray that follows.
    def gidAddr as int init $idRangeOffsets + $i * 2 + $ro + ($cp - $startc) * 2;
    if ($gidAddr + 2 > $sub + ushort($b, $sub + 2)) {
        throwCmapOverrun($cp);
    }
    def gid as int init ushort($b, $gidAddr);
    if ($gid == 0) {
        return 0;
    }
    return ($gid + sshort($b, $idDeltas + $i * 2)) % 65536;
}

# coverageLookup is the segmented-coverage lookup (full Unicode range). The
# groups are sorted by start code, so binary-search them (a CJK font has
# thousands of groups; a linear scan per lookup is far too slow).
func coverageLookup(b as bytes, sub as int, cp as int) {
    def nGroups as int init ulong($b, $sub + 12);
    def lo as int init 0;
    def hi as int init $nGroups - 1;
    while ($lo <= $hi) {
        def mid as int init ($lo + $hi) // 2;
        def g as int init $sub + 16 + $mid * 12;
        def startc as int init ulong($b, $g);
        def endc as int init ulong($b, $g + 4);
        if ($cp < $startc) {
            $hi = $mid - 1;
        } elseif ($cp > $endc) {
            $lo = $mid + 1;
        } else {
            return ulong($b, $g + 8) + ($cp - $startc);
        }
    }
    return 0;
}

# ---- metrics ----

/**
 * The font's units-per-em (the coordinate scale of every outline / metric).
 * @param f {Font} the font
 * @return {int} units per em
 */
export func unitsPerEm(f as Font) as int {
    return $f.unitsPerEm;
}

/**
 * The font family name.
 * @param f {Font} the font
 * @return {string} the family name
 */
export func name(f as Font) as string {
    return $f.family;
}

/**
 * The typographic ascender in font units (OS/2 `sTypoAscender`, else the hhea
 * ascent). The distance from the baseline to the top of the em box.
 * @param f {Font} the font
 * @return {int} the ascender
 */
export func ascender(f as Font) as int {
    return $f.ascender;
}

/**
 * The typographic descender in font units (OS/2 `sTypoDescender`, else hhea).
 * Conventionally negative (below the baseline).
 * @param f {Font} the font
 * @return {int} the descender
 */
export func descender(f as Font) as int {
    return $f.descender;
}

/**
 * The typographic line gap in font units (OS/2 `sTypoLineGap`, else hhea): the
 * recommended extra leading between lines. Line height = ascender - descender +
 * lineGap.
 * @param f {Font} the font
 * @return {int} the line gap
 */
export func lineGap(f as Font) as int {
    return $f.lineGap;
}

/**
 * The capital height in font units (OS/2 `sCapHeight`): the height of a flat
 * capital such as `H`. 0 when the font has no OS/2 v2+ table.
 * @param f {Font} the font
 * @return {int} the cap height, or 0 when unavailable
 */
export func capHeight(f as Font) as int {
    return $f.capHeight;
}

/**
 * The x-height in font units (OS/2 `sxHeight`): the height of a lowercase `x`.
 * 0 when the font has no OS/2 v2+ table.
 * @param f {Font} the font
 * @return {int} the x-height, or 0 when unavailable
 */
export func xHeight(f as Font) as int {
    return $f.xHeight;
}

# checkGlyphId throws kind "font" for a glyph id outside 0..numGlyphs-1, whose
# advance or outline would be read from unrelated bytes.
func checkGlyphId(gid as int, numGlyphs as int, where as string) {
    if ($gid < 0 or $gid >= $numGlyphs) {
        throw Error{
            kind: "font",
            message: $where + ": glyph id " + convert.toString($gid) + " outside 0.." +
                convert.toString($numGlyphs - 1)
        };
    }
}

# advanceOf reads the horizontal advance of a glyph id from hmtx.
func advanceOf(f as Font, gid as int) {
    checkGlyphId($gid, $f.numGlyphs, "font");
    if ($gid < $f.numHMetrics) {
        return ushort($f.data, $f.hmtx + $gid * 4);
    }
    return ushort($f.data, $f.hmtx + ($f.numHMetrics - 1) * 4);
}

/**
 * The horizontal advance width of the glyph for a codepoint, in font units.
 * @param f {Font} the font
 * @param cp {int} the Unicode codepoint
 * @return {int} the advance width
 */
export func advance(f as Font, cp as int) as int {
    try {
        return advanceOf($f, glyphIndex($f, $cp));
    } catch (e) {
        malformed($e, "font.advance");
    }
}

/**
 * The glyph id (index) a codepoint maps to through the font's character map, or 0
 * (`.notdef`) when the font lacks the codepoint. The identifier a PDF embeds
 * under Identity encoding.
 * @param f {Font} the font
 * @param cp {int} the Unicode codepoint
 * @return {int} the glyph id
 */
export func glyphId(f as Font, cp as int) as int {
    try {
        return glyphIndex($f, $cp);
    } catch (e) {
        malformed($e, "font.glyphId");
    }
}

/**
 * The horizontal advance width of a glyph id, in font units (the raw hmtx metric,
 * for building a PDF `W` widths array keyed by glyph / CID).
 * @param f {Font} the font
 * @param gid {int} the glyph id
 * @return {int} the advance width
 * @throws {Error} kind "font" for a glyph id outside 0..numGlyphs-1
 */
export func advanceGid(f as Font, gid as int) as int {
    try {
        return advanceOf($f, $gid);
    } catch (e) {
        malformed($e, "font.advanceGid");
    }
}

/**
 * Batch glyph-id lookup: map a list of codepoints to their glyph ids in one call.
 * Prefer this over calling `glyphId` per character: one call walks the whole list
 * with the character-map lookup inlined, where a per-character loop pays a
 * module call and a lookup setup per codepoint (about a third less time on a
 * 20,000-character text).
 * @param f {Font} the font
 * @param cps {list of int} the codepoints
 * @return {list of int} the glyph ids, in order
 */
export func glyphIds(f as Font, cps as list of int) as list of int {
    try {
        # cmapBatch reads the font bytes with direct indexing and inlines the
        # format-4 / format-12 lookups, so the batch makes one call, not one per
        # codepoint.
        return cmapBatch($f.data, $f.cmapFmt, $f.cmapSub, $f.numGlyphs, $cps);
    } catch (e) {
        malformed($e, "font.glyphIds");
    }
}

# cmapBatch maps a list of codepoints to glyph ids in one pass, indexing the
# font bytes `d` directly (the format-4 / format-12 lookups inlined, so there is
# no call per codepoint). Semantics match glyphIndex, the numGlyphs check too.
# A text repeats few distinct codepoints, so each is looked up once and then
# read from `seen`: a binary search costs about ten byte reads per step.
func cmapBatch(d as bytes, fmt as int, sub as int, numGlyphs as int, cps as list of int) {
    def out as list of int init [];
    def seen as map of int to int init {};
    if ($fmt == 4) {
        def segBytes as int init ($d[$sub + 6] << 8) | $d[$sub + 7];
        def segCount as int init $segBytes // 2;
        def subEnd as int init $sub + (($d[$sub + 2] << 8) | $d[$sub + 3]);
        def endCodes as int init $sub + 14;
        def startCodes as int init $endCodes + $segBytes + 2;
        def idDeltas as int init $startCodes + $segBytes;
        def idRangeOffsets as int init $idDeltas + $segBytes;
        for (def cp in $cps) {
            if (maps.has($seen, $cp)) {
                $out[] = $seen[$cp];
                continue;
            }
            def gid as int init 0;
            def i as int init $segCount;
            if ($cp <= 65535) {
                $i = firstSegment($d, $endCodes, $segCount, $cp);
            }
            if ($i < $segCount) {
                def so as int init $startCodes + $i * 2;
                def startc as int init ($d[$so] << 8) | $d[$so + 1];
                if ($cp >= $startc) {
                    def roAddr as int init $idRangeOffsets + $i * 2;
                    def ro as int init ($d[$roAddr] << 8) | $d[$roAddr + 1];
                    def dAddr as int init $idDeltas + $i * 2;
                    def delta as int init binary.readInt("be", $d, $dAddr, 2);
                    if ($ro == 0) {
                        $gid = ($cp + $delta) % 65536;
                    } else {
                        def gAddr as int init $roAddr + $ro + ($cp - $startc) * 2;
                        if ($gAddr + 2 > $subEnd) {
                            throwCmapOverrun($cp);
                        }
                        def raw as int init ($d[$gAddr] << 8) | $d[$gAddr + 1];
                        if ($raw != 0) {
                            $gid = ($raw + $delta) % 65536;
                        }
                    }
                }
            }
            if ($gid >= $numGlyphs) {
                checkGid($gid, $numGlyphs, $cp);
            }
            $seen[$cp] = $gid;
            $out[] = $gid;
        }
    } elseif ($fmt == 12) {
        def nGroups as int init binary.readUint("be", $d, $sub + 12, 4);
        for (def cp in $cps) {
            if (maps.has($seen, $cp)) {
                $out[] = $seen[$cp];
                continue;
            }
            def gid as int init 0;
            def lo as int init 0;
            def hi as int init $nGroups - 1;
            while ($lo <= $hi) {
                def mid as int init ($lo + $hi) // 2;
                def g as int init $sub + 16 + $mid * 12;
                def startc as int init binary.readUint("be", $d, $g, 4);
                def endc as int init binary.readUint("be", $d, $g + 4, 4);
                if ($cp < $startc) {
                    $hi = $mid - 1;
                } elseif ($cp > $endc) {
                    $lo = $mid + 1;
                } else {
                    $gid = binary.readUint("be", $d, $g + 8, 4) + ($cp - $startc);
                    $lo = $hi + 1;
                }
            }
            if ($gid >= $numGlyphs) {
                checkGid($gid, $numGlyphs, $cp);
            }
            $seen[$cp] = $gid;
            $out[] = $gid;
        }
    } else {
        for (def cp in $cps) {
            $out[] = 0;
        }
    }
    return $out;
}

/**
 * Batch advance-width lookup: the advances (font units) for a list of glyph ids,
 * in one call, the same values `advanceGid` gives. Prefer this over `advanceGid`
 * per glyph (see `glyphIds`).
 * @param f {Font} the font
 * @param gids {list of int} the glyph ids
 * @return {list of int} the advance widths, in order
 * @throws {Error} kind "font" for a glyph id outside 0..numGlyphs-1
 */
export func advances(f as Font, gids as list of int) as list of int {
    try {
        return hmtxBatch($f.data, $f.hmtx, $f.numHMetrics, $f.numGlyphs, $gids);
    } catch (e) {
        malformed($e, "font.advances");
    }
}

# hmtxBatch reads advances for a list of glyph ids in one pass, indexing the font
# bytes `d` directly so the batch pays a single font copy. Semantics match
# advanceOf (a gid past numHMetrics shares the last long metric's advance).
func hmtxBatch(d as bytes, hmtx as int, nh as int, numGlyphs as int, gids as list of int) {
    def out as list of int init [];
    for (def gid in $gids) {
        if ($gid < 0 or $gid >= $numGlyphs) {
            checkGlyphId($gid, $numGlyphs, "font.advances");
        }
        def g as int init $gid;
        if ($g >= $nh) {
            $g = $nh - 1;
        }
        def o as int init $hmtx + $g * 4;
        $out[] = ($d[$o] << 8) | $d[$o + 1];
    }
    return $out;
}

/**
 * The number of glyphs in the font.
 * @param f {Font} the font
 * @return {int} the glyph count
 */
export func numGlyphs(f as Font) as int {
    return $f.numGlyphs;
}

/**
 * Whether the font uses CFF / PostScript outlines (an OpenType `OTTO`) rather
 * than TrueType `glyf` outlines.
 * @param f {Font} the font
 * @return {bool} true for a CFF font
 */
export func isCff(f as Font) as bool {
    return $f.cff != 0;
}

/**
 * The font bounding box in font units as [xMin, yMin, xMax, yMax] (the `head`
 * table's global glyph bounds, for a PDF `FontBBox`).
 * @param f {Font} the font
 * @return {list of int} [xMin, yMin, xMax, yMax]
 */
export func bbox(f as Font) as list of int {
    return [$f.xMin, $f.yMin, $f.xMax, $f.yMax];
}

/**
 * The raw font file bytes, exactly as given to `parse` (or read by `open`), for
 * embedding the font program in a container such as a PDF `FontFile2`.
 * @param f {Font} the font
 * @return {bytes} the font file contents
 */
export func data(f as Font) as bytes {
    return $f.data;
}

/**
 * The kerning adjustment between two codepoints in font units (negative pulls
 * them closer). Reads the legacy `kern` table (version 0, format-0 subtables
 * that kern horizontally: not cross-stream, not minimum values; one with the
 * override bit replaces the sum so far); 0 when the font has no `kern` table
 * or no pair entry. Modern fonts carry kerning in GPOS instead, which this does
 * not read.
 * @param f {Font} the font
 * @param left {int} the left codepoint
 * @param right {int} the right codepoint
 * @return {int} the kerning adjustment, or 0
 */
export func kern(f as Font, left as int, right as int) as int {
    try {
        if ($f.kern == 0) {
            return 0;
        }
        def g1 as int init glyphIndex($f, $left);
        def g2 as int init glyphIndex($f, $right);
        if ($g1 == 0 or $g2 == 0) {
            return 0;
        }
        return kernPair($f.data, $f.kern, $g1, $g2);
    } catch (e) {
        malformed($e, "font.kern");
    }
}

# kernSubtableSize returns the size of the version-0 kern subtable at `pos`. A
# format-0 subtable's size follows from its pair count: its 16-bit length field
# wraps in fonts with more than 10,920 pairs, so that field is only checked to
# agree modulo 65536. Any other format uses its length field, which must cover
# at least the 6-byte header.
func kernSubtableSize(b as bytes, pos as int) {
    def stLen as int init ushort($b, $pos + 2);
    def coverage as int init ushort($b, $pos + 4);
    if (($coverage >> 8) == 0) {
        def size as int init 14 + 6 * ushort($b, $pos + 6);
        if (($size % 65536) != $stLen) {
            throw Error{
                kind: "font",
                message: "font.parse: kern subtable length disagrees with its pair count"
            };
        }
        return $size;
    }
    if ($stLen < 6) {
        throw Error{kind: "font", message: "font.parse: kern subtable shorter than its header"};
    }
    return $stLen;
}

# checkKern validates a kern table's structure at parse, so kernPair can walk
# it: every subtable lies inside the table. An Apple table (version 1.0, a
# 32-bit version field) is not read and kerns nothing.
func checkKern(b as bytes, kern as int, kernLen as int) {
    if ($kernLen < 4) {
        throw Error{kind: "font", message: "font.parse: kern table too short"};
    }
    if (ushort($b, $kern) != 0) {
        return;
    }
    def nTables as int init ushort($b, $kern + 2);
    def pos as int init $kern + 4;
    def end as int init $kern + $kernLen;
    for (def t in 0..$nTables) {
        if ($pos + 6 > $end) {
            throw Error{kind: "font", message: "font.parse: kern subtables run past the table"};
        }
        $pos = $pos + kernSubtableSize($b, $pos);
        if ($pos > $end) {
            throw Error{kind: "font", message: "font.parse: kern subtables run past the table"};
        }
    }
}

# kernPair sums the kerning for a glyph pair across the kern table's format-0
# subtables that kern horizontally (coverage bit 0 set, minimum bit 1 and
# cross-stream bit 2 clear). A subtable with the override bit (3) replaces the
# sum so far when it has the pair. The table was checked by checkKern.
func kernPair(b as bytes, kern as int, leftGid as int, rightGid as int) {
    if (ushort($b, $kern) != 0) {
        return 0; # Apple 'kern' (version 1.0) layout not supported
    }
    def nTables as int init ushort($b, $kern + 2);
    def pos as int init $kern + 4;
    def total as int init 0;
    for (def t in 0..$nTables) {
        def coverage as int init ushort($b, $pos + 4);
        if (($coverage >> 8) == 0 and ($coverage & 7) == 1) {
            def v as int init kernFormatZero($b, $pos + 6, $leftGid, $rightGid);
            if (($coverage & 8) != 0) {
                if (kernHas($b, $pos + 6, $leftGid, $rightGid)) {
                    $total = $v;
                }
            } else {
                $total = $total + $v;
            }
        }
        $pos = $pos + kernSubtableSize($b, $pos);
    }
    return $total;
}

# kernHas reports whether a format-0 subtable lists the pair (an override
# subtable replaces the sum only for pairs it has).
func kernHas(b as bytes, p as int, leftGid as int, rightGid as int) {
    def nPairs as int init ushort($b, $p);
    def key as int init ($leftGid << 16) | $rightGid;
    def lo as int init 0;
    def hi as int init $nPairs - 1;
    while ($lo <= $hi) {
        def mid as int init ($lo + $hi) // 2;
        def k as int init binary.readUint("be", $b, $p + 8 + $mid * 6, 4);
        if ($k == $key) {
            return true;
        }
        if ($k < $key) {
            $lo = $mid + 1;
        } else {
            $hi = $mid - 1;
        }
    }
    return false;
}

# kernFormatZero binary-searches a format-0 subtable's sorted pair array.
func kernFormatZero(b as bytes, p as int, leftGid as int, rightGid as int) {
    def nPairs as int init ushort($b, $p);
    def pairs as int init $p + 8; # past nPairs / searchRange / entrySelector / rangeShift
    def key as int init ($leftGid << 16) | $rightGid;
    def lo as int init 0;
    def hi as int init $nPairs - 1;
    while ($lo <= $hi) {
        def mid as int init ($lo + $hi) // 2;
        def rec as int init $pairs + $mid * 6;
        def k as int init binary.readUint("be", $b, $rec, 4);
        if ($k == $key) {
            return binary.readInt("be", $b, $rec + 4, 2);
        }
        if ($k < $key) {
            $lo = $mid + 1;
        } else {
            $hi = $mid - 1;
        }
    }
    return 0;
}

# ---- loca / glyf ----

# glyfRange returns [start, end] byte offsets of a glyph id within the glyf
# table. The loca entries must not decrease and must stay inside glyf.
func glyfRange(f as Font, gid as int) {
    def r as list of int init [];
    if ($f.longLoca) {
        $r = [ulong($f.data, $f.loca + $gid * 4), ulong($f.data, $f.loca + ($gid + 1) * 4)];
    } else {
        $r = [
            ushort($f.data, $f.loca + $gid * 2) * 2,
            ushort($f.data, $f.loca + ($gid + 1) * 2) * 2
        ];
    }
    if ($r[1] < $r[0] or $r[1] > $f.glyfLen) {
        throw Error{
            kind: "font",
            message: "font.glyph: loca range of glyph " + convert.toString($gid) +
                " lies outside glyf"
        };
    }
    return $r;
}

/**
 * The full outline of the glyph for a codepoint: its contours (on / off-curve
 * points), advance, and bounding box. A codepoint the font lacks maps to glyph 0
 * (`.notdef`).
 * @param f {Font} the font
 * @param cp {int} the Unicode codepoint
 * @return {Glyph} the glyph outline
 */
export func glyph(f as Font, cp as int) as Glyph {
    try {
        def gid as int init glyphIndex($f, $cp);
        return glyphById($f, $gid, 0);
    } catch (e) {
        malformed($e, "font.glyph");
    }
}

# Composite glyphs recurse (a component may itself be composite). The depth cap
# (> 8) bounds nesting but NOT fan-out: a chain of composites each referencing the
# next many times decodes exponentially many components. COMPOSITE_BUDGET caps the
# cumulative component count across one glyph decode - threaded through the
# recursion - so a hostile font is a fast catchable error, not a hang. Real fonts
# use a handful of components a few levels deep, far under this.
def const COMPOSITE_BUDGET as int init 1024;

# The most points one composite glyph may assemble. The component budget alone
# does not bound the output: 16 references to one 65,535-point simple glyph
# (a 1 KB file) are 1M points, 800 MB and 10 s. A simple glyph holds at most
# 65,536 points by its format; a real composite is a few components of a few
# hundred.
def const MAX_GLYPH_POINTS as int init 100000;

# DecodeResult / CompResult thread the remaining component budget back out of the
# recursion alongside the decoded value (Jennifer is value-semantic, so a shared
# mutable counter is not available). `advance` is the component's advance when it
# carries USE_MY_METRICS, else -1.
def struct DecodeResult {
    glyph as Glyph,
    budget as int
};
def struct CompResult {
    contours as list of Contour,
    budget as int,
    advance as int
};

# glyphById decodes glyph `gid`. `depth` guards composite nesting; a fresh
# component budget is seeded here, one per top-level glyph decode.
func glyphById(f as Font, gid as int, depth as int) {
    def r as DecodeResult init decodeGlyphB($f, $gid, $depth, COMPOSITE_BUDGET);
    return $r.glyph;
}

# decodeGlyphB is glyphById's budget-threading worker: it returns the decoded
# glyph plus the component budget left after decoding it.
func decodeGlyphB(f as Font, gid as int, depth as int, budget as int) {
    if ($f.cff != 0) {
        return DecodeResult{glyph: cffGlyphById($f, $gid), budget: $budget};
    }
    if ($depth > 8) {
        throw Error{kind: "limit", message: "font.glyph: composite nesting too deep"};
    }
    def adv as int init advanceOf($f, $gid);
    def rng as list of int init glyfRange($f, $gid);
    if ($rng[1] <= $rng[0]) {
        # empty glyph (no outline), e.g. a space
        return DecodeResult{
            glyph: Glyph{advance: $adv, xMin: 0, yMin: 0, xMax: 0, yMax: 0, contours: []},
            budget: $budget
        };
    }
    if ($rng[1] - $rng[0] < 10) {
        throw Error{
            kind: "font",
            message: "font.glyph: glyph " + convert.toString($gid) + " is shorter than its header"
        };
    }
    def g as int init $f.glyf + $rng[0];
    def numContours as int init sshort($f.data, $g);
    def xMin as int init sshort($f.data, $g + 2);
    def yMin as int init sshort($f.data, $g + 4);
    def xMax as int init sshort($f.data, $g + 6);
    def yMax as int init sshort($f.data, $g + 8);
    if ($numContours < 0) {
        def cr as CompResult init compositeB($f, $g + 10, $f.glyf + $rng[1], $depth, $budget);
        if ($cr.advance >= 0) {
            $adv = $cr.advance;
        }
        return DecodeResult{
            glyph: Glyph{
                advance: $adv,
                xMin: $xMin,
                yMin: $yMin,
                xMax: $xMax,
                yMax: $yMax,
                contours: $cr.contours
            },
            budget: $cr.budget
        };
    }
    def cs as list of Contour init simpleGlyph($f.data, $g + 10, $numContours, $f.glyf + $rng[1]);
    return DecodeResult{
        glyph: Glyph{
            advance: $adv,
            xMin: $xMin,
            yMin: $yMin,
            xMax: $xMax,
            yMax: $yMax,
            contours: $cs
        },
        budget: $budget
    };
}

# simpleGlyph decodes a simple glyph's contours starting at `p` (just past the
# 10-byte glyph header). `end` is the glyph's end offset from loca: no read may
# pass it (the bytes after it belong to the next glyph).
func simpleGlyph(b as bytes, p as int, numContours as int, end as int) {
    if ($p + $numContours * 2 + 2 > $end) {
        throwOverrun();
    }
    def ends as list of int init [];
    def pos as int init $p;
    for (def i in 0..$numContours) {
        def e as int init ushort($b, $pos);
        if ($i > 0 and $e <= $ends[$i - 1]) {
            throw Error{kind: "font", message: "font.glyph: contour end points do not increase"};
        }
        $ends[] = $e;
        $pos = $pos + 2;
    }
    def numPoints as int init 0;
    if ($numContours > 0) {
        $numPoints = $ends[$numContours - 1] + 1;
    }
    # skip instructions
    def instrLen as int init ushort($b, $pos);
    $pos = $pos + 2 + $instrLen;
    # flags (with the repeat encoding)
    def flags as list of int init [];
    repeat {
        if (len($flags) >= $numPoints) {
            break;
        }
        if ($pos >= $end) {
            throwOverrun();
        }
        def fl as int init $b[$pos];
        $pos = $pos + 1;
        $flags[] = $fl;
        if (($fl & 8) != 0) {
            if ($pos >= $end) {
                throwOverrun();
            }
            def rep as int init $b[$pos];
            $pos = $pos + 1;
            for (def r in 0..$rep) {
                if (len($flags) < $numPoints) {
                    $flags[] = $fl;
                }
            }
        }
    } until (false);
    # The coordinate bytes the flags call for must fit before `end`.
    def need as int init 0;
    for (def fl in $flags) {
        if (($fl & 2) != 0) {
            $need = $need + 1;
        } elseif (($fl & 16) == 0) {
            $need = $need + 2;
        }
        if (($fl & 4) != 0) {
            $need = $need + 1;
        } elseif (($fl & 32) == 0) {
            $need = $need + 2;
        }
    }
    if ($pos + $need > $end) {
        throwOverrun();
    }
    # x coordinates (delta-encoded)
    def xs as list of int init [];
    def x as int init 0;
    for (def i in 0..$numPoints) {
        def fl as int init $flags[$i];
        if (($fl & 2) != 0) {
            def dx as int init $b[$pos];
            $pos = $pos + 1;
            if (($fl & 16) == 0) {
                $dx = 0 - $dx;
            }
            $x = $x + $dx;
        } elseif (($fl & 16) == 0) {
            $x = $x + sshort($b, $pos);
            $pos = $pos + 2;
        }
        $xs[] = $x;
    }
    # y coordinates
    def ys as list of int init [];
    def y as int init 0;
    for (def i in 0..$numPoints) {
        def fl as int init $flags[$i];
        if (($fl & 4) != 0) {
            def dy as int init $b[$pos];
            $pos = $pos + 1;
            if (($fl & 32) == 0) {
                $dy = 0 - $dy;
            }
            $y = $y + $dy;
        } elseif (($fl & 32) == 0) {
            $y = $y + sshort($b, $pos);
            $pos = $pos + 2;
        }
        $ys[] = $y;
    }
    # split into contours by end indices
    def out as list of Contour init [];
    def startPt as int init 0;
    for (def c in 0..$numContours) {
        def pts as list of Point init [];
        for (def i as int init $startPt; $i <= $ends[$c]; $i = $i + 1) {
            $pts[] = Point{x: $xs[$i], y: $ys[$i], onCurve: ($flags[$i] & 1) != 0};
        }
        $out[] = Contour{points: $pts};
        $startPt = $ends[$c] + 1;
    }
    return $out;
}

func throwOverrun() {
    throw Error{kind: "font", message: "font.glyph: a glyph runs past its loca range"};
}

# Composite component flags.
def const ARGS_ARE_WORDS as int init 0x0001;
def const ARGS_ARE_XY_VALUES as int init 0x0002;
def const WE_HAVE_A_SCALE as int init 0x0008;
def const MORE_COMPONENTS as int init 0x0020;
def const WE_HAVE_AN_X_AND_Y_SCALE as int init 0x0040;
def const WE_HAVE_A_TWO_BY_TWO as int init 0x0080;
def const USE_MY_METRICS as int init 0x0200;
def const SCALED_COMPONENT_OFFSET as int init 0x0800;

# componentSize is the length in bytes of a component record with these flags.
func componentSize(flags as int) {
    def size as int init 6;
    if (($flags & ARGS_ARE_WORDS) != 0) {
        $size = 8;
    }
    if (($flags & WE_HAVE_A_SCALE) != 0) {
        return $size + 2;
    }
    if (($flags & WE_HAVE_AN_X_AND_Y_SCALE) != 0) {
        return $size + 4;
    }
    if (($flags & WE_HAVE_A_TWO_BY_TWO) != 0) {
        return $size + 8;
    }
    return $size;
}

# compositeB decodes a composite glyph's components, transforming each referenced
# glyph's contours into place. `end` is the glyph's end offset from loca, which no
# component record may pass. It threads the component budget: each component
# decrements it and a sub-decode continues from the remainder, so the cumulative
# component count across the whole recursion is bounded; MAX_GLYPH_POINTS bounds
# the points assembled. A component is placed by an x/y offset (scaled by its
# transform with SCALED_COMPONENT_OFFSET) or, without ARGS_ARE_XY_VALUES, by
# matching one of the points placed so far to one of its own.
func compositeB(f as Font, p as int, end as int, depth as int, budget as int) {
    def out as list of Contour init [];
    def placed as list of Point init [];
    def pos as int init $p;
    def bud as int init $budget;
    def metrics as int init -1;
    repeat {
        if ($pos + 2 > $end) {
            throwOverrun();
        }
        def flags as int init ushort($f.data, $pos);
        if ($pos + componentSize($flags) > $end) {
            throwOverrun();
        }
        def compGid as int init ushort($f.data, $pos + 2);
        $pos = $pos + 4;
        $bud = $bud - 1;
        if ($bud < 0) {
            throw Error{
                kind: "limit",
                message: "font.glyph: composite exceeds component budget (malformed / hostile font)"
            };
        }
        if ($compGid >= $f.numGlyphs) {
            throw Error{
                kind: "font",
                message: "font.glyph: composite component glyph " + convert.toString($compGid) +
                    " is past the font's " + convert.toString($f.numGlyphs) + " glyphs"
            };
        }
        def arg1 as int init 0;
        def arg2 as int init 0;
        def xy as bool init ($flags & ARGS_ARE_XY_VALUES) != 0;
        if (($flags & ARGS_ARE_WORDS) != 0) {
            if ($xy) {
                $arg1 = sshort($f.data, $pos);
                $arg2 = sshort($f.data, $pos + 2);
            } else {
                $arg1 = ushort($f.data, $pos);
                $arg2 = ushort($f.data, $pos + 2);
            }
            $pos = $pos + 4;
        } else {
            if ($xy) {
                $arg1 = sbyte($f.data, $pos);
                $arg2 = sbyte($f.data, $pos + 1);
            } else {
                $arg1 = ubyte($f.data, $pos);
                $arg2 = ubyte($f.data, $pos + 1);
            }
            $pos = $pos + 2;
        }
        # transform matrix (F2Dot14), default identity
        def a as float init 1.0;
        def bb as float init 0.0;
        def cc as float init 0.0;
        def d as float init 1.0;
        if (($flags & WE_HAVE_A_SCALE) != 0) {
            $a = scaleAt($f.data, $pos);
            $d = $a;
            $pos = $pos + 2;
        } elseif (($flags & WE_HAVE_AN_X_AND_Y_SCALE) != 0) {
            $a = scaleAt($f.data, $pos);
            $d = scaleAt($f.data, $pos + 2);
            $pos = $pos + 4;
        } elseif (($flags & WE_HAVE_A_TWO_BY_TWO) != 0) {
            $a = scaleAt($f.data, $pos);
            $bb = scaleAt($f.data, $pos + 2);
            $cc = scaleAt($f.data, $pos + 4);
            $d = scaleAt($f.data, $pos + 6);
            $pos = $pos + 8;
        }
        def subr as DecodeResult init decodeGlyphB($f, $compGid, $depth + 1, $bud);
        $bud = $subr.budget;
        def sub as Glyph init $subr.glyph;
        if (($flags & USE_MY_METRICS) != 0) {
            $metrics = $sub.advance;
        }
        # The component's points, transformed but not yet moved.
        def comp as list of Contour init [];
        def compPts as list of Point init [];
        for (def subc in $sub.contours) {
            def moved as list of Point init [];
            for (def sp in $subc.points) {
                def q as Point init Point{
                    x: round($a * $sp.x + $cc * $sp.y),
                    y: round($bb * $sp.x + $d * $sp.y),
                    onCurve: $sp.onCurve
                };
                $moved[] = $q;
                $compPts[] = $q;
            }
            $comp[] = Contour{points: $moved};
        }
        def dx as int init $arg1;
        def dy as int init $arg2;
        if (not $xy) {
            if ($arg1 >= len($placed) or $arg2 >= len($compPts)) {
                throw Error{
                    kind: "font",
                    message: "font.glyph: composite matches point " + convert.toString($arg1) +
                        " to " +
                        convert.toString($arg2) + ", past the points there are"
                };
            }
            $dx = $placed[$arg1].x - $compPts[$arg2].x;
            $dy = $placed[$arg1].y - $compPts[$arg2].y;
        } elseif (($flags & SCALED_COMPONENT_OFFSET) != 0) {
            $dx = round($a * $arg1 + $cc * $arg2);
            $dy = round($bb * $arg1 + $d * $arg2);
        }
        if (len($placed) + len($compPts) > MAX_GLYPH_POINTS) {
            throw Error{
                kind: "limit",
                message: "font.glyph: composite assembles more than " +
                    convert.toString(MAX_GLYPH_POINTS) +
                    " points (malformed / hostile font)"
            };
        }
        for (def ct in $comp) {
            def moved as list of Point init [];
            for (def q in $ct.points) {
                def m as Point init Point{x: $q.x + $dx, y: $q.y + $dy, onCurve: $q.onCurve};
                $moved[] = $m;
                $placed[] = $m;
            }
            $out[] = Contour{points: $moved};
        }
        if (($flags & MORE_COMPONENTS) == 0) {
            break;
        }
    } until (false);
    return CompResult{contours: $out, budget: $bud, advance: $metrics};
}

func scaleAt(b as bytes, o as int) {
    return sshort($b, $o) / 16384.0;
}
func round(v as float) {
    if ($v >= 0.0) {
        return math.trunc($v + 0.5);
    }
    return math.trunc($v - 0.5);
}

# ---- path ----

/**
 * The glyph outline for a codepoint as an SVG path `d` string, in font-unit
 * coordinates (y-up, as fonts store them - flip y for screen rendering).
 * Quadratic segments render as `Q` commands. An empty glyph yields `""`.
 * @param f {Font} the font
 * @param cp {int} the Unicode codepoint
 * @return {string} the SVG path data
 */
export func glyphPath(f as Font, cp as int) as string {
    try {
        if ($f.cff != 0) {
            return cffGlyphPath($f, glyphIndex($f, $cp));
        }
        def gl as Glyph init glyph($f, $cp);
        def parts as list of string init [];
        for (def ct in $gl.contours) {
            $parts[] = contourPath($ct.points);
        }
        return strings.join($parts, " ");
    } catch (e) {
        malformed($e, "font.glyphPath");
    }
}

func num(n as int) {
    return convert.toString($n);
}

# contourPath renders one contour's on / off-curve points to an SVG subpath.
func contourPath(pts as list of Point) {
    def n as int init len($pts);
    if ($n == 0) {
        return "";
    }
    # Build a working sequence that starts on an on-curve point and returns to it.
    def seq as list of Point init [];
    def startIdx as int init -1;
    for (def i in 0..$n) {
        if ($pts[$i].onCurve) {
            $startIdx = $i;
            break;
        }
    }
    if ($startIdx < 0) {
        # all off-curve: synthesize an on-curve start at the midpoint of the
        # last and first control points.
        def mid as Point init Point{
            x: ($pts[$n - 1].x + $pts[0].x) // 2,
            y: ($pts[$n - 1].y + $pts[0].y) // 2,
            onCurve: true
        };
        $seq[] = $mid;
        for (def p in $pts) {
            $seq[] = $p;
        }
        $seq[] = $mid;
    } else {
        for (def k in 0..$n) {
            $seq[] = $pts[($startIdx + $k) % $n];
        }
        $seq[] = $pts[$startIdx];
    }
    # Segments collect and join once: growing `d` with `+` per contour point is
    # O(N^2) over a long glyph outline.
    def segs as list of string init ["M " + num($seq[0].x) + " " + num($seq[0].y)];
    def i as int init 1;
    def m as int init len($seq);
    repeat {
        if ($i >= $m) {
            break;
        }
        if ($seq[$i].onCurve) {
            $segs[] = " L " + num($seq[$i].x) + " " + num($seq[$i].y);
            $i = $i + 1;
        } else {
            def cx as int init $seq[$i].x;
            def cy as int init $seq[$i].y;
            if ($i + 1 < $m and $seq[$i + 1].onCurve) {
                $segs[] = " Q " + num($cx) + " " + num($cy) + " " + num($seq[$i + 1].x) + " " +
                    num($seq[$i + 1].y);
                $i = $i + 2;
            } else {
                # two consecutive off-curve points: the implied on-curve point is
                # their midpoint.
                def midx as int init ($cx + $seq[$i + 1].x) // 2;
                def midy as int init ($cy + $seq[$i + 1].y) // 2;
                $segs[] = " Q " + num($cx) + " " + num($cy) + " " + num($midx) + " " + num($midy);
                $i = $i + 1;
            }
        }
    } until (false);
    return strings.join($segs, "") + " Z";
}

# ---- name ----

# readFamily reads name ID 1 (family). The record is chosen first and only it
# is decoded: Windows Unicode (3,1 / 3,10), else the Unicode platform (0), else
# Windows symbol (3,0), all UTF-16BE; else Mac Roman (1,0). Other encodings are
# skipped; a font with none of these has no family name ("").
func readFamily(b as bytes, tables as map of string to int, lengths as map of string to int) {
    if (not maps.has($tables, "name")) {
        return "";
    }
    def nm as int init $tables["name"];
    def nameLen as int init $lengths["name"];
    if ($nameLen < 6) {
        throw Error{kind: "font", message: "font.parse: name table too short"};
    }
    def count as int init ushort($b, $nm + 2);
    def storage as int init $nm + ushort($b, $nm + 4);
    if (6 + $count * 12 > $nameLen) {
        throw Error{kind: "font", message: "font.parse: name records run past the table"};
    }
    def best as int init -1;
    def bestScore as int init 0;
    for (def i in 0..$count) {
        def rec as int init $nm + 6 + $i * 12;
        if (ushort($b, $rec + 6) == 1) {
            def score as int init nameScore(ushort($b, $rec), ushort($b, $rec + 2));
            if ($score > $bestScore) {
                $bestScore = $score;
                $best = $rec;
            }
        }
    }
    if ($best < 0) {
        return "";
    }
    def sLen as int init ushort($b, $best + 8);
    def sOff as int init $storage + ushort($b, $best + 10);
    if ($sOff + $sLen > $nm + $nameLen) {
        throw Error{kind: "font", message: "font.parse: family name lies outside the name table"};
    }
    if ($bestScore == 1) {
        return encoding.decode("macintosh", $b[$sOff..$sOff + $sLen]);
    }
    return decodeUtf16($b, $sOff, $sLen);
}

# nameScore ranks a name record's platform / encoding: 4 Windows Unicode, 3 the
# Unicode platform, 2 Windows symbol (UTF-16BE too), 1 Mac Roman, 0 unreadable.
func nameScore(plat as int, enc as int) {
    if ($plat == 3 and ($enc == 1 or $enc == 10)) {
        return 4;
    }
    if ($plat == 0) {
        return 3;
    }
    if ($plat == 3 and $enc == 0) {
        return 2;
    }
    if ($plat == 1 and $enc == 0) {
        return 1;
    }
    return 0;
}

# decodeUtf16 decodes `length` bytes of UTF-16BE, surrogate pairs included. An
# odd length or an unpaired surrogate is a malformed name.
func decodeUtf16(b as bytes, off as int, length as int) {
    if (($length % 2) != 0) {
        throw Error{kind: "font", message: "font.parse: UTF-16 name of odd length"};
    }
    def out as bytes;
    def i as int init 0;
    while ($i < $length) {
        def cp as int init ($b[$off + $i] << 8) | $b[$off + $i + 1];
        $i = $i + 2;
        if ($cp >= 0xD800 and $cp <= 0xDBFF and $i < $length) {
            def lo as int init ($b[$off + $i] << 8) | $b[$off + $i + 1];
            if ($lo >= 0xDC00 and $lo <= 0xDFFF) {
                $cp = 0x10000 + (($cp - 0xD800) << 10) + ($lo - 0xDC00);
                $i = $i + 2;
            }
        }
        if ($cp >= 0xD800 and $cp <= 0xDFFF) {
            throw Error{kind: "font", message: "font.parse: unpaired UTF-16 surrogate in a name"};
        }
        $out = appendChar($out, $cp);
    }
    return encoding.decode("utf-8", $out);
}
# appendChar returns out with a codepoint's UTF-8 bytes appended.
func appendChar(out as bytes, cp as int) {
    if ($cp < 128) {
        $out[] = $cp;
    } elseif ($cp < 2048) {
        $out[] = 192 | ($cp >> 6);
        $out[] = 128 | ($cp & 63);
    } elseif ($cp < 65536) {
        $out[] = 224 | ($cp >> 12);
        $out[] = 128 | (($cp >> 6) & 63);
        $out[] = 128 | ($cp & 63);
    } else {
        $out[] = 240 | ($cp >> 18);
        $out[] = 128 | (($cp >> 12) & 63);
        $out[] = 128 | (($cp >> 6) & 63);
        $out[] = 128 | ($cp & 63);
    }
    return $out;
}
