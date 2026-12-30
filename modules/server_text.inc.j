# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# server_text.inc.j - text from the other side of a connection, made fit for an
# error message. This file is spliced into the network modules via `include` and
# is not a standalone module: it relies on the including module's `regex`.

# SERVER_TEXT_MAX is the most characters of server text a message shows.
def const SERVER_TEXT_MAX as int init 512;

# plain cuts a string for an error message, turns line breaks into a space and
# replaces anything else but printable ASCII, so a message stays one line and
# carries no terminal escape.
func plain(text as string, most as int) as string {
    def cut as string init $text;
    def more as string init "";
    if (len($text) > $most) {
        $cut = $text[..$most];
        $more = "...";
    }
    $cut = regex.replace('[ \t]*[\r\n]+[ \t]*', $cut, " ");
    return regex.replace("[^ -~]", $cut, "?") + $more;
}
