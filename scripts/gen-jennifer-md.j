#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Write JENNIFER.md (M32.14): the hand-written template
 * docs/jennifer-md/JENNIFER.template.md with its index markers replaced by the
 * library and module indexes built from the symbol index (symbols.json,
 * scripts/gen-symbols.j). Each library and module is one Markdown list item of
 * its current names (functions; structs; enums; types; constants), then its
 * curated note (a library's libsig `-- note:`, a module's `@note`), wrapped at
 * 80 columns. Deprecated and removed names are left out. Nothing that changes
 * per commit (the version) is written, so the output is reproducible.
 *
 * Run from the repository root (`make jennifer-md`):
 *   jennifer run scripts/gen-jennifer-md.j [--check] [SYMBOLS [OUT]]
 *
 * SYMBOLS defaults to symbols.json (`make symbols`), OUT to JENNIFER.md.
 * --check writes nothing: it exits 1 when OUT differs from what would be
 * written.
 */

use io;
use fs;
use os;
use strings;
use lists;
use maps;
use json;
use regex;
use encoding;

# The symbols.json layout this generator reads (scripts/gen-symbols.j FORMAT).
def const FORMAT as int init 1;
def const TEMPLATE as string init "docs/jennifer-md/JENNIFER.template.md";
def const LIBRARY_MARKER as string init "<!-- jennifer-md: library-index -->";
def const MODULE_MARKER as string init "<!-- jennifer-md: module-index -->";
def const WIDTH as int init 80;

/**
 * One library or module of the index.
 * @field name {string} the library or module name
 * @field kind {string} "library" or "module"
 * @field full {bool} default binary only
 * @field note {string} the curated note, or ""
 */
def struct Entry {
    name as string,
    kind as string,
    full as bool,
    note as string
};

# fail stops the generator with a message.
func fail(msg as string) {
    throw Error{kind: "gen", message: "gen-jennifer-md: " + $msg};
}

func readIndex(file as string) as json.Value {
    def idx as json.Value init json.decode(fs.readString($file));
    if (not json.has($idx, "/format") or json.asInt($idx, "/format") != FORMAT) {
        fail($file + ": not a symbols.json of format {FORMAT}");
    }
    return $idx;
}

# entries returns the current libraries and modules, each list sorted by name.
func entries(idx as json.Value, kind as string) as list of Entry {
    def out as list of Entry;
    for (def i in 0..json.length($idx, "/sources")) {
        def s as json.Value init json.get($idx, "/sources/{$i}");
        if (json.asString($s, "/kind") == $kind and json.asString($s, "/status") == "current") {
            $out[] = Entry{
                name: json.asString($s, "/name"),
                kind: $kind,
                full: json.has($s, "/full") and json.asBool($s, "/full"),
                note: noteOf($s)
            };
        }
    }
    return lists.sortBy($out, entryName);
}

func entryName(e as Entry) as string {
    return $e.name;
}

func noteOf(s as json.Value) as string {
    if (not json.has($s, "/note")) {
        return "";
    }
    return strings.trim(json.asString($s, "/note"));
}

# namesBySource maps "source kind" ("lib:strings function") to the current
# symbols' bare names.
func namesBySource(idx as json.Value) as map of string to list of string {
    def out as map of string to list of string;
    for (def i in 0..json.length($idx, "/symbols")) {
        def s as json.Value init json.get($idx, "/symbols/{$i}");
        if (json.asString($s, "/status") == "current") {
            def key as string init json.asString($s, "/source") + " " + json.asString($s, "/kind");
            if (not maps.has($out, $key)) {
                $out[$key] = [];
            }
            $out[$key][] = json.asString($s, "/name");
        }
    }
    return $out;
}

# itemText is an entry's list item on one line:
# `- **`name`** `[full]` - fns; structs: ...; constants: .... note`.
func itemText(e as Entry, names as map of string to list of string) as string {
    def src as string init "lib:" + $e.name;
    if ($e.kind == "module") {
        $src = "module:" + $e.name;
    }
    def parts as list of string;
    for (def k in [
        ["function", ""],
        ["struct", "structs: "],
        ["enum", "enums: "],
        ["type", "types: "],
        ["constant", "constants: "]
    ]) {
        if (maps.has($names, $src + " " + $k[0])) {
            $parts[] = $k[1] + strings.join(lists.sort($names[$src + " " + $k[0]]), " ");
        }
    }
    def head as string init "- **`" + $e.name + "`**";
    if ($e.full) {
        $head = $head + " `[full]`";
    }
    def text as string init $head;
    if (len($parts) > 0) {
        $text = $text + " - " + strings.join($parts, "; ") + ".";
    }
    if ($e.note != "") {
        if (len($parts) == 0) {
            $text = $text + " -";
        }
        $text = $text + " " + $e.note;
    }
    return $text;
}

# startsBlock reports whether a word would open a Markdown block (a list
# item, a heading, a quote, a fence, a setext underline) at the start of a
# continuation line, so wrap never breaks before it.
func startsBlock(word as string) as bool {
    if ($word == "-" or $word == "+" or $word == "*") {
        return true;
    }
    if (strings.startsWith($word, "#") or strings.startsWith($word, ">") or
        strings.startsWith($word, "```")) {
        return true;
    }
    return regex.matches('^([0-9]+[.)]|=+|-+)$', $word);
}

# wrap breaks a list item at spaces into lines of at most WIDTH columns, the
# continuation lines indented two spaces. A word longer than a line stays
# whole; a word that would open a block is kept with the word before it.
func wrap(text as string) as list of string {
    def words as list of string;
    for (def w in strings.split($text, " ")) {
        if ($w == "") {
            continue;
        }
        if (len($words) > 0 and startsBlock($w)) {
            $words[len($words) - 1] = $words[len($words) - 1] + " " + $w;
        } else {
            $words[] = $w;
        }
    }
    def lines as list of string;
    def line as string init "";
    for (def w in $words) {
        if ($line == "") {
            $line = $w;
            if (len($lines) > 0) {
                $line = "  " + $w;
            }
        } elseif (len($line) + 1 + len($w) <= WIDTH) {
            $line = $line + " " + $w;
        } else {
            $lines[] = $line;
            $line = "  " + $w;
        }
    }
    if ($line != "") {
        $lines[] = $line;
    }
    return $lines;
}

func indexText(es as list of Entry, names as map of string to list of string) as string {
    def lines as list of string;
    for (def e in $es) {
        $lines = lists.concat($lines, wrap(itemText($e, $names)));
    }
    return strings.join($lines, "\n");
}

# render returns the template with each marker line replaced by its index. A
# marker must stand alone on its line, once; an unknown `<!-- jennifer-md:`
# marker is an error.
func render(template as string, idx as json.Value) as string {
    def names as map of string to list of string init namesBySource($idx);
    def blocks as map of string to string init {
        LIBRARY_MARKER: indexText(entries($idx, "library"), $names),
        MODULE_MARKER: indexText(entries($idx, "module"), $names)
    };
    def seen as map of string to int;
    def out as list of string;
    for (def line in strings.split($template, "\n")) {
        if (maps.has($blocks, $line)) {
            $out[] = $blocks[$line];
            if (maps.has($seen, $line)) {
                fail(TEMPLATE + ": the marker " + $line + " appears twice");
            }
            $seen[$line] = 1;
        } elseif (strings.contains($line, "<!-- jennifer-md:")) {
            fail(TEMPLATE + ": unknown marker line " + $line);
        } else {
            $out[] = $line;
        }
    }
    for (def m in maps.keys($blocks)) {
        if (not maps.has($seen, $m)) {
            fail(TEMPLATE + ": the marker " + $m + " is missing (it stands alone on its line)");
        }
    }
    return strings.join($out, "\n");
}

# main parses the arguments and writes (or checks) the file.
func main() {
    def check as bool init false;
    def args as list of string;
    for (def a in os.ARGS[1..]) {
        if ($a == "--check") {
            $check = true;
        } elseif (strings.startsWith($a, "-")) {
            fail("usage: jennifer run scripts/gen-jennifer-md.j [--check] [SYMBOLS [OUT]]");
        } else {
            $args[] = $a;
        }
    }
    if (len($args) > 2) {
        fail("usage: jennifer run scripts/gen-jennifer-md.j [--check] [SYMBOLS [OUT]]");
    }
    def symbols as string init "symbols.json";
    def target as string init "JENNIFER.md";
    if (len($args) >= 1) {
        $symbols = $args[0];
    }
    if (len($args) == 2) {
        $target = $args[1];
    }
    def text as string init render(fs.readString(TEMPLATE), readIndex($symbols));
    if ($check) {
        if (not fs.exists($target) or fs.readString($target) != $text) {
            io.eprintf(
                "%s is stale: regenerate it with `make build-go jennifer-md` and commit it\n",
                $target);
            exit 1;
        }
        io.printf("%s is current\n", $target);
    } else {
        fs.writeString($target, $text);
        io.printf("wrote %s: %d bytes\n", $target, len(encoding.encode("utf-8", $text)));
    }
}

main();
