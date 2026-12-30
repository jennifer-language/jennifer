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

# zplDots converts millimetres to dots and refuses a result outside lo..hi, the
# range the ZPL parameter `what` takes: written anyway, the printer would reject
# it or print another size.
func zplDots(what as string, mm as float, lo as int, hi as int, dpi as int) {
    def dots as int init mmToDots($mm, $dpi);
    if ($dots < $lo or $dots > $hi) {
        fail("{$what} {$mm} mm is {$dots} dots at {$dpi} dpi; zpl takes {$lo} to {$hi}");
    }
    return $dots;
}

# ZPL_MAX_DOTS is the largest size ^GB, ^A0 and the bar heights take.
def const ZPL_MAX_DOTS as int init 32000;

# ZPL_MAX_DPI is far above the 600 dpi of the finest print heads.
def const ZPL_MAX_DPI as int init 2400;

# QR_MAX_DOTS is ^BQ's largest magnification.
def const QR_MAX_DOTS as int init 10;

# ZPL_RATIO is the wide:narrow ratio of ITF and Code 39 when none is given.
def const ZPL_RATIO as float init 3.0;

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

# zplCode128 is Code 128 / GS1-128 field data. ^BC reads `>` and the character
# after it as a subset or function code (`>8` is FNC1), before and after ^FH, so
# a data `>` is written as its own code, `>0`.
func zplCode128(s as string) {
    return zplEscape(strings.replace($s, ">", ">0"));
}

# zplModule is a barcode's ^BY: the narrow-element (module) width in dots, default
# 2, and for the ratio-based codes the wide:narrow ratio in steps of 0.1. The
# ratio is always written for those, since ^BY keeps the last one it was given.
func zplModule(f as Field, dpi as int) {
    def mw as int init 2;
    if ($f.moduleWidth > 0.0) {
        $mw = zplDots("barcode moduleWidth", $f.moduleWidth, 1, 10, $dpi);
    }
    if ($f.barcodeType != "itf" and $f.barcodeType != "code39") {
        return "^BY{$mw}";
    }
    def ratio as float init ZPL_RATIO;
    if ($f.ratio > 0.0) {
        $ratio = $f.ratio;
    }
    if ($ratio < 2.0 or $ratio > 3.0) {
        fail("barcode ratio {$ratio}: zpl takes 2.0 to 3.0");
    }
    $ratio = math.round($ratio * 10.0) / 10;
    return "^BY{$mw},{$ratio}";
}

# zplCheckDigit is the check-digit flag of ^B2 and ^B3, which add Mod 10 to ITF
# and Mod 43 to Code 39. Another scheme would print other data than asked for.
func zplCheckDigit(f as Field) {
    if ($f.checkDigit == "") {
        return "N";
    }
    if (($f.barcodeType == "itf" and $f.checkDigit == "mod10") or
        ($f.barcodeType == "code39" and $f.checkDigit == "mod43")) {
        return "Y";
    }
    fail("zpl cannot add a " + $f.checkDigit + " check digit to " + $f.barcodeType);
}

# zplBarcode renders the barcode command body (after the ^FO origin). The field's
# `h` is the bar height for linear codes, or the module size for 2D codes.
# Options: `hideText` toggles the human-readable interpretation line, `checkDigit`
# turns on a symbology's native check digit (Code 39 / ITF; other codes carry it
# in the data), `errorLevel` sets the QR error-correction level.
func zplBarcode(f as Field, dpi as int) {
    def btype as string init $f.barcodeType;
    def data as string init $f.data;
    def hri as string init "Y";
    if ($f.hideText) {
        $hri = "N";
    }
    def chk as string init zplCheckDigit($f);
    # Every ^FD goes through ^FH and zplEscape, so no data, whatever its
    # symbology, can carry a ZPL metacharacter (^ ~ _) or a control into the
    # stream: the escaped hex runs are decoded by the printer.
    def esc as string init "^FH^FD" + zplEscape($data);
    if ($btype == "qr") {
        return zplQr($f, $dpi);
    }
    if ($btype == "datamatrix") {
        # ^BX: module height in dots, quality 200 = ECC200.
        def module as int init zplDots("barcode module size", $f.h, 1, ZPL_MAX_DOTS, $dpi);
        return "^BXN,{$module},200" + $esc + "^FS";
    }
    def hs as string init convert.toString(zplDots("barcode height", $f.h, 1, ZPL_MAX_DOTS, $dpi));
    def by as string init zplModule($f, $dpi);
    if ($btype == "code128") {
        return $by + "^BCN," + $hs + "," + $hri + ",N,N^FH^FD" + zplCode128($data) + "^FS";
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
    # gs1-128: ^BC mode D = UCC/EAN (GS1-128); parenthesised AI data is parsed.
    return $by + "^BCN," + $hs + "," + $hri + ",N,N,D^FH^FD" + zplCode128($data) + "^FS";
}

# zplQr renders a QR code (after the ^FO origin). The magnification is the module
# size in dots. The default module size stands for "1 mm, or the largest the
# printer has": at 300 dpi and above it is over ^BQ's limit.
func zplQr(f as Field, dpi as int) {
    # errorLevel goes raw into the ^FD data prefix; `barcode` has validated it as
    # L / M / Q / H, and "" means the default M.
    def lvl as string init "M";
    if (not ($f.errorLevel == "")) {
        $lvl = $f.errorLevel;
    }
    def mag as int init QR_MAX_DOTS;
    if ($f.h != DEFAULT_MODULE_SIZE or mmToDots($f.h, $dpi) < QR_MAX_DOTS) {
        $mag = zplDots("qr module size", $f.h, 1, QR_MAX_DOTS, $dpi);
    }
    return "^BQN,2,{$mag}^FH^FD" + $lvl + "A," + zplEscape($f.data) + "^FS";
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
        def mm as float init $f.h;
        if ($f.points > 0) {
            $mm = $f.points * 25.4 / 72.0;
        }
        def h as string init convert.toString(zplDots("text height", $mm, 1, ZPL_MAX_DOTS, $dpi));
        # `bold` has no effect: ^A0, the one scalable font every ZPL printer has,
        # is CG Triumvirate Bold Condensed (already bold), and ZPL has no standard
        # regular counterpart to switch between.
        return $origin + "^A0" + zplOrient($f.rotation) + "," + $h + "," + $h + "^FH^FD" +
            zplEscape($f.data) + "^FS";
    }
    if ($f.kind == "box") {
        def w as int init zplDots("box width", $f.w, 1, ZPL_MAX_DOTS, $dpi);
        def h as int init zplDots("box height", $f.h, 1, ZPL_MAX_DOTS, $dpi);
        def line as int init zplDots("box thickness", $f.thickness, 1, ZPL_MAX_DOTS, $dpi);
        return $origin + "^GB{$w},{$h},{$line}^FS";
    }
    if ($f.kind == "image") {
        # Recall a stored graphic by name at native size. The name goes raw into
        # ^XG, so one holding a ZPL metacharacter (^ ~), the parameter separator
        # `,` or a control is refused: it could inject a command or set the
        # magnification.
        if (regex.matches('[\x00-\x1f\x7f^~,]', $f.data)) {
            fail("zpl image name must not hold ^, ~, a comma or a control character: " + $f.data);
        }
        return $origin + "^XG" + $f.data + ",1,1^FS";
    }
    return $origin + zplBarcode($f, $dpi);
}

# renderZpl renders a whole label as a ZPL command stream.
func renderZpl(label as Label, dpi as int) {
    if ($dpi < 1 or $dpi > ZPL_MAX_DPI) {
        fail("zpl render needs a dpi of 1 to {ZPL_MAX_DPI}, got {$dpi}");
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
