# `font` - TrueType / OpenType font parsing

Import with `import "font.j" as font;`. A **pure-Jennifer** TrueType / OpenType
parser: read a `.ttf` / `.otf` from `bytes` and expose its metrics, character
map, and glyph outlines. No Go and no dependency (the `bytes` type and the
bitwise operators read the big-endian tables), so it runs on **both binaries**.

Both outline backends ship: the **TrueType `glyf`** backend (simple + composite
glyphs, quadratic curves) and the **CFF / PostScript** backend for OpenType
`OTTO` fonts (a Type2 charstring interpreter with global / local subroutines and
CID-keyed FDArray / FDSelect, so CJK fonts outline too), detected on parse. It
parses `head`, `cmap` (formats 4 and 12), `maxp` / `hhea` / `hmtx`, `OS/2`
(vertical metrics), the legacy `kern` table, `loca` / `glyf` or `CFF `, and
`name`.

```jennifer
use io;
import "font.j" as font;

def f as font.Font init font.open("/usr/share/fonts/TTF/DejaVuSans.ttf");
io.printf("%s, %d upem\n", font.name($f), font.unitsPerEm($f));
io.printf("<path d=\"%s\"/>\n", font.glyphPath($f, 65));   # outline of 'A'
```

Runnable: [`examples/modules/font_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/font_demo.j) (a word rendered to an SVG).

## Surface

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `font.parse(b)` | `Font` | Parse a font from `bytes` (`.ttf` or `.otf`). |
| `font.open(path)` | `Font` | Read a font file and parse it. |
| `font.unitsPerEm(f)` | `int` | The em-square size - the coordinate scale of every metric and outline. |
| `font.name(f)` | `string` | The font family name (name ID 1: Windows Unicode, else the Unicode platform, else Windows symbol, else Mac Roman; `""` when none). |
| `font.advance(f, codepoint)` | `int` | The horizontal advance width of a codepoint's glyph, in font units. |
| `font.kern(f, left, right)` | `int` | The `kern`-table pair adjustment between two codepoints (0 when absent): format-0 subtables that kern horizontally; cross-stream and minimum-value subtables are skipped, an override subtable replaces the sum. |
| `font.ascender(f)` | `int` | Typographic ascender (OS/2 `sTypoAscender`, else hhea). |
| `font.descender(f)` | `int` | Typographic descender (negative). |
| `font.lineGap(f)` | `int` | Typographic line gap (line height = ascender - descender + lineGap). |
| `font.capHeight(f)` | `int` | Cap height (OS/2 `sCapHeight`; 0 when unavailable). |
| `font.xHeight(f)` | `int` | x-height (OS/2 `sxHeight`; 0 when unavailable). |
| `font.glyphPath(f, codepoint)` | `string` | The glyph outline as an SVG path `d` string. |
| `font.glyph(f, codepoint)` | `Glyph` | The raw outline: contours of on / off-curve points, advance, and bounding box. |
| `font.glyphId(f, codepoint)` | `int` | The glyph id the character map gives a codepoint (`0`, `.notdef`, when the font lacks it) - what a PDF embeds under Identity encoding. |
| `font.glyphIds(f, codepoints)` | `list of int` | `glyphId` for a whole `list of int` in one call; faster than a loop for a long text. |
| `font.advanceGid(f, gid)` | `int` | The advance width of a glyph id, in font units (for a PDF `W` widths array). A glyph id outside `0..numGlyphs-1` throws kind `"font"`. |
| `font.advances(f, gids)` | `list of int` | `advanceGid` for a whole `list of int` of glyph ids in one call; faster than a loop for a long text. |
| `font.numGlyphs(f)` | `int` | The number of glyphs in the font. |
| `font.isCff(f)` | `bool` | Whether the outlines are CFF / PostScript (an OpenType `OTTO` font) rather than TrueType `glyf`. |
| `font.bbox(f)` | `list of int` | The font bounding box `[xMin, yMin, xMax, yMax]` in font units (for a PDF `FontBBox`). |
| `font.data(f)` | `bytes` | The raw font file bytes as parsed (for embedding the font program, e.g. a PDF `FontFile2`). |

The character map is a Unicode subtable in format 4 or 12 (Windows or Unicode
platform); format 12 is preferred, since format 4 covers only the BMP. A font
with neither is refused at `parse`. A codepoint the font lacks maps to glyph 0
(`.notdef`). A character map that
gives a codepoint a glyph id past `numGlyphs` is a malformed font: the lookup
(`glyphId`, `glyphIds`, `advance`, `glyph`, `glyphPath`, `kern`) throws kind
`"font"`.

## Coordinates and outlines

Everything is in **font units** - divide by `unitsPerEm` (typically 1000 or
2048) to get em fractions, then multiply by your point size. Fonts store **y
pointing up**, so flip y for screen rendering (an SVG `transform="scale(1,-1)"`
around the whole word does it).

`font.glyphPath` emits an SVG path: `M` / `L` for straight segments, `Q`
(quadratic Bezier) for TrueType curves, and `C` (cubic Bezier) for CFF curves -
each backend's native curve type. For the raw outline, `font.glyph` returns a
`Glyph` (whose points are always quadratic - a CFF cubic is approximated as two
quadratics there, while `glyphPath` keeps the cubic). Points are rounded to whole
font units; the fractions a CFF charstring holds are summed before rounding:

| Struct | Fields |
|---|---|
| `Glyph` | `advance`, `xMin`, `yMin`, `xMax`, `yMax` (int), `contours` (`list of Contour`) |
| `Contour` | `points` (`list of Point`) |
| `Point` | `x`, `y` (int), `onCurve` (bool; an off-curve point is a quadratic control point) |

Composite glyphs (an accented letter built from a base plus a mark) are resolved
into a single set of contours, with each component's translation and scale
applied.

## Laying out a string

Walk the string, outline each glyph, and advance the pen by its advance width:

```jennifer
use io;
use convert;
use strings;
import "font.j" as font;

def f as font.Font init font.open("/usr/share/fonts/TTF/DejaVuSans.ttf");
def x as int init 0;
for (def ch in strings.chars("Hello")) {
    def cp as int init convert.toCodepoint($ch);
    # one SVG path per glyph, shifted right by the pen position
    io.printf("<path transform=\"translate(%d,0)\" d=\"%s\"/>\n", $x, font.glyphPath($f, $cp));
    $x = $x + font.advance($f, $cp);
}
```

Pair kerning from the legacy `kern` table is available via `font.kern(f, left,
right)` (add it to the pen advance); vertical metrics come from `font.ascender` /
`descender` / `lineGap` / `capHeight` / `xHeight`.

```jennifer
use io;
import "font.j" as font;

def f as font.Font init font.open("/usr/share/fonts/TTF/DejaVuSans.ttf");
def prev as int init 65;   # 'A'
def cp as int init 86;     # 'V'
def x as int init font.advance($f, $prev) + font.kern($f, $prev, $cp);   # kerned advance
io.printf("pen after A: %d units\n", $x);
```

## Scope

**In:** TrueType `glyf` and OpenType `CFF ` outlines (including CID-keyed CJK
fonts, subroutines, and the flex operators), composite glyphs placed by offset
or by matched points, `cmap` formats 4 and 12, `hmtx` advances, OS/2 vertical
metrics, and legacy `kern`-table pair kerning. **Out:** kerning / shaping from
`GPOS` / `GSUB` (modern fonts put kerning there; the legacy `kern` table is
read), hinting, colour / emoji tables, `CFF2` and variable-font axes, font
collections (`.ttc`), and in CFF charstrings the arithmetic operators and
`seac` (Type 1 accented-glyph composition): a glyph that uses one throws kind
`"font"` rather than drawing a wrong or empty outline.

A hostile font cannot hang the outliner. Charstring subroutine nesting and total
operations are bounded, as are a composite glyph's depth, its total component
count and the points it assembles (100,000); each raises a catchable kind
`"limit"` error, and so does a CFF DICT above 64 KiB. Every table loop is finite.

Malformed input is an error, never a best guess. `parse` checks the table
directory (every table inside the file, none twice), the lengths of the tables
it reads, `indexToLocFormat`, the chosen `cmap` subtable (its own `length` field
included), the `kern` subtables, the family name record, and the structures of a
`CFF ` table: its DICTs (at most 48 operands, no reserved byte), and the offsets
they name, which must lie inside the table. The accessors check what they reach: a glyph id
outside the font, a `loca` range outside `glyf`, a simple glyph whose outline
runs past its own `loca` range or whose contour end points do not increase, a
component past the last
glyph or a matched point that does not exist, and in a charstring an operator
with the wrong number of arguments, drawing before the first moveto, a call to
a missing subroutine, a reserved operator or a missing `endchar`. Each fails
with `Error{kind: "font"}` from `parse` or from the accessor that reads the bad
part (`glyph`, `glyphPath`, `advance`, `advances`, `glyphIds`, `kern`, ...),
never with a generic runtime fault or a silently empty glyph.

The tests parse tiny committed fixtures
(`modules/testdata/font_fixture.ttf` and `font_fixture_cff.otf`, regenerable with
`scripts/gen-font-fixture.py`); the CFF backend is cross-checked against
`fontTools` (pixel-exact outlines, IoU 1.0) over ~170 glyphs on real system
fonts, including a CID-keyed CJK font, and a hand-crafted recursive font pins the
guard.

## Performance

Opening a font is fast even for a multi-megabyte CJK CFF font, because
`parse` only reads the table directory and headers. Glyph access scales with the glyph, not the font: a
single CharStrings / subr INDEX entry is read in O(1) (never walking the whole
65k-glyph INDEX), the format-12 cmap is binary-searched, and CFF subroutines are
fetched on demand, so outlining a CJK glyph does not depend on the font's
size. There is
no need to cache or serialise a parsed `Font`: it is the raw file bytes plus a
small table of offsets, so re-`open`ing the file is as fast as reloading a cache.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Inside a document pipeline: doctree, MyST, reST and fonts](https://academy.jennifer-lang.dev/talks/mplx/doctree/) | embedding TrueType fonts, outlines and kerning |

## API reference

Every exported function, struct and constant of `font`, with its signature, generated
from the module's doc comments: [the `font` API reference](../api/font.md).
