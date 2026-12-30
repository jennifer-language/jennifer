# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# label_test.j - white-box tests for label.j. Run with:
#
#     jennifer test modules/label_test.j
#
# The overlay splices label.j (and its included label_zpl.inc.j / label_cab.inc.j) in
# front of this file, so the tests reach the private helpers (mmToDots,
# zplEscape, cabField) by bare identifier. The networked `send` (:9100 raw port)
# is covered against an in-process fake printer in the Go suite (TestLabelSend).
use testing;

# noopts returns a zero-value BarcodeOptions (the "no options" default).
func noopts() {
    def o as BarcodeOptions;
    return $o;
}

# sampleLabel builds one label used by both dialect render tests.
func sampleLabel() {
    def l as Label init new(50.0, 30.0);
    $l = textAt(
        $l,
        "HELLO",
        5.0,
        5.0,
        TextOptions{height: 4.0, points: 0, rotation: 0, bold: false});
    $l = box($l, 2.0, 2.0, 46.0, 26.0, 0.5);
    $l = barcodeAt($l, "code128", "12345678", 5.0, 20.0);
    $l = quantity($l, 2);
    return $l;
}

func testMmToDots() {
    testing.assertEqual(mmToDots(10.0, 203), 80);
    testing.assertEqual(mmToDots(25.4, 203), 203);
    testing.assertEqual(mmToDots(25.4, 300), 300);
}

func testZplEscape() {
    testing.assertEqual(zplEscape("HELLO"), "HELLO");
    testing.assertEqual(zplEscape("a^b~c_d"), "a_5Eb_7Ec_5Fd");
}

func testRenderZpl() {
    def want as string init "^XA\n^CI28\n^PW400\n^LL240\n^FO40,40^A0N,32,32^FH^FDHELLO^FS\n" +
        "^FO16,16^GB368,208,4^FS\n^FO40,160^BY2^BCN,120,Y,N,N^FH^FD12345678^FS\n^PQ2\n^XZ\n";
    testing.assertEqual(render(sampleLabel(), zpl(203)), $want);
}

func testRenderCab() {
    def want as string init "m m\nJ\nS 0,0,30.0,30.0,50.0\nT 5.0,5.0,0,3,4.0;HELLO\n" +
        "G 2.0,2.0,0;R:46.0,26.0,0.5,0.5\nB 5.0,20.0,0,CODE128,15.0,0.3;12345678\nA 2\n";
    testing.assertEqual(render(sampleLabel(), cab()), $want);
}

func testRenderCabItf() {
    def l as Label init barcodeAt(new(40.0, 20.0), "itf", "1234567890123", 5.0, 5.0);
    def want as string init "m m\nJ\nS 0,0,20.0,20.0,40.0\nB 5.0,5.0,0,2OF5INTERLEAVED,15.0,0.3," +
        "3;01234567890123\nA 1\n";
    testing.assertEqual(render($l, cab()), $want);
}

func testItfPadsOddLength() {
    def l as Label init barcodeAt(new(30.0, 20.0), "itf", "123", 0.0, 0.0);
    testing.assertEqual($l.fields[0].data, "0123");
}

func testItfKeepsEvenLength() {
    def l as Label init barcodeAt(new(30.0, 20.0), "itf", "1234", 0.0, 0.0);
    testing.assertEqual($l.fields[0].data, "1234");
}

# A numeric symbology (EAN) rejects non-digit data at the boundary, so ZPL / CAB
# metacharacters can never reach the raw ^FD / `;` field (printer-command injection).
func testEanRejectsNonNumeric() {
    def threw as bool init false;
    def kind as string init "";
    try {
        barcodeAt(new(40.0, 20.0), "ean13", "12^XA0000", 0.0, 0.0);
    } catch (e) {
        $threw = true;
        $kind = $e.kind;
    }
    testing.assertTrue($threw);
    testing.assertEqual($kind, "label");
}

# A newline in text is flattened in the cab output, so it cannot
# terminate the command line and inject a following command.
func testCabFlattensNewlineInData() {
    def l as Label init textAt(new(40.0, 20.0), "AB\nCD", 5.0, 5.0, plainMm(3.0));
    def out as string init render($l, cab());
    testing.assertTrue(strings.contains($out, "AB CD"));
    testing.assertFalse(strings.contains($out, "AB\nCD"));
}

func testCabExtraBarcodes() {
    def a as Label init barcodeAt(new(50.0, 20.0), "code39", "ABC123", 5.0, 5.0);
    testing.assertEqual(
        render($a, cab()),
        "m m\nJ\nS 0,0,20.0,20.0,50.0\nB 5.0,5.0,0,CODE39,15.0,0.3,3;ABC123\nA 1\n");
    def b as Label init barcodeAt(new(80.0, 30.0), "gs1-128", "(00)300653005555555552", 5.0, 5.0);
    testing.assertEqual(
        render($b, cab()),
        "m m\nJ\nS 0,0,30.0,30.0,80.0\nB 5.0,5.0,0,EAN128,15.0,0.3;(00)300653005555555552\nA 1\n");
    def c as Label init barcodeAt(new(30.0, 30.0), "datamatrix", "HELLO", 5.0, 5.0);
    testing.assertEqual(
        render($c, cab()),
        "m m\nJ\nS 0,0,30.0,30.0,30.0\nB 5.0,5.0,0,DATAMATRIX,1.0;HELLO\nA 1\n");
}

func testZplExtraBarcodes() {
    def a as Label init barcodeAt(new(50.0, 20.0), "code39", "ABC123", 5.0, 5.0);
    testing.assertEqual(
        render($a, zpl(203)),
        "^XA\n^CI28\n^PW400\n^LL160\n^FO40,40^BY2,3.0^B3N,N,120,Y,N^FH^FDABC123^FS\n^PQ1\n^XZ\n");
    def b as Label init barcodeAt(new(80.0, 30.0), "gs1-128", "(00)300653005555555552", 5.0, 5.0);
    testing.assertEqual(
        render($b, zpl(203)),
        "^XA\n^CI28\n^PW639\n^LL240\n^FO40,40^BY2^BCN,120,Y,N,N," +
            "D^FH^FD(00)300653005555555552^FS\n^PQ1\n^XZ\n");
    def c as Label init barcodeAt(new(30.0, 30.0), "datamatrix", "HELLO", 5.0, 5.0);
    testing.assertEqual(
        render($c, zpl(203)),
        "^XA\n^CI28\n^PW240\n^LL240\n^FO40,40^BXN,8,200^FH^FDHELLO^FS\n^PQ1\n^XZ\n");
}

func testImageBothDialects() {
    def l as Label init image(new(40.0, 40.0), 10.0, 10.0, "LOGO");
    testing.assertEqual(
        render($l, cab()),
        "m m\nJ\nS 0,0,40.0,40.0,40.0\nI 10.0,10.0,0,1,1,a;LOGO\nA 1\n");
    testing.assertEqual(
        render($l, zpl(203)),
        "^XA\n^CI28\n^PW320\n^LL320\n^FO80,80^XGLOGO,1,1^FS\n^PQ1\n^XZ\n");
}

func testBarcodeOptionsCab() {
    # hideText -> lowercase symbology name (suppress the human-readable line).
    def a as BarcodeOptions;
    $a.hideText = true;
    def la as Label init barcodeAt(new(50.0, 20.0), "code128", "12345", 5.0, 5.0, $a);
    testing.assertEqual(
        render($la, cab()),
        "m m\nJ\nS 0,0,20.0,20.0,50.0\nB 5.0,5.0,0,code128,15.0,0.3;12345\nA 1\n");
    # checkDigit -> +MOD10.
    def b as BarcodeOptions;
    $b.checkDigit = "mod10";
    def lb as Label init barcodeAt(
        new(80.0, 30.0),
        "gs1-128",
        "(00)30065300555555555",
        5.0,
        5.0,
        $b);
    testing.assertEqual(
        render($lb, cab()),
        "m m\nJ\nS 0,0,30.0,30.0,80.0\nB 5.0,5.0,0,EAN128+MOD10,15.0,0.3;" +
            "(00)30065300555555555\nA 1\n");
    # errorLevel + explicit height override.
    def c as BarcodeOptions;
    $c.errorLevel = "H";
    $c.height = 2.0;
    def lc as Label init barcodeAt(new(30.0, 30.0), "qr", "hello", 5.0, 5.0, $c);
    testing.assertEqual(
        render($lc, cab()),
        "m m\nJ\nS 0,0,30.0,30.0,30.0\nB 5.0,5.0,0,QRCODE+ELH,2.0;hello\nA 1\n");
}

func testBarcodeOptionsZpl() {
    # hideText -> interpretation line N.
    def a as BarcodeOptions;
    $a.hideText = true;
    def la as Label init barcodeAt(new(50.0, 20.0), "code128", "12345", 5.0, 5.0, $a);
    testing.assertEqual(
        render($la, zpl(203)),
        "^XA\n^CI28\n^PW400\n^LL160\n^FO40,40^BY2^BCN,120,N,N,N^FH^FD12345^FS\n^PQ1\n^XZ\n");
    # checkDigit -> ITF native check digit Y.
    def b as BarcodeOptions;
    $b.checkDigit = "mod10";
    def lb as Label init barcodeAt(new(40.0, 20.0), "itf", "123456", 5.0, 5.0, $b);
    testing.assertEqual(
        render($lb, zpl(203)),
        "^XA\n^CI28\n^PW320\n^LL160\n^FO40,40^BY2,3.0^B2N,120,Y,N,Y^FH^FD0123456^FS\n^PQ1\n^XZ\n");
    # QR error level -> ^FD prefix.
    def c as BarcodeOptions;
    $c.errorLevel = "H";
    def lc as Label init barcodeAt(new(30.0, 30.0), "qr", "hello", 5.0, 5.0, $c);
    testing.assertEqual(
        render($lc, zpl(203)),
        "^XA\n^CI28\n^PW240\n^LL240\n^FO40,40^BQN,2,8^FH^FDHA,hello^FS\n^PQ1\n^XZ\n");
}

func badItf() {
    barcodeAt(new(10.0, 10.0), "itf", "12a4", 0.0, 0.0);
}

func badBarcodeType() {
    barcodeAt(new(10.0, 10.0), "pdf417", "x", 0.0, 0.0);
}

func badDialect() {
    def dev as Device;
    $dev.dialect = "xyz";
    $dev.dpi = 203;
    render(new(10.0, 10.0), $dev);
}

func testInvalidInputsThrow() {
    testing.assertThrows("badItf", "label");
    testing.assertThrows("badBarcodeType", "label");
    testing.assertThrows("badDialect", "label");
}

func testEanEightCab() {
    # hideText -> lowercase; explicit height and narrow-element width.
    def o as BarcodeOptions;
    $o.hideText = true;
    $o.height = 6.0;
    $o.moduleWidth = 0.2;
    def l as Label init barcodeAt(new(20.0, 15.0), "ean8", "93125192", 3.7, 2.0, $o);
    testing.assertEqual(
        render($l, cab()),
        "m m\nJ\nS 0,0,15.0,15.0,20.0\nB 3.7,2.0,0,ean8,6.0,0.2;93125192\nA 1\n");
}

func testEanEightZpl() {
    def o as BarcodeOptions;
    $o.height = 6.0;
    def l as Label init barcodeAt(new(20.0, 15.0), "ean8", "93125192", 3.7, 2.0, $o);
    testing.assertEqual(
        render($l, zpl(203)),
        "^XA\n^CI28\n^PW160\n^LL120\n^FO30,16^BY2^B8N,48,Y,N^FH^FD93125192^FS\n^PQ1\n^XZ\n");
}

func testTextRotationBoldPointsCab() {
    def o as TextOptions;
    $o.rotation = 90;
    $o.bold = true;
    $o.points = 8;
    def l as Label init textAt(new(20.0, 15.0), "06", 2.2, 4.0, $o);
    testing.assertEqual(
        render($l, cab()),
        "m m\nJ\nS 0,0,15.0,15.0,20.0\nT 2.2,4.0,90,5,pt8;06\nA 1\n");
}

func testTextRotationZpl() {
    def o as TextOptions;
    $o.rotation = 90;
    $o.points = 8;
    def l as Label init textAt(new(20.0, 15.0), "06", 2.2, 4.0, $o);
    # 8 pt at 203 dpi = round(8 * 203 / 72) = 23 dots.
    testing.assertEqual(
        render($l, zpl(203)),
        "^XA\n^CI28\n^PW160\n^LL120\n^FO18,32^A0B,23,23^FH^FD06^FS\n^PQ1\n^XZ\n");
}

# ZPL sets the print width (^PW) and label length (^LL) from the label size in
# dots at the target dpi: 100 x 50 mm at 300 dpi is 1181 x 591 dots.
func testZplLabelSize() {
    def l as Label init new(100.0, 50.0);
    def out as string init render($l, zpl(300));
    testing.assertEqual($out, "^XA\n^CI28\n^PW1181\n^LL591\n^PQ1\n^XZ\n");
}

# ZPL ignores bold: ^A0 is a bold face already, so the output is unchanged.
func testZplIgnoresBold() {
    def o as TextOptions;
    $o.height = 3.0;
    def plain as Label init textAt(new(20.0, 15.0), "X", 2.0, 2.0, $o);
    $o.bold = true;
    def bold as Label init textAt(new(20.0, 15.0), "X", 2.0, 2.0, $o);
    testing.assertEqual(render($bold, zpl(203)), render($plain, zpl(203)));
}

func testCabSetupPreamble() {
    # A 4-up die (columns > 1 -> the column pitch + count are appended).
    def s as CabSetup;
    $s.jobName = "Barcode1";
    $s.heat = 100;
    $s.speed = 5;
    $s.mode = "T,R0";
    $s.orientation = "R";
    $s.sensor = "l1";
    $s.height = 12.0;
    $s.pitch = 15.0;
    $s.width = 17.0;
    $s.columnPitch = 20.0;
    $s.columns = 4;
    def l as Label init textAt(new(20.0, 15.0), "U260322", 2.2, 10.0, plainPt(8));
    testing.assertEqual(
        render($l, cab($s)),
        "m m\nJ Barcode1\nH 100,5,T,R0\nO R\nS l1;0.0,0.0,12.0,15.0,17.0,20.0,4\n" +
            "T 2.2,10.0,0,5,pt8;U260322\nA 1\n");
}

# CabSetup made without fields is cab()'s default.
func testCabSetupOptional() {
    def none as CabSetup;
    testing.assertEqual(cab($none), cab());
    def s as CabSetup;
    $s.jobName = "J1";
    testing.assertEqual(cab($s).cab.jobName, "J1");
}

func testItfRatioOption() {
    # an explicit ratio + narrow width overrides the ITF defaults (ne 0.3, ratio 3).
    def o as BarcodeOptions;
    $o.hideText = true;
    $o.height = 6.0;
    $o.moduleWidth = 0.2;
    $o.ratio = 2.0;
    def l as Label init barcodeAt(new(20.0, 15.0), "itf", "8864441113", 2.0, 3.1, $o);
    testing.assertEqual(
        render($l, cab()),
        "m m\nJ\nS 0,0,15.0,15.0,20.0\nB 2.0,3.1,0,2of5interleaved,6.0,0.2,2.0;8864441113\nA 1\n");
}

func testCabSizeSingleUp() {
    # width set but columns <= 1 -> a single-up geometry, no column pitch/count.
    def s as CabSetup;
    $s.sensor = "l1";
    $s.height = 12.0;
    $s.pitch = 15.0;
    $s.width = 17.0;
    def l as Label init textAt(new(20.0, 15.0), "X", 2.0, 2.0, plainMm(3.0));
    testing.assertEqual(
        render($l, cab($s)),
        "m m\nJ\nS l1;0.0,0.0,12.0,15.0,17.0\nT 2.0,2.0,0,3,3.0;X\nA 1\n");
}

# plainPt returns a bold, point-sized, unrotated TextOptions (used by the cab
# preamble test).
func plainPt(pt as int) {
    def o as TextOptions;
    $o.points = $pt;
    $o.bold = true;
    return $o;
}

func testDefaultCabUnchanged() {
    # A zero-value CabSetup still emits the bare J / derived S (no H / O).
    def l as Label init textAt(new(50.0, 30.0), "HI", 5.0, 5.0, plainMm(4.0));
    testing.assertEqual(
        render($l, cab()),
        "m m\nJ\nS 0,0,30.0,30.0,50.0\nT 5.0,5.0,0,3,4.0;HI\nA 1\n");
}

# plainMm returns a plain millimetre-height TextOptions.
func plainMm(h as float) {
    def o as TextOptions;
    $o.height = $h;
    return $o;
}

# An image name cannot add ^XG parameters or commands, and is never altered: a
# name with a character ^XG cannot carry is refused.
func testZplImageNameRefused() {
    for (def name in ["R:LOGO.GRF,9,9", "^", "a~b", "a\nb"]) {
        testing.assertThrowsArgs("renderWith", [image(new(50.0, 30.0), 1.0, 1.0, $name)], "label");
    }
    def l as Label init image(new(50.0, 30.0), 1.0, 1.0, "R:LOGO.GRF");
    testing.assertContains(render($l, zpl(203)), "^XGR:LOGO.GRF,1,1^FS");
}

# ZPL output selects UTF-8 (^CI28) right after ^XA, so the hex-escaped UTF-8
# bytes of non-ASCII text print as the characters they encode.
func testZplSelectsUtf8() {
    def l as Label init textAt(new(20.0, 10.0), "Grüße", 1.0, 1.0, plainMm(3.0));
    testing.assertEqual(
        render($l, zpl(203)),
        "^XA\n^CI28\n^PW160\n^LL80\n^FO8,8^A0N,24,24^FH^FDGr_C3_BC_C3_9Fe^FS\n^PQ1\n^XZ\n");
}

# Builders that must throw kind "label" (see testInvalidBuildInputsThrow).
func badNegativeSize() {
    new(-50.0, 30.0);
}

func badZeroSize() {
    new(50.0, 0.0);
}

func badEanLength() {
    barcodeAt(new(40.0, 20.0), "ean13", "12345", 0.0, 0.0);
}

func badEanCheck() {
    barcodeAt(new(40.0, 20.0), "ean13", "4006381333932", 0.0, 0.0);
}

func badEan8Length() {
    barcodeAt(new(40.0, 20.0), "ean8", "123456789", 0.0, 0.0);
}

func badCode39Star() {
    barcodeAt(new(40.0, 20.0), "code39", "AB*CD", 0.0, 0.0);
}

func badCode39Lower() {
    barcodeAt(new(40.0, 20.0), "code39", "abc", 0.0, 0.0);
}

func badEmptyData() {
    barcodeAt(new(40.0, 20.0), "code128", "", 0.0, 0.0);
}

func badQrLevel() {
    def o as BarcodeOptions;
    $o.errorLevel = "Z";
    barcodeAt(new(40.0, 20.0), "qr", "hello", 0.0, 0.0, $o);
}

func badLinearLevel() {
    def o as BarcodeOptions;
    $o.errorLevel = "H";
    barcodeAt(new(40.0, 20.0), "code128", "hello", 0.0, 0.0, $o);
}

func badCheckDigit() {
    def o as BarcodeOptions;
    $o.checkDigit = "mod7";
    barcodeAt(new(40.0, 20.0), "code128", "hello", 0.0, 0.0, $o);
}

func badBarcodeHeight() {
    def o as BarcodeOptions;
    $o.height = -1.0;
    barcodeAt(new(40.0, 20.0), "code128", "hello", 0.0, 0.0, $o);
}

func badRotation() {
    def o as TextOptions;
    $o.height = 3.0;
    $o.rotation = 45;
    textAt(new(40.0, 20.0), "x", 0.0, 0.0, $o);
}

func badTextSize() {
    def o as TextOptions;
    $o.points = -8;
    textAt(new(40.0, 20.0), "x", 0.0, 0.0, $o);
}

func badTextNoSize() {
    def o as TextOptions;
    textAt(new(40.0, 20.0), "x", 0.0, 0.0, $o);
}

func badOrigin() {
    box(new(40.0, 20.0), -1.0, 0.0, 5.0, 5.0, 0.5);
}

func badBoxSize() {
    box(new(40.0, 20.0), 1.0, 1.0, 5.0, -5.0, 0.5);
}

func badQuantity() {
    quantity(new(40.0, 20.0), -3);
}

func badQuantityHuge() {
    quantity(new(40.0, 20.0), 100000000);
}

func badQuantityStruct() {
    def l as Label init new(40.0, 20.0);
    $l.quantity = 0;
    render($l, cab());
}

# Invalid sizes, data and options are refused at the builder (kind "label")
# instead of reaching the printer as an invalid or silently altered command.
func testInvalidBuildInputsThrow() {
    for (def name in [
        "badNegativeSize",
        "badZeroSize",
        "badEanLength",
        "badEanCheck",
        "badEan8Length",
        "badCode39Star",
        "badCode39Lower",
        "badEmptyData",
        "badQrLevel",
        "badLinearLevel",
        "badCheckDigit",
        "badBarcodeHeight",
        "badRotation",
        "badTextSize",
        "badTextNoSize",
        "badOrigin",
        "badBoxSize",
        "badQuantity",
        "badQuantityHuge",
        "badQuantityStruct"
    ]) {
        testing.assertThrows($name, "label");
    }
}

# EAN data with the check digit omitted, or with a correct one, is accepted.
func testEanLengthsAccepted() {
    def l as Label init barcodeAt(new(40.0, 20.0), "ean13", "400638133393", 0.0, 0.0);
    $l = barcodeAt($l, "ean13", "4006381333931", 0.0, 0.0);
    $l = barcodeAt($l, "ean8", "9638507", 0.0, 0.0);
    $l = barcodeAt($l, "ean8", "96385074", 0.0, 0.0);
    testing.assertEqual(len($l.fields), 4);
}

# render re-runs the builder checks on every field: a field edited on the struct
# past the builder cannot inject ZPL (`^IDR:*.*` deletes printer files) or a cab
# command, and an unknown kind is refused too.
func editedEanData() {
    def l as Label init barcodeAt(new(50.0, 30.0), "ean13", "400638133393", 1.0, 1.0);
    $l.fields[0].data = "1^FS^XA^IDR:*.*^FS^XZ";
    render($l, zpl(203));
}
func editedItfDataCab() {
    def l as Label init barcodeAt(new(50.0, 30.0), "itf", "1234", 1.0, 1.0);
    $l.fields[0].data = "12;34";
    render($l, cab());
}
func editedCheckDigit() {
    def l as Label init barcodeAt(new(50.0, 30.0), "code128", "AB", 1.0, 1.0);
    $l.fields[0].checkDigit = "MOD10;x";
    render($l, cab());
}
func editedRotation() {
    def t as TextOptions;
    $t.height = 3.0;
    def l as Label init textAt(new(50.0, 30.0), "hi", 1.0, 1.0, $t);
    $l.fields[0].rotation = 45;
    render($l, zpl(203));
}
func editedBarcodeType() {
    def l as Label init barcodeAt(new(50.0, 30.0), "code128", "AB", 1.0, 1.0);
    $l.fields[0].barcodeType = "pdf417";
    render($l, zpl(203));
}
func editedKind() {
    def l as Label init box(new(50.0, 30.0), 1.0, 1.0, 5.0, 5.0, 0.5);
    $l.fields[0].kind = "circle";
    render($l, cab());
}
func editedOrigin() {
    def l as Label init box(new(50.0, 30.0), 1.0, 1.0, 5.0, 5.0, 0.5);
    $l.fields[0].x = -1.0;
    render($l, zpl(203));
}
func testRenderRechecksEditedFields() {
    for (def name in [
        "editedEanData",
        "editedItfDataCab",
        "editedCheckDigit",
        "editedRotation",
        "editedBarcodeType",
        "editedKind",
        "editedOrigin"
    ]) {
        testing.assertThrows($name, "label");
    }
}

# Every ZPL ^FD, the numeric symbologies' included, goes through ^FH and
# zplEscape, so no symbology writes raw field data into the stream.
func testZplEveryFieldDataIsEscaped() {
    def l as Label init barcodeAt(new(50.0, 30.0), "ean13", "400638133393", 1.0, 1.0);
    $l = barcodeAt($l, "itf", "1234", 1.0, 10.0);
    def out as string init render($l, zpl(203));
    testing.assertEqual(occurrences($out, "^FD"), 2);
    testing.assertEqual(occurrences($out, "^FH^FD"), 2);
    # zplField escapes whatever reaches it, metacharacters included.
    def f as Field init $l.fields[0];
    $f.data = "1^XA~_";
    testing.assertTrue(strings.contains(zplField($f, 203), "^FH^FD1_5EXA_7E_5F^FS"));
}

# ZPL's ^BY takes 1 to 10 dots: a moduleWidth that rounds outside that at the
# device's dpi is refused instead of written as ^BY0 or ^BY16.
func moduleWidthTooThin() {
    def o as BarcodeOptions;
    $o.moduleWidth = 0.05;
    render(barcodeAt(new(50.0, 30.0), "code128", "ABC", 1.0, 1.0, $o), zpl(203));
}
func moduleWidthTooWide() {
    def o as BarcodeOptions;
    $o.moduleWidth = 2.0;
    render(barcodeAt(new(50.0, 30.0), "code128", "ABC", 1.0, 1.0, $o), zpl(203));
}
func testZplModuleWidthRange() {
    testing.assertThrows("moduleWidthTooThin", "label");
    testing.assertThrows("moduleWidthTooWide", "label");
    def o as BarcodeOptions;
    $o.moduleWidth = 0.125; # 1 dot at 203 dpi
    def lo as string init render(
        barcodeAt(new(50.0, 30.0), "code128", "A", 1.0, 1.0, $o),
        zpl(203));
    testing.assertTrue(strings.contains($lo, "^BY1^"));
    $o.moduleWidth = 1.25; # 10 dots at 203 dpi
    def hi as string init render(
        barcodeAt(new(50.0, 30.0), "code128", "A", 1.0, 1.0, $o),
        zpl(203));
    testing.assertTrue(strings.contains($hi, "^BY10^"));
    # cab takes the width in millimetres and is not bound by ZPL's dot range.
    $o.moduleWidth = 2.0;
    def c as string init render(barcodeAt(new(50.0, 30.0), "code128", "A", 1.0, 1.0, $o), cab());
    testing.assertTrue(strings.contains($c, ",2.0;A"));
}

# send dials host:port; a bare IPv6 address is bracketed so its colons are not
# read as the port separator.
func testPrinterAddress() {
    testing.assertEqual(printerAddress("192.168.1.50", 9100), "192.168.1.50:9100");
    testing.assertEqual(printerAddress("printer.lan", 9100), "printer.lan:9100");
    testing.assertEqual(printerAddress("::1", 9100), "[::1]:9100");
    testing.assertEqual(printerAddress("fe80::1%eth0", 9100), "[fe80::1%eth0]:9100");
    testing.assertEqual(printerAddress("[::1]", 9100), "[::1]:9100");
}

# occurrences counts how many times needle appears in haystack.
func occurrences(haystack as string, needle as string) {
    return len(strings.split($haystack, $needle)) - 1;
}

func renderWith(l as Label) {
    render($l, zpl(203));
}

# Label declares quantity 1; an explicit 0 is refused at render.
func testLabelQuantityDefault() {
    def l as Label;
    testing.assertEqual($l.quantity, 1);
    testing.assertEqual(new(50.0, 30.0).quantity, 1);
    def bad as Label init new(50.0, 30.0);
    $bad.quantity = 0;
    testing.assertThrowsArgs("renderWith", [$bad], "label");
}

func renderCabWith(l as Label, setup as CabSetup) {
    render($l, cab($setup));
}

func addBarcode(type as string, opts as BarcodeOptions, data as string) {
    return barcodeAt(new(50.0, 30.0), $type, $data, 1.0, 1.0, $opts);
}

# In ^BC data `>` opens a subset or function code: a data `>` is written `>0`.
func testZplCode128Invocation() {
    def l as Label init addBarcode("code128", noopts(), "A>8B>:C");
    testing.assertContains(render($l, zpl(203)), "^FDA>08B>0:C^FS");
    $l = addBarcode("gs1-128", noopts(), "(10)A>8");
    testing.assertContains(render($l, zpl(203)), "^FD(10)A>08^FS");
    # Only Code 128 has invocation codes, and cab has none.
    $l = addBarcode("qr", noopts(), "A>8");
    testing.assertContains(render($l, zpl(203)), "A>8^FS");
    $l = addBarcode("code128", noopts(), "A>8");
    testing.assertContains(render($l, cab()), ";A>8\n");
}

func testCode128TakesPrintableAscii() {
    for (def d in ["\u65e5\u672c", "A\u0001", "A\nB", "A\u007f"]) {
        testing.assertThrowsArgs("addBarcode", ["code128", noopts(), $d], "label");
        testing.assertThrowsArgs("addBarcode", ["gs1-128", noopts(), $d], "label");
    }
    testing.assertEqual(addBarcode("code128", noopts(), " ~").fields[0].data, " ~");
}

# The printer's check digit counts as one of the paired ITF digits.
func testItfPadsForTheCheckDigit() {
    def o as BarcodeOptions;
    $o.checkDigit = "mod10";
    testing.assertEqual(addBarcode("itf", $o, "1234567890123").fields[0].data, "1234567890123");
    testing.assertEqual(addBarcode("itf", $o, "1234").fields[0].data, "01234");
}

func testCheckDigitIsLinearOnly() {
    def o as BarcodeOptions;
    $o.checkDigit = "mod10";
    testing.assertThrowsArgs("addBarcode", ["qr", $o, "ABC"], "label");
    testing.assertThrowsArgs("addBarcode", ["datamatrix", $o, "ABC"], "label");
}

func testZplRatio() {
    def o as BarcodeOptions;
    $o.ratio = 2.0;
    testing.assertContains(render(addBarcode("itf", $o, "1234"), zpl(203)), "^BY2,2.0^B2N");
    $o.ratio = 2.5;
    testing.assertContains(render(addBarcode("code39", $o, "AB"), zpl(203)), "^BY2,2.5^B3N");
    for (def bad in [1.9, 3.5]) {
        $o.ratio = $bad;
        testing.assertThrowsArgs("renderWith", [addBarcode("itf", $o, "1234")], "label");
    }
}

# A size outside the printer's range at this dpi is refused, not clamped.
func testZplSizeRange() {
    def o as BarcodeOptions;
    $o.height = 5.0; # 40 dots, over the QR magnification of 10
    testing.assertThrowsArgs("renderWith", [addBarcode("qr", $o, "A")], "label");
    $o.height = 0.01;
    for (def type in ["qr", "datamatrix", "code128"]) {
        testing.assertThrowsArgs("renderWith", [addBarcode($type, $o, "A")], "label");
    }
    def l as Label init new(50.0, 30.0);
    testing.assertThrowsArgs("renderWith", [box($l, 1.0, 1.0, 9.0, 5.0, 0.05)], "label");
    testing.assertThrowsArgs("renderWith", [box($l, 1.0, 1.0, 0.01, 5.0, 0.5)], "label");
    testing.assertThrowsArgs("renderWith", [textAt($l, "x", 1.0, 1.0, plainMm(0.01))], "label");
    # The default QR module size is the printer's largest where 1 mm is over it.
    $l = addBarcode("qr", noopts(), "A");
    testing.assertContains(render($l, zpl(203)), "^BQN,2,8^");
    testing.assertContains(render($l, zpl(600)), "^BQN,2,10^");
}

# ESC starts an immediate cab command and `[` a field the printer replaces.
func testCabRefusesControlsAndSpecialFields() {
    def none as CabSetup;
    def l as Label init new(50.0, 30.0);
    for (def d in ["a\u001b!", "a\u0000", "a\tb", "x[DATE]"]) {
        testing.assertThrowsArgs(
            "renderCabWith",
            [textAt($l, $d, 1.0, 1.0, plainMm(3.0)), $none],
            "label");
        testing.assertThrowsArgs("renderCabWith", [image($l, 1.0, 1.0, $d), $none], "label");
        testing.assertThrowsArgs("renderCabWith", [addBarcode("qr", noopts(), $d), $none], "label");
    }
    # A line break in a barcode would change the data it holds.
    testing.assertThrowsArgs("renderCabWith", [addBarcode("qr", noopts(), "a\nb"), $none], "label");
    def s as CabSetup;
    $s.jobName = "a\u001b!";
    testing.assertThrowsArgs("renderCabWith", [$l, $s], "label");
    def allow as CabSetup;
    $allow.allowSpecialFields = true;
    $l = textAt($l, "x[DATE]", 1.0, 1.0, plainMm(3.0));
    testing.assertContains(render($l, cab($allow)), ";x[DATE]\n");
}

# An explicit width uses the setup's own height and pitch, so they must be set.
func testCabGeometryIsComplete() {
    def l as Label init new(50.0, 30.0);
    def s as CabSetup;
    $s.width = 50.0;
    testing.assertThrowsArgs("renderCabWith", [$l, $s], "label");
    $s.height = 30.0;
    testing.assertThrowsArgs("renderCabWith", [$l, $s], "label");
    $s.pitch = 33.0;
    testing.assertContains(render($l, cab($s)), "S 0.0,0.0,30.0,33.0,50.0\n");
    $s.columns = 2;
    testing.assertThrowsArgs("renderCabWith", [$l, $s], "label");
    $s.width = -1.0;
    testing.assertThrowsArgs("renderCabWith", [$l, $s], "label");
}

func testSendTimeout() {
    def none as SendOptions;
    testing.assertEqual(sendTimeout($none), 30000);
    testing.assertEqual(sendTimeout(SendOptions{timeoutMs: 250}), 250);
    testing.assertThrowsArgs("sendTimeout", [SendOptions{timeoutMs: -1}], "label");
}

# Sizes and positions out of range are kind "label" in both dialects, at the
# builder and for a value set on the struct.
func boxOf(x as float, w as float) {
    return box(new(50.0, 30.0), $x, 1.0, $w, 2.0, 1.0);
}
func renderEdited(x as float, w as float, width as float, device as Device) {
    def l as Label init boxOf(1.0, 1.0);
    $l.width = $width;
    $l.fields[0].x = $x;
    $l.fields[0].w = $w;
    return render($l, $device);
}
func testSizeRange() {
    testing.assertThrowsArgs("boxOf", [1e300, 5.0], "label");
    testing.assertThrowsArgs("boxOf", [1.0, 1e300], "label");
    testing.assertThrowsArgs("boxOf", [1.0, 0.0001], "label");
    testing.assertThrowsArgs("new", [50.0, 10001.0], "label");
    for (def device in [zpl(203), cab()]) {
        renderEdited(1.0, 1.0, 50.0, $device);
        testing.assertThrowsArgs("renderEdited", [1e300, 1.0, 50.0, $device], "label");
        testing.assertThrowsArgs("renderEdited", [1.0, 1e300, 50.0, $device], "label");
        testing.assertThrowsArgs("renderEdited", [1.0, 1.0, -50.0, $device], "label");
        testing.assertThrowsArgs("renderEdited", [1.0, 1.0, 0.0, $device], "label");
    }
    testing.assertThrowsArgs("renderEdited", [1.0, 1.0, 50.0, zpl(math.MAX_INT)], "label");
}

# JScript has no exponent notation, so a cab number has at most three decimals.
func testCabNumbers() {
    testing.assertContains(render(boxOf(0.00000001, 0.1 + 0.2), cab()), "G 0.0,1.0,0;R:0.3,2.0,");
    testing.assertEqual(cabNumber(12.3456), "12.346");
}

# A label prints the same check digit in both dialects or not at all.
func checked(type as string, data as string, digit as string) {
    def o as BarcodeOptions;
    $o.checkDigit = $digit;
    return barcodeAt(new(50.0, 30.0), $type, $data, 1.0, 1.0, $o);
}
func checkedZpl(type as string, digit as string) {
    return render(checked($type, "1234567", $digit), zpl(203));
}
func testCheckDigitPerSymbology() {
    testing.assertContains(checkedZpl("itf", "mod10"), "^B2N,120,Y,N,Y");
    testing.assertContains(checkedZpl("code39", "mod43"), "^B3N,Y,");
    testing.assertContains(render(checked("code39", "123", "mod11"), cab()), "CODE39+MOD11");
    for (def pair in [["itf", "mod11"], ["code39", "mod10"], ["code128", "mod10"]]) {
        testing.assertThrowsArgs("checkedZpl", $pair, "label");
    }
    testing.assertThrowsArgs("checked", ["ean13", "123456789012", "mod10"], "label");
}

# ITF digits come in pairs, also for data set on the struct.
func renderItf(data as string) {
    def l as Label init checked("itf", "1234", "");
    $l.fields[0].data = $data;
    return render($l, zpl(203));
}
func testItfPairs() {
    renderItf("123456");
    testing.assertThrowsArgs("renderItf", ["123"], "label");
}
