# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Describe and print labels for industrial label printers. One module, one way
 * to describe a label, with the printer language as a **selectable backend** (a
 * `Device` dialect), not a module per printer. A three-stage pipeline keeps the
 * stages independent: **build** a device-independent `Label` in millimetres,
 * **render** it to a chosen dialect string, then **emit** that string anywhere
 * (a file, a database, or the thin `send` convenience over `net` to a printer's
 * `:9100` raw port). Dialects: `"zpl"` (Zebra Programming Language, raster -
 * needs the target `dpi`) and `"cab"` (cab JScript, millimetre-native); each
 * dialect encoder lives in its own file (`label_zpl.inc.j` / `label_cab.inc.j`) spliced
 * in via `include`, so a new dialect is a new file plus a branch in `render`.
 * Build and render are pure and run on both binaries; only `send` needs the
 * default `jennifer` binary.
 * @module label
 * @note Units are mm; `send` (port 9100) needs the default binary.
 * @example
 * use io;
 * import "label.j" as label;
 * def l as label.Label init label.new(50.0, 30.0);
 * def t as label.TextOptions; $t.height = 4.0;
 * $l = label.textAt($l, "HELLO", 5.0, 5.0, $t);
 * def o as label.BarcodeOptions;
 * $l = label.barcodeAt($l, "code128", "12345678", 5.0, 15.0);
 * io.printf("%s", label.render($l, label.zpl(203)));
 */
use math;
use strings;
use convert;
use net;
use encoding;
use regex;
use lists;

# Default linear-barcode height and 2D-code module size, in millimetres (the
# barcode builder takes no size; a follow-on may add a BarcodeOptions). For a 2D
# symbology (qr / datamatrix) the field's `h` carries the module size instead of
# a bar height.
def const DEFAULT_BARCODE_HEIGHT as float init 15.0;
def const DEFAULT_MODULE_SIZE as float init 1.0;

# MAX_QUANTITY is the largest copy count both dialects accept (ZPL ^PQ caps at
# 99,999,999).
def const MAX_QUANTITY as int init 99999999;

# MAX_RATIO is the largest wide:narrow ratio, above what any printer takes.
def const MAX_RATIO as float init 100.0;

# Default network timeout (ms) for `send`, so an unreachable or wedged printer fails the
# print instead of hanging the calling program forever (matching every other
# network client in the tree). Bounds both the dial and the write.
def const CONNECT_TIMEOUT_MS as int init 30000;

# --- types ------------------------------------------------------------------

/**
 * One field on a label. `kind` selects which attributes matter: "text" uses
 * `h` as the font height and `data` as the content; "barcode" uses
 * `barcodeType`, `h` (bar height, or module size for a 2D code), and `data`;
 * "box" uses `w`, `h`, `thickness`; "image" uses `data` as the stored name.
 * @field kind {string} "text", "barcode", "box", or "image"
 * @field x {float} the x origin in millimetres
 * @field y {float} the y origin in millimetres
 * @field w {float} the box width in millimetres (0 otherwise)
 * @field h {float} box height / barcode height (or 2D module size) / text font height, in
 * millimetres
 * @field thickness {float} the box line thickness in millimetres (0 otherwise)
 * @field barcodeType {string} the symbology for a barcode field (empty otherwise)
 * @field data {string} the text content, barcode data, or image name
 * @field checkDigit {string} a barcode's printer-added check digit ("" | "mod10" | ...)
 * @field errorLevel {string} a 2D barcode's error-correction level ("" | "L" | "M" | "Q" | "H")
 * @field hideText {bool} suppress a linear barcode's human-readable line
 * @field rotation {int} text rotation in degrees counter-clockwise (0, 90, 180, 270)
 * @field points {int} text font size in points; 0 means use `h` as a millimetre height
 * @field bold {bool} bold text face
 * @field moduleWidth {float} a linear barcode's narrow-element width in millimetres (0 = dialect
 * default)
 * @field ratio {float} a ratio-based barcode's wide:narrow ratio (0 = dialect default)
 */
export def struct Field {
    kind as string,
    x as float,
    y as float,
    w as float,
    h as float,
    thickness as float,
    barcodeType as string,
    data as string,
    checkDigit as string,
    errorLevel as string,
    hideText as bool,
    rotation as int,
    points as int,
    bold as bool,
    moduleWidth as float,
    ratio as float
};

/**
 * A device-independent label: its physical size in millimetres, the number of
 * copies to print, and its fields. Value-semantic - every builder returns a new
 * Label.
 * @field width {float} the label width in millimetres
 * @field height {float} the label height in millimetres
 * @field quantity {int} the number of copies to print, 1..99,999,999 (default 1;
 *   0 is refused)
 * @field fields {list of Field} the placed fields
 */
export def struct Label {
    width as float,
    height as float,
    quantity as int init 1,
    fields as list of Field
};

/**
 * Options for a text field. A zero-value struct
 * (`def o as label.TextOptions;`) means an unrotated, non-bold field sized by
 * `height`. Set `points` for a point-sized font (it wins over `height`).
 * @field height {float} the font height in millimetres (used when `points` is 0)
 * @field points {int} the font size in points; when > 0 it is used instead of `height`
 * @field rotation {int} rotation in degrees counter-clockwise: 0, 90, 180, or 270
 * @field bold {bool} true selects a bold face (cab: Swiss 721 Bold; ZPL ignores it, its `^A0` font
 * being bold already)
 */
export def struct TextOptions {
    height as float,
    points as int,
    rotation as int,
    bold as bool
};

/**
 * cab-only print-setup that has no ZPL equivalent, carried on the render target
 * so it can be reproduced without leaking into the device-independent `Label`. A
 * zero-value struct emits none of it (a bare `J`, no `H`/`O` line, and an `S`
 * line derived from the label size). Every field is optional; the cab encoder
 * emits a command only when the corresponding field is set. ZPL ignores it all.
 * @field jobName {string} the `J` job name; "" emits a bare `J`
 * @field heat {int} the `H` heat/contrast level
 * @field speed {int} the `H` print speed
 * @field mode {string} the trailing `H` tokens verbatim, e.g. "T,R0"; "" and heat/speed 0 omit the
 * `H` line
 * @field orientation {string} the `O` orientation token, e.g. "R"; "" omits the `O` line
 * @field sensor {string} the `S` photocell/sensor type, e.g. "l1" (die-cut labels with gap); ""
 * emits no prefix
 * @field xOffset {float} the `S` horizontal origin offset in millimetres
 * @field yOffset {float} the `S` vertical origin offset in millimetres
 * @field height {float} the `S` label height in millimetres (transport direction)
 * @field pitch {float} the `S` label pitch in millimetres (label height + gap between labels)
 * @field width {float} the `S` label width in millimetres; 0 derives the whole `S` line (offsets,
 * height, pitch, columns ignored) from the label size
 * @field columnPitch {float} the `S` horizontal distance to the next column in millimetres
 * (multi-up dies)
 * @field columns {int} the `S` number of labels across; <= 1 emits a single-up geometry
 * @field allowSpecialFields {bool} true lets field data hold cab special fields such as `[DATE]`,
 * which the printer replaces; by default a `[` in field data is refused
 */
export def struct CabSetup {
    jobName as string,
    heat as int,
    speed as int,
    mode as string,
    orientation as string,
    sensor as string,
    xOffset as float,
    yOffset as float,
    height as float,
    pitch as float,
    width as float,
    columnPitch as float,
    columns as int,
    allowSpecialFields as bool
};

/**
 * The render target: which dialect to emit and, for raster dialects, the
 * printer resolution. Build one with `label.zpl(dpi)` or `label.cab(setup?)`
 * rather than a raw literal.
 * @field dialect {string} "zpl" or "cab"
 * @field dpi {int} the printer dots-per-inch (used by "zpl"; ignored by "cab")
 * @field cab {CabSetup} cab-only print-setup (ignored by "zpl")
 */
export def struct Device {
    dialect as string,
    dpi as int,
    cab as CabSetup
};

# noCab returns a zero-value CabSetup (emit no cab-specific setup).
func noCab() {
    return CabSetup{
        jobName: "",
        heat: 0,
        speed: 0,
        mode: "",
        orientation: "",
        sensor: "",
        xOffset: 0.0,
        yOffset: 0.0,
        height: 0.0,
        pitch: 0.0,
        width: 0.0,
        columnPitch: 0.0,
        columns: 0,
        allowSpecialFields: false
    };
}

/**
 * Build a ZPL render target for a printer of the given resolution.
 * @param dpi {int} the printer dots-per-inch
 * @return {Device} a ZPL device
 */
export func zpl(dpi as int) as Device {
    return Device{dialect: "zpl", dpi: $dpi, cab: noCab()};
}

/**
 * Build a cab JScript render target, carrying cab print-setup when given.
 * @param setup? {CabSetup} the cab-only print-setup (job name, heat, orientation, sensor,
 *     geometry); left out, the default print-setup
 * @return {Device} a cab device
 */
export func cab(setup? as CabSetup) as Device {
    return Device{dialect: "cab", dpi: 0, cab: $setup};
}

/**
 * Optional refinements for a barcode. A zero-value struct
 * (`def o as label.BarcodeOptions;`) means no options: default size, no added
 * check digit, default error correction, human-readable line shown.
 * @field height {float} bar height (linear) or module size (2D) in millimetres; 0 uses the default
 * @field checkDigit {string} let the printer add a check digit: "" (none), "mod10", "mod11",
 * "mod16", "mod36", or "mod43"; linear codes other than EAN only. zpl adds "mod10" on itf and
 * "mod43" on code39, and refuses the others at `render`
 * @field errorLevel {string} 2D error-correction level "L", "M", "Q" or "H"; "" sends none
 *     (cab: the printer's own default; zpl writes "M", its documented default)
 * @field hideText {bool} true suppresses a linear barcode's human-readable line
 * @field moduleWidth {float} a linear barcode's narrow-element width in millimetres; 0 uses the
 * dialect default (cab; zpl uses its own default module width)
 * @field ratio {float} the wide:narrow bar ratio for a ratio-based code (Interleaved 2 of 5 / Code
 * 39); 0 uses the default (3). zpl takes 2.0 to 3.0 in steps of 0.1
 */
export def struct BarcodeOptions {
    height as float,
    checkDigit as string,
    errorLevel as string,
    hideText as bool,
    moduleWidth as float,
    ratio as float
};

# --- build (exported) -------------------------------------------------------

# fail throws a "label" error: every invalid input is refused at the builder, so
# no dialect ever emits a command a printer would reject or misread.
func fail(msg as string) {
    throw Error{kind: "label", message: "label: " + $msg};
}

# MIN_MM and MAX_MM bound every size and position in millimetres, far beyond any
# printer: the dot counts then stay exact ints, and no size rounds to 0.
def const MIN_MM as float init 0.001;
def const MAX_MM as float init 10000.0;

# checkOrigin refuses a field origin outside 0..MAX_MM (no dialect has negative
# positions).
func checkOrigin(x as float, y as float) {
    if ($x < 0.0 or $y < 0.0) {
        fail("field origin must not be negative: {$x},{$y}");
    }
    if ($x > MAX_MM or $y > MAX_MM) {
        fail("field origin must be at most {MAX_MM} mm: {$x},{$y}");
    }
}

# checkSize refuses a size outside MIN_MM..MAX_MM.
func checkSize(what as string, mm as float) {
    if ($mm < MIN_MM or $mm > MAX_MM) {
        fail("{$what} must be {MIN_MM} to {MAX_MM} mm, got {$mm}");
    }
}

# checkLabelSize refuses a label size that is not positive or out of range.
func checkLabelSize(width as float, height as float) {
    if ($width <= 0.0 or $height <= 0.0) {
        fail("label size must be positive: {$width} x {$height}");
    }
    checkSize("label width", $width);
    checkSize("label height", $height);
}

# checkQuantity refuses a copy count outside 1..MAX_QUANTITY.
func checkQuantity(n as int) {
    if ($n < 1 or $n > MAX_QUANTITY) {
        fail("quantity must be 1.." + convert.toString(MAX_QUANTITY) + ", got {$n}");
    }
}

/**
 * Start a new, empty label of the given size in millimetres (quantity 1).
 * @param width {float} the label width in millimetres
 * @param height {float} the label height in millimetres
 * @return {Label} a fresh, empty label
 * @throws {Error} kind "label" when width or height is outside 0.001..10000
 */
export func new(width as float, height as float) as Label {
    checkLabelSize($width, $height);
    def fs as list of Field init [];
    return Label{width: $width, height: $height, fields: $fs};
}

/**
 * Place a text field, returning a new Label.
 * @param label {Label} the label to extend
 * @param content {string} the text to print
 * @param x {float} the x origin in millimetres
 * @param y {float} the y origin in millimetres
 * @param opts {TextOptions} the text options (font height)
 * @return {Label} a new Label with the text field added
 * @throws {Error} kind "label" for an origin outside 0..10000 mm, a rotation other than 0 / 90 /
 * 180 / 270, a negative size, or neither `points` nor `height` set
 */
export func textAt(
    label as Label,
    content as string,
    x as float,
    y as float,
    opts as TextOptions) as Label {
    checkOrigin($x, $y);
    checkTextShape($opts.rotation, $opts.points, $opts.height);
    def f as Field init Field{
        kind: "text",
        x: $x,
        y: $y,
        w: 0.0,
        h: $opts.height,
        thickness: 0.0,
        barcodeType: "",
        data: $content,
        checkDigit: "",
        errorLevel: "",
        hideText: false,
        rotation: $opts.rotation,
        points: $opts.points,
        bold: $opts.bold,
        moduleWidth: 0.0,
        ratio: 0.0
    };
    def out as Label init $label;
    $out.fields[] = $f;
    return $out;
}

# checkTextShape refuses a text rotation other than 0 / 90 / 180 / 270, a
# negative size, or a field with neither a point size nor a height.
func checkTextShape(rotation as int, points as int, height as float) {
    if (not ($rotation == 0 or $rotation == 90 or $rotation == 180 or $rotation == 270)) {
        fail("text rotation must be 0, 90, 180 or 270, got {$rotation}");
    }
    if ($points < 0 or $height < 0.0) {
        fail("text size must not be negative");
    }
    if ($points == 0 and $height == 0.0) {
        fail("text needs a positive height or points");
    }
    if ($points > 0) {
        checkSize("text height", $points * 25.4 / 72.0);
    } else {
        checkSize("text height", $height);
    }
}

# checkBarcodeType refuses a symbology the dialects do not know.
func checkBarcodeType(type as string) {
    if (not ($type == "code128" or $type == "ean13" or $type == "ean8" or $type == "itf" or
        $type == "code39" or
        $type == "gs1-128" or $type == "datamatrix" or $type == "qr")) {
        fail("unknown barcode type: " + $type);
    }
}

# checkBoxSize refuses a box whose width, height or line thickness is not positive.
func checkBoxSize(w as float, h as float, thickness as float) {
    if ($w <= 0.0 or $h <= 0.0 or $thickness <= 0.0) {
        fail("box width, height and thickness must be positive");
    }
    checkSize("box width", $w);
    checkSize("box height", $h);
    checkSize("box thickness", $thickness);
}

# checkField re-runs a builder's checks on a field, so `render` refuses a field
# edited on the struct (`$l.fields[0].data = ...`) past the builder: such a value
# would otherwise reach the command stream unchecked.
func checkField(f as Field) {
    checkOrigin($f.x, $f.y);
    if ($f.kind == "text") {
        checkTextShape($f.rotation, $f.points, $f.h);
    } elseif ($f.kind == "barcode") {
        checkBarcodeType($f.barcodeType);
        checkBarcodeData($f.barcodeType, $f.data);
        checkBarcodeOptions(
            $f.barcodeType,
            BarcodeOptions{
                height: $f.h,
                checkDigit: $f.checkDigit,
                errorLevel: $f.errorLevel,
                hideText: $f.hideText,
                moduleWidth: $f.moduleWidth,
                ratio: $f.ratio
            });
        checkSize("barcode height", $f.h);
        if ($f.barcodeType == "itf" and itfDigits($f.data, $f.checkDigit) % 2 == 1) {
            fail("itf prints pairs of digits, check digit included: " + $f.data);
        }
    } elseif ($f.kind == "box") {
        checkBoxSize($f.w, $f.h, $f.thickness);
    } elseif ($f.kind == "image") {
        if ($f.data == "") {
            fail("image name is empty");
        }
    } else {
        fail("unknown field kind: " + $f.kind);
    }
}

# itfDigits is the number of digits an ITF symbol prints, the printer's check
# digit included.
func itfDigits(data as string, checkDigit as string) {
    if ($checkDigit == "") {
        return len($data);
    }
    return len($data) + 1;
}

# isDigits reports whether s is a non-empty run of ASCII digits.
func isDigits(s as string) {
    return regex.matches('^[0-9]+$', $s);
}

# eanCheckOk reports whether the last digit of an EAN-13 / EAN-8 string is its
# check digit (weights 3, 1, 3, ... from the right, check digit excluded).
func eanCheckOk(d as string) {
    def sum as int init 0;
    def weight as int init 3;
    def i as int init len($d) - 2;
    while ($i >= 0) {
        $sum = $sum + convert.toInt($d[$i..$i + 1]) * $weight;
        $weight = 4 - $weight;
        $i = $i - 1;
    }
    return (10 - $sum % 10) % 10 == convert.toInt($d[len($d) - 1..len($d)]);
}

# checkBarcodeData validates a barcode payload for its symbology: no symbology
# takes empty data; EAN-13 / EAN-8 take 12 / 7 digits (the printer adds the check
# digit) or 13 / 8 with a valid check digit; ITF is numeric; Code 39 takes its
# 43-character set (uppercase, digits, `-. $/+%`), `*` being its start / stop;
# Code 128 / GS1-128 take printable ASCII.
func checkBarcodeData(type as string, d as string) {
    if ($d == "") {
        fail($type + " barcode data is empty");
    }
    # Numeric symbologies (EAN-13 / EAN-8 / ITF) are emitted into a raw ^FD on the
    # ZPL / CAB side, so non-digit data would be a printer-command-injection vector
    # (`^` `~` `_`, `;`, or a newline). Reject non-numeric data here, at the boundary.
    if ($type == "ean13" or $type == "ean8" or $type == "itf") {
        if (not isDigits($d)) {
            fail($type + " barcode data must be numeric: " + $d);
        }
    }
    if ($type == "ean13" or $type == "ean8") {
        def full as int init 13;
        if ($type == "ean8") {
            $full = 8;
        }
        if (not (len($d) == $full or len($d) == $full - 1)) {
            def short as int init $full - 1;
            fail($type + " barcode data needs {$short} or {$full} digits, got " + $d);
        }
        if (len($d) == $full and not eanCheckOk($d)) {
            fail($type + " barcode check digit mismatch: " + $d);
        }
    }
    if ($type == "code39" and not regex.matches('^[0-9A-Z. $/+%-]+$', $d)) {
        fail("code39 barcode data takes 0-9, A-Z and -. $/+% only: " + $d);
    }
    if (($type == "code128" or $type == "gs1-128") and not regex.matches('^[ -~]+$', $d)) {
        fail($type + " barcode data takes printable ASCII only: " + $d);
    }
}

# checkBarcodeOptions validates BarcodeOptions: sizes are not negative and in
# range, the check digit is one of the documented schemes (linear codes only, and
# not EAN, which carries its own), and an error level (2D codes only) is L / M /
# Q / H.
func checkBarcodeOptions(type as string, opts as BarcodeOptions) {
    if ($opts.height < 0.0 or $opts.moduleWidth < 0.0 or $opts.ratio < 0.0) {
        fail("barcode height, moduleWidth and ratio must not be negative");
    }
    if ($opts.height > 0.0) {
        checkSize("barcode height", $opts.height);
    }
    if ($opts.moduleWidth > 0.0) {
        checkSize("barcode moduleWidth", $opts.moduleWidth);
    }
    if ($opts.ratio > MAX_RATIO or ($opts.ratio > 0.0 and $opts.ratio < 1.0)) {
        fail("barcode ratio must be 1 to {MAX_RATIO}, got {$opts.ratio}");
    }
    def cd as string init $opts.checkDigit;
    if (not lists.contains(["", "mod10", "mod11", "mod16", "mod36", "mod43"], $cd)) {
        fail("unknown barcode checkDigit: " + $cd);
    }
    if ($cd != "" and lists.contains(["qr", "datamatrix", "ean13", "ean8"], $type)) {
        fail("checkDigit does not apply to " + $type + ", which carries its own check");
    }
    def el as string init $opts.errorLevel;
    if ($el == "") {
        return;
    }
    if (not ($type == "qr" or $type == "datamatrix")) {
        fail("errorLevel applies to a 2D barcode (qr / datamatrix), not " + $type);
    }
    if (not ($el == "L" or $el == "M" or $el == "Q" or $el == "H")) {
        fail("barcode errorLevel must be L, M, Q or H, got " + $el);
    }
}

/**
 * Place a barcode field, returning a new Label. `type` is a linear symbology -
 * "code128", "ean13", "ean8", "itf" (Interleaved 2 of 5), "code39", "gs1-128" -
 * or a 2D symbology - "datamatrix", "qr". `opts` refines it (size, check digit, 2D error
 * level, human-readable line). ITF is numeric-only and even-length (its digits are paired):
 * non-numeric data is rejected and odd-length data is padded with a leading zero
 * (so a 13-digit body becomes ITF-14). With a `checkDigit` the printer adds one
 * digit, so there the data is padded to an odd length instead. GS1-128 data uses the parenthesised
 * Application Identifier form, e.g. `(00)3006...`.
 * @param label {Label} the label to extend
 * @param type {string} the barcode symbology
 * ("code128"/"ean13"/"ean8"/"itf"/"code39"/"gs1-128"/"datamatrix"/"qr")
 * @param data {string} the barcode data
 * @param x {float} the x origin in millimetres
 * @param y {float} the y origin in millimetres
 * @param opts? {BarcodeOptions} size / check-digit / error-level / text refinements
 * @return {Label} a new Label with the barcode field added
 * @throws {Error} kind "label" for an unknown type, an origin outside 0..10000 mm, invalid
 * data (empty; EAN / ITF not numeric; EAN of the wrong length or check digit; Code
 * 39 outside its character set; Code 128 / GS1-128 outside printable ASCII) or
 * invalid options (a negative size or one outside 0.001..10000 mm, an unknown
 * check digit or one on an EAN or 2D code, an error level other than L / M / Q / H
 * or on a linear code)
 */
export func barcodeAt(
    label as Label,
    type as string,
    data as string,
    x as float,
    y as float,
    opts? as BarcodeOptions) as Label {
    checkBarcodeType($type);
    checkOrigin($x, $y);
    checkBarcodeData($type, $data);
    checkBarcodeOptions($type, $opts);
    def d as string init $data;
    if ($type == "itf") {
        # The digits are paired.
        if (itfDigits($d, $opts.checkDigit) % 2 == 1) {
            $d = "0" + $d;
        }
    }
    # A 2D symbology carries a module size in `h`; a linear one a bar height. An
    # explicit opts.height (mm) overrides the default.
    def size as float init DEFAULT_BARCODE_HEIGHT;
    if ($type == "qr" or $type == "datamatrix") {
        $size = DEFAULT_MODULE_SIZE;
    }
    if ($opts.height > 0.0) {
        $size = $opts.height;
    }
    def f as Field init Field{
        kind: "barcode",
        x: $x,
        y: $y,
        w: 0.0,
        h: $size,
        thickness: 0.0,
        barcodeType: $type,
        data: $d,
        checkDigit: $opts.checkDigit,
        errorLevel: $opts.errorLevel,
        hideText: $opts.hideText,
        rotation: 0,
        points: 0,
        bold: false,
        moduleWidth: $opts.moduleWidth,
        ratio: $opts.ratio
    };
    def out as Label init $label;
    $out.fields[] = $f;
    return $out;
}

/**
 * Place an image referenced by name, returning a new Label. The image must be
 * pre-stored on the printer (cab: the `images/` folder; ZPL: a stored graphic);
 * `name` is the stored name in that dialect's convention. Printed at native
 * size; a bitmap cannot be embedded in the job.
 * @param label {Label} the label to extend
 * @param x {float} the x origin in millimetres
 * @param y {float} the y origin in millimetres
 * @param name {string} the stored image name
 * @return {Label} a new Label with the image field added
 * @throws {Error} kind "label" for an origin outside 0..10000 mm or an empty name
 */
export func image(label as Label, x as float, y as float, name as string) as Label {
    checkOrigin($x, $y);
    if ($name == "") {
        fail("image name is empty");
    }
    def f as Field init Field{
        kind: "image",
        x: $x,
        y: $y,
        w: 0.0,
        h: 0.0,
        thickness: 0.0,
        barcodeType: "",
        data: $name,
        checkDigit: "",
        errorLevel: "",
        hideText: false,
        rotation: 0,
        points: 0,
        bold: false,
        moduleWidth: 0.0,
        ratio: 0.0
    };
    def out as Label init $label;
    $out.fields[] = $f;
    return $out;
}

/**
 * Place a rectangular box (outline), returning a new Label.
 * @param label {Label} the label to extend
 * @param x {float} the x origin in millimetres
 * @param y {float} the y origin in millimetres
 * @param w {float} the box width in millimetres
 * @param h {float} the box height in millimetres
 * @param thickness {float} the line thickness in millimetres
 * @return {Label} a new Label with the box added
 * @throws {Error} kind "label" for an origin outside 0..10000 mm or a size that is not positive
 */
export func box(
    label as Label,
    x as float,
    y as float,
    w as float,
    h as float,
    thickness as float) as Label {
    checkOrigin($x, $y);
    checkBoxSize($w, $h, $thickness);
    def f as Field init Field{
        kind: "box",
        x: $x,
        y: $y,
        w: $w,
        h: $h,
        thickness: $thickness,
        barcodeType: "",
        data: "",
        checkDigit: "",
        errorLevel: "",
        hideText: false,
        rotation: 0,
        points: 0,
        bold: false,
        moduleWidth: 0.0,
        ratio: 0.0
    };
    def out as Label init $label;
    $out.fields[] = $f;
    return $out;
}

/**
 * Set the number of copies to print, returning a new Label.
 * @param label {Label} the label to update
 * @param n {int} the number of copies, 1..99,999,999
 * @return {Label} a new Label with the quantity set
 * @throws {Error} kind "label" for a count outside 1..99,999,999
 */
export func quantity(label as Label, n as int) as Label {
    checkQuantity($n);
    def out as Label init $label;
    $out.quantity = $n;
    return $out;
}

# --- render (exported) ------------------------------------------------------

/**
 * Render a label to a dialect command string. Every field gets the builder's
 * checks again, so a field or quantity edited directly on the struct is refused
 * rather than written to the printer unchecked.
 * @param label {Label} the label to render
 * @param device {Device} the target dialect (and dpi for raster dialects)
 * @return {string} the printer command stream
 * @throws {Error} kind "label" for an unknown dialect, a quantity outside
 * 1..99,999,999, a label size outside 0.001..10000 mm, a field a
 * builder would refuse (set directly on the struct); for
 * ZPL a dpi outside 1..2400, a size out of the printer's range at the device's dpi, a barcode ratio
 * outside 2.0 to 3.0, a check digit other than mod10 on itf or mod43 on
 * code39, or an image name holding `^`, `~`, `,` or a control; for cab
 * a control character in a field, a `[` without `allowSpecialFields`, or a
 * `CabSetup` with a width but no height or pitch
 */
export func render(label as Label, device as Device) as string {
    checkQuantity($label.quantity);
    checkLabelSize($label.width, $label.height);
    for (def f in $label.fields) {
        checkField($f);
    }
    if ($device.dialect == "zpl") {
        return renderZpl($label, $device.dpi);
    }
    if ($device.dialect == "cab") {
        return renderCab($label, $device.cab);
    }
    throw Error{kind: "label", message: "label: unknown dialect: " + $device.dialect};
}

# --- dialect encoders (each in its own file, spliced in here) ---------------
#
# A new printer language is a new file plus a branch in `render` above, with no
# change to the build API. The included files declare no `use` of their own -
# they rely on this file's imports and structs.
include "label_zpl.inc.j";
include "label_cab.inc.j";

# --- emit (exported; needs the default binary via net) ----------------------

/**
 * Options for `send`.
 * @field timeoutMs {int} how long the connect and the write may each take, in
 * milliseconds; 0 is the default (30000), `math.MAX_INT` no deadline
 */
export def struct SendOptions {
    timeoutMs as int
};

# sendTimeout resolves SendOptions.timeoutMs: 0 is the default, a negative value
# is refused.
func sendTimeout(opts as SendOptions) {
    if ($opts.timeoutMs < 0) {
        fail("send timeoutMs must not be negative");
    }
    if ($opts.timeoutMs == 0) {
        return CONNECT_TIMEOUT_MS;
    }
    return $opts.timeoutMs;
}

/**
 * Send a rendered command stream to a printer's raw `:9100` port over TCP.
 * @param host {string} the printer host or IP
 * @param port {int} the raw print port (usually 9100)
 * @param rendered {string} the rendered command stream from `render`
 * @param opts? {SendOptions} the timeout; left out, 30 seconds
 * @throws {Error} on a network failure (a positioned `net` error); kind "timeout"
 * when the connect or the write takes too long; kind "label" for a negative timeout
 */
export func send(host as string, port as int, rendered as string, opts? as SendOptions) as null {
    def timeoutMs as int init sendTimeout($opts);
    def conn as net.Conn init net.connect(
        printerAddress($host, $port),
        net.ConnectOptions{timeoutMs: $timeoutMs});
    defer net.close($conn); # closed even when the write throws
    net.setWriteDeadline($conn, $timeoutMs); # bound the write
    net.writeBytes($conn, encoding.encode("utf-8", $rendered));
}

# printerAddress joins a host and port into the `host:port` form `net` dials. A
# bare IPv6 address (it holds a `:`) is bracketed, `[::1]:9100`; an already
# bracketed one is kept as given.
func printerAddress(host as string, port as int) {
    if (strings.contains($host, ":") and not strings.startsWith($host, "[")) {
        return "[{$host}]:{$port}";
    }
    return "{$host}:{$port}";
}
