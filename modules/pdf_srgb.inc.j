# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# pdf_srgb.inc.j - the sRGB ICC profile a PDF/A document's output intent
# embeds (`render` with `Document.pdfa`). Included (textual splice) into
# pdf.j. Private to the pdf module.
#
# The profile is sRGB-v4.icc from Compact ICC Profiles
# (https://github.com/saucecontrol/Compact-ICC-Profiles, commit bdd84663061b;
# ICC version 4.2, display class, 480 bytes, SHA-256
# c56e1685d888f5edb92fe07f2750f387f8fe8e91b32ff8fb0b56bfbbb9458353), byte for
# byte. It is dedicated to the public domain under CC0-1.0, which its
# copyright tag ("CC0") states.

# The profile, base64 in lines; srgbProfile decodes it.
def const SRGB_ICC as list of string init [
    "AAAB4GxjbXMEIAAAbW50clJHQiBYWVogB+IAAwAUAAkADgAdYWNzcE1TRlQAAAAAc2F3c2N0cmwAAAAAAAAAAAAA",
    "AAAAAPbWAAEAAAAA0y1oYW5keem/Vlo+AbaDI4VVRvdPqgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAK",
    "ZGVzYwAAAPwAAAAkY3BydAAAASAAAAAid3RwdAAAAUQAAAAUY2hhZAAAAVgAAAAsclhZWgAAAYQAAAAUZ1hZWgAA",
    "AZgAAAAUYlhZWgAAAawAAAAUclRSQwAAAcAAAAAgZ1RSQwAAAcAAAAAgYlRSQwAAAcAAAAAgbWx1YwAAAAAAAAAB",
    "AAAADGVuVVMAAAAIAAAAHABzAFIARwBCbWx1YwAAAAAAAAABAAAADGVuVVMAAAAGAAAAHABDAEMAMAAAWFlaIAAA",
    "AAAAAPbWAAEAAAAA0y1zZjMyAAAAAAABDD8AAAXd///zJgAAB5AAAP2S///7of///aIAAAPcAADAcVhZWiAAAAAA",
    "AABvoAAAOPIAAAOPWFlaIAAAAAAAAGKWAAC3iQAAGNpYWVogAAAAAAAAJKAAAA+FAAC2xHBhcmEAAAAAAAMAAAAC",
    "ZmkAAPKnAAANWQAAE9AAAApb"
];

# srgbProfile is the profile's bytes.
func srgbProfile() as bytes {
    return encoding.fromText("base64", strings.join(SRGB_ICC, ""));
}
