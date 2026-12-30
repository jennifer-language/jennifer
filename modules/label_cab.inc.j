# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.25.0
#
# label_cab.j - the cab JScript encoder for the `label` module. This file is
# spliced into label.j via `include` and is not a standalone module: it declares
# no `use` of its own and relies on label.j's imports (math / strings / convert) and
# its Field / Label / CabSetup structs.
#
# cab JScript references (keep for extending cab support - QR/DataMatrix options,
# fonts, the S sensor type and gap, heat/speed, applicator, etc.):
#   Introduction:      https://www.cab.de/media/pushfile.cfm?file=3962
#   Programming manual: https://www.cab.de/media/pushfile.cfm?file=3047
#
# Grammar used here, from the cab JScript Programming Manual (edition 05/2025).
# The encoder emits the manual's canonical forms (full barcode names, not the
# deprecated one-letter short codes). All values millimetres; no spaces between
# comma-separated parameters; no space after the final `;`; one line per command
# (LF):
#   m m                              measurement in millimetres
#   J {name}                         job start (clear the image buffer); optional name
#   H heat,speed{,mode}              heat/contrast, print speed, trailing mode tokens
#   O orientation                    label orientation (e.g. R = reversed)
#   S {ptype;}xo,yo,ho,dy,wd{,dx}{,col}  label size: sensor type, x/y offset, label
#                                    height, pitch (height+gap), width, and - for
#                                    multi-up dies - the column pitch + column count
#   T x,y,r,font,size;text           text (r = rotation; font 3 = Swiss 721, 5 = Bold,
#                                    596 = Monospace; size = "ptN" or mm)
#   B x,y,r,type,size;data           barcode (UPPERCASE type = human-readable line,
#                                    lowercase = suppressed)
#   G x,y,r;R:w,h,hD,vD              rectangle (hD/vD = horizontal/vertical line thickness)
#   A quantity                       print n copies
# Barcode `size` by type: code128 / EAN-13 / EAN-8 = height,ne; 2 of 5 Interleaved
# = height,ne,ratio; QR = moduleSize (all mm; ne = narrow element). The J/H/O/S
# print-setup lines come from a `label.CabSetup`; the H/O lines are cab-only (no
# ZPL equivalent).

def const BARCODE_NARROW as float init 0.3; # narrow-element width (mm)
def const ITF_RATIO as int init 3; # wide:narrow ratio for ratio-oriented linear codes

# cabNumber writes a millimetre value or ratio with at most three decimals:
# JScript takes no exponent notation, which a very small float prints in.
func cabNumber(v as float) as string {
    return convert.toString(math.round($v * 1000.0) / 1000);
}

# cabBarcodeType maps a portable type to a cab symbology name (uppercase, so the
# human-readable line is printed for the linear codes).
func cabBarcodeType(btype as string) {
    if ($btype == "code128") {
        return "CODE128";
    }
    if ($btype == "ean13") {
        return "EAN13";
    }
    if ($btype == "ean8") {
        return "EAN8";
    }
    if ($btype == "itf") {
        return "2OF5INTERLEAVED";
    }
    if ($btype == "code39") {
        return "CODE39";
    }
    if ($btype == "gs1-128") {
        # cab's JScript command token for GS1-128 / UCC-128 is "EAN128".
        return "EAN128";
    }
    if ($btype == "datamatrix") {
        return "DATAMATRIX";
    }
    return "QRCODE";
}

# cabText is a value on a command line. CR and LF become a space: either would end
# the line and let the value inject a following command. Any other control is
# refused, ESC above all, which starts an immediate printer command.
func cabText(s as string) {
    def out as string init regex.replace('[\r\n]', $s, " ");
    cabRefuseControls($out);
    return $out;
}

# cabRefuseControls refuses a value holding a control character.
func cabRefuseControls(s as string) {
    if (regex.matches('[\x00-\x1f\x7f]', $s)) {
        fail("a control character in a cab field: " + regex.replace('[\x00-\x1f\x7f]', $s, "?"));
    }
}

# cabData checks a field's content. A `[` opens a special field the printer
# replaces (`[DATE]`, a counter, an input prompt), so it is refused unless
# the setup allows it.
func cabData(s as string, setup as CabSetup) {
    if (strings.contains($s, "[") and not $setup.allowSpecialFields) {
        fail("`[` starts a cab special field; set CabSetup.allowSpecialFields to use them: " + $s);
    }
    return $s;
}

# cabBarcodeName builds the cab type token with its options: lowercase suppresses
# the human-readable line, `+MODxx` appends a check digit, `+ELx` sets a 2D error
# level.
func cabBarcodeName(f as Field) {
    def name as string init cabBarcodeType($f.barcodeType);
    if ($f.hideText) {
        $name = strings.lower($name);
    }
    if (not ($f.checkDigit == "")) {
        $name = $name + "+" + strings.upper($f.checkDigit);
    }
    if (not ($f.errorLevel == "")) {
        $name = $name + "+EL" + $f.errorLevel;
    }
    return $name;
}

# cabBarcode renders the barcode `B` command for one field. A 2D code (QR /
# DataMatrix) takes a single module-size value (carried in `h`); the linear codes
# take height,ne, and the ratio-oriented ones (2 of 5, Code 39) also a ratio. A
# line break in the data is refused, not flattened: the symbol would hold other
# data than asked for.
func cabBarcode(f as Field, setup as CabSetup) {
    def data as string init cabData($f.data, $setup);
    cabRefuseControls($data);
    def head as string init "B " + cabNumber($f.x) + "," + cabNumber($f.y) + ",0," +
        cabBarcodeName($f);
    if ($f.barcodeType == "qr" or $f.barcodeType == "datamatrix") {
        return $head + "," + cabNumber($f.h) + ";" + $data;
    }
    def ne as float init BARCODE_NARROW;
    if ($f.moduleWidth > 0.0) {
        $ne = $f.moduleWidth;
    }
    def size as string init "," + cabNumber($f.h) + "," + cabNumber($ne);
    if ($f.barcodeType == "itf" or $f.barcodeType == "code39") {
        def ratioStr as string init convert.toString(ITF_RATIO);
        if ($f.ratio > 0.0) {
            $ratioStr = cabNumber($f.ratio);
        }
        $size = $size + "," + $ratioStr;
    }
    return $head + $size + ";" + $data;
}

# cabField renders one field as a cab JScript command.
func cabField(f as Field, setup as CabSetup) {
    def x as string init cabNumber($f.x);
    def y as string init cabNumber($f.y);
    if ($f.kind == "text") {
        # font 3 = Swiss 721, 5 = Swiss 721 Bold; a point size is written "ptN",
        # otherwise the size is a millimetre height.
        def font as string init "3";
        if ($f.bold) {
            $font = "5";
        }
        def size as string init cabNumber($f.h);
        if ($f.points > 0) {
            $size = "pt{$f.points}";
        }
        return "T {$x},{$y},{$f.rotation},{$font},{$size};" + cabText(cabData($f.data, $setup));
    }
    if ($f.kind == "box") {
        def line as string init cabNumber($f.thickness);
        return "G {$x},{$y},0;R:" + cabNumber($f.w) + "," + cabNumber($f.h) + "," + $line + "," +
            $line;
    }
    if ($f.kind == "image") {
        # Autoload a stored image (mag 1,1) from the printer's images/ folder.
        return "I " + $x + "," + $y + ",0,1,1,a;" + cabText(cabData($f.data, $setup));
    }
    return cabBarcode($f, $setup);
}

# checkCabGeometry refuses an `S` line the printer cannot use: with a width set,
# the height and pitch are written as given, so they must be set too, and a
# multi-up die needs its column pitch.
func checkCabGeometry(setup as CabSetup) {
    if ($setup.width < 0.0) {
        fail("CabSetup.width must not be negative");
    }
    if ($setup.width == 0.0) {
        return;
    }
    if ($setup.height <= 0.0 or $setup.pitch <= 0.0) {
        fail("CabSetup with a width needs a positive height and pitch");
    }
    if ($setup.columns > 1 and $setup.columnPitch <= 0.0) {
        fail("CabSetup with several columns needs a positive columnPitch");
    }
    if ($setup.columns > 1) {
        checkSize("CabSetup.columnPitch", $setup.columnPitch);
    }
    checkSize("CabSetup.width", $setup.width);
    checkSize("CabSetup.height", $setup.height);
    checkSize("CabSetup.pitch", $setup.pitch);
    for (def offset in [$setup.xOffset, $setup.yOffset]) {
        if ($offset < -MAX_MM or $offset > MAX_MM) {
            fail("a CabSetup offset must be at most {MAX_MM} mm either way, got {$offset}");
        }
    }
}

# renderCab renders a whole label as a cab JScript job. `setup` carries the
# cab-only print-setup (job name, heat/speed, orientation, sensor, S geometry); a
# zero-value setup emits a bare `J`, no `H`/`O`, and an `S` line derived from the
# label size with gap 0 (dy = height - adjust the geometry if your media has a
# gap between labels).
func renderCab(label as Label, setup as CabSetup) {
    checkCabGeometry($setup);
    def out as string init "m m\nJ";
    if (not ($setup.jobName == "")) {
        $out = $out + " " + cabText($setup.jobName);
    }
    $out = $out + "\n";
    # H (heat/speed): emitted only when something is set.
    if (not ($setup.mode == "") or not ($setup.heat == 0) or not ($setup.speed == 0)) {
        $out = $out + "H {$setup.heat},{$setup.speed}";
        if (not ($setup.mode == "")) {
            $out = $out + "," + cabText($setup.mode);
        }
        $out = $out + "\n";
    }
    # O (orientation): emitted only when set.
    if (not ($setup.orientation == "")) {
        $out = $out + "O " + cabText($setup.orientation) + "\n";
    }
    # S (label geometry): an explicit width means "use these dimensions"; width 0
    # derives a single-up, gap-0 geometry from the label size. The optional column
    # pitch + count are emitted only for a multi-up die (columns > 1).
    $out = $out + "S ";
    if (not ($setup.sensor == "")) {
        $out = $out + cabText($setup.sensor) + ";";
    }
    if ($setup.width == 0.0) {
        def h as string init cabNumber($label.height);
        $out = $out + "0,0," + $h + "," + $h + "," + cabNumber($label.width);
    } else {
        $out = $out + cabNumber($setup.xOffset) + "," + cabNumber($setup.yOffset) + "," +
            cabNumber($setup.height) + "," + cabNumber($setup.pitch) + "," +
            cabNumber($setup.width);
        if ($setup.columns > 1) {
            $out = $out + "," + cabNumber($setup.columnPitch) + ",{$setup.columns}";
        }
    }
    $out = $out + "\n";
    def parts as list of string init [$out];
    for (def f in $label.fields) {
        $parts[] = cabField($f, $setup) + "\n";
    }
    # `render` has checked the quantity is within 1..99,999,999.
    $parts[] = "A {$label.quantity}\n";
    return strings.join($parts, "");
}
