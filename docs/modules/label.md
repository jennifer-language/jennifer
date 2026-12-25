# `label` - industrial label printing

Import with `import "label.j" as label;`. Describe and print labels for
industrial label printers. One module covers every printer: the printer
language is a selectable backend (a `Device` dialect). A three-stage pipeline
keeps the stages independent:

1. **build** a device-independent `Label` in millimetres,
2. **render** it to a chosen dialect string, and
3. **emit** that string anywhere.

Build and render are pure text and run on both binaries; only `send` (the
`:9100` convenience) uses `net`, so it needs the default `jennifer` binary.

```jennifer
import "label.j" as label;

def l as label.Label init label.new(50.0, 30.0);          # 50 x 30 mm
def t as label.TextOptions; $t.height = 4.0;
$l = label.textAt($l, "HELLO", 5.0, 5.0, $t);
def o as label.BarcodeOptions;                            # zero-value = defaults
$l = label.barcodeAt($l, "code128", "12345678", 5.0, 15.0, $o);
def zpl as string init label.render($l, label.zpl(203));
# label.send("192.168.1.50", 9100, $zpl);                 # to a printer's raw port
```

Runnable: [`examples/modules/label_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/label_demo.j).

## Stage 1 - build (device-independent, millimetres)

Every builder is value-semantic and returns a new `Label`, so a label is
assembled by reassignment. Coordinates and sizes are millimetres, not device
dots.

| Call / type                                       | Notes                                             |
| ------------------------------------------------- | ------------------------------------------------- |
| `label.Label`                                     | `width`, `height` (mm), `quantity` (default 1; `0` is refused at render), `fields`. |
| `label.Field`                                     | one placed field (`kind` "text"/"barcode"/"box"/"image"; `barcodeType` the symbology of a barcode). |
| `label.TextOptions`                               | `height` (mm), `points` (pt, wins over height), `rotation` (0/90/180/270), `bold`. |
| `label.new(width, height)`                        | A new empty label of that size in mm (quantity 1); both must be positive. |
| `label.textAt(label, content, x, y, opts)`        | Place text at (x, y); `opts` is a `TextOptions`.  |
| `label.barcodeAt(label, type, data, x, y, opts?)` | Place a barcode (symbologies + `opts` below).     |
| `label.text`, `label.barcode`                     | Deprecated: the same with the content last; removed in 0.32.0. |
| `label.box(label, x, y, w, h, thickness)`         | Place a rectangular outline (all mm, all positive). |
| `label.image(label, x, y, name)`                  | Place a pre-stored image by name (native size).   |
| `label.quantity(label, n)`                        | Set the number of copies (1 to 99,999,999).       |

`TextOptions` is zero-value-friendly (`def t as label.TextOptions;`): an
unrotated, non-bold field sized by `height` mm. Set `points` for a point-sized
font (it wins over `height`), `rotation` to turn it (degrees counter-clockwise),
and `bold` for a bold face. A text field needs a positive `height` or `points`;
rotation is one of 0, 90, 180 and 270. Both dialects honour rotation and point
size (cab via the `r` / `ptN` fields, ZPL via the field-orientation letter and a
dots conversion). Only cab honours `bold` (font 5, Swiss 721 Bold); ZPL
ignores it, because `^A0`, the one scalable font every ZPL printer has, is CG
Triumvirate Bold Condensed, so ZPL text is always that bold face.

Barcode `type` is a **linear** symbology - `"code128"`, `"ean13"`, `"ean8"`,
`"itf"` (Interleaved 2 of 5), `"code39"`, `"gs1-128"` - or a **2D** symbology -
`"datamatrix"`, `"qr"`. GS1-128 data uses the parenthesised Application
Identifier form (`(00)3006...`). `label.image` references an image already
stored on the printer (cab: the `images/` folder; ZPL: a stored graphic);
`name` is the stored name in that dialect's convention.

`opts` is a `label.BarcodeOptions` refining the barcode; a zero-value struct
(`def o as label.BarcodeOptions;`) means the defaults:

| Field | Effect |
| ----- | ------ |
| `height` (float, mm) | Bar height (linear) or module size (2D); `0` uses the default (15 mm / 1 mm; a ZPL `qr` of 1 mm is at most 10 dots). |
| `checkDigit` (string) | Append an auto-computed check digit: `"mod10"`, `"mod11"`, `"mod16"`, `"mod36"`, `"mod43"` (`""` = none). On cab this is `+MODxx`; on ZPL it toggles a symbology's native check (Code 39 / ITF) - Code 128 / EAN / GS1 carry the check digit in the data. Linear codes only. |
| `errorLevel` (string) | 2D error-correction level `"L"`/`"M"`/`"Q"`/`"H"`; only for `qr` / `datamatrix`. `""` states none: a cab job sends no level and the printer uses its own default, a zpl job writes `M`, the default ZPL documents. Not a declared default, since cab leaves the choice to the printer. |
| `hideText` (bool) | `true` suppresses a linear code's human-readable line. |
| `moduleWidth` (float, mm) | A linear code's narrow-element width; `0` uses the dialect default (cab writes it as `ne`; ZPL uses its default `^BY` module width). |
| `ratio` (float) | The wide:narrow bar ratio for a ratio-based code (Interleaved 2 of 5 / Code 39); `0` uses the default (3). ZPL takes 2.0 to 3.0, in steps of 0.1. |

**ITF** (Interleaved 2 of 5, the standard shipping-carton symbology) is
numeric-only and even-length because the encoding pairs digits: `label.barcodeAt`
rejects non-numeric ITF data and pads odd-length data with a leading zero (so a
13-digit body becomes ITF-14). With a `checkDigit` the printer adds one digit, so
the data is padded to an odd length instead: a 13-digit body stays as it is.

Invalid input is refused when the label is built, so no dialect emits a command
a printer would reject or silently alter. Each case throws kind `"label"`: a
non-positive label size or box dimension; an empty image name; an unknown
barcode `type`; empty barcode data; EAN-13 / EAN-8 data that is not 12 /
7 digits (the printer adds the check digit) or 13 / 8 digits with a valid check
digit; Code 39 data outside `0-9 A-Z - . space $ / + %` (`*` is its start / stop
character); Code 128 or GS1-128 data outside printable ASCII; a negative size, an
unknown `checkDigit` or one on a 2D code, or an `errorLevel` on a linear code; a negative field origin; a text rotation other than 0 / 90 / 180 /
270; and a quantity outside 1..99,999,999. `render` runs these checks again on
every field and the quantity, so a value edited on the struct directly
(`$l.fields[0].data = ...`) is refused rather than written to the printer.

## Stage 2 - render (to a dialect)

`label.render(label, device)` returns the command stream for the device's
dialect as a plain string. Build the `device` with a constructor rather than a
raw literal:

| Constructor | Notes |
| ----------- | ----- |
| `label.zpl(dpi)` | A ZPL target at the given printer resolution; `render` throws kind `"label"` for a `dpi` of 0 or less. |
| `label.cab(setup?)` | A cab target, carrying an explicit `label.CabSetup` when given (left out: the default print-setup). `cabWith` is a deprecated alias, removed in 0.32.0. |

The resolution converts millimetres to dots for raster dialects; millimetre-
native dialects ignore it. An unknown dialect throws (kind `"label"`).

- **`"zpl"` - Zebra Programming Language.** The dominant, public label
  language; cab Squix printers accept it too, so this one dialect drives most
  hardware. Emits `^XA` / `^FO` / `^A0` / `^FD` / `^FS`, `^BY` / `^BC` (with
  `^BE` for EAN-13, `^B8` for EAN-8, `^B2` for ITF, `^B3` for Code 39, `^BX` for
  Data Matrix, `^BQ` for QR), `^GB`, `^XG` for a stored image, `^PQ`, `^XZ`,
  converting millimetres to dots at the target `dpi`. `^CI28` follows `^XA`, so the printer reads field data as UTF-8, and then `^PW` / `^LL` set the
  print width and label length from `Label.width` / `height` (in dots at `dpi`),
  so the job does not depend on the media setup stored in the printer. The `^A0`
  orientation letter carries text rotation; a point size converts to dots;
  `bold` is ignored (`^A0` is a bold face already, see above). Every `^FD`,
  text and barcode data of every symbology, is escaped via `^FH` hex for the ZPL
  command characters (`^`, `~`, `_`), controls and non-ASCII bytes; a `>` in Code
  128 / GS1-128 data, which `^BC` would read as a function code, is written `>0`.
  A value the printer cannot take throws kind `"label"` at render: a size that is
  out of range in dots at the target `dpi` (`moduleWidth` and the `qr` module size
  1 to 10, any other size 1 to 32000), a `ratio` outside 2.0 to 3.0, or an image
  name holding `^`, `~`, `,` or a control character.
- **`"cab"` - cab JScript.** The native language of cab printers,
  millimetre-native (it ignores `dpi`). Emits `m` / `J` / `H` / `O` / `S` / `T`
  / `B` / `G` / `A` per the cab JScript Programming Manual (edition 05/2025):
  `T x,y,r,font,size;text` (`r` = rotation, font 3 = Swiss 721 / 5 = Bold, size =
  `ptN` or mm), `G x,y,r;R:w,h,hD,vD` for a box, and `B x,y,r,type,size;data`
  where an **uppercase** type name prints the human-readable line and a
  **lowercase** one suppresses it, with size `height,ne` for Code 128 / GS1-128 /
  EAN-13 / EAN-8, `height,ne,ratio` for Interleaved 2 of 5 and Code 39, and a
  single module size for QR and Data Matrix. A line break in text becomes a space.
  Kind `"label"`: a line break in barcode data, any other control character (an
  `ESC` starts an immediate printer command), and a `[`, which opens a special
  field (`[DATE]`, a counter, an input prompt), unless `CabSetup.allowSpecialFields`
  is set.

### cab print-setup (`CabSetup`)

The `J` (job name), `H` (heat/speed), `O` (orientation), and `S` (label sensor +
geometry) lines are printer/media setup with no ZPL equivalent, so they live in a
cab-only `label.CabSetup` passed via `label.cab(setup)`. Every field is
optional; the encoder emits a command only when the matching field is set, and a
zero-value setup (`label.cab()`) emits a bare `J`, no `H`/`O`, and an `S` line
derived from the label size. ZPL ignores the struct entirely.

| Field | cab line |
| ----- | -------- |
| `jobName` (string) | `J <name>` (bare `J` when empty). |
| `heat` (int), `speed` (int), `mode` (string) | `H <heat>,<speed>,<mode>` (omitted when all are zero/empty). |
| `orientation` (string) | `O <orientation>` (e.g. `"R"`; omitted when empty). |
| `sensor` (string) | the `S` photocell/sensor type (e.g. `"l1"` = die-cut with gap -> `S l1;...`). |
| `xOffset`, `yOffset` (float, mm) | the `S` horizontal / vertical origin offset. |
| `height` (float, mm) | the `S` label height (transport direction). |
| `pitch` (float, mm) | the `S` label pitch = label height + the gap between labels. |
| `width` (float, mm) | the `S` label width. **`width` 0 derives the whole `S` line from the label size** (offsets, height, pitch and columns are then ignored; the sensor prefix stays). |
| `columnPitch` (float, mm), `columns` (int) | multi-up dies: the horizontal column pitch and label count; appended only when `columns > 1` and `width` is set. |
| `allowSpecialFields` (bool) | `true` lets field data hold cab special fields such as `[DATE]`. Leave it `false` for data from outside. |

With `width` set, `height` and `pitch` (and `columnPitch` when `columns > 1`) must
be positive, else `render` throws kind `"label"`.

The `S` line is `S [sensor;]xo,yo,ho,dy,wd[,dx,col]`. So a 4-up die of 17 x 12 mm
die-cut labels with a 3 mm gap (pitch 15) at a 20 mm column pitch is:

```jennifer
import "label.j" as label;

def l as label.Label init label.new(17.0, 12.0);
def setup as label.CabSetup;
$setup.jobName = "Shipping";
$setup.heat = 100; $setup.speed = 5; $setup.mode = "T,R0";
$setup.orientation = "R";
$setup.sensor = "l1";
$setup.height = 12.0; $setup.pitch = 15.0; $setup.width = 17.0;
$setup.columnPitch = 20.0; $setup.columns = 4;   # -> S l1;0.0,0.0,12.0,15.0,17.0,20.0,4
def job as string init label.render($l, label.cab($setup));
```

> **cab dialect note.** The encoder follows the cab JScript Programming Manual
> (edition 05/2025) and emits the manual's canonical forms - full barcode names
> rather than the deprecated one-letter short codes. The derived `S` label-size
> line uses gap 0 (`dy = height`); set the `CabSetup` `height` / `pitch` /
> `width` (and `columnPitch` / `columns` for a multi-up die) to match your media.

## Stage 3 - emit (transport-agnostic)

The rendered string is yours to deliver: write it to a spool file or a USB
device node with `fs`, store it, or send it over the network. The module ships
one convenience for the common case:

| Call                              | Notes                                                     |
| --------------------------------- | --------------------------------------------------------- |
| `label.send(host, port, rendered, opts?)` | Open a TCP connection and write the stream (raw `:9100`). `opts` is a `label.SendOptions{timeoutMs}`, the time the connect and the write may each take: `0` is the default of 30 s, `math.MAX_INT` no deadline, a negative value throws kind `"label"`. A bare IPv6 `host` (`"fd00::5"`) is bracketed for the dial. |

Because emit is separate from render, a label can be printed, saved, or tested
without a printer attached.

## Testing

The pure logic - the millimetre-to-dots conversion, ZPL hex escaping, ITF
validation / padding, and both dialects' exact command output for a sample
label - is unit-tested in the overlay (`modules/label_test.j`). The `send`
`:9100` path is covered against an in-process fake printer in the Go test suite
(`TestLabelSend`).

## Out of scope

- **Two dialects** (`zpl`, `cab`). Adding another is a new encoder plus a
  dialect string, with no change to the build API.
- **Images are by reference only.** `label.image` recalls an image already
  stored on the printer; a bitmap cannot be embedded in the job.
- **Text rotation, point sizes, and a bold face** are covered by `TextOptions`;
  barcode size, narrow-element width, check digit, 2D error level, and the
  human-readable line by `BarcodeOptions`; cab print-setup by `CabSetup`. There
  is no font selection beyond regular/bold, and no Aztec, MaxiCode, PDF417 or
  GS1 DataBar symbology.
- **Brother ESC/P** is raster/bitmap, not a field command language, so it does
  not fit this vector-field model and is not a planned dialect.

## See also

- [net.md](../libraries/net.md) - the transport `send` uses.
- [fs.md](../libraries/fs.md) - for spooling a rendered label to a file / device.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Images, barcodes and labels with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/imaging/) | ZPL and cab labels with pictures, built and rendered |

## API reference

Every exported function, struct and constant of `label`, with its signature, generated
from the module's doc comments: [the `label` API reference](../api/label.md).
