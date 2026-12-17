#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * The barcode module (modules/barcode.j): generate scannable codes as images.
 * Prints a QR code as terminal art, writes a QR PNG and SVG, and writes a
 * Code 128 barcode PNG - all decodable by any scanner. Pure `.j`; runs on both
 * binaries. Output files land in the current directory.
 * Run: jennifer run examples/modules/barcode_demo.j [text]
 * @module barcode_demo
 */
use io;
use os;
use fs;
import "../../modules/barcode.j" as barcode;

def text as string init "https://github.com/jennifer-language/jennifer/";
if (len(os.ARGS) > 1) {
    $text = os.ARGS[1];
}

def o as barcode.Options; # the defaults, then a smaller scale
$o.scale = 6;

# QR as terminal art (Unicode half-blocks).
def qr as barcode.Symbol init barcode.encode("qr", $text, $o);
io.printf(
    "QR for: %s   (version %d, %dx%d modules)\n\n",
    $text,
    ($qr.size - 17) // 4,
    $qr.size,
    $qr.size);
io.printf("%s\n", barcode.terminal($qr));

# QR to PNG and SVG.
fs.writeBytes("qr.png", barcode.png($qr, $o));
fs.writeString("qr.svg", barcode.svg($qr, $o));

# A Code 128 barcode to PNG.
def code as barcode.Symbol init barcode.encode("code128", "JENNIFER-2026", $o);
fs.writeBytes("code128.png", barcode.png($code, $o));

# A DataMatrix (2D, ECC200) - the square counterpart to QR, shown on the terminal.
def dm as barcode.Symbol init barcode.encode("datamatrix", "JENNIFER"); # default options
io.printf("DataMatrix (%dx%d):\n%s\n", $dm.size, $dm.size, barcode.terminal($dm));

# A retail EAN-13 and a GS1-128 (SSCC + batch); the EAN-13 SVG carries a
# human-readable digit line below the bars.
fs.writeString("ean13.svg", barcode.svg(barcode.encode("ean13", "400638133393", $o), $o));
def gs1 as barcode.Symbol init barcode.encode("gs1-128", "(01)09501101020917(10)ABC123", $o);
fs.writeBytes("gs1-128.png", barcode.png($gs1, $o));

io.printf("wrote qr.png, qr.svg, code128.png, ean13.svg, gs1-128.png\n");
