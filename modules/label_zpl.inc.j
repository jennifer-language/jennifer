# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.27.0
#
# label_zpl.j - the ZPL (Zebra Programming Language) encoder for the `label`
# module. This file is spliced into label.j via `include` and is not a
# standalone module: it declares no `use` of its own and relies on label.j's
# imports (math / strings / convert) and its Field / Label structs.
#
# ZPL II reference: https://www.zebra.com (public ZPL II Programming Guide).

# mmToDots converts millimetres to printer dots at the given dpi (rounded).
func mmToDots(mm as float, dpi as int) {
    return math.round($mm * $dpi / 25.4);
}

# zplEscape hex-escapes the ZPL command characters (^ ~ _) and any non-printable
# or non-ASCII byte as `_XX`, to be used after a `^FH` field-hex indicator.
func zplEscape(s as string) {
    def raw as bytes init encoding.encode("utf-8", $s);
    def parts as list of string init [];
    def i as int init 0;
    while ($i < len($raw)) {
        def b as int init $raw[$i];
        if ($b == 94 or $b == 126 or $b == 95 or $b < 32 or $b > 126) {
            $parts[] = "_" + strings.upper(encoding.toText("hex", $raw[$i..$i + 1]));
        } else {
            $parts[] = convert.fromCodepoint($b);
        }
        $i = $i + 1;
    }
    return strings.join($parts, "");
}

# zplBarcode renders the barcode command body (after the ^FO origin). `h` is the
# bar height in dots for linear codes, or the module size in dots for 2D codes.
# Options: `hideText` toggles the human-readable interpretation line, `checkDigit`
# turns on a symbology's native check digit (Code 39 / ITF; other codes carry it
# in the data), `errorLevel` sets the QR error-correction level.
func zplBarcode(f as Field, h as int, dpi as int) {
    def hs as string init convert.toString($h);
    def btype as string init $f.barcodeType;
    def data as string init $f.data;
    def hri as string init "Y";
    if ($f.hideText) {
        $hri = "N";
    }
    def chk as string init "N";
    if (not ($f.checkDigit == "")) {
        $chk = "Y";
    }
    # ^BY sets the narrow-element (module) width in dots; default 2. ZPL takes
    # 1 to 10, so a moduleWidth rounding outside that at this dpi is refused, not
    # sent as a ^BY the printer would reject or misread.
    def by as string init "^BY2";
    if ($f.moduleWidth > 0.0) {
        def mw as int init mmToDots($f.moduleWidth, $dpi);
        if ($mw < 1 or $mw > 10) {
            fail("barcode moduleWidth {$f.moduleWidth} mm is {$mw} dots at {$dpi} dpi; " +
                "zpl takes 1 to 10");
        }
        $by = "^BY{$mw}";
    }
    # Every ^FD goes through ^FH and zplEscape, so no data, whatever its
    # symbology, can carry a ZPL metacharacter (^ ~ _) or a control into the
    # stream: the escaped hex runs are decoded by the printer.
    def esc as string init "^FH^FD" + zplEscape($data);
    if ($btype == "code128") {
        return $by + "^BCN," + $hs + "," + $hri + ",N,N" + $esc + "^FS";
    }
    if ($btype == "ean13") {
        return $by + "^BEN," + $hs + "," + $hri + ",N" + $esc + "^FS";
    }
    if ($btype == "ean8") {
        return $by + "^B8N," + $hs + "," + $hri + ",N" + $esc + "^FS";
    }
    if ($btype == "itf") {
        return $by + "^B2N," + $hs + "," + $hri + ",N," + $chk + $esc + "^FS";
    }
    if ($btype == "code39") {
        return $by + "^B3N," + $chk + "," + $hs + "," + $hri + ",N" + $esc + "^FS";
    }
    if ($btype == "gs1-128") {
        # ^BC mode D = UCC/EAN (GS1-128); parenthesised AI data is parsed.
        return $by + "^BCN," + $hs + "," + $hri + ",N,N,D" + $esc + "^FS";
    }
    if ($btype == "datamatrix") {
        # ^BX: module height in dots, quality 200 = ECC200.
        return "^BXN," + $hs + ",200" + $esc + "^FS";
    }
    # errorLevel goes raw into the ^FD data prefix; `barcode` has validated it as
    # L / M / Q / H, and "" means the default M.
    def lvl as string init "M";
    if (not ($f.errorLevel == "")) {
        $lvl = $f.errorLevel;
    }
    # QR magnification (1..10) comes from the module size in dots (`h`), so the
    # symbol honours BarcodeOptions.height / DPI instead of a hard-coded 5.
    def mag as int init $h;
    if ($mag < 1) {
        $mag = 1;
    }
    if ($mag > 10) {
        $mag = 10;
    }
    return "^BQN,2,{$mag}^FH^FD" + $lvl + "A," + zplEscape($data) + "^FS";
}

# zplOrient maps a rotation in degrees to a ZPL field orientation letter. The
# API contract (and the cab dialect) rotate counter-clockwise, so 90 -> B
# (bottom-up) and 270 -> R (rotated); ZPL's own letters read clockwise.
func zplOrient(rotation as int) {
    if ($rotation == 90) {
        return "B";
    }
    if ($rotation == 180) {
        return "I";
    }
    if ($rotation == 270) {
        return "R";
    }
    return "N";
}

# zplField renders one field as a ZPL command sequence.
func zplField(f as Field, dpi as int) {
    def origin as string init "^FO" + convert.toString(mmToDots($f.x, $dpi)) + "," +
        convert.toString(mmToDots($f.y, $dpi));
    if ($f.kind == "text") {
        # A point size (1/72 inch) wins over a millimetre height when set.
        def dots as int init mmToDots($f.h, $dpi);
        if ($f.points > 0) {
            $dots = math.round(convert.toFloat($f.points) * convert.toFloat($dpi) / 72.0);
        }
        def h as string init convert.toString($dots);
        # `bold` has no effect: ^A0, the one scalable font every ZPL printer has,
        # is CG Triumvirate Bold Condensed (already bold), and ZPL has no standard
        # regular counterpart to switch between.
        return $origin + "^A0" + zplOrient($f.rotation) + "," + $h + "," + $h + "^FH^FD" +
            zplEscape($f.data) + "^FS";
    }
    if ($f.kind == "box") {
        return $origin + "^GB" + convert.toString(mmToDots($f.w, $dpi)) + "," +
            convert.toString(mmToDots($f.h, $dpi)) + "," +
            convert.toString(mmToDots($f.thickness, $dpi)) + "^FS";
    }
    if ($f.kind == "image") {
        # Recall a stored graphic by name at native size. The name goes raw into
        # ^XG, so strip ZPL metacharacters (^ ~), CR/LF and the parameter
        # separator `,`: a crafted name could otherwise inject a command or set
        # the magnification.
        def nm as string init strings.replace($f.data, "^", "");
        $nm = strings.replace($nm, "~", "");
        $nm = strings.replace($nm, ",", "");
        $nm = strings.replace($nm, "\r", "");
        $nm = strings.replace($nm, "\n", "");
        return $origin + "^XG" + $nm + ",1,1^FS";
    }
    return $origin + zplBarcode($f, mmToDots($f.h, $dpi), $dpi);
}

# renderZpl renders a whole label as a ZPL command stream.
func renderZpl(label as Label, dpi as int) {
    if ($dpi <= 0) {
        throw Error{kind: "label", message: "label: zpl render needs a positive dpi"};
    }
    # Each field's ZPL is appended and the stream joined once, so a label with
    # many fields stays linear instead of re-copying the growing command string.
    # ^CI28 selects UTF-8, so the `_XX` hex runs zplEscape writes for non-ASCII
    # text decode as the UTF-8 bytes they are (the default code page is not UTF-8).
    # ^PW (print width) and ^LL (label length) come from the label size, so the
    # job does not depend on the media setup stored in the printer.
    def pw as int init mmToDots($label.width, $dpi);
    def ll as int init mmToDots($label.height, $dpi);
    def parts as list of string init ["^XA\n^CI28\n^PW{$pw}\n^LL{$ll}\n"];
    for (def f in $label.fields) {
        $parts[] = zplField($f, $dpi) + "\n";
    }
    # `render` has checked the quantity is within ^PQ's 1..99,999,999.
    return strings.join($parts, "") + "^PQ{$label.quantity}\n^XZ\n";
}
