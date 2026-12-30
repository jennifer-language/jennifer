# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.26.0
#
# font_cff.j - the CFF (Compact Font Format) / Type2 charstring backend for the
# font module, included (textual splice) into font.j. It parses the `CFF ` table
# of an OpenType `OTTO` font - its INDEX / DICT structures, global and local
# subroutines, and (for CID-keyed fonts) the FDArray / FDSelect - and interprets
# each glyph's Type2 charstring into an outline. CFF outlines are cubic; each
# cubic is split into two quadratics so the result fits font.j's quadratic
# `Glyph` model and renders through the same `glyphPath`. Private to the module;
# it declares no `use` of its own and relies on font.j's imports.

# A Type2 charstring interpreter (byte-code VM): runCharstring legitimately runs
# past the L201 statement-count limit. Every other lint check stays active. This
# directive rides along when font.j splices this file in, so it suppresses there
# too (findings stay keyed to font_cff.j).
# lint-disable-file: L201

# The top-level structures of a CFF table, read once by parse: offsets into the
# font file.
def struct Cff {
    end as int, # the offset just past the CFF table
    charStrings as int, # CharStrings INDEX offset
    gsubr as int, # global subr INDEX offset
    lsubr as int, # local subr INDEX offset (non-CID; 0 when none)
    fdselect as int, # FDSelect offset (0 for a font that is not CID-keyed)
    fdarray as int # FDArray INDEX offset (0 likewise)
};

# slong reads a signed 32-bit big-endian integer.
func slong(b as bytes, o as int) {
    return binary.readInt("be", $b, $o, 4);
}

# readOffN reads a `size`-byte (1..4) big-endian unsigned integer.
func readOffN(b as bytes, o as int, size as int) {
    if ($size == 3) {
        return ($b[$o] << 16) | binary.readUint("be", $b, $o + 1, 2);
    }
    return binary.readUint("be", $b, $o, $size);
}

# cffIndexCount returns an INDEX's entry count (O(1)).
func cffIndexCount(b as bytes, off as int) {
    return ushort($b, $off);
}

# cffIndexEntry returns the [start, end] byte range of a single INDEX entry
# without materialising the whole INDEX - O(1), so a glyph query on a large
# (e.g. CJK, 65k-glyph) CharStrings INDEX does not walk every entry. An entry
# outside the CFF table, which ends at `end`, is kind "font".
func cffIndexEntry(b as bytes, off as int, i as int, end as int) {
    def count as int init ushort($b, $off);
    def offSize as int init $b[$off + 2];
    def offArr as int init $off + 3;
    def dataBase as int init $offArr + ($count + 1) * $offSize - 1;
    def s as int init $dataBase + readOffN($b, $offArr + $i * $offSize, $offSize);
    def e as int init $dataBase + readOffN($b, $offArr + ($i + 1) * $offSize, $offSize);
    if ($s > $e or $e > $end) {
        cffFail("an INDEX entry lies outside the CFF table");
    }
    return [$s, $e];
}

# cffIndexEnd returns the byte offset just past an INDEX (to reach the next one).
func cffIndexEnd(b as bytes, off as int) {
    def count as int init ushort($b, $off);
    if ($count == 0) {
        return $off + 2;
    }
    def offSize as int init $b[$off + 2];
    def offArr as int init $off + 3;
    def dataBase as int init $offArr + ($count + 1) * $offSize - 1;
    return $dataBase + readOffN($b, $offArr + $count * $offSize, $offSize);
}

# cffFail throws kind "font" for a malformed CFF table.
func cffFail(what as string) {
    throw Error{kind: "font", message: "font: malformed CFF table: " + $what};
}

# A DICT takes at most 48 operands per operator. MAX_DICT_BYTES is far above the
# few hundred bytes of a real one.
def const MAX_DICT_OPERANDS as int init 48;
def const MAX_DICT_BYTES as int init 65536;

# parseDict parses a CFF DICT in [start, end) into a map from operator key to its
# operand list. A two-byte operator `12 x` is keyed `1200 + x`. Real operands
# (which our operators never need) are recorded as 0.
func parseDict(b as bytes, start as int, end as int) {
    if ($end - $start > MAX_DICT_BYTES) {
        throw Error{
            kind: "limit",
            message: "font: a CFF DICT is longer than " + convert.toString(MAX_DICT_BYTES) +
                " bytes"
        };
    }
    def ops as map of int to list of int init {};
    def stack as list of int init [];
    def pos as int init $start;
    while ($pos < $end) {
        def b0 as int init $b[$pos];
        if ($b0 <= 21) {
            def key as int init $b0;
            $pos = $pos + 1;
            if ($b0 == 12) {
                $key = 1200 + $b[$pos];
                $pos = $pos + 1;
            }
            $ops[$key] = $stack;
            $stack = [];
            continue;
        }
        if (len($stack) == MAX_DICT_OPERANDS) {
            cffFail("a DICT operator has more than 48 operands");
        }
        if ($b0 == 28) {
            $stack[] = sshort($b, $pos + 1);
            $pos = $pos + 3;
        } elseif ($b0 == 29) {
            $stack[] = slong($b, $pos + 1);
            $pos = $pos + 5;
        } elseif ($b0 == 30) {
            # real number: consume nibbles until one is 0xf
            $pos = $pos + 1;
            def going as bool init true;
            while ($going) {
                def by as int init $b[$pos];
                $pos = $pos + 1;
                if ((($by >> 4) & 0xf) == 0xf or ($by & 0xf) == 0xf) {
                    $going = false;
                }
            }
            $stack[] = 0;
        } elseif ($b0 < 32 or $b0 == 255) {
            cffFail("reserved byte " + convert.toString($b0) + " in a DICT");
        } elseif ($b0 <= 246) {
            $stack[] = $b0 - 139;
            $pos = $pos + 1;
        } elseif ($b0 <= 250) {
            $stack[] = ($b0 - 247) * 256 + $b[$pos + 1] + 108;
            $pos = $pos + 2;
        } else {
            $stack[] = -($b0 - 251) * 256 - $b[$pos + 1] - 108;
            $pos = $pos + 2;
        }
    }
    if ($pos > $end) {
        cffFail("a DICT is cut off inside an entry");
    }
    return $ops;
}

# dictOffset returns the file offset a DICT operator with one table offset names.
# An absent operator, or an offset outside the table [cff, end), is kind "font".
func dictOffset(
    ops as map of int to list of int,
    key as int,
    cff as int,
    end as int,
    what as string) {
    if (not maps.has($ops, $key) or len($ops[$key]) != 1) {
        cffFail("no " + $what + " offset");
    }
    def rel as int init $ops[$key][0];
    if ($rel <= 0 or $cff + $rel >= $end) {
        cffFail("the " + $what + " offset lies outside the CFF table");
    }
    return $cff + $rel;
}

# privateSubrs returns the offset of the local subrs INDEX that a Top or font
# DICT names by way of its Private DICT, 0 when there is none.
func privateSubrs(b as bytes, dict as map of int to list of int, cff as int, end as int) {
    if (not maps.has($dict, 18)) {
        return 0;
    }
    def range as list of int init $dict[18]; # size, offset
    if (len($range) == 2 and $range[0] == 0) {
        return 0; # an empty DICT, wherever it is
    }
    if (len($range) != 2 or $range[0] < 0 or $range[1] < 0 or $cff + $range[1] + $range[0] > $end) {
        cffFail("the Private DICT lies outside the CFF table");
    }
    def start as int init $cff + $range[1];
    def priv as map of int to list of int init parseDict($b, $start, $start + $range[0]);
    if (not maps.has($priv, 19)) {
        return 0;
    }
    return dictOffset($priv, 19, $start, $end, "Subrs");
}

# subrBias is the Type2 subroutine-number bias for a subr count.
func subrBias(count as int) {
    if ($count < 1240) {
        return 107;
    }
    if ($count < 33900) {
        return 1131;
    }
    return 32768;
}

# cffContext parses the CFF header and top-level structures of the CFF table at
# [cff, end).
func cffContext(b as bytes, cff as int, end as int) {
    def p as int init $cff + $b[$cff + 2]; # skip header (hdrSize at +2)
    def topIndex as int init cffIndexEnd($b, $p); # past the Name INDEX
    if ($topIndex + 2 > $end or cffIndexCount($b, $topIndex) == 0) {
        cffFail("no Top DICT");
    }
    def topRange as list of int init cffIndexEntry($b, $topIndex, 0, $end);
    $p = cffIndexEnd($b, $topIndex);
    def gsubr as int init cffIndexEnd($b, $p); # past the String INDEX
    if ($gsubr + 2 > $end) {
        cffFail("the String INDEX runs past the CFF table");
    }
    def top as map of int to list of int init parseDict($b, $topRange[0], $topRange[1]);
    def ctx as Cff init Cff{
        end: $end,
        charStrings: dictOffset($top, 17, $cff, $end, "CharStrings"),
        gsubr: $gsubr,
        lsubr: privateSubrs($b, $top, $cff, $end),
        fdselect: 0,
        fdarray: 0
    };
    if (maps.has($top, 1230)) { # the ROS operator marks a CID font
        $ctx.fdarray = dictOffset($top, 1236, $cff, $end, "FDArray");
        $ctx.fdselect = dictOffset($top, 1237, $cff, $end, "FDSelect");
    }
    return $ctx;
}

# cffOf returns the CFF structures parse kept in a font.
func cffOf(f as Font) {
    return Cff{
        end: $f.cffEnd,
        charStrings: $f.cffCharStrings,
        gsubr: $f.cffGlobalSubrs,
        lsubr: $f.cffLocalSubrs,
        fdselect: $f.cffFdSelect,
        fdarray: $f.cffFdArray
    };
}

# fdSelectLookup maps a glyph id to its font-DICT index (FDSelect format 0 / 3).
# Another format, or a glyph in no range, is kind "font": a guessed font DICT
# would run the glyph's charstring with the subroutines of another.
func fdSelectLookup(b as bytes, off as int, gid as int) {
    def fmt as int init $b[$off];
    if ($fmt == 0) {
        return $b[$off + 1 + $gid];
    }
    if ($fmt == 3) {
        def nRanges as int init ushort($b, $off + 1);
        def base as int init $off + 3;
        for (def i in 0..$nRanges) {
            def first as int init ushort($b, $base + $i * 3);
            def next as int init ushort($b, $base + ($i + 1) * 3);
            if ($gid >= $first and $gid < $next) {
                return $b[$base + $i * 3 + 2];
            }
        }
        throw Error{
            kind: "font",
            message: "font.glyph: glyph " + convert.toString($gid) + " is in no FDSelect range"
        };
    }
    throw Error{
        kind: "font",
        message: "font.glyph: unknown FDSelect format " + convert.toString($fmt)
    };
}

# cffLocalSubr returns the local-subr INDEX offset for a glyph (the shared subrs
# for a non-CID font, or the FD-specific subrs for a CID font; 0 when none).
func cffLocalSubr(f as Font, ctx as Cff, gid as int) {
    if ($ctx.fdarray == 0) {
        return $ctx.lsubr;
    }
    def b as bytes init $f.data;
    def fd as int init fdSelectLookup($b, $ctx.fdselect, $gid);
    if ($fd >= cffIndexCount($b, $ctx.fdarray)) {
        throw Error{
            kind: "font",
            message: "font.glyph: glyph " + convert.toString($gid) + " selects font DICT " +
                convert.toString($fd) + ", which does not exist"
        };
    }
    def r as list of int init cffIndexEntry($b, $ctx.fdarray, $fd, $ctx.end);
    return privateSubrs($b, parseDict($b, $r[0], $r[1]), $f.cff, $ctx.end);
}

# cffGlyphById decodes CFF glyph `gid` into a Glyph (quadratic outline).
func cffGlyphById(f as Font, gid as int) {
    def adv as int init advanceOf($f, $gid);
    def contours as list of list of list of int init runCharstring($f, cffOf($f), $gid);
    def out as list of Contour init [];
    def minx as int init 0;
    def miny as int init 0;
    def maxx as int init 0;
    def maxy as int init 0;
    def seen as bool init false;
    for (def cmds in $contours) {
        def pts as list of Point init [];
        def px as int init 0;
        def py as int init 0;
        for (def cmd in $cmds) {
            if ($cmd[0] == 0) {
                $px = $cmd[1];
                $py = $cmd[2];
                $pts[] = Point{x: $px, y: $py, onCurve: true};
            } elseif ($cmd[0] == 1) {
                $px = $cmd[1];
                $py = $cmd[2];
                $pts[] = Point{x: $px, y: $py, onCurve: true};
            } else {
                # cubic (px,py)->(cmd5,cmd6) via controls (cmd1,cmd2),(cmd3,cmd4):
                # split into two quadratics so it fits the on/off-curve model.
                $pts = appendCubicAsQuads(
                    $pts,
                    $px,
                    $py,
                    $cmd[1],
                    $cmd[2],
                    $cmd[3],
                    $cmd[4],
                    $cmd[5],
                    $cmd[6]);
                $px = $cmd[5];
                $py = $cmd[6];
            }
        }
        if (len($pts) > 0) {
            $out[] = Contour{points: $pts};
            for (def pt in $pts) {
                if (not $seen or $pt.x < $minx) {
                    $minx = $pt.x;
                }
                if (not $seen or $pt.y < $miny) {
                    $miny = $pt.y;
                }
                if (not $seen or $pt.x > $maxx) {
                    $maxx = $pt.x;
                }
                if (not $seen or $pt.y > $maxy) {
                    $maxy = $pt.y;
                }
                $seen = true;
            }
        }
    }
    return Glyph{advance: $adv, xMin: $minx, yMin: $miny, xMax: $maxx, yMax: $maxy, contours: $out};
}

# appendCubicAsQuads splits a cubic Bezier into two quadratics and appends their
# off-curve control + on-curve end points.
func appendCubicAsQuads(
    pts as list of Point,
    p0x as int,
    p0y as int,
    c1x as int,
    c1y as int,
    c2x as int,
    c2y as int,
    p3x as int,
    p3y as int) {
    # de Casteljau split at t = 0.5
    def m0x as int init ($p0x + $c1x) // 2;
    def m0y as int init ($p0y + $c1y) // 2;
    def m1x as int init ($c1x + $c2x) // 2;
    def m1y as int init ($c1y + $c2y) // 2;
    def m2x as int init ($c2x + $p3x) // 2;
    def m2y as int init ($c2y + $p3y) // 2;
    def q0x as int init ($m0x + $m1x) // 2;
    def q0y as int init ($m0y + $m1y) // 2;
    def q1x as int init ($m1x + $m2x) // 2;
    def q1y as int init ($m1y + $m2y) // 2;
    def midx as int init ($q0x + $q1x) // 2;
    def midy as int init ($q0y + $q1y) // 2;
    # quadratic control of half-cubic (P0,m0,q0,mid) = (3*m0 - P0 + 3*q0 - mid)/4
    def qax as int init (3 * $m0x - $p0x + 3 * $q0x - $midx) // 4;
    def qay as int init (3 * $m0y - $p0y + 3 * $q0y - $midy) // 4;
    $pts[] = Point{x: $qax, y: $qay, onCurve: false};
    $pts[] = Point{x: $midx, y: $midy, onCurve: true};
    def qbx as int init (3 * $q1x - $midx + 3 * $m2x - $p3x) // 4;
    def qby as int init (3 * $q1y - $midy + 3 * $m2y - $p3y) // 4;
    $pts[] = Point{x: $qbx, y: $qby, onCurve: false};
    $pts[] = Point{x: $p3x, y: $p3y, onCurve: true};
    return $pts;
}

# Work budgets for the Type2 interpreter. The frame-DEPTH guard (>= 64) bounds
# recursion but NOT total work: a charstring whose subroutines each call the next
# one twice stays shallow yet runs exponentially many operations, and unbounded
# operand pushes without an operator grow the stack without limit. These two caps
# bound total work and memory so a hostile font is a fast catchable error, not a
# hang / OOM. CFF_MAX_OPS is generous (a complex CJK glyph is well under it);
# CFF_MAX_STACK is the Type2 operand-stack limit (48).
def const CFF_MAX_OPS as int init 200000;
def const CFF_MAX_STACK as int init 48;

# CS_ONE is 1.0 in a charstring's 16.16 fixed-point numbers, CS_HALF 0.5.
def const CS_ONE as int init 65536;
def const CS_HALF as int init 32768;

# csFail throws kind "font" for a malformed charstring.
func csFail(message as string) {
    throw Error{kind: "font", message: "font.glyph: charstring " + $message};
}

# csArgs throws unless operator `name` got an argument count `ok` accepts.
func csArgs(name as string, n as int, ok as bool) {
    if (not $ok) {
        csFail($name + " has the wrong number of arguments (" + convert.toString($n) + ")");
    }
}

# isDrawOp reports whether the operator at `pos` draws (a line, curve or flex
# operator), which needs a current point from an earlier moveto.
func isDrawOp(b as bytes, pos as int) {
    def op as int init $b[$pos];
    if ($op == 12) {
        def op2 as int init $b[$pos + 1];
        return $op2 >= 34 and $op2 <= 37;
    }
    return ($op >= 5 and $op <= 8) or $op == 24 or $op == 25 or $op == 26 or $op == 27 or
        $op == 30 or $op == 31;
}

# runCharstring interprets a glyph's Type2 charstring, returning its contours as
# a list of command lists ([0,x,y]=moveto, [1,x,y]=lineto, [2,..]=curveto). It is
# strict: an operator with the wrong argument count, a drawing operator before
# the first moveto, a reserved or arithmetic operator, a call to a subroutine
# that does not exist, `seac` (accented-glyph composition) and a charstring
# without endchar are kind "font", never an empty or partial outline.
# Operands and the current point are 16.16 fixed-point ints: operands are relative,
# so rounding each one would shift every later point. The finished absolute
# points are rounded to font units.
func runCharstring(f as Font, ctx as Cff, gid as int) {
    def b as bytes init $f.data;
    if ($gid >= cffIndexCount($b, $ctx.charStrings)) {
        csFail("for glyph " + convert.toString($gid) + " is past the CharStrings INDEX");
    }
    def csRange as list of int init cffIndexEntry($b, $ctx.charStrings, $gid, $ctx.end);
    # Read subr entries on demand (O(1) each) rather than materialising the whole
    # subr INDEX, which a CJK font can make very large.
    def gsubrOff as int init $ctx.gsubr;
    def gsubrCount as int init cffIndexCount($b, $gsubrOff);
    def gBias as int init subrBias($gsubrCount);
    def lsubrOff as int init cffLocalSubr($f, $ctx, $gid);
    def lsubrCount as int init 0;
    if ($lsubrOff > 0) {
        $lsubrCount = cffIndexCount($b, $lsubrOff);
    }
    def lBias as int init subrBias($lsubrCount);

    def contours as list of list of list of int init [];
    def cur as list of list of int init [];
    def stack as list of int init [];
    def x as int init 0;
    def y as int init 0;
    def open as bool init false;
    def nStems as int init 0;
    def haveWidth as bool init false;
    def done as bool init false;
    def frames as list of list of int init [[$csRange[1], $csRange[0]]];
    def ops as int init 0;

    repeat {
        if (len($frames) == 0 or $done) {
            break;
        }
        $ops = $ops + 1;
        if ($ops > CFF_MAX_OPS) {
            throw Error{
                kind: "limit",
                message: "font.glyph: charstring exceeds operation budget (malformed / " +
                    "hostile font)"
            };
        }
        if (len($stack) > CFF_MAX_STACK) {
            throw Error{kind: "font", message: "font.glyph: charstring operand stack overflow"};
        }
        def ti as int init len($frames) - 1;
        def fend as int init $frames[$ti][0];
        def pos as int init $frames[$ti][1];
        if ($pos >= $fend) {
            # A subroutine may end without `return`; the glyph's own charstring
            # must end with endchar.
            if ($ti == 0) {
                csFail("ends without endchar");
            }
            $frames = $frames[..$ti];
            continue;
        }
        def b0 as int init $b[$pos];

        if ($b0 == 28) {
            $stack[] = sshort($b, $pos + 1) * CS_ONE;
            $frames[$ti][1] = $pos + 3;
            continue;
        }
        if ($b0 == 255) {
            $stack[] = slong($b, $pos + 1); # 16.16 fixed
            $frames[$ti][1] = $pos + 5;
            continue;
        }
        if ($b0 >= 32) {
            if ($b0 <= 246) {
                $stack[] = ($b0 - 139) * CS_ONE;
                $frames[$ti][1] = $pos + 1;
            } elseif ($b0 <= 250) {
                $stack[] = (($b0 - 247) * 256 + $b[$pos + 1] + 108) * CS_ONE;
                $frames[$ti][1] = $pos + 2;
            } else {
                $stack[] = (-($b0 - 251) * 256 - $b[$pos + 1] - 108) * CS_ONE;
                $frames[$ti][1] = $pos + 2;
            }
            continue;
        }

        # --- operators ---
        def ns as int init len($stack);
        if (not $open and isDrawOp($b, $pos)) {
            csFail("draws before its first moveto");
        }
        if ($b0 == 1 or $b0 == 3 or $b0 == 18 or $b0 == 23) {
            # hstem / vstem / hstemhm / vstemhm
            if (not $haveWidth and ($ns % 2) == 1) {
                $stack = $stack[1..$ns];
            }
            csArgs("hstem / vstem", len($stack), len($stack) >= 2 and (len($stack) % 2) == 0);
            $haveWidth = true;
            $nStems = $nStems + len($stack) // 2;
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 19 or $b0 == 20) {
            # hintmask / cntrmask: absorb implicit vstem args, then skip mask bytes
            if (not $haveWidth and ($ns % 2) == 1) {
                $stack = $stack[1..$ns];
            }
            csArgs("hintmask", len($stack), (len($stack) % 2) == 0);
            $haveWidth = true;
            $nStems = $nStems + len($stack) // 2;
            $stack = [];
            $frames[$ti][1] = $pos + 1 + ($nStems + 7) // 8;
        } elseif ($b0 == 21) {
            # rmoveto
            def a as list of int init $stack;
            if (not $haveWidth and len($a) > 2) {
                $a = $a[1..];
            }
            csArgs("rmoveto", len($a), len($a) == 2);
            $haveWidth = true;
            if ($open) {
                $contours[] = $cur;
            }
            $cur = [];
            $x = $x + $a[0];
            $y = $y + $a[1];
            $cur[] = [0, $x, $y];
            $open = true;
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 22 or $b0 == 4) {
            # hmoveto / vmoveto
            def a as list of int init $stack;
            if (not $haveWidth and len($a) > 1) {
                $a = $a[1..];
            }
            csArgs("hmoveto / vmoveto", len($a), len($a) == 1);
            $haveWidth = true;
            if ($open) {
                $contours[] = $cur;
            }
            $cur = [];
            if ($b0 == 22) {
                $x = $x + $a[0];
            } else {
                $y = $y + $a[0];
            }
            $cur[] = [0, $x, $y];
            $open = true;
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 5) {
            # rlineto
            csArgs("rlineto", $ns, $ns >= 2 and ($ns % 2) == 0);
            def i as int init 0;
            while ($i + 2 <= len($stack)) {
                $x = $x + $stack[$i];
                $y = $y + $stack[$i + 1];
                $cur[] = [1, $x, $y];
                $i = $i + 2;
            }
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 6 or $b0 == 7) {
            # hlineto / vlineto: alternating lines
            csArgs("hlineto / vlineto", $ns, $ns >= 1);
            def horiz as bool init $b0 == 6;
            def i as int init 0;
            while ($i < len($stack)) {
                if ($horiz) {
                    $x = $x + $stack[$i];
                } else {
                    $y = $y + $stack[$i];
                }
                $cur[] = [1, $x, $y];
                $horiz = not $horiz;
                $i = $i + 1;
            }
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 8) {
            # rrcurveto
            csArgs("rrcurveto", $ns, $ns >= 6 and ($ns % 6) == 0);
            def i as int init 0;
            while ($i + 6 <= len($stack)) {
                def c1x as int init $x + $stack[$i];
                def c1y as int init $y + $stack[$i + 1];
                def c2x as int init $c1x + $stack[$i + 2];
                def c2y as int init $c1y + $stack[$i + 3];
                $x = $c2x + $stack[$i + 4];
                $y = $c2y + $stack[$i + 5];
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $x, $y];
                $i = $i + 6;
            }
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 24) {
            # rcurveline: curves then a final line
            csArgs("rcurveline", $ns, $ns >= 8 and (($ns - 2) % 6) == 0);
            def i as int init 0;
            while ($i + 6 <= len($stack) - 2) {
                def c1x as int init $x + $stack[$i];
                def c1y as int init $y + $stack[$i + 1];
                def c2x as int init $c1x + $stack[$i + 2];
                def c2y as int init $c1y + $stack[$i + 3];
                $x = $c2x + $stack[$i + 4];
                $y = $c2y + $stack[$i + 5];
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $x, $y];
                $i = $i + 6;
            }
            $x = $x + $stack[$i];
            $y = $y + $stack[$i + 1];
            $cur[] = [1, $x, $y];
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 25) {
            # rlinecurve: lines then a final curve
            csArgs("rlinecurve", $ns, $ns >= 8 and (($ns - 6) % 2) == 0);
            def i as int init 0;
            while ($i + 2 <= len($stack) - 6) {
                $x = $x + $stack[$i];
                $y = $y + $stack[$i + 1];
                $cur[] = [1, $x, $y];
                $i = $i + 2;
            }
            def c1x as int init $x + $stack[$i];
            def c1y as int init $y + $stack[$i + 1];
            def c2x as int init $c1x + $stack[$i + 2];
            def c2y as int init $c1y + $stack[$i + 3];
            $x = $c2x + $stack[$i + 4];
            $y = $c2y + $stack[$i + 5];
            $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $x, $y];
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 26 or $b0 == 27) {
            # vvcurveto (26) / hhcurveto (27)
            csArgs("vvcurveto / hhcurveto", $ns, $ns >= 4 and ($ns % 4) <= 1);
            def i as int init 0;
            def d1 as int init 0;
            if ((len($stack) % 4) == 1) {
                $d1 = $stack[0];
                $i = 1;
            }
            while ($i + 4 <= len($stack)) {
                def c1x as int init 0;
                def c1y as int init 0;
                if ($b0 == 26) {
                    $c1x = $x + $d1;
                    $c1y = $y + $stack[$i];
                } else {
                    $c1x = $x + $stack[$i];
                    $c1y = $y + $d1;
                }
                def c2x as int init $c1x + $stack[$i + 1];
                def c2y as int init $c1y + $stack[$i + 2];
                if ($b0 == 26) {
                    $x = $c2x;
                    $y = $c2y + $stack[$i + 3];
                } else {
                    $x = $c2x + $stack[$i + 3];
                    $y = $c2y;
                }
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $x, $y];
                $d1 = 0;
                $i = $i + 4;
            }
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 30 or $b0 == 31) {
            # vhcurveto (30) / hvcurveto (31): alternating curves
            csArgs("vhcurveto / hvcurveto", $ns, $ns >= 4 and ($ns % 4) <= 1);
            def horiz as bool init $b0 == 31;
            def i as int init 0;
            def n as int init len($stack);
            while ($i + 4 <= $n) {
                def last5 as bool init ($n - $i) == 5;
                def c1x as int init 0;
                def c1y as int init 0;
                def c2x as int init 0;
                def c2y as int init 0;
                if ($horiz) {
                    $c1x = $x + $stack[$i];
                    $c1y = $y;
                    $c2x = $c1x + $stack[$i + 1];
                    $c2y = $c1y + $stack[$i + 2];
                    $y = $c2y + $stack[$i + 3];
                    if ($last5) {
                        $x = $c2x + $stack[$i + 4];
                    } else {
                        $x = $c2x;
                    }
                } else {
                    $c1x = $x;
                    $c1y = $y + $stack[$i];
                    $c2x = $c1x + $stack[$i + 1];
                    $c2y = $c1y + $stack[$i + 2];
                    $x = $c2x + $stack[$i + 3];
                    if ($last5) {
                        $y = $c2y + $stack[$i + 4];
                    } else {
                        $y = $c2y;
                    }
                }
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $x, $y];
                $horiz = not $horiz;
                $i = $i + 4;
            }
            $stack = [];
            $frames[$ti][1] = $pos + 1;
        } elseif ($b0 == 10 or $b0 == 29) {
            # callsubr (local) / callgsubr (global)
            csArgs("callsubr", $ns, $ns >= 1);
            if ($stack[len($stack) - 1] % CS_ONE != 0) {
                csFail("calls a subroutine by a fractional number");
            }
            def idx as int init $stack[len($stack) - 1] // CS_ONE;
            $stack = $stack[..len($stack) - 1];
            $frames[$ti][1] = $pos + 1;
            def subOff as int init $lsubrOff;
            def subCount as int init $lsubrCount;
            def bias as int init $lBias;
            if ($b0 == 29) {
                $subOff = $gsubrOff;
                $subCount = $gsubrCount;
                $bias = $gBias;
            }
            def si as int init $idx + $bias;
            if ($si < 0 or $si >= $subCount) {
                csFail("calls subroutine " + convert.toString($idx) + ", which does not exist");
            }
            # Bound subroutine nesting: the Type2 limit is 10, so a chain far
            # past that is a malformed (or hostile) font trying to make the
            # frame stack grow without end. Reject rather than hang.
            if (len($frames) >= 64) {
                throw Error{
                    kind: "limit",
                    message: "font.glyph: charstring subroutine nesting too deep"
                };
            }
            def r as list of int init cffIndexEntry($b, $subOff, $si, $ctx.end);
            $frames[] = [$r[1], $r[0]];
        } elseif ($b0 == 11) {
            # return
            $frames = $frames[..$ti];
        } elseif ($b0 == 14) {
            # endchar: an optional width; four more arguments are seac, the
            # Type 1 accented-glyph composition, which is not supported.
            def n as int init $ns;
            if (not $haveWidth and ($n == 1 or $n == 5)) {
                $n = $n - 1;
            }
            if ($n == 4) {
                csFail("uses seac (accented-glyph composition), which is not supported");
            }
            csArgs("endchar", $n, $n == 0);
            $done = true;
        } elseif ($b0 == 12) {
            # escape operators: flex family produce two curves
            def op2 as int init $b[$pos + 1];
            $frames[$ti][1] = $pos + 2;
            if ($op2 < 34 or $op2 > 37) {
                csFail("uses escape operator 12 " + convert.toString($op2) +
                    ", an arithmetic or reserved operator, which is not supported");
            }
            def want as list of int init [7, 13, 9, 11];
            csArgs("flex", $ns, $ns == $want[$op2 - 34]);
            if ($op2 == 34) {
                # hflex
                def c1x as int init $x + $stack[0];
                def c1y as int init $y;
                def c2x as int init $c1x + $stack[1];
                def c2y as int init $c1y + $stack[2];
                def e1x as int init $c2x + $stack[3];
                def e1y as int init $c2y;
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $e1x, $e1y];
                def c3x as int init $e1x + $stack[4];
                def c3y as int init $e1y;
                def c4x as int init $c3x + $stack[5];
                def c4y as int init $c1y;
                $x = $c4x + $stack[6];
                $y = $c1y;
                $cur[] = [2, $c3x, $c3y, $c4x, $c4y, $x, $y];
            } elseif ($op2 == 35) {
                # flex
                def c1x as int init $x + $stack[0];
                def c1y as int init $y + $stack[1];
                def c2x as int init $c1x + $stack[2];
                def c2y as int init $c1y + $stack[3];
                def e1x as int init $c2x + $stack[4];
                def e1y as int init $c2y + $stack[5];
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $e1x, $e1y];
                def c3x as int init $e1x + $stack[6];
                def c3y as int init $e1y + $stack[7];
                def c4x as int init $c3x + $stack[8];
                def c4y as int init $c3y + $stack[9];
                $x = $c4x + $stack[10];
                $y = $c4y + $stack[11];
                $cur[] = [2, $c3x, $c3y, $c4x, $c4y, $x, $y];
            } elseif ($op2 == 36) {
                # hflex1
                def sy as int init $y;
                def c1x as int init $x + $stack[0];
                def c1y as int init $y + $stack[1];
                def c2x as int init $c1x + $stack[2];
                def c2y as int init $c1y + $stack[3];
                def e1x as int init $c2x + $stack[4];
                def e1y as int init $c2y;
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $e1x, $e1y];
                def c3x as int init $e1x + $stack[5];
                def c3y as int init $e1y;
                def c4x as int init $c3x + $stack[6];
                def c4y as int init $c3y + $stack[7];
                $x = $c4x + $stack[8];
                $y = $sy;
                $cur[] = [2, $c3x, $c3y, $c4x, $c4y, $x, $y];
            } elseif ($op2 == 37) {
                # flex1
                def sx as int init $x;
                def sy as int init $y;
                def c1x as int init $x + $stack[0];
                def c1y as int init $y + $stack[1];
                def c2x as int init $c1x + $stack[2];
                def c2y as int init $c1y + $stack[3];
                def e1x as int init $c2x + $stack[4];
                def e1y as int init $c2y + $stack[5];
                $cur[] = [2, $c1x, $c1y, $c2x, $c2y, $e1x, $e1y];
                def c3x as int init $e1x + $stack[6];
                def c3y as int init $e1y + $stack[7];
                def c4x as int init $c3x + $stack[8];
                def c4y as int init $c3y + $stack[9];
                def dx as int init 0;
                def dy as int init 0;
                def k as int init 0;
                while ($k < 10) {
                    if (($k % 2) == 0) {
                        $dx = $dx + $stack[$k];
                    } else {
                        $dy = $dy + $stack[$k];
                    }
                    $k = $k + 1;
                }
                if (math.abs($dx) > math.abs($dy)) {
                    $x = $c4x + $stack[10];
                    $y = $sy;
                } else {
                    $x = $sx;
                    $y = $c4y + $stack[10];
                }
                $cur[] = [2, $c3x, $c3y, $c4x, $c4y, $x, $y];
            }
            $stack = [];
        } else {
            # 0, 2, 9, 13, 15, 16, 17 are reserved
            csFail("uses reserved operator " + convert.toString($b0));
        }
    } until (false);

    if ($open) {
        $contours[] = $cur;
    }
    # Round the absolute points to font units.
    def out as list of list of list of int init [];
    for (def ct in $contours) {
        def cmds as list of list of int init [];
        for (def cmd in $ct) {
            def units as list of int init [$cmd[0]];
            for (def i in 1..len($cmd)) {
                $units[] = ($cmd[$i] + CS_HALF) // CS_ONE;
            }
            $cmds[] = $units;
        }
        $out[] = $cmds;
    }
    return $out;
}

# cffGlyphPath renders CFF glyph `gid` as an SVG path with native cubic (`C`)
# segments - the accurate outline, without the quadratic approximation `glyph`
# applies to fit its point model.
func cffGlyphPath(f as Font, gid as int) {
    def contours as list of list of list of int init runCharstring($f, cffOf($f), $gid);
    def parts as list of string init [];
    for (def cmds in $contours) {
        def segs as list of string init [];
        for (def cmd in $cmds) {
            if ($cmd[0] == 0) {
                $segs = ["M " + num($cmd[1]) + " " + num($cmd[2])];
            } elseif ($cmd[0] == 1) {
                $segs[] = "L " + num($cmd[1]) + " " + num($cmd[2]);
            } else {
                $segs[] = "C " + num($cmd[1]) + " " + num($cmd[2]) + " " + num($cmd[3]) + " " +
                    num($cmd[4]) + " " + num($cmd[5]) + " " + num($cmd[6]);
            }
        }
        if (len($segs) > 0) {
            $parts[] = strings.join($segs, " ") + " Z";
        }
    }
    return strings.join($parts, " ");
}
