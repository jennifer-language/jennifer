#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Write the symbol index, symbols.json (M31.21): every builtin, constant,
 * struct and type of the libraries (from `jennifer doc --json`) and every
 * exported function, struct, enum and constant of the bundled modules (from
 * their doc comments, through docblock.parse), with the deprecated and
 * removed names of both. scripts/gen-module-docs.j renders the module API
 * reference from this file and scripts/gen-api-site.j the API search site, so
 * the book and the site describe the same surface.
 *
 * Run from the repository root:
 *   jennifer run --sysmoddir=modules scripts/gen-symbols.j [OUT]
 *
 * OUT defaults to docs/api/symbols.json (gitignored, generated like the rest
 * of docs/api/). The library side comes from the interpreter named by the
 * JENNIFER environment variable (default `jennifer` on PATH), which must be
 * the interpreter running this script: its version is checked.
 *
 * The layout is described in docs/technical/cli_doc.md; FORMAT is its version.
 */

use io;
use fs;
use os;
use path;
use strings;
use lists;
use maps;
use json;
use meta;
use regex;

import "../modules/docblock.j" as docblock;

# The symbols.json layout version; readers refuse any other.
def const FORMAT as int init 1;
# The `jennifer doc --json` layout this script reads.
def const DOC_FORMAT as int init 1;
def const MODDIR as string init "modules";
def const DEFAULT_OUT as string init "docs/api/symbols.json";

/**
 * A parameter of a module function, or a field of a struct.
 * @field name {string} the parameter or field name
 * @field type {string} the declared type
 * @field description {string} the doc comment's text for it
 * @field default {string} a struct field's declared default as source, "" for
 *   none and for a parameter
 * @field optional {bool} an optional last parameter (`opts? as T`)
 * @field variadic {bool} a variadic last parameter (`...xs as list of T`)
 */
def struct Param {
    name as string,
    type as string,
    description as string,
    default as string,
    optional as bool,
    variadic as bool
};

/**
 * A documented result or thrown error of a module function.
 * @field type {string} the type
 * @field description {string} what it means
 */
def struct Typed {
    type as string,
    description as string
};

/**
 * A deprecated or removed part of a symbol: one call shape or one field.
 * @field name {string} the qualified name (`net.readAll/2`, `http.Options.caCert`)
 * @field kind {string} "shape" or "field"
 * @field status {string} "deprecated" or "removed"
 * @field instead {string} what to use instead
 * @field release {string} the release that removes (removed) it
 */
def struct Change {
    name as string,
    kind as string,
    status as string,
    instead as string,
    release as string
};

/**
 * One symbol of the index.
 * @field source {string} `lib:<lib>` or `module:<module>`
 * @field name {string} the bare name
 * @field qualified {string} `<lib or module>.<name>`
 * @field kind {string} "function", "constant", "struct", "enum" or "type"
 * @field signature {string} how it is written, one line per call shape
 * @field summary {string} the one-line summary
 * @field doc {string} the rest of the doc comment
 * @field status {string} "current", "deprecated" or "removed"
 * @field instead {string} what to use instead (deprecated, removed)
 * @field release {string} the release that removes (removed) it
 * @field since {string} the doc comment's `@since`
 * @field prose {string} the library's or module's prose page, or ""
 * @field params {list of Param} a module function's parameters
 * @field returns {Typed} a module function's documented result
 * @field throws {list of Typed} a module function's documented errors
 * @field examples {list of string} a module function's examples
 * @field fields {list of Param} a struct's fields
 * @field changes {list of Change} deprecated or removed shapes and fields
 */
def struct Symbol {
    source as string,
    name as string,
    qualified as string,
    kind as string,
    signature as list of string,
    summary as string,
    doc as string,
    status as string,
    instead as string,
    release as string,
    since as string,
    prose as string,
    params as list of Param,
    returns as Typed,
    throws as list of Typed,
    examples as list of string,
    fields as list of Param,
    changes as list of Change
};

/**
 * A library or module: the page the site gives it.
 * @field source {string} `lib:<lib>` or `module:<module>`
 * @field kind {string} "library" or "module"
 * @field name {string} the library or module name
 * @field summary {string} its one-line summary
 * @field doc {string} the rest of the module's doc comment
 * @field status {string} "current", "deprecated" or "removed"
 * @field instead {string} what to use instead (deprecated, removed)
 * @field release {string} the release that removed it
 * @field prose {string} its prose page, or ""
 * @field api {string} its generated API page, or ""
 * @field full {bool} only the default binary provides it: a library's libsig
 *   `-- full`, a module that needs a capability (its own
 *   `# pragma-jennifer-capability:` or a bundled module's it imports)
 * @field note {string} its curated note (a library's libsig `-- note:`, a
 *   module's `@note`), or ""
 */
def struct Source {
    source as string,
    kind as string,
    name as string,
    summary as string,
    doc as string,
    status as string,
    instead as string,
    release as string,
    prose as string,
    api as string,
    full as bool,
    note as string
};

/**
 * The whole index.
 * @field format {int} the layout version (FORMAT)
 * @field version {string} the interpreter's version
 * @field sources {list of Source} every library and module
 * @field symbols {list of Symbol} every symbol
 */
def struct Index {
    format as int,
    version as string,
    sources as list of Source,
    symbols as list of Symbol
};

# fail stops the generator with a message.
func fail(msg as string) {
    throw Error{kind: "gen", message: "gen-symbols: " + $msg};
}

func blankSymbol(source as string, ns as string, name as string, kind as string) as Symbol {
    return Symbol{
        source: $source,
        name: $name,
        qualified: $ns + "." + $name,
        kind: $kind,
        signature: [],
        summary: "",
        doc: "",
        status: "current",
        instead: "",
        release: "",
        since: "",
        prose: "",
        params: [],
        returns: Typed{type: "", description: ""},
        throws: [],
        examples: [],
        fields: [],
        changes: []
    };
}

func blankSource(source as string, kind as string, name as string) as Source {
    return Source{
        source: $source,
        kind: $kind,
        name: $name,
        summary: "",
        doc: "",
        status: "current",
        instead: "",
        release: "",
        prose: "",
        api: "",
        full: false,
        note: ""
    };
}

# --- the library side: jennifer doc --json ---

func readDoc() as json.Value {
    def bin as string init "jennifer";
    if (os.hasEnv("JENNIFER")) {
        $bin = os.getEnv("JENNIFER");
    }
    def r as os.Result init os.run([$bin, "doc", "--json"]);
    if ($r.exitCode != 0) {
        fail("`" + $bin + " doc --json` exited " + "{$r.exitCode}: " + $r.stderr);
    }
    def d as json.Value init json.decode($r.stdout);
    def format as int init json.asInt($d, "/format");
    if ($format != DOC_FORMAT) {
        fail("`" + $bin + " doc --json` has format {$format}, want {DOC_FORMAT}");
    }
    if (json.asString($d, "/version") != meta.VERSION) {
        fail("`" + $bin + " doc --json` is version " + json.asString($d, "/version") +
            ", this interpreter " + meta.VERSION + " (set JENNIFER to this binary)");
    }
    return $d;
}

# libraryPage reads a library's prose page: its path and the summary after
# the title's ` - `.
func libraryPage(lib as string) as Source {
    def s as Source init blankSource("lib:" + $lib, "library", $lib);
    def page as string init "docs/libraries/" + $lib + ".md";
    if (not fs.exists($page)) {
        fail("library " + $lib + " has no prose page " + $page);
    }
    $s.prose = $page;
    def title as string init strings.split(fs.readString($page), "\n")[0];
    def cut as int init strings.indexOf($title, " - ");
    if ($cut >= 0) {
        $s.summary = strings.trim($title[$cut + 3..]);
    }
    return $s;
}

# libraryNotes copies each library's `-- full` marker and `-- note:` text from
# the doc dump's `libraries` into its source.
func libraryNotes(d as json.Value, srcs as map of string to Source) as map of string to Source {
    def out as map of string to Source init $srcs;
    for (def i in 0..json.length($d, "/libraries")) {
        def lib as json.Value init json.get($d, "/libraries/{$i}");
        def key as string init "lib:" + json.asString($lib, "/name");
        if (not maps.has($out, $key)) {
            fail("library " + json.asString($lib, "/name") +
                " has a libsig table but registers nothing");
        }
        $out[$key].full = json.asBool($lib, "/full");
        $out[$key].note = json.asString($lib, "/note");
    }
    return $out;
}

func librarySymbols(d as json.Value, srcs as map of string to Source) as list of Symbol {
    def out as list of Symbol;
    for (def i in 0..json.length($d, "/builtins")) {
        def b as json.Value init json.get($d, "/builtins/{$i}");
        def lib as string init json.asString($b, "/lib");
        def s as Symbol init blankSymbol(
            "lib:" + $lib,
            $lib,
            json.asString($b, "/name"),
            "function");
        $s.signature = json.asStrings($b, "/signatures");
        $s.summary = json.asString($b, "/summary");
        $s.prose = $srcs["lib:" + $lib].prose;
        $out[] = $s;
    }
    for (def i in 0..json.length($d, "/constants")) {
        def c as json.Value init json.get($d, "/constants/{$i}");
        def lib as string init json.asString($c, "/lib");
        def s as Symbol init blankSymbol(
            "lib:" + $lib,
            $lib,
            json.asString($c, "/name"),
            "constant");
        $s.signature = [$s.qualified + " as " + json.asString($c, "/type")];
        $s.prose = $srcs["lib:" + $lib].prose;
        $out[] = $s;
    }
    for (def i in 0..json.length($d, "/structs")) {
        def st as json.Value init json.get($d, "/structs/{$i}");
        def lib as string init json.asString($st, "/lib");
        def s as Symbol init blankSymbol(
            "lib:" + $lib,
            $lib,
            json.asString($st, "/name"),
            "struct");
        if (json.asBool($st, "/object")) {
            $s.kind = "type";
        }
        for (def k in 0..json.length($st, "/fields")) {
            def dflt as string init "";
            if (json.has($st, "/fields/{$k}/default")) {
                $dflt = json.asString($st, "/fields/{$k}/default");
            }
            $s.fields[] = Param{
                name: json.asString($st, "/fields/{$k}/name"),
                type: json.asString($st, "/fields/{$k}/type"),
                description: "",
                default: $dflt,
                optional: false,
                variadic: false
            };
        }
        $s.signature = [structSignature($s.qualified, $s.fields)];
        if ($s.kind == "type") {
            $s.signature = [$s.qualified];
        }
        $s.prose = $srcs["lib:" + $lib].prose;
        $out[] = $s;
    }
    return $out;
}

func structSignature(qualified as string, fields as list of Param) as string {
    def parts as list of string;
    for (def f in $fields) {
        if ($f.default == "") {
            $parts[] = $f.name + " as " + $f.type;
        } else {
            $parts[] = $f.name + " as " + $f.type + " init " + $f.default;
        }
    }
    if (len($parts) == 0) {
        return "def struct " + $qualified + ' {}';
    }
    return "def struct " + $qualified + ' { ' + strings.join($parts, ", ") + ' }';
}

# --- the module side: docblock.parse ---

# entryModules returns the sorted stems of the modules to document: every
# module source that is not a *_test.j overlay and not a *.inc.j partial (a
# partial is documented through the parent that includes it).
func entryModules() as list of string {
    def stems as list of string;
    for (def name in fs.list(MODDIR)) {
        if (strings.endsWith($name, ".j") and not strings.endsWith($name, "_test.j") and
            not strings.endsWith($name, ".inc.j")) {
            $stems[] = path.stem($name);
        }
    }
    return lists.sort($stems);
}

# withPartials returns a module's source with each `include "x.inc.j";` line
# (with or without `./`) replaced by that partial's source.
func withPartials(src as string) as string {
    def out as list of string;
    for (def line in strings.split($src, "\n")) {
        def t as string init strings.trim($line);
        if (strings.startsWith($t, "include \"") and strings.endsWith($t, ".inc.j\";")) {
            $out[] = fs.readString(path.join(MODDIR, strings.trimPrefix($t[9..len($t) - 2], "./")));
        } else {
            $out[] = $line;
        }
    }
    return strings.join($out, "\n");
}

# moduleImports returns the bundled modules a module's source imports
# (`import "x.j"` or `import "./x.j"`, with or without `as`).
func moduleImports(src as string) as list of string {
    def out as list of string;
    for (def line in strings.split($src, "\n")) {
        def m as regex.Match init regex.find('^\s*import "(?:\./)?([a-z][a-z0-9_]*)\.j"', $line);
        if ($m.start >= 0) {
            $out[] = $m.groups[0];
        }
    }
    return $out;
}

# hasCapability reports whether a module's source declares a capability
# (`# pragma-jennifer-capability: net`), which jennifer-tiny refuses to load.
func hasCapability(src as string) as bool {
    for (def line in strings.split($src, "\n")) {
        if (strings.startsWith($line, "# pragma-jennifer-capability:")) {
            return true;
        }
    }
    return false;
}

# fullModules returns the modules only the default binary loads: those that
# declare a capability, and those that import one (to any depth).
func fullModules(sources as map of string to string) as map of string to bool {
    def full as map of string to bool;
    for (def mod in maps.keys($sources)) {
        $full[$mod] = hasCapability($sources[$mod]);
    }
    def changed as bool init true;
    while ($changed) {
        $changed = false;
        for (def mod in maps.keys($sources)) {
            if (not $full[$mod] and importsFull($sources[$mod], $full)) {
                $full[$mod] = true;
                $changed = true;
            }
        }
    }
    return $full;
}

# importsFull reports whether a module's source imports a module marked full.
func importsFull(src as string, full as map of string to bool) as bool {
    for (def dep in moduleImports($src)) {
        if (maps.has($full, $dep) and $full[$dep]) {
            return true;
        }
    }
    return false;
}

func moduleParams(ps as list of docblock.ParamDoc) as list of Param {
    def out as list of Param;
    for (def p in $ps) {
        $out[] = Param{
            name: $p.name,
            type: $p.type,
            description: $p.description,
            default: $p.default,
            optional: $p.optional,
            variadic: $p.variadic
        };
    }
    return $out;
}

# deprecate marks a symbol deprecated by its doc comment's @deprecated text.
func deprecate(s as Symbol, text as string) as Symbol {
    if ($text != "") {
        $s.status = "deprecated";
        $s.instead = $text;
    }
    return $s;
}

# paramDecl is a parameter as declared: `name as T`, `opts? as T`, `...xs as list
# of T`.
func paramDecl(p as docblock.ParamDoc) as string {
    if ($p.optional) {
        return $p.name + "? as " + $p.type;
    }
    if ($p.variadic) {
        return "..." + $p.name + " as " + $p.type;
    }
    return $p.name + " as " + $p.type;
}

func moduleSymbols(mod as string, doc as docblock.FileDoc, prose as string) as list of Symbol {
    def out as list of Symbol;
    def src as string init "module:" + $mod;
    for (def f in $doc.funcs) {
        if ($f.exported and not $f.internal) {
            def s as Symbol init blankSymbol($src, $mod, $f.name, "function");
            $s.params = moduleParams($f.params);
            def parts as list of string;
            for (def p in $f.params) {
                $parts[] = paramDecl($p);
            }
            def sig as string init $s.qualified + "(" + strings.join($parts, ", ") + ")";
            if ($f.returns.type != "") {
                $sig = $sig + " as " + $f.returns.type;
            }
            $s.signature = [$sig];
            $s.summary = $f.summary;
            $s.doc = $f.description;
            $s.since = $f.since;
            $s.prose = $prose;
            $s.returns = Typed{type: $f.returns.type, description: $f.returns.description};
            for (def t in $f.throws) {
                $s.throws[] = Typed{type: $t.type, description: $t.description};
            }
            $s.examples = $f.examples;
            $out[] = deprecate($s, $f.deprecated);
        }
    }
    for (def st in $doc.structs) {
        if ($st.exported and not $st.internal) {
            def s as Symbol init blankSymbol($src, $mod, $st.name, "struct");
            $s.fields = moduleParams($st.fields);
            $s.signature = [structSignature($s.qualified, $s.fields)];
            $s.summary = $st.summary;
            $s.doc = $st.description;
            $s.since = $st.since;
            $s.prose = $prose;
            $out[] = deprecate($s, $st.deprecated);
        }
    }
    for (def e in $doc.enums) {
        if ($e.exported and not $e.internal) {
            def s as Symbol init blankSymbol($src, $mod, $e.name, "enum");
            $s.signature = ["def enum " + $s.qualified];
            $s.summary = $e.summary;
            $s.doc = $e.description;
            $s.since = $e.since;
            $s.prose = $prose;
            $out[] = deprecate($s, $e.deprecated);
        }
    }
    for (def c in $doc.consts) {
        if ($c.exported and not $c.internal) {
            def s as Symbol init blankSymbol($src, $mod, $c.name, "constant");
            $s.signature = [$s.qualified + " as " + $c.type];
            $s.summary = $c.summary;
            $s.doc = $c.description;
            $s.since = $c.since;
            $s.prose = $prose;
            $out[] = deprecate($s, $c.deprecated);
        }
    }
    return $out;
}

# --- deprecated and removed names ---

# symbolIndex maps "source qualified" to the symbol's position.
func symbolIndex(syms as list of Symbol) as map of string to int {
    def idx as map of string to int;
    for (def i in 0..len($syms)) {
        $idx[$syms[$i].source + " " + $syms[$i].qualified] = $i;
    }
    return $idx;
}

# parentOf is the symbol a shape or field change belongs to: `net.readAll/2`
# -> `net.readAll`, `http.Options.caCert` -> `http.Options`.
func parentOf(name as string, kind as string) as string {
    if ($kind == "shape") {
        return $name[..strings.lastIndexOf($name, "/")];
    }
    return $name[..strings.lastIndexOf($name, ".")];
}

/**
 * The symbols and sources being assembled, threaded through retire.
 * @field syms {list of Symbol} the symbols
 * @field srcs {map of string to Source} the sources by `source`
 */
def struct Parts {
    syms as list of Symbol,
    srcs as map of string to Source
};

# retire applies the deprecated (status "deprecated") or removed (status
# "removed") entries of the doc dump at ptr to the symbols and sources.
func retire(d as json.Value, ptr as string, status as string, parts as Parts) as Parts {
    def syms as list of Symbol init $parts.syms;
    def srcs as map of string to Source init $parts.srcs;
    def idx as map of string to int init symbolIndex($syms);
    for (def i in 0..json.length($d, $ptr)) {
        def r as json.Value init json.get($d, $ptr + "/{$i}");
        def source as string init json.asString($r, "/source");
        def name as string init json.asString($r, "/name");
        def kind as string init json.asString($r, "/kind");
        def instead as string init json.asString($r, "/instead");
        def release as string init json.asString($r, "/release");
        if ($kind == "module") {
            if (maps.has($srcs, $source)) {
                fail("removed module " + $name + " is still bundled");
            }
            def m as Source init blankSource($source, "module", $name);
            $m.status = $status;
            $m.instead = $instead;
            $m.release = $release;
            $srcs[$source] = $m;
        } elseif ($kind == "shape" or $kind == "field") {
            def parent as string init $source + " " + parentOf($name, $kind);
            if (not maps.has($idx, $parent)) {
                fail("the " + $kind + " " + $name + " belongs to no symbol");
            }
            $syms[$idx[$parent]].changes[] = Change{
                name: $name,
                kind: $kind,
                status: $status,
                instead: $instead,
                release: $release
            };
        } elseif ($kind == "function" and maps.has($idx, $source + " " + $name)) {
            if ($status == "removed") {
                fail("removed " + $name + " is still in " + $source);
            }
            def k as int init $idx[$source + " " + $name];
            $syms[$k].status = "deprecated";
            $syms[$k].instead = $instead;
            $syms[$k].release = $release;
        } elseif ($kind == "function") {
            if ($status != "removed") {
                fail("deprecated " + $name + " is not in " + $source);
            }
            def ns as string init $name[..strings.indexOf($name, ".")];
            def s as Symbol init blankSymbol($source, $ns, $name[len($ns) + 1..], "function");
            $s.status = "removed";
            $s.instead = $instead;
            $s.release = $release;
            if (maps.has($srcs, $source)) {
                $s.prose = $srcs[$source].prose;
            }
            $idx[$s.source + " " + $s.qualified] = len($syms);
            $syms[] = $s;
        } else {
            fail("unknown retired kind " + $kind + " of " + $name);
        }
    }
    return Parts{syms: $syms, srcs: $srcs};
}

# --- driver ---

func kindRank(kind as string) as string {
    def ranks as map of string to string init {
        "function": "1",
        "struct": "2",
        "enum": "3",
        "type": "4",
        "constant": "5"
    };
    return $ranks[$kind];
}

func symbolKey(s as Symbol) {
    return $s.source + " " + kindRank($s.kind) + " " + $s.name;
}

func sourceKey(s as Source) {
    return $s.source;
}

func generate(out as string) {
    def d as json.Value init readDoc();
    def srcs as map of string to Source;
    for (def k in ["/builtins", "/constants", "/structs"]) {
        for (def i in 0..json.length($d, $k)) {
            def lib as string init json.asString($d, $k + "/{$i}/lib");
            if (not maps.has($srcs, "lib:" + $lib)) {
                $srcs["lib:" + $lib] = libraryPage($lib);
            }
        }
    }
    $srcs = libraryNotes($d, $srcs);
    def syms as list of Symbol init librarySymbols($d, $srcs);
    def texts as map of string to string;
    for (def mod in entryModules()) {
        $texts[$mod] = withPartials(fs.readString(path.join(MODDIR, $mod + ".j")));
    }
    def full as map of string to bool init fullModules($texts);
    for (def mod in entryModules()) {
        def doc as docblock.FileDoc init docblock.parse($texts[$mod]);
        def s as Source init blankSource("module:" + $mod, "module", $mod);
        $s.summary = $doc.module.summary;
        $s.doc = $doc.module.description;
        $s.full = $full[$mod];
        $s.note = $doc.module.note;
        $s.api = "docs/api/" + $mod + ".md";
        if (fs.exists("docs/modules/" + $mod + ".md")) {
            $s.prose = "docs/modules/" + $mod + ".md";
        }
        if ($doc.module.deprecated != "") {
            $s.status = "deprecated";
            $s.instead = $doc.module.deprecated;
        }
        $srcs["module:" + $mod] = $s;
        $syms = lists.concat($syms, moduleSymbols($mod, $doc, $s.prose));
    }
    def parts as Parts init Parts{syms: $syms, srcs: $srcs};
    $parts = retire($d, "/deprecated", "deprecated", $parts);
    $parts = retire($d, "/removed", "removed", $parts);
    def index as Index init Index{
        format: FORMAT,
        version: meta.VERSION,
        sources: lists.sortBy(maps.values($parts.srcs), sourceKey),
        symbols: lists.sortBy($parts.syms, symbolKey)
    };
    def dir as string init path.dir($out);
    if ($dir != "" and $dir != ".") {
        fs.mkdirAll($dir);
    }
    fs.writeString($out, json.encodePretty($index) + "\n");
    io.printf("wrote %s: %d sources, %d symbols\n", $out, len($index.sources), len($index.symbols));
}

if (len(os.ARGS) > 2) {
    fail("usage: jennifer run scripts/gen-symbols.j [OUT]");
}
def target as string init DEFAULT_OUT;
if (len(os.ARGS) == 2) {
    $target = os.ARGS[1];
}
generate($target);
