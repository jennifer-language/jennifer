#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Build the API search site (api.jennifer-lang.dev, M31.21) from the symbol
 * indexes of several interpreter versions: the `jennifer-<tag>-symbols.json`
 * asset of each release and the index docs.yml generates for `main`.
 *
 * Run from the repository root:
 *   jennifer run scripts/gen-api-site.j [--docs=URL] OUTDIR [LABEL=]FILE...
 *
 * Each FILE is a symbols.json (scripts/gen-symbols.j); LABEL names its version
 * in the site (default: the interpreter version the file records), so `main`
 * can stand for a development build. A file of another format version, two
 * files of one version or label, and a non-empty OUTDIR are errors. --docs is
 * the documentation site that the prose links point into (default
 * https://jennifer-lang.dev/).
 *
 * The site is static: OUTDIR/index.html searches in the browser (bare or
 * qualified name and any part of it, filtered by kind and source) over
 * OUTDIR/data/<label>.js; OUTDIR/<label>/ holds one page per library and
 * module with an anchor per symbol (`#<kind>-<name>`).
 */

use io;
use fs;
use os;
use path;
use strings;
use lists;
use maps;
use json;
use regex;

import "../modules/html.j" as html;
import "../modules/semver.j" as semver;

# The symbols.json layout this builder reads (scripts/gen-symbols.j FORMAT).
def const FORMAT as int init 1;
def const DEFAULT_DOCS as string init "https://jennifer-lang.dev/";
def const LABEL_PATTERN as string init '^[a-z0-9][a-z0-9.+-]*$';

/**
 * One indexed version.
 * @field label {string} its name in the site and its directory
 * @field version {string} the interpreter version the file records
 * @field index {json.Value} the whole symbols.json
 */
def struct Release {
    label as string,
    version as string,
    index as json.Value
};

func fail(msg as string) {
    throw Error{kind: "gen", message: "gen-api-site: " + $msg};
}

func esc(s as string) as string {
    return html.escape($s);
}

# inline renders doc text: HTML-escaped, `code` spans as <code>, blank lines
# as paragraph breaks.
func inline(s as string) as string {
    def parts as list of string init strings.split($s, "`");
    def out as list of string;
    for (def i in 0..len($parts)) {
        if ($i % 2 == 1 and $i < len($parts) - 1) {
            $out[] = "<code>" + esc($parts[$i]) + "</code>";
        } elseif ($i % 2 == 1) {
            $out[] = esc("`" + $parts[$i]);
        } else {
            $out[] = esc($parts[$i]);
        }
    }
    return strings.join($out, "");
}

func paragraphs(s as string) as string {
    def out as list of string;
    for (def p in strings.split(strings.trim($s), "\n\n")) {
        if (strings.trim($p) != "") {
            $out[] = "<p>" + inline(strings.trim($p)) + "</p>";
        }
    }
    return strings.join($out, "\n");
}

# docsUrl maps a repository path (`docs/libraries/strings.md`) to its page on
# the documentation site.
func docsUrl(docs as string, file as string) as string {
    if (not strings.startsWith($file, "docs/") or not strings.endsWith($file, ".md")) {
        fail("prose link " + $file + " is not a docs/*.md page");
    }
    return $docs + $file[5..len($file) - 3] + ".html";
}

func anchor(kind as string, name as string) as string {
    return $kind + "-" + $name;
}

# pageOf is a source's page within its version directory.
func pageOf(source as string) as string {
    if (strings.startsWith($source, "lib:")) {
        return "lib-" + $source[4..] + ".html";
    }
    if (strings.startsWith($source, "module:")) {
        return "module-" + $source[7..] + ".html";
    }
    fail("unknown source " + $source);
    return "";
}

# --- loading ---

func load(arg as string) as Release {
    def label as string init "";
    def file as string init $arg;
    def eq as int init strings.indexOf($arg, "=");
    if ($eq >= 0) {
        $label = $arg[..$eq];
        $file = $arg[$eq + 1..];
    }
    def idx as json.Value init json.decode(fs.readString($file));
    if (json.typeOf($idx, "/format") != "int" or json.asInt($idx, "/format") != FORMAT) {
        fail($file + ": not a symbols.json of format {FORMAT}");
    }
    def version as string init json.asString($idx, "/version");
    if (not semver.isValid($version)) {
        fail($file + ": version " + $version + " is not a release or development version");
    }
    if ($label == "") {
        $label = $version;
    }
    if (not regex.matches(LABEL_PATTERN, $label)) {
        fail("label " + $label + " must match " + LABEL_PATTERN);
    }
    return Release{label: $label, version: $version, index: $idx};
}

func symKey(sym as json.Value) as string {
    return json.asString($sym, "/source") + " " + json.asString($sym, "/kind") + " " +
        json.asString($sym, "/qualified");
}

# sinceMap gives each symbol the first version (oldest first) that has it
# and does not list it as removed (none for the oldest); a doc comment's
# @since wins.
func sinceMap(rels as list of Release) as map of string to string {
    def out as map of string to string;
    for (def r in $rels) {
        for (def i in 0..json.length($r.index, "/symbols")) {
            def sym as json.Value init json.get($r.index, "/symbols/{$i}");
            def key as string init symKey($sym);
            if (json.asString($sym, "/status") != "removed" and not maps.has($out, $key)) {
                $out[$key] = $r.version;
            }
        }
    }
    # The oldest index cannot tell when its symbols arrived: they get none.
    def oldest as string init $rels[0].version;
    def kept as map of string to string;
    for (def key in maps.keys($out)) {
        if ($out[$key] != $oldest) {
            $kept[$key] = $out[$key];
        }
    }
    return $kept;
}

# --- pages ---

func head(title as string, root as string) as string {
    return "<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n" +
        "<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n" +
        "<title>" + esc($title) + "</title>\n" +
        "<link rel=\"stylesheet\" href=\"" + $root + "site.css\">\n</head>\n<body>\n";
}

# versionLinks links every version's directory, the current one in bold.
func versionLinks(rels as list of Release, current as string, root as string) as string {
    def links as list of string;
    for (def r in $rels) {
        if ($r.label == $current) {
            $links[] = "<strong>" + esc($r.label) + "</strong>";
        } else {
            $links[] = '<a href="' + $root + esc($r.label) + '/index.html">' + esc($r.label) +
                "</a>";
        }
    }
    return strings.join($links, " ");
}

func nav(rels as list of Release, current as string, root as string) as string {
    return '<nav><a href="' + $root + 'index.html">Search</a> | versions: ' +
        versionLinks($rels, $current, $root) + "</nav>\n";
}

func statusBadge(node as json.Value, prefix as string) as string {
    def status as string init json.asString($node, "/status");
    def instead as string init json.asString($node, "/instead");
    def release as string init json.asString($node, "/release");
    if ($status == "current") {
        return "";
    }
    def text as string init "<strong>" + esc($prefix + $status) + "</strong>";
    if ($release != "") {
        if ($status == "removed") {
            $text = $text + " in " + esc($release);
        } else {
            $text = $text + ", removed in " + esc($release);
        }
    }
    if ($instead != "") {
        $text = $text + ": " + inline($instead);
    }
    return '<p class="status ' + esc($status) + '">' + $text + "</p>\n";
}

func defList(title as string, node as json.Value, ptr as string) as string {
    if (json.length($node, $ptr) == 0) {
        return "";
    }
    def out as list of string;
    $out[] = "<h4>" + esc($title) + "</h4>\n<dl>";
    for (def i in 0..json.length($node, $ptr)) {
        def item as json.Value init json.get($node, $ptr + "/{$i}");
        def term as string init "";
        if (json.has($item, "/name")) {
            $term = json.asString($item, "/name") + " as ";
        }
        $out[] = "<dt><code>" + esc($term + json.asString($item, "/type")) + "</code></dt><dd>" +
            inline(json.asString($item, "/description")) + "</dd>";
    }
    $out[] = "</dl>\n";
    return strings.join($out, "\n");
}

func symbolSection(sym as json.Value, since as map of string to string) as string {
    def kind as string init json.asString($sym, "/kind");
    def name as string init json.asString($sym, "/name");
    def out as list of string;
    $out[] = '<section class="sym" id="' + esc(anchor($kind, $name)) + '">';
    $out[] = '<h3><a href="#' + esc(anchor($kind, $name)) + '">' +
        esc(json.asString($sym, "/qualified")) + '</a> <span class="kind">' + esc($kind) +
        "</span></h3>";
    def sigs as list of string init json.asStrings($sym, "/signature");
    if (len($sigs) > 0) {
        $out[] = "<pre>" + esc(strings.join($sigs, "\n")) + "</pre>";
    }
    $out[] = statusBadge($sym, "");
    def meta as list of string;
    def key as string init symKey($sym);
    if (json.asString($sym, "/since") != "") {
        $meta[] = "since " + esc(json.asString($sym, "/since"));
    } elseif (maps.has($since, $key)) {
        $meta[] = "new in " + esc($since[$key]);
    }
    if (len($meta) > 0) {
        $out[] = '<p class="meta">' + strings.join($meta, ", ") + "</p>";
    }
    if (json.asString($sym, "/summary") != "") {
        $out[] = "<p>" + inline(json.asString($sym, "/summary")) + "</p>";
    }
    $out[] = paragraphs(json.asString($sym, "/doc"));
    $out[] = defList("Parameters", $sym, "/params");
    if (json.asString($sym, "/returns/type") != "") {
        $out[] = "<h4>Returns</h4>\n<dl><dt><code>" + esc(json.asString($sym, "/returns/type")) +
            "</code></dt><dd>" + inline(json.asString($sym, "/returns/description")) + "</dd></dl>";
    }
    $out[] = defList("Throws", $sym, "/throws");
    $out[] = defList("Fields", $sym, "/fields");
    for (def ex in json.asStrings($sym, "/examples")) {
        $out[] = '<pre class="example">' + esc($ex) + "</pre>";
    }
    for (def i in 0..json.length($sym, "/changes")) {
        def ch as json.Value init json.get($sym, "/changes/{$i}");
        $out[] = statusBadge(
            $ch,
            json.asString($ch, "/kind") + " " + json.asString($ch, "/name") + " ");
    }
    $out[] = "</section>\n";
    return strings.join($out, "\n");
}

func sourcePage(
    rels as list of Release,
    r as Release,
    src as json.Value,
    syms as list of json.Value,
    since as map of string to string,
    docs as string) as string {
    def name as string init json.asString($src, "/name");
    def kind as string init json.asString($src, "/kind");
    def out as list of string;
    $out[] = head($name + " (" + $kind + ") - Jennifer " + $r.label + " API", "../");
    $out[] = nav($rels, $r.label, "../");
    $out[] = "<main>\n<h1><code>" + esc($name) + "</code> <span class=\"kind\">" + esc($kind) +
        "</span></h1>";
    $out[] = statusBadge($src, "");
    if (json.asString($src, "/summary") != "") {
        $out[] = "<p>" + inline(json.asString($src, "/summary")) + "</p>";
    }
    $out[] = paragraphs(json.asString($src, "/doc"));
    def how as string init "<code>use " + esc($name) + ";</code>";
    if ($kind == "module") {
        $how = "<code>import \"" + esc($name) + ".j\" as " + esc($name) + ";</code>";
    }
    def links as list of string;
    if (json.asString($src, "/prose") != "") {
        $links[] = '<a href="' + esc(docsUrl($docs, json.asString($src, "/prose"))) +
            '">prose page</a>';
    }
    if (json.asString($src, "/api") != "") {
        $links[] = '<a href="' + esc(docsUrl($docs, json.asString($src, "/api"))) +
            '">API reference in the book</a>';
    }
    $out[] = '<p class="meta">' + $how + " " + strings.join($links, " | ") + "</p>";
    if (len($syms) > 0) {
        $out[] = "<h2>Contents</h2>\n<ul class=\"toc\">";
        for (def s in $syms) {
            $out[] = '<li><a href="#' +
                esc(anchor(json.asString($s, "/kind"), json.asString($s, "/name"))) + '">' +
                esc(json.asString($s, "/name")) + '</a> <span class="kind">' +
                esc(json.asString($s, "/kind")) + "</span> " +
                inline(json.asString($s, "/summary")) +
                "</li>";
        }
        $out[] = "</ul>\n<h2>Symbols</h2>";
    }
    for (def s in $syms) {
        $out[] = symbolSection($s, $since);
    }
    $out[] = "</main>\n</body>\n</html>\n";
    return strings.join($out, "\n");
}

# sourceBadge marks a deprecated or removed library or module in a listing.
func sourceBadge(src as json.Value) as string {
    def status as string init json.asString($src, "/status");
    if ($status == "current") {
        return "";
    }
    return " <span class=\"kind\">" + esc($status) + "</span>";
}

func versionPage(rels as list of Release, r as Release) as string {
    def out as list of string;
    $out[] = head("Jennifer " + $r.label + " API", "../");
    $out[] = nav($rels, $r.label, "../");
    $out[] = "<main>\n<h1>Jennifer " + esc($r.label) + "</h1>\n<p class=\"meta\">interpreter " +
        esc($r.version) + "</p>";
    for (def kind in ["library", "module"]) {
        $out[] = "<h2>" + esc($kind) + "s</h2>\n<table>";
        for (def i in 0..json.length($r.index, "/sources")) {
            def src as json.Value init json.get($r.index, "/sources/{$i}");
            if (json.asString($src, "/kind") == $kind) {
                $out[] = '<tr><td><a href="' + esc(pageOf(json.asString($src, "/source"))) +
                    '"><code>' + esc(json.asString($src, "/name")) + "</code></a>" +
                    sourceBadge($src) +
                    "</td><td>" + inline(json.asString($src, "/summary")) + "</td></tr>";
            }
        }
        $out[] = "</table>";
    }
    $out[] = "</main>\n</body>\n</html>\n";
    return strings.join($out, "\n");
}

# searchData is a version's search index as a script: compact entries the
# search page filters in the browser.
func searchData(r as Release) as string {
    def entries as list of map of string to string;
    for (def i in 0..json.length($r.index, "/symbols")) {
        def sym as json.Value init json.get($r.index, "/symbols/{$i}");
        def source as string init json.asString($sym, "/source");
        $entries[] = {
            "q": json.asString($sym, "/qualified"),
            "n": json.asString($sym, "/name"),
            "k": json.asString($sym, "/kind"),
            "s": $source,
            "t": json.asString($sym, "/status"),
            "d": json.asString($sym, "/summary"),
            "u": $r.label + "/" + pageOf($source) + "#" +
                anchor(json.asString($sym, "/kind"), json.asString($sym, "/name"))
        };
    }
    # json.encode escapes <, > and &, so the data cannot close the script.
    return 'window.JSYM = window.JSYM || {};' + "\nwindow.JSYM[" + json.encode($r.label) + "] = " +
        json.encode($entries) + ";\n";
}

func searchPage(rels as list of Release, opening as string) as string {
    def opts as list of string;
    for (def r in lists.reverse($rels)) {
        def sel as string init "";
        if ($r.label == $opening) {
            $sel = " selected";
        }
        $opts[] = '<option value="' + esc($r.label) + '"' + $sel + ">" + esc($r.label) +
            "</option>";
    }
    return head("Jennifer API search", "") + '<main>\n<h1>Jennifer API</h1>\n' +
        '<form id="f" onsubmit="return false">\n' +
        '<input id="q" type="search" placeholder="trim, strings.tr, csv.parse" autofocus> ' +
        '<select id="ver" aria-label="version">' + strings.join($opts, "") + "</select> " +
        '<select id="kind" aria-label="kind"><option value="">every kind</option>' +
        '<option>function</option><option>struct</option><option>enum</option>' +
        '<option>type</option><option>constant</option></select> ' +
        '<select id="src" aria-label="source"></select>\n</form>\n' +
        '<p id="count" class="meta"></p>\n<ol id="results"></ol>\n' +
        '<p class="meta">Browse a version: ' + versionLinks($rels, "", "") + "</p>\n</main>\n" +
        "<script>\n" + SEARCH_JS + "</script>\n</body>\n</html>\n";
}

def const SITE_CSS as string init ':root { color-scheme: light dark; --fg: #1d1d1f; --bg: #fff; --muted: #666; --line: #ddd; --accent: #6a3d9a; --code: #f4f2f7; }
@media (prefers-color-scheme: dark) { :root { --fg: #e8e6ea; --bg: #17161a; --muted: #a09ca6; --line: #333; --accent: #c3a3ec; --code: #242229; } }
body { margin: 0; padding: 0 16px; background: var(--bg); color: var(--fg); font: 16px/1.5 system-ui, sans-serif; }
main, nav { max-width: 60rem; margin: 0 auto; }
nav { padding: 12px 0; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
a { color: var(--accent); }
code, pre { font-family: ui-monospace, monospace; background: var(--code); }
code { padding: 0 3px; border-radius: 3px; }
pre { padding: 8px 12px; overflow-x: auto; border-radius: 4px; }
.kind, .meta { color: var(--muted); font-size: 0.9em; font-weight: normal; }
.sym { border-top: 1px solid var(--line); padding-top: 4px; }
.status { padding: 4px 8px; border-left: 4px solid #c90; }
.status.removed { border-color: #c33; }
table { border-collapse: collapse; width: 100%; }
td { border-bottom: 1px solid var(--line); padding: 4px 8px; vertical-align: top; }
input, select { font: inherit; padding: 4px; max-width: 100%; }
#q { width: 20rem; max-width: 100%; }
#results li { margin: 4px 0; }
';

def const SEARCH_JS as string init '(function () {
  "use strict";
  var q = document.getElementById("q"), ver = document.getElementById("ver");
  var kind = document.getElementById("kind"), src = document.getElementById("src");
  var out = document.getElementById("results"), count = document.getElementById("count");
  var LIMIT = 200;
  function data() { return (window.JSYM || {})[ver.value]; }
  function load(then) {
    if (data()) { then(); return; }
    var s = document.createElement("script");
    s.src = "data/" + encodeURIComponent(ver.value) + ".js";
    s.onload = then;
    s.onerror = function () { count.textContent = "could not load the index of " + ver.value; };
    document.head.appendChild(s);
  }
  function fillSources() {
    var keep = src.value, seen = {}, list = [];
    data().forEach(function (e) { if (!seen[e.s]) { seen[e.s] = true; list.push(e.s); } });
    list.sort();
    src.textContent = "";
    [["", "every source"], ["lib:", "libraries"], ["module:", "modules"]].concat(
      list.map(function (s) { return [s, s]; })).forEach(function (p) {
      var o = document.createElement("option");
      o.value = p[0]; o.textContent = p[1];
      src.appendChild(o);
    });
    src.value = seen[keep] || keep === "lib:" || keep === "module:" ? keep : "";
  }
  function rank(e, t) {
    var n = e.n.toLowerCase(), qn = e.q.toLowerCase();
    if (n === t || qn === t) { return 0; }
    if (n.indexOf(t) === 0 || qn.indexOf(t) === 0) { return 1; }
    if (n.indexOf(t) >= 0 || qn.indexOf(t) >= 0) { return 2; }
    return -1;
  }
  function run() {
    var t = q.value.trim().toLowerCase(), k = kind.value, s = src.value, hits = [];
    data().forEach(function (e) {
      if (k && e.k !== k) { return; }
      if (s && !(s.slice(-1) === ":" ? e.s.indexOf(s) === 0 : e.s === s)) { return; }
      var r = t === "" ? 3 : rank(e, t);
      if (r >= 0) { hits.push([r, e]); }
    });
    hits.sort(function (a, b) { return a[0] - b[0] || (a[1].q < b[1].q ? -1 : a[1].q > b[1].q ? 1 : 0); });
    out.textContent = "";
    hits.slice(0, LIMIT).forEach(function (h) {
      var e = h[1], li = document.createElement("li"), a = document.createElement("a");
      a.href = e.u; a.textContent = e.q;
      li.appendChild(a);
      var m = document.createElement("span");
      m.className = "kind";
      m.textContent = " " + e.k + (e.t !== "current" ? ", " + e.t : "") + " ";
      li.appendChild(m);
      li.appendChild(document.createTextNode(e.d));
      out.appendChild(li);
    });
    count.textContent = hits.length + " match" + (hits.length === 1 ? "" : "es") +
      (hits.length > LIMIT ? ", the first " + LIMIT + " shown" : "");
    var p = new URLSearchParams();
    if (q.value) { p.set("q", q.value); }
    p.set("v", ver.value);
    if (k) { p.set("k", k); }
    if (s) { p.set("s", s); }
    history.replaceState(null, "", "?" + p.toString());
  }
  var init = new URLSearchParams(location.search);
  if (init.get("v")) { ver.value = init.get("v"); }
  if (init.get("q")) { q.value = init.get("q"); }
  if (init.get("k")) { kind.value = init.get("k"); }
  function refresh() { load(function () { fillSources(); run(); }); }
  load(function () { fillSources(); if (init.get("s")) { src.value = init.get("s"); } run(); });
  q.addEventListener("input", function () { if (data()) { run(); } });
  kind.addEventListener("change", function () { if (data()) { run(); } });
  src.addEventListener("change", function () { if (data()) { run(); } });
  ver.addEventListener("change", refresh);
})();
';

# --- driver ---

# sortReleases orders the releases oldest first by their versions.
func sortReleases(rels as list of Release) as list of Release {
    def out as list of Release;
    for (def r in $rels) {
        def at as int init len($out);
        for (def i in 0..len($out)) {
            if ($at == len($out) and
                semver.compare(semver.parse($r.version), semver.parse($out[$i].version)) < 0) {
                $at = $i;
            }
        }
        $out = lists.concat(lists.concat($out[..$at], [$r]), $out[$at..]);
    }
    return $out;
}

func build(outdir as string, docs as string, args as list of string) {
    if (fs.exists($outdir) and (not fs.isDir($outdir) or len(fs.list($outdir)) > 0)) {
        fail($outdir + " exists and is not an empty directory");
    }
    def rels as list of Release;
    def labels as map of string to bool;
    def versions as map of string to bool;
    for (def a in $args) {
        def r as Release init load($a);
        if (maps.has($labels, $r.label) or maps.has($versions, $r.version)) {
            fail("version " + $r.version + " (label " + $r.label + ") is given twice");
        }
        $labels[$r.label] = true;
        $versions[$r.version] = true;
        $rels[] = $r;
    }
    $rels = sortReleases($rels);
    def since as map of string to string init sinceMap($rels);
    # The search opens on the newest release; on the newest index when no
    # release is given.
    def opening as string init $rels[len($rels) - 1].label;
    for (def r in $rels) {
        if (semver.parse($r.version).prerelease == "") {
            $opening = $r.label;
        }
    }
    fs.mkdirAll(path.join($outdir, "data"));
    fs.writeString(path.join($outdir, "site.css"), SITE_CSS);
    fs.writeString(path.join($outdir, "index.html"), searchPage($rels, $opening));
    def pages as int init 0;
    for (def r in $rels) {
        def dir as string init path.join($outdir, $r.label);
        fs.mkdirAll($dir);
        fs.writeString(path.join($outdir, "data", $r.label + ".js"), searchData($r));
        fs.writeString(path.join($dir, "index.html"), versionPage($rels, $r));
        def bySource as map of string to list of json.Value;
        for (def i in 0..json.length($r.index, "/symbols")) {
            def sym as json.Value init json.get($r.index, "/symbols/{$i}");
            def source as string init json.asString($sym, "/source");
            if (not maps.has($bySource, $source)) {
                $bySource[$source] = [];
            }
            $bySource[$source][] = $sym;
        }
        for (def i in 0..json.length($r.index, "/sources")) {
            def src as json.Value init json.get($r.index, "/sources/{$i}");
            def source as string init json.asString($src, "/source");
            def syms as list of json.Value;
            if (maps.has($bySource, $source)) {
                $syms = $bySource[$source];
            }
            fs.writeString(
                path.join($dir, pageOf($source)),
                sourcePage($rels, $r, $src, $syms, $since, $docs));
            $pages = $pages + 1;
        }
    }
    io.printf("wrote %s: %d versions, %d pages\n", $outdir, len($rels), $pages);
}

def docsBase as string init DEFAULT_DOCS;
def rest as list of string;
for (def a in os.ARGS[1..]) {
    if (strings.startsWith($a, "--docs=")) {
        $docsBase = $a[7..];
        if (not strings.endsWith($docsBase, "/") or html.safeUrl($docsBase) != $docsBase) {
            fail("--docs must be an http(s) URL ending in /");
        }
    } elseif (strings.startsWith($a, "-")) {
        fail("unknown option " + $a);
    } else {
        $rest[] = $a;
    }
}
if (len($rest) < 2) {
    fail("usage: jennifer run scripts/gen-api-site.j [--docs=URL] OUTDIR [LABEL=]FILE...");
}
build($rest[0], $docsBase, $rest[1..]);
