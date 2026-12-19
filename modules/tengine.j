# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * A small text template engine for lightweight CMS-style rendering - a subset of
 * Go's `text/template` (the Go / Hugo style), evaluated directly over a
 * `json.Value` data tree. `render` parses each template it reaches once, into a
 * flat node table, and then walks it, so a malformed template throws before any
 * output and a `range` body is not re-scanned per element. Dotted paths resolve
 * against the current node one key per segment (`.a.b` reads key `a`, then key
 * `b`; `.` is the current node); `$` is the root node, `$var` a variable; a
 * missing key renders as empty.
 *
 * SECURITY: output is **not** auto-escaped (this is `text/template`, not
 * `html/template`). Rendering untrusted data into an HTML page is an XSS hole
 * unless you escape it yourself: pipe every value that reaches HTML through the
 * `html` pipe (`{{ .userInput | html }}`), or escape upstream. The engine will
 * emit whatever the data contains, `<script>` included.
 *
 * Actions: value output; `if` / `else if` / `else` with the comparison / boolean
 * functions `eq` `ne` `lt` `le` `gt` `ge` `and` `or` `not` (parenthesised
 * nesting allowed); `range` (with an optional `$i, $e :=` index / element bind)
 * and `with`, each with an `else`; variable assignment `{{ $x := PIPE }}`;
 * `{{ define }}` / `{{ template }}` / `{{ block }}` layout inheritance;
 * `{{/* comments */}}`; `{{-` / `-}}` whitespace-trim markers; and output pipes
 * `upper` `lower` `title` `trim` `html` `urlize` `default` `truncate` `join`
 * `len`. Over the compiled-in `json` / `strings` / `lists` / `maps` / `convert`
 * libraries, so it runs on **both** binaries.
 * @module tengine
 * @note Not auto-escaped: pipe HTML through `html`.
 * @example
 * use json;
 * import "tengine.j" as tengine;
 *
 * def set as tengine.Set init tengine.newSet();
 * $set = tengine.add($set, "base", '<h1>{{ .title }}</h1>{{ template "body" . }}');
 * $set = tengine.add($set, "page", '{{ define "body" }}<p>{{ .msg | html }}</p>{{ end }}');
 * def out as string init tengine.render($set, "base", json.decode('{"title":"Hi","msg":"a<b"}'));
 * # out == "<h1>Hi</h1><p>a&lt;b</p>"
 */
use json;
use strings;
use lists;
use maps;
use math;
use convert;
use kv;
use regex;
use io;

/**
 * A value-semantic set of named template sources (kept as two parallel lists).
 * Build it with `newSet`, populate it with `add`, and render an entry with
 * `render`.
 * @field names {list of string} the template names
 * @field sources {list of string} the template sources, positionally paired with `names`
 */
export def struct Set {
    names as list of string,
    sources as list of string
};

# The two halves of a control body, plus the index of the source just after the
# closing `{{ end }}` (into the shared rune list, so the caller resumes by setting
# its cursor - not by rebuilding the remaining template).
def struct BlockParts {
    thenPart as string,
    elsePart as string,
    remainderStart as int
};

# A parsed `"name" arg` tail of a template / block / define action.
def struct NameArg {
    name as string,
    arg as string
};

# One step of the recursive expression evaluator: a value and the token index
# just past what it consumed.
def struct Eval {
    value as json.Value,
    pos as int
};

# The `$i, $e :=` binding parsed off a `range` action (empty names = none).
def struct RangeVars {
    indexVar as string,
    elemVar as string,
    source as string
};

# The evolving state of a `{{ else }}` / `{{ else if }}` split inside takeBlock.
def struct ElseState {
    inElse as bool,
    opened as int,
    elsePart as string
};

# One parsed action or text run. `kind` is "text", "output", "assign", "if",
# "with", "range", "template", "block" or "define"; `text` holds the literal
# text, the assigned variable or the template name; `pipe` the pipeline, one
# token list per stage; `body` / `elseBody` index Prog.bodies (-1 for none).
def struct Node {
    kind as string,
    text as string,
    pipe as list of list of string,
    indexVar as string,
    elemVar as string,
    body as int,
    elseBody as int
};

# A parsed template: a flat node table, the bodies as lists of node indices
# (body 0 is the top level), and the template names it includes.
def struct Prog {
    nodes as list of Node,
    bodies as list of list of int,
    refs as list of string
};

# The lexed actions and text runs of one template, in source order.
def struct Lexed {
    items as list of string,
    isText as list of bool
};

# The recursive-descent parser state, threaded through its helpers. `stop` is
# how the last body ended ("eof", "end" or "else"), `stopRest` the tail of that
# else (`if C` in `{{ else if C }}`), `body` the index of the body just parsed.
def struct Parser {
    items as list of string,
    isText as list of bool,
    pos as int,
    prog as Prog,
    stop as string,
    stopRest as string,
    body as int
};

# Everything a render shares: the set, one Prog per set entry (parsed when the
# render reaches it), and the render-wide budget counters.
def struct Ctx {
    set as Set,
    progs as list of Prog,
    budget as kv.Store
};

# A parsed printf verb spec (`%[-][0][width][.prec]verb`) and the format position
# just past it.
def struct Verb {
    verb as string,
    width as int,
    leftAlign as bool,
    zeroPad as bool,
    prec as int,
    pos as int
};

# Nesting cap for exec's recursion: control blocks, template / block includes,
# and range bodies all re-enter exec one level deeper. A template that includes
# itself (directly or through a partner) would otherwise recurse until the
# interpreter's stack dies - a fatal crash, not a catchable error. 256 levels
# is far beyond any legitimate page.
def const MAX_NESTING as int init 256;

# MAX_OUTPUT_BYTES bounds the TOTAL output a single render may produce, across
# every template / block expansion. MAX_NESTING bounds recursion depth, not work:
# a chain where each template includes the previous one twice renders 2^depth
# leaf copies at a shallow depth (a "billion laughs"), so the depth cap never
# fires. Counting produced output into a shared counter and throwing the moment
# it crosses this budget caps the work at O(budget) regardless of the nesting
# arithmetic. Generous (10 MiB) so no legitimate page is affected.
def const MAX_OUTPUT_BYTES as int init 10485760;

# The output budget does not bound work that produces no output: a value built
# by printf or a pipe and kept in a variable (`{{ $b := printf "%s%s" $a $a }}`
# doubles per action, 9 bytes rendered), or nested ranges with empty bodies.
# MAX_BUILD_BYTES bounds the characters built by printf and the string pipes
# plus the string values assigned to variables; MAX_STEPS bounds the actions
# evaluated plus the range iterations. Both are per render.
def const MAX_BUILD_BYTES as int init 67108864;
def const MAX_STEPS as int init 250000;

# MAX_FLOAT_PREC caps a `%f` precision: past 18 digits a float64 carries no
# more information, and the fixed-point rounding below needs 10^prec in an int.
def const MAX_FLOAT_PREC as int init 18;

# countOut adds a produced output fragment to the render-wide shared counter and
# throws when the running total crosses MAX_OUTPUT_BYTES. The counters live in a
# kv.Store whose handle is threaded through exec (a value-semantic copy of the
# handle still shares one backing map), so the total aggregates across every
# expansion - a per-call integer would reset on each sibling branch.
func countOut(budget as kv.Store, frag as string) {
    if (len($frag) == 0) {
        return;
    }
    def total as int init kv.incr($budget, "out", len($frag));
    if ($total > MAX_OUTPUT_BYTES) {
        throw Error{
            kind: "limit",
            message: "tengine: rendered output exceeds {MAX_OUTPUT_BYTES} bytes " +
                "(runaway template expansion?)"
        };
    }
    return;
}

# countBuilt charges `n` built characters against MAX_BUILD_BYTES.
func countBuilt(budget as kv.Store, n as int) {
    if ($n == 0) {
        return;
    }
    if (kv.incr($budget, "built", $n) > MAX_BUILD_BYTES) {
        throw Error{
            kind: "limit",
            message: "tengine: values built in one render exceed {MAX_BUILD_BYTES} characters"
        };
    }
    return;
}

# countStep charges one evaluated action or range iteration against MAX_STEPS.
func countStep(budget as kv.Store) {
    if (kv.incr($budget, "steps", 1) > MAX_STEPS) {
        throw Error{
            kind: "limit",
            message: "tengine: render exceeds {MAX_STEPS} actions and range iterations"
        };
    }
    return;
}

# fail throws a malformed-template error.
func fail(msg as string) {
    throw Error{kind: "tengine", message: "tengine: " + $msg};
}

# --- set construction (exported) --------------------------------------------

/**
 * Create an empty template set.
 * @return {Set} a fresh, empty set
 */
export func newSet() as Set {
    def names as list of string init [];
    def sources as list of string init [];
    return Set{names: $names, sources: $sources};
}

# addRaw stores one name -> source pair, returning a new Set. A name already in
# the set is replaced (the later definition wins); appending a duplicate would
# leave the first one in force and drop the new source without a word.
func addRaw(set as Set, name as string, src as string) {
    def s as Set init $set;
    def i as int init lists.indexOf($s.names, $name);
    if ($i >= 0) {
        $s.sources[$i] = $src;
        return $s;
    }
    $s.names[] = $name;
    $s.sources[] = $src;
    return $s;
}

# setHas reports whether the set holds a template of the given name.
func setHas(set as Set, name as string) {
    return lists.contains($set.names, $name);
}

# setGet returns the source of a named template, or "" if absent.
func setGet(set as Set, name as string) {
    def i as int init lists.indexOf($set.names, $name);
    if ($i < 0) {
        return "";
    }
    return $set.sources[$i];
}

/**
 * Add a template source under `name`, returning a new Set. Any top-level
 * `{{ define "x" }}...{{ end }}` blocks are pulled out and registered as their
 * own entries `x`, so a page can define the sections its base layout pulls in.
 * Whitespace-trim markers (`{{-` / `-}}`) are applied as the source is stored.
 * A name (or a `define`d name) already in the set is replaced.
 * @param set {Set} the set to extend
 * @param name {string} the template name
 * @param src {string} the template source text
 * @return {Set} a new Set with the template (and any `define`s) added
 * @throws {Error} kind "tengine" on an unterminated action
 */
export func add(set as Set, name as string, src as string) as Set {
    def s as Set init $set;
    # Actions are stripped out as the source is stored; the residual text
    # accumulates in a list and joins once, so a template with many actions is
    # not re-copied per action (O(N^2) in the source size).
    def residual as list of string init [];
    def text as string init trimMarkers($src);
    def ops as list of int init openPositions($text);
    if (len($ops) == 0) {
        return addRaw($s, $name, $text);
    }
    def cs as list of string init strings.chars($text);
    def n as int init len($cs);
    def pos as int init 0;
    def oc as int init 0;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            $residual[] = tSlice($cs, $pos, $n);
            break;
        }
        def pre as string init tSlice($cs, $pos, $i);
        def actionStart as int init $i + 2;
        def j as int init closeActionAt($cs, $actionStart);
        if ($j < 0) {
            throw Error{kind: "tengine", message: "tengine: unterminated action in " + $name};
        }
        def action as string init strings.trim(tSlice($cs, $actionStart, $j));
        def tailStart as int init $j + 2;
        if (firstWord($action) == "define") {
            $residual[] = $pre;
            def na as NameArg init parseNameArg("define", strings.trim(afterFirstWord($action)));
            def bp as BlockParts init takeBlock($ops, $oc, $cs, $tailStart);
            $s = addRaw($s, $na.name, $bp.thenPart);
            $pos = $bp.remainderStart;
        } else {
            $residual[] = $pre + '{{' + $action + '}}';
            $pos = $tailStart;
        }
    }
    return addRaw($s, $name, strings.join($residual, ""));
}

# --- rendering (exported) ---------------------------------------------------

/**
 * Render the named template against a `json.Value` data tree. The entry and
 * every template it includes are parsed first, so a malformed one throws
 * before any output is produced.
 * @param set {Set} the template set
 * @param entry {string} the name of the template to render
 * @param data {json.Value} the root data node
 * @return {string} the rendered output
 * @throws {Error} kind "tengine" if `entry` (or a referenced template) is absent
 *   or a template is malformed; kind "limit" when a render cap is reached
 */
export func render(set as Set, entry as string, data as json.Value) as string {
    if (not setHas($set, $entry)) {
        throw Error{kind: "tengine", message: "tengine: no such template: " + $entry};
    }
    def progs as list of Prog init [];
    def done as list of bool init [];
    for (def k in 0..len($set.names)) {
        $progs[] = emptyProg();
        $done[] = false;
    }
    def queue as list of string init [$entry];
    def qi as int init 0;
    while ($qi < len($queue)) {
        def ti as int init lists.indexOf($set.names, $queue[$qi]);
        $qi = $qi + 1;
        if ($ti >= 0 and not $done[$ti]) {
            $done[$ti] = true;
            $progs[$ti] = compile($set.sources[$ti]);
            for (def r in $progs[$ti].refs) {
                $queue[] = $r;
            }
        }
    }
    # A fresh render-wide budget, shared (by handle) through every expansion so
    # the caps bound the total work, not just depth.
    def budget as kv.Store init kv.open();
    defer kv.close($budget);
    kv.set($budget, "out", "0", 0);
    kv.set($budget, "built", "0", 0);
    kv.set($budget, "steps", "0", 0);
    def ctx as Ctx init Ctx{set: $set, progs: $progs, budget: $budget};
    return exec($ctx, lists.indexOf($set.names, $entry), 0, $data, $data, emptyVars(), 0);
}

# --- parsing (private) -------------------------------------------------------

func emptyProg() {
    def nodes as list of Node init [];
    def bodies as list of list of int init [];
    def refs as list of string init [];
    return Prog{nodes: $nodes, bodies: $bodies, refs: $refs};
}

func emptyPipe() {
    def p as list of list of string init [];
    return $p;
}

func newNode(kind as string) {
    return Node{
        kind: $kind,
        text: "",
        pipe: emptyPipe(),
        indexVar: "",
        elemVar: "",
        body: -1,
        elseBody: -1
    };
}

# lex splits a template source into its text runs and (trimmed) actions.
func lex(src as string) {
    def items as list of string init [];
    def isText as list of bool init [];
    def ops as list of int init openPositions($src);
    if (len($ops) == 0) {
        if (len($src) > 0) {
            $items[] = $src;
            $isText[] = true;
        }
        return Lexed{items: $items, isText: $isText};
    }
    def cs as list of string init strings.chars($src);
    def n as int init len($cs);
    def pos as int init 0;
    def oc as int init 0;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            if ($pos < $n) {
                $items[] = tSlice($cs, $pos, $n);
                $isText[] = true;
            }
            break;
        }
        if ($i > $pos) {
            $items[] = tSlice($cs, $pos, $i);
            $isText[] = true;
        }
        def j as int init closeActionAt($cs, $i + 2);
        if ($j < 0) {
            fail("unterminated action");
        }
        $items[] = strings.trim(tSlice($cs, $i + 2, $j));
        $isText[] = false;
        $pos = $j + 2;
    }
    return Lexed{items: $items, isText: $isText};
}

# compile parses one template source into a Prog.
func compile(src as string) {
    def lx as Lexed init lex($src);
    def p as Parser init Parser{
        items: $lx.items,
        isText: $lx.isText,
        pos: 0,
        prog: emptyProg(),
        stop: "",
        stopRest: "",
        body: -1
    };
    $p = parseBody($p, true);
    return $p.prog;
}

# newBody appends an empty body to the parser's Prog; its index is
# len(bodies) - 1.
func newBody(p as Parser) {
    def ints as list of int init [];
    $p.prog.bodies[] = $ints;
    return $p;
}

func addNode(p as Parser, b as int, n as Node) {
    $p.prog.nodes[] = $n;
    $p.prog.bodies[$b][] = len($p.prog.nodes) - 1;
    return $p;
}

# parseBody parses actions into a new body until EOF (top level only), an
# `{{ end }}` or an `{{ else ... }}`, recording which in `stop`.
func parseBody(p as Parser, top as bool) {
    $p = newBody($p);
    def b as int init len($p.prog.bodies) - 1;
    while (true) {
        if ($p.pos >= len($p.items)) {
            if (not $top) {
                fail('missing {{ end }}');
            }
            $p.stop = "eof";
            $p.body = $b;
            return $p;
        }
        def item as string init $p.items[$p.pos];
        def text as bool init $p.isText[$p.pos];
        $p.pos = $p.pos + 1;
        def kw as string init "";
        if (not $text) {
            $kw = firstWord($item);
        }
        if ($kw == "end" or $kw == "else") {
            checkStop($top, $kw, $item);
            $p.stop = $kw;
            $p.stopRest = strings.trim(afterFirstWord($item));
            $p.body = $b;
            return $p;
        }
        if ($kw == "if" or $kw == "with" or $kw == "range" or $kw == "block" or $kw == "define") {
            $p = parseControl($p, $b, $kw, strings.trim(afterFirstWord($item)));
        } elseif ($text or not strings.startsWith($item, "/*")) {
            def sn as Node init simpleNode($item, $text, $kw);
            if ($kw == "template") {
                $p.prog.refs[] = $sn.text;
            }
            $p = addNode($p, $b, $sn);
        }
    }
    return $p;
}

# checkStop rejects an `{{ end }}` / `{{ else }}` with nothing open, and an
# `{{ end }}` with trailing words.
func checkStop(top as bool, kw as string, item as string) {
    if ($kw == "else" and $top) {
        fail('{{ else }} outside if / with / range');
    }
    if ($kw == "end" and ($top or not ($item == "end"))) {
        fail('unexpected {{ ' + $item + ' }}');
    }
    return;
}

# simpleNode parses a text run or a template / assignment / output action.
func simpleNode(item as string, text as bool, kw as string) {
    if ($text) {
        def tn as Node init newNode("text");
        $tn.text = $item;
        return $tn;
    }
    if ($kw == "template") {
        def na as NameArg init parseNameArg($kw, strings.trim(afterFirstWord($item)));
        def n as Node init newNode("template");
        $n.text = $na.name;
        if (len($na.arg) > 0) {
            $n.pipe = parsePipeline($na.arg);
        }
        return $n;
    }
    if (regex.matches('^\$[^\s|()"\x27`]*\s*:=', $item)) {
        return parseAssign($item);
    }
    def on as Node init newNode("output");
    $on.pipe = parsePipeline($item);
    return $on;
}

# parseAssign parses `$name := PIPELINE`.
func parseAssign(action as string) {
    if (not regex.matches('^\$[A-Za-z_][A-Za-z0-9_]*\s*:=', $action)) {
        fail('bad variable name in {{ ' + $action + ' }}');
    }
    def eq as int init strings.indexOf($action, ":=");
    def n as Node init newNode("assign");
    $n.text = strings.trim($action[1..$eq]);
    $n.pipe = parsePipeline($action[$eq + 2..]);
    return $n;
}

# parseControl parses an if / with / range / block / define action, its body,
# and its else chain (`{{ else }}`, or `{{ else if C }}` / `else with` /
# `else range`, which nest one control node as the whole else body and share
# the closing `{{ end }}`), adding the node to body `b`.
func parseControl(p as Parser, b as int, kw as string, rest as string) {
    def n as Node init newNode($kw);
    if ($kw == "if" or $kw == "with") {
        $n.pipe = parsePipeline($rest);
    } elseif ($kw == "range") {
        def rv as RangeVars init parseRange($rest);
        $n.indexVar = $rv.indexVar;
        $n.elemVar = $rv.elemVar;
        $n.pipe = parsePipeline($rv.source);
    } else {
        def na as NameArg init parseNameArg($kw, $rest);
        $n.text = $na.name;
        if (len($na.arg) > 0) {
            $n.pipe = parsePipeline($na.arg);
        }
        if ($kw == "block") {
            $p.prog.refs[] = $na.name;
        }
    }
    $p = parseBody($p, false);
    $n.body = $p.body;
    if ($p.stop == "else") {
        if ($kw == "block" or $kw == "define") {
            fail('{{ else }} inside {{ ' + $kw + ' }}');
        }
        def tail as string init $p.stopRest;
        if (len($tail) == 0) {
            $p = parseBody($p, false);
            if ($p.stop == "else") {
                fail('a second {{ else }} in one block');
            }
            $n.elseBody = $p.body;
        } else {
            def kw2 as string init firstWord($tail);
            if (not ($kw2 == "if" or $kw2 == "with" or $kw2 == "range")) {
                fail('bad {{ else ' + $tail + ' }}');
            }
            $p = newBody($p);
            def eb as int init len($p.prog.bodies) - 1;
            $p = parseControl($p, $eb, $kw2, strings.trim(afterFirstWord($tail)));
            $n.elseBody = $eb;
        }
    }
    $p = addNode($p, $b, $n);
    return $p;
}

# parseRange parses a range pipeline into its optional `$i, $e :=` binding and
# the source expression.
func parseRange(pipeline as string) {
    def ident as string init '\$[A-Za-z_][A-Za-z0-9_]*';
    if (not regex.matches('^' + $ident + '(\s*,\s*' + $ident + ')?\s*:=', $pipeline)) {
        return RangeVars{indexVar: "", elemVar: "", source: $pipeline};
    }
    def assign as int init strings.indexOf($pipeline, ":=");
    def lhs as string init strings.trim($pipeline[..$assign]);
    def source as string init strings.trim($pipeline[$assign + 2..]);
    def comma as int init strings.indexOf($lhs, ",");
    if ($comma < 0) {
        return RangeVars{indexVar: "", elemVar: $lhs[1..], source: $source};
    }
    def idx as string init strings.trim($lhs[..$comma]);
    def elem as string init strings.trim($lhs[$comma + 1..]);
    return RangeVars{indexVar: $idx[1..], elemVar: $elem[1..], source: $source};
}

# parsePipeline splits and tokenises a pipeline and checks its shape: the first
# stage is one expression, each later stage a known pipe with the right number
# of arguments.
func parsePipeline(src as string) {
    if (len(strings.trim($src)) == 0) {
        fail("missing value in action");
    }
    def out as list of list of string init [];
    for (def seg in splitPipes($src)) {
        def toks as list of string init tokenize($seg);
        if (len($toks) == 0) {
            fail("empty pipeline stage in " + $src);
        }
        if (len($out) == 0) {
            if (checkExpr($toks, 0) < len($toks)) {
                fail("unexpected " + $toks[checkExpr($toks, 0)] + " in " + $src);
            }
        } else {
            checkStage($toks);
        }
        $out[] = decodeLiterals($toks);
    }
    return $out;
}

# decodeLiterals replaces each quoted literal (checked by checkTerm) with its
# decoded text in raw `'...'` form, so a render does not decode it per use.
func decodeLiterals(toks as list of string) {
    def out as list of string init [];
    for (def t in $toks) {
        if (isQuote($t[..1])) {
            $out[] = "'" + unquote($t) + "'";
        } else {
            $out[] = $t;
        }
    }
    return $out;
}

# checkStage checks one pipe stage: its name and argument count.
func checkStage(toks as list of string) {
    def name as string init $toks[0];
    def n as int init len($toks);
    if ($name == "upper" or $name == "lower" or $name == "title" or $name == "trim" or
        $name == "html" or $name == "urlize" or $name == "len") {
        if ($n > 1) {
            fail("pipe " + $name + " takes no argument");
        }
        return;
    }
    if ($name == "default" or $name == "truncate" or $name == "join") {
        if ($n < 2 or checkExpr($toks, 1) < $n) {
            fail("pipe " + $name + " takes one argument");
        }
        return;
    }
    if ($name == "printf") {
        if ($n < 2) {
            fail("pipe printf needs a format");
        }
        def p as int init 1;
        while ($p < $n) {
            $p = checkExpr($toks, $p);
        }
        return;
    }
    fail("unknown pipe function: " + $name);
}

# checkExpr checks the expression starting at token `pos` (the shape evalExpr
# walks) and returns the position just past it.
func checkExpr(toks as list of string, pos as int) as int {
    if ($pos >= len($toks)) {
        fail("missing operand in " + strings.join($toks, " "));
    }
    def tok as string init $toks[$pos];
    if ($tok == "(") {
        def q as int init checkExpr($toks, $pos + 1);
        if ($q >= len($toks) or not ($toks[$q] == ")")) {
            fail("missing ) in " + strings.join($toks, " "));
        }
        return $q + 1;
    }
    if ($tok == ")" or $tok == ":=") {
        fail("unexpected " + $tok + " in " + strings.join($toks, " "));
    }
    if ($tok == "not") {
        return checkExpr($toks, $pos + 1);
    }
    if ($tok == "and" or $tok == "or" or $tok == "printf") {
        def p as int init checkExpr($toks, $pos + 1);
        while ($p < len($toks) and not ($toks[$p] == ")")) {
            $p = checkExpr($toks, $p);
        }
        return $p;
    }
    if (isFunc($tok)) {
        return checkExpr($toks, checkExpr($toks, $pos + 1));
    }
    checkTerm($tok);
    return $pos + 1;
}

# checkTerm rejects a malformed literal: a bad string, or a token that starts
# like a number but is not one.
func checkTerm(tok as string) {
    def c as string init $tok[..1];
    if (isQuote($c)) {
        unquote($tok);
        return;
    }
    if (isDigit($c) or $c == "-" or $c == "+") {
        if (not isNumber($tok)) {
            fail("bad number " + $tok);
        }
        try {
            json.decode($tok);
        } catch (e) {
            fail("number out of range " + $tok);
        }
    }
    return;
}

# --- rendering (private) -----------------------------------------------------

# exec renders body `b` of template `ti` against the current node (`.`), the
# root (`$`), and the variable environment, returning the output. `depth` counts
# nesting levels (control blocks, template / block includes, range bodies) and
# trips MAX_NESTING so an include cycle throws instead of overflowing the stack.
func exec(
    ctx as Ctx,
    ti as int,
    b as int,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    depth as int) {
    if ($depth > MAX_NESTING) {
        throw Error{
            kind: "limit",
            message: "tengine: nesting exceeds {MAX_NESTING} levels (template include cycle?)"
        };
    }
    # Collect output fragments and join once: an accumulating `+` over a large
    # template (or a big rendered sub-block) is O(N^2) in the output size.
    def parts as list of string init [];
    def env as map of string to json.Value init $vars;
    for (def ni in $ctx.progs[$ti].bodies[$b]) {
        def kind as string init $ctx.progs[$ti].nodes[$ni].kind;
        if ($kind == "text") {
            def t as string init $ctx.progs[$ti].nodes[$ni].text;
            countOut($ctx.budget, $t);
            $parts[] = $t;
        } elseif ($kind == "output") {
            countStep($ctx.budget);
            def s as string init nodeToString(
                evalPipe($ctx.progs[$ti].nodes[$ni].pipe, $node, $root, $env, $ctx.budget));
            countOut($ctx.budget, $s);
            $parts[] = $s;
        } elseif ($kind == "assign") {
            countStep($ctx.budget);
            def v as json.Value init evalPipe(
                $ctx.progs[$ti].nodes[$ni].pipe,
                $node,
                $root,
                $env,
                $ctx.budget);
            if (json.typeOf($v) == "string") {
                countBuilt($ctx.budget, len(json.asString($v)));
            }
            $env[$ctx.progs[$ti].nodes[$ni].text] = $v;
        } elseif (not ($kind == "define")) {
            countStep($ctx.budget);
            $parts[] = execControl(
                $ctx,
                $ti,
                $ctx.progs[$ti].nodes[$ni],
                $node,
                $root,
                $env,
                $depth);
        }
    }
    return strings.join($parts, "");
}

# execControl renders one control or include node, returning the produced
# output.
func execControl(
    ctx as Ctx,
    ti as int,
    n as Node,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    depth as int) {
    if ($n.kind == "if" or $n.kind == "with") {
        def val as json.Value init evalPipe($n.pipe, $node, $root, $vars, $ctx.budget);
        if (isTruthy($val)) {
            if ($n.kind == "with") {
                return exec($ctx, $ti, $n.body, $val, $root, $vars, $depth + 1);
            }
            return exec($ctx, $ti, $n.body, $node, $root, $vars, $depth + 1);
        }
        if ($n.elseBody < 0) {
            return "";
        }
        return exec($ctx, $ti, $n.elseBody, $node, $root, $vars, $depth + 1);
    }
    if ($n.kind == "range") {
        def val as json.Value init evalPipe($n.pipe, $node, $root, $vars, $ctx.budget);
        return execRange($ctx, $ti, $n, $val, $node, $root, $vars, $depth);
    }
    def argNode as json.Value init $node;
    if (len($n.pipe) > 0) {
        $argNode = evalPipe($n.pipe, $node, $root, $vars, $ctx.budget);
    }
    def target as int init lists.indexOf($ctx.set.names, $n.text);
    if ($target >= 0) {
        return exec($ctx, $target, 0, $argNode, $argNode, emptyVars(), $depth + 1);
    }
    if ($n.kind == "template") {
        throw Error{kind: "tengine", message: "tengine: no such template: " + $n.text};
    }
    # block: no override in the set, so the inline default renders
    return exec($ctx, $ti, $n.body, $argNode, $argNode, emptyVars(), $depth + 1);
}

# execRange renders a range body once per element (list) or value (map, insertion
# order), rebinding `.` and any `$i, $e` bindings; an empty collection renders the
# else part. Each iteration counts against MAX_STEPS.
func execRange(
    ctx as Ctx,
    ti as int,
    n as Node,
    val as json.Value,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    depth as int) {
    def t as string init json.typeOf($val);
    # Collect per-iteration fragments and join once: an accumulating `+` over a
    # large range is O(N^2) in the rendered output size.
    def parts as list of string init [];
    def count as int init 0;
    if ($t == "list" or $t == "map") {
        $count = json.length($val);
    }
    if ($count == 0) {
        if ($n.elseBody < 0) {
            return "";
        }
        return exec($ctx, $ti, $n.elseBody, $node, $root, $vars, $depth + 1);
    }
    def keys as list of string init [];
    if ($t == "map") {
        $keys = json.keys($val);
    }
    def env as map of string to json.Value init $vars;
    def empty as bool init len($ctx.progs[$ti].bodies[$n.body]) == 0;
    for (def i in 0..$count) {
        countStep($ctx.budget);
        if (not $empty) {
            def ptr as string init "/{$i}";
            if ($t == "map") {
                $ptr = "/" + pointerKey($keys[$i]);
            }
            def elem as json.Value init json.get($val, $ptr);
            if (len($n.indexVar) > 0) {
                $env[$n.indexVar] = rangeKey($t, $keys, $i);
            }
            if (len($n.elemVar) > 0) {
                $env[$n.elemVar] = $elem;
            }
            $parts[] = exec($ctx, $ti, $n.body, $elem, $root, $env, $depth + 1);
        }
    }
    return strings.join($parts, "");
}

# rangeKey is the `$i` of a range iteration: the index of a list element, the
# key of a map entry.
func rangeKey(t as string, keys as list of string, i as int) {
    if ($t == "map") {
        return strVal($keys[$i]);
    }
    return numVal($i);
}

# pointerKey escapes one key for a JSON Pointer (RFC 6901): `~` as `~0`, then
# `/` as `~1`, so a key holding either names itself, not a nested path.
func pointerKey(k as string) {
    if (not strings.contains($k, "~") and not strings.contains($k, "/")) {
        return $k;
    }
    return strings.replace(strings.replace($k, "~", "~0"), "/", "~1");
}

# takeBlock scans forward from just after an opening keyword to its matching
# `{{ end }}`, splitting on a depth-0 `{{ else }}`. A depth-0 `{{ else if C }}`
# is desugared into a nested `{{ if C }}` inside the else part. Nested openers
# bump depth. `from` is the caller's cursor into `ops`, at or before `start`.
func takeBlock(ops as list of int, from as int, cs as list of string, start as int) {
    def depth as int init 0;
    def inElse as bool init false;
    def opened as int init 0;
    # Parts accumulate in lists and join once at the end; appending to a string
    # per action is O(N^2) in the block body size. The scan runs over the shared
    # rune list `cs` from `start` (no re-chars of the tail), and the remainder is
    # returned as an index so the caller resumes by moving its cursor.
    def thenList as list of string init [];
    def elseList as list of string init [];
    def pos as int init $start;
    def oc as int init $from;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            throw Error{kind: "tengine", message: 'tengine: missing {{ end }}'};
        }
        def pre as string init tSlice($cs, $pos, $i);
        if ($inElse) {
            $elseList[] = $pre;
        } else {
            $thenList[] = $pre;
        }
        def actionStart as int init $i + 2;
        def j as int init closeActionAt($cs, $actionStart);
        if ($j < 0) {
            throw Error{kind: "tengine", message: "tengine: unterminated action"};
        }
        def action as string init strings.trim(tSlice($cs, $actionStart, $j));
        def tailStart as int init $j + 2;
        def fw as string init firstWord($action);
        def literal as string init '{{' + $action + '}}';
        if ($fw == "if" or $fw == "range" or $fw == "with" or $fw == "block" or $fw == "define") {
            $depth = $depth + 1;
            if ($inElse) {
                $elseList[] = $literal;
            } else {
                $thenList[] = $literal;
            }
        } elseif ($action == "end") {
            if ($depth == 0) {
                return BlockParts{
                    thenPart: strings.join($thenList, ""),
                    elsePart: repeatEnds(strings.join($elseList, ""), $opened),
                    remainderStart: $tailStart
                };
            }
            $depth = $depth - 1;
            if ($inElse) {
                $elseList[] = $literal;
            } else {
                $thenList[] = $literal;
            }
        } elseif ($fw == "else" and $depth == 0) {
            def es as ElseState init handleElse(
                $action,
                $inElse,
                $opened,
                strings.join($elseList, ""));
            $inElse = $es.inElse;
            $opened = $es.opened;
            $elseList = [$es.elsePart];
        } else {
            if ($inElse) {
                $elseList[] = $literal;
            } else {
                $thenList[] = $literal;
            }
        }
        $pos = $tailStart;
    }
}

# repeatEnds appends `n` closing `{{end}}` actions (to balance desugared else-ifs).
func repeatEnds(s as string, n as int) {
    def out as string init $s;
    def k as int init 0;
    while ($k < $n) {
        $out = $out + '{{end}}';
        $k = $k + 1;
    }
    return $out;
}

# handleElse advances the else-split state for a depth-0 `{{ else }}` /
# `{{ else if C }}`: a plain else starts (or, in an else-if chain, appends) the
# else part; an else-if desugars to a nested `{{ if C }}` counted in `opened`.
func handleElse(action as string, inElse as bool, opened as int, elsePart as string) {
    def cond as string init strings.trim(afterFirstWord($action));
    if (len($cond) == 0) {
        if ($opened == 0 and not $inElse) {
            return ElseState{inElse: true, opened: $opened, elsePart: $elsePart};
        }
        return ElseState{inElse: $inElse, opened: $opened, elsePart: $elsePart + '{{else}}'};
    }
    if ($opened == 0 and not $inElse) {
        return ElseState{inElse: true, opened: 1, elsePart: $elsePart + '{{' + $cond + '}}'};
    }
    return ElseState{
        inElse: $inElse,
        opened: $opened + 1,
        elsePart: $elsePart + '{{else}}{{' + $cond + '}}'
    };
}

# --- expression evaluation (private) ----------------------------------------

# resolveTerm resolves one term to a json.Value: `.` / `.a.b` (against the node),
# `$` / `$.a.b` (root), `$var` / `$var.a.b` (variable), a "quoted" string, a
# number, `true` / `false`, or a bare word (a string).
func resolveTerm(
    term as string,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value) {
    if ($term == ".") {
        return $node;
    }
    if ($term == "$") {
        return $root;
    }
    if (strings.startsWith($term, "$")) {
        def rest as string init $term[1..];
        if (strings.startsWith($rest, ".")) {
            return lookup($root, $rest);
        }
        def dot as int init strings.indexOf($rest, ".");
        def vname as string init $rest;
        def sub as string init "";
        if ($dot >= 0) {
            $vname = $rest[..$dot];
            $sub = $rest[$dot..];
        }
        if (not maps.has($vars, $vname)) {
            return nullVal();
        }
        if (len($sub) == 0) {
            return $vars[$vname];
        }
        return lookup($vars[$vname], $sub);
    }
    if (strings.startsWith($term, ".")) {
        return lookup($node, $term);
    }
    if ($term[..1] == "'") {
        # a literal decodeLiterals already decoded: strip the quotes
        return strVal($term[1..len($term) - 1]);
    }
    if ($term == "true") {
        return boolVal(true);
    }
    if ($term == "false") {
        return boolVal(false);
    }
    if (isNumber($term)) {
        return json.decode($term);
    }
    return strVal($term);
}

# lookup resolves a dotted path (".a.b") against a base value, one key per
# segment: each is escaped into a JSON Pointer token, so a `/` or `~` in a
# segment is part of the key name, not a path step.
func lookup(base as json.Value, dotted as string) {
    def ptr as string init "";
    if (strings.contains($dotted, "/") or strings.contains($dotted, "~")) {
        def segs as list of string init [];
        for (def seg in strings.split($dotted, ".")[1..]) {
            $segs[] = "/" + pointerKey($seg);
        }
        $ptr = strings.join($segs, "");
    } else {
        $ptr = strings.replace($dotted, ".", "/");
    }
    if (json.has($base, $ptr)) {
        return json.get($base, $ptr);
    }
    return nullVal();
}

# The template scanners below walk a precomputed rune list (`strings.chars` once
# per source) with an integer cursor, instead of repeatedly re-slicing a
# shrinking `rest` string. `strings.substring` is O(source length) on every call
# (it recounts the runes), so threading the remainder made a template with N
# actions O(N^2); indexing a shared rune list keeps each step proportional to the
# token it consumes, so scanning is linear in the source size.

# openPositions returns the rune index of every `{{` in src, ascending, from one
# native split. The text between actions is usually most of a template, so a
# scan in .j would dominate; `strings.indexOf(s, sub, from)` recounts the runes
# before `from` on every call, which made N actions O(N^2).
func openPositions(src as string) {
    def parts as list of string init regex.split('\{\{', $src);
    def out as list of int init [];
    def pos as int init 0;
    for (def k in 0..len($parts) - 1) {
        $pos = $pos + len($parts[$k]);
        $out[] = $pos;
        $pos = $pos + 2;
    }
    return $out;
}

# seekOpen advances cursor c over `ops` (from openPositions) past every `{{`
# before pos. A scan position never lands inside a `{{`, so the first entry at
# or after pos is the next open.
func seekOpen(ops as list of int, c as int, pos as int) {
    def k as int init $c;
    while ($k < len($ops) and $ops[$k] < $pos) {
        $k = $k + 1;
    }
    return $k;
}

# openAt returns the `{{` index under cursor c, or -1 past the last one.
func openAt(ops as list of int, c as int) {
    if ($c < len($ops)) {
        return $ops[$c];
    }
    return -1;
}

# tSlice returns the substring cs[a..b) as a string (b-a work, not source-length).
func tSlice(cs as list of string, a as int, b as int) {
    return strings.join($cs[$a..$b], "");
}

# isQuote reports whether a character opens a string literal: `"` (escapes
# interpreted, as in Go) or a raw `'` / backquote (no escapes).
func isQuote(c as string) {
    return $c == "\"" or $c == "'" or $c == "`";
}

# quoteEnd returns the index just past the string literal opening at cs[i]: its
# closing quote, skipping a backslash-escaped character in a `"` string (len(cs)
# if it is unterminated).
func quoteEnd(cs as list of string, i as int) as int {
    def q as string init $cs[$i];
    def n as int init len($cs);
    def j as int init $i + 1;
    while ($j < $n and not ($cs[$j] == $q)) {
        if ($cs[$j] == "\\" and $q == "\"") {
            $j = $j + 1;
        }
        $j = $j + 1;
    }
    return math.min($j + 1, $n);
}

# unquote decodes a quoted term (quotes included). A `'` or backquoted string is
# raw; a double-quoted one takes Go's escapes: `\a \b \f \n \r \t \v \\ \"`,
# `\xHH` and `\ooo` (ASCII only), `\uXXXX`, `\UXXXXXXXX`. Anything else, a
# surrogate or out-of-range code point, or a missing closing quote throws.
func unquote(term as string) as string {
    def q as string init $term[..1];
    def cs as list of string init strings.chars($term);
    def n as int init len($cs) - 1;
    if ($n < 1 or not ($cs[$n] == $q) or not (quoteEnd($cs, 0) == $n + 1)) {
        throw Error{kind: "tengine", message: "tengine: unterminated string " + $term};
    }
    if (not ($q == "\"")) {
        return tSlice($cs, 1, $n);
    }
    def parts as list of string init [];
    def i as int init 1;
    while ($i < $n) {
        if ($cs[$i] == "\\") {
            def width as int init escapeWidth($cs[$i + 1]);
            if ($width == 0 or $i + $width > $n) {
                throw Error{kind: "tengine", message: "tengine: bad escape in " + $term};
            }
            $parts[] = escapedChar(tSlice($cs, $i + 1, $i + $width), $term);
            $i = $i + $width;
        } else {
            $parts[] = $cs[$i];
            $i = $i + 1;
        }
    }
    return strings.join($parts, "");
}

# escapeWidth is the length of an escape (backslash included) from the
# character after the backslash; 0 for an unknown escape.
func escapeWidth(e as string) as int {
    if (strings.indexOf("abfnrtv\\\"", $e) >= 0) {
        return 2;
    }
    if ($e == "x") {
        return 4;
    }
    if ($e == "u") {
        return 6;
    }
    if ($e == "U") {
        return 10;
    }
    if (strings.indexOf("01234567", $e) >= 0) {
        return 4;
    }
    return 0;
}

# escapedChar decodes one escape without its backslash (`n`, `x41`, `101`,
# `u00e9`, ...).
func escapedChar(esc as string, term as string) as string {
    def e as string init $esc[..1];
    def simple as int init strings.indexOf("abfnrtv\\\"", $e);
    if ($simple >= 0) {
        def codes as list of int init [7, 8, 12, 10, 13, 9, 11, 92, 34];
        return convert.fromCodepoint($codes[$simple]);
    }
    def digits as string init $esc[1..];
    def allowed as string init "0123456789abcdefABCDEF";
    def radix as int init 16;
    if (strings.indexOf("01234567", $e) >= 0) {
        $digits = $esc;
        $allowed = "01234567";
        $radix = 8;
    }
    for (def d in strings.chars($digits)) {
        if (strings.indexOf($allowed, $d) < 0) {
            throw Error{kind: "tengine", message: "tengine: bad escape in " + $term};
        }
    }
    def cp as int init convert.toInt($digits, $radix);
    def ascii as bool init not ($e == "u" or $e == "U");
    if (($ascii and $cp > 127) or $cp > 1114111 or ($cp >= 55296 and $cp <= 57343)) {
        throw Error{kind: "tengine", message: "tengine: bad escape in " + $term};
    }
    return convert.fromCodepoint($cp);
}

# closeActionAt finds the `}}` that ends an action, scanning a shared rune list
# from `from` (the index just after an opening `{{`) and returning the absolute
# index of the matching top-level `}}` (its first `}`), or -1 if unterminated. A
# `}}` inside a quoted string does not count; in a `{{/* ... */}}` comment the
# scan runs to the `*/}}` terminator, so a `}}` in the comment body is ignored.
func closeActionAt(cs as list of string, from as int) {
    def n as int init len($cs);
    # Detect a comment: skip leading whitespace and an optional `-` trim marker,
    # then look for `/*`.
    def k as int init $from;
    while ($k < $n and
        ($cs[$k] == " " or $cs[$k] == "\t" or $cs[$k] == "\r" or $cs[$k] == "\n" or
        $cs[$k] == "-")) {
        $k = $k + 1;
    }
    if ($k + 1 < $n and $cs[$k] == "/" and $cs[$k + 1] == "*") {
        def i as int init $k + 2;
        while ($i + 1 < $n) {
            if ($cs[$i] == "*" and $cs[$i + 1] == "/") {
                def j as int init $i + 2;
                while ($j < $n and ($cs[$j] == " " or $cs[$j] == "\t" or $cs[$j] == "-")) {
                    $j = $j + 1;
                }
                if ($j + 1 < $n and $cs[$j] == '}' and $cs[$j + 1] == '}') {
                    return $j;
                }
            }
            $i = $i + 1;
        }
        return -1;
    }
    def i as int init $from;
    while ($i < $n) {
        def c as string init $cs[$i];
        if (isQuote($c)) {
            $i = quoteEnd($cs, $i);
        } elseif ($c == '}' and $i + 1 < $n and $cs[$i + 1] == '}') {
            return $i;
        } else {
            $i = $i + 1;
        }
    }
    return -1;
}

# splitPipes splits a pipeline on top-level `|`, ignoring a `|` inside a quoted
# string or parentheses (so `printf "%s|%s"` and a literal `"a|b"` stay one
# stage). Replaces a naive `strings.split(pipeline, "|")`.
func splitPipes(s as string) {
    def out as list of string init [];
    def cur as string init "";
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def i as int init 0;
    def depth as int init 0;
    while ($i < $n) {
        def c as string init $cs[$i];
        if (isQuote($c)) {
            def e as int init quoteEnd($cs, $i);
            $cur = $cur + tSlice($cs, $i, $e);
            $i = $e - 1;
        } elseif ($c == "(") {
            $depth = $depth + 1;
            $cur = $cur + $c;
        } elseif ($c == ")") {
            if ($depth > 0) {
                $depth = $depth - 1;
            }
            $cur = $cur + $c;
        } elseif ($c == "|" and $depth == 0) {
            $out[] = $cur;
            $cur = "";
        } else {
            $cur = $cur + $c;
        }
        $i = $i + 1;
    }
    $out[] = $cur;
    return $out;
}

func tokenize(expr as string) {
    def toks as list of string init [];
    def cur as string init "";
    def cs as list of string init strings.chars($expr);
    def i as int init 0;
    def n as int init len($cs);
    while ($i < $n) {
        def c as string init $cs[$i];
        if ($c == " " or $c == "\t" or $c == "\r" or $c == "\n") {
            if (len($cur) > 0) {
                $toks[] = $cur;
                $cur = "";
            }
            $i = $i + 1;
        } elseif ($c == "(" or $c == ")") {
            if (len($cur) > 0) {
                $toks[] = $cur;
                $cur = "";
            }
            $toks[] = $c;
            $i = $i + 1;
        } elseif (isQuote($c)) {
            if (len($cur) > 0) {
                $toks[] = $cur;
                $cur = "";
            }
            def e as int init quoteEnd($cs, $i);
            $toks[] = tSlice($cs, $i, $e);
            $i = $e;
        } else {
            $cur = $cur + $c;
            $i = $i + 1;
        }
    }
    if (len($cur) > 0) {
        $toks[] = $cur;
    }
    return $toks;
}

# isFunc reports whether a token names a built-in function usable in an
# expression (comparison / boolean, or printf).
func isFunc(name as string) {
    return $name == "eq" or $name == "ne" or $name == "lt" or $name == "le" or
        $name == "gt" or $name == "ge" or $name == "and" or $name == "or" or
        $name == "not" or $name == "printf";
}

# evalExpr evaluates a prefix expression starting at token `pos`, returning the
# value and the position just past it. The shape was checked by checkExpr when
# the template was parsed.
func evalExpr(
    toks as list of string,
    pos as int,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    budget as kv.Store) {
    def tok as string init $toks[$pos];
    if ($tok == "(") {
        def inner as Eval init evalExpr($toks, $pos + 1, $node, $root, $vars, $budget);
        return Eval{value: $inner.value, pos: $inner.pos + 1};
    }
    if (isFunc($tok)) {
        return evalFunc($tok, $toks, $pos + 1, $node, $root, $vars, $budget);
    }
    return Eval{value: resolveTerm($tok, $node, $root, $vars), pos: $pos + 1};
}

# evalFunc applies a condition / boolean function or printf to its argument
# expressions.
func evalFunc(
    name as string,
    toks as list of string,
    pos as int,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    budget as kv.Store) {
    if ($name == "printf") {
        def parts as list of json.Value init [];
        def p as int init $pos;
        while ($p < len($toks) and not ($toks[$p] == ")")) {
            def a as Eval init evalExpr($toks, $p, $node, $root, $vars, $budget);
            $p = $a.pos;
            $parts[] = $a.value;
        }
        return Eval{
            value: strVal(sprintfValues(nodeToString($parts[0]), $parts[1..], $budget)),
            pos: $p
        };
    }
    if ($name == "not") {
        def a as Eval init evalExpr($toks, $pos, $node, $root, $vars, $budget);
        return Eval{value: boolVal(not isTruthy($a.value)), pos: $a.pos};
    }
    if ($name == "and" or $name == "or") {
        def acc as bool init ($name == "and");
        def p as int init $pos;
        while ($p < len($toks) and not ($toks[$p] == ")")) {
            def a as Eval init evalExpr($toks, $p, $node, $root, $vars, $budget);
            $p = $a.pos;
            if ($name == "and") {
                $acc = $acc and isTruthy($a.value);
            } else {
                $acc = $acc or isTruthy($a.value);
            }
        }
        return Eval{value: boolVal($acc), pos: $p};
    }
    def a as Eval init evalExpr($toks, $pos, $node, $root, $vars, $budget);
    def b as Eval init evalExpr($toks, $a.pos, $node, $root, $vars, $budget);
    return Eval{value: boolVal(compareValues($name, $a.value, $b.value)), pos: $b.pos};
}

# compareValues applies a comparison function to two values.
func compareValues(op as string, a as json.Value, b as json.Value) {
    def equal as bool init valuesEqual($a, $b);
    if ($op == "eq") {
        return $equal;
    }
    if ($op == "ne") {
        return not $equal;
    }
    def order as int init compareOrder($a, $b);
    if ($op == "lt") {
        return $order < 0;
    }
    if ($op == "le") {
        return $order <= 0;
    }
    if ($op == "gt") {
        return $order > 0;
    }
    return $order >= 0;
}

# valuesEqual is type-aware equality: numbers compare numerically, strings and
# bools by value; mixed types are unequal.
func valuesEqual(a as json.Value, b as json.Value) {
    def ta as string init json.typeOf($a);
    def tb as string init json.typeOf($b);
    if (isNumeric($ta) and isNumeric($tb)) {
        return numOf($a) == numOf($b);
    }
    if ($ta == "string" and $tb == "string") {
        return json.asString($a) == json.asString($b);
    }
    if ($ta == "bool" and $tb == "bool") {
        return json.asBool($a) == json.asBool($b);
    }
    if ($ta == "null" and $tb == "null") {
        return true;
    }
    return false;
}

# compareOrder returns -1 / 0 / 1: numeric when both are numbers, else lexical.
func compareOrder(a as json.Value, b as json.Value) {
    if (isNumeric(json.typeOf($a)) and isNumeric(json.typeOf($b))) {
        def fa as float init numOf($a);
        def fb as float init numOf($b);
        if ($fa < $fb) {
            return -1;
        }
        if ($fa > $fb) {
            return 1;
        }
        return 0;
    }
    def sa as string init nodeToString($a);
    def sb as string init nodeToString($b);
    if ($sa < $sb) {
        return -1;
    }
    if ($sa > $sb) {
        return 1;
    }
    return 0;
}

# --- output pipelines (private) ---------------------------------------------

# evalPipe evaluates a parsed `term | func | func` pipeline to a value.
func evalPipe(
    pipe as list of list of string,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    budget as kv.Store) {
    def val as json.Value init evalExpr($pipe[0], 0, $node, $root, $vars, $budget).value;
    def k as int init 1;
    while ($k < len($pipe)) {
        $val = applyPipe($pipe[$k], $val, $node, $root, $vars, $budget);
        $k = $k + 1;
    }
    return $val;
}

# built charges a string a pipe built against MAX_BUILD_BYTES and wraps it.
func built(budget as kv.Store, s as string) {
    countBuilt($budget, len($s));
    return strVal($s);
}

# applyPipe applies one parsed pipe stage (a function name and its argument
# tokens, checked by checkStage) to a value, returning the transformed value.
func applyPipe(
    toks as list of string,
    val as json.Value,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    budget as kv.Store) {
    def name as string init $toks[0];
    if ($name == "upper") {
        return built($budget, strings.upper(nodeToString($val)));
    }
    if ($name == "lower") {
        return built($budget, strings.lower(nodeToString($val)));
    }
    if ($name == "title") {
        return built($budget, titleCase(nodeToString($val)));
    }
    if ($name == "trim") {
        return built($budget, strings.trim(nodeToString($val)));
    }
    if ($name == "html") {
        return built($budget, escapeHtml(nodeToString($val)));
    }
    if ($name == "urlize") {
        return built($budget, urlize(nodeToString($val)));
    }
    if ($name == "len") {
        return numVal(lengthOf($val));
    }
    if ($name == "printf") {
        def fmtEval as Eval init evalExpr($toks, 1, $node, $root, $vars, $budget);
        def args as list of json.Value init [];
        def p as int init $fmtEval.pos;
        while ($p < len($toks)) {
            def a as Eval init evalExpr($toks, $p, $node, $root, $vars, $budget);
            $p = $a.pos;
            $args[] = $a.value;
        }
        $args[] = $val;
        return strVal(sprintfValues(nodeToString($fmtEval.value), $args, $budget));
    }
    def arg as json.Value init evalExpr($toks, 1, $node, $root, $vars, $budget).value;
    if ($name == "default") {
        if (isTruthy($val)) {
            return $val;
        }
        return $arg;
    }
    if ($name == "truncate") {
        if (not (json.typeOf($arg) == "int")) {
            fail("truncate needs an integer, got " + json.typeOf($arg));
        }
        return built($budget, truncateStr(nodeToString($val), json.asInt($arg)));
    }
    # join (checkStage admits no other name)
    return built($budget, joinList($val, nodeToString($arg)));
}

# --- printf (private) -------------------------------------------------------

# sprintfValues formats `args` per a printf format string. Verbs: %s %v (string),
# %d (integer), %f (float), %t (bool), %% (literal). Flags `-` (left-align) and
# `0` (zero-pad), a width, and `.prec` (float decimals, or a string's max length).
# Each formatted piece is charged against MAX_BUILD_BYTES before the pieces are
# joined; a lone `%` or another verb throws.
func sprintfValues(format as string, args as list of json.Value, budget as kv.Store) {
    def pieces as list of string init [];
    def cs as list of string init strings.chars($format);
    def i as int init 0;
    def n as int init len($cs);
    def ai as int init 0;
    def lit as int init 0;
    while ($i < $n) {
        if (not ($cs[$i] == "%")) {
            $pieces[] = $cs[$i];
            $lit = $lit + 1;
            $i = $i + 1;
        } elseif ($i + 1 < $n and $cs[$i + 1] == "%") {
            $pieces[] = "%";
            $lit = $lit + 1;
            $i = $i + 2;
        } else {
            def spec as Verb init parseVerb($cs, $i + 1);
            $i = $spec.pos;
            def arg as json.Value init nullVal();
            if ($ai < len($args)) {
                $arg = $args[$ai];
                $ai = $ai + 1;
            }
            def piece as string init formatVerb($spec, $arg);
            countBuilt($budget, len($piece));
            $pieces[] = $piece;
        }
    }
    countBuilt($budget, $lit);
    return strings.join($pieces, "");
}

# parseVerb reads a verb spec from `cs` starting just after the `%`.
func parseVerb(cs as list of string, start as int) {
    def i as int init $start;
    def n as int init len($cs);
    def leftAlign as bool init false;
    def zeroPad as bool init false;
    while ($i < $n and ($cs[$i] == "-" or $cs[$i] == "0")) {
        if ($cs[$i] == "-") {
            $leftAlign = true;
        } else {
            $zeroPad = true;
        }
        $i = $i + 1;
    }
    def width as int init 0;
    while ($i < $n and isDigit($cs[$i])) {
        $width = verbNumber($width, $cs[$i]);
        $i = $i + 1;
    }
    def prec as int init -1;
    if ($i < $n and $cs[$i] == ".") {
        $i = $i + 1;
        $prec = 0;
        while ($i < $n and isDigit($cs[$i])) {
            $prec = verbNumber($prec, $cs[$i]);
            $i = $i + 1;
        }
    }
    def verb as string init "";
    if ($i < $n) {
        $verb = $cs[$i];
        $i = $i + 1;
    }
    return Verb{
        verb: $verb,
        width: $width,
        leftAlign: $leftAlign,
        zeroPad: $zeroPad,
        prec: $prec,
        pos: $i
    };
}

# verbNumber appends a digit to a width / precision. Past MAX_OUTPUT_BYTES it
# throws: the padding would be allocated before the output budget sees it.
func verbNumber(acc as int, digit as string) {
    def v as int init $acc * 10 + toDigit($digit);
    if ($v > MAX_OUTPUT_BYTES) {
        throw Error{
            kind: "limit",
            message: "tengine: printf width / precision exceeds {MAX_OUTPUT_BYTES}"
        };
    }
    return $v;
}

# formatVerb renders one argument per a parsed verb spec.
func formatVerb(spec as Verb, arg as json.Value) {
    if (not strings.contains("sdftv", $spec.verb) or len($spec.verb) == 0) {
        fail("printf: bad verb %" + $spec.verb);
    }
    if ($spec.verb == "d") {
        return padNumber(
            convert.toString(intValueOf($arg)),
            $spec.width,
            $spec.leftAlign,
            $spec.zeroPad);
    }
    if ($spec.verb == "f") {
        def p as int init 6;
        if ($spec.prec >= 0) {
            $p = $spec.prec;
        }
        if ($p > MAX_FLOAT_PREC) {
            fail("printf: %f precision above {MAX_FLOAT_PREC}");
        }
        return padNumber(
            formatFloatStr(floatValueOf($arg), $p),
            $spec.width,
            $spec.leftAlign,
            $spec.zeroPad);
    }
    if ($spec.verb == "t") {
        return padStr(boolStr(isTruthy($arg)), $spec.width, $spec.leftAlign);
    }
    def s as string init nodeToString($arg);
    if ($spec.prec >= 0 and len($s) > $spec.prec) {
        $s = $s[..$spec.prec];
    }
    return padStr($s, $spec.width, $spec.leftAlign);
}

# padStr space-pads a string to `width` (right-aligned unless leftAlign).
func padStr(s as string, width as int, leftAlign as bool) {
    if (len($s) >= $width) {
        return $s;
    }
    def pad as string init strings.replicate(" ", $width - len($s));
    if ($leftAlign) {
        return $s + $pad;
    }
    return $pad + $s;
}

# padNumber pads a numeric string, honouring zero-pad (after any leading `-`).
func padNumber(s as string, width as int, leftAlign as bool, zeroPad as bool) {
    if (len($s) >= $width) {
        return $s;
    }
    def count as int init $width - len($s);
    if ($leftAlign) {
        return $s + strings.replicate(" ", $count);
    }
    if ($zeroPad) {
        if (strings.startsWith($s, "-")) {
            return "-" + strings.replicate("0", $count) + $s[1..];
        }
        return strings.replicate("0", $count) + $s;
    }
    return strings.replicate(" ", $count) + $s;
}

# formatFloatStr renders a float with exactly `prec` decimal places (prec <=
# MAX_FLOAT_PREC). It rounds in fixed point; a value too large for that (its
# fraction is gone at that size anyway) is left to io.sprintf.
func formatFloatStr(f as float, prec as int) {
    def neg as bool init $f < 0.0;
    def a as float init $f;
    if ($neg) {
        $a = 0.0 - $a;
    }
    def scale as int init 1;
    def k as int init 0;
    while ($k < $prec) {
        $scale = $scale * 10;
        $k = $k + 1;
    }
    if ($a * convert.toFloat($scale) >= 9.0e18) {
        return io.sprintf("%f|prec={$prec}", $f);
    }
    def scaled as int init math.round($a * convert.toFloat($scale));
    def s as string init convert.toString($scaled // $scale);
    if ($prec > 0) {
        def frac as string init convert.toString($scaled % $scale);
        while (len($frac) < $prec) {
            $frac = "0" + $frac;
        }
        $s = $s + "." + $frac;
    }
    if ($neg) {
        return "-" + $s;
    }
    return $s;
}

# intValueOf coerces a value to an int for %d: an int as is, a float or a
# numeric string truncated, anything else 0. A string that is not a number, or
# a value outside the int range, throws.
func intValueOf(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "int") {
        return json.asInt($v);
    }
    if ($t == "float" or $t == "string") {
        def f as float init floatValueOf($v);
        if ($t == "string" and regex.matches('^-?[0-9]+$', json.asString($v))) {
            try {
                return convert.toInt(json.asString($v));
            } catch (e) {
                fail("printf %d: " + json.asString($v) + " is out of the int range");
            }
        }
        if (math.abs($f) >= 9.2e18) {
            fail("printf %d: {$f} is out of the int range");
        }
        return math.trunc($f);
    }
    return 0;
}

# floatValueOf coerces a value to a float for %f: a number as is, a numeric
# string parsed, anything else 0. A string that is not a number throws.
func floatValueOf(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "int") {
        return convert.toFloat(json.asInt($v));
    }
    if ($t == "float") {
        return json.asFloat($v);
    }
    if ($t == "string") {
        def s as string init json.asString($v);
        if (not isNumber($s)) {
            fail("printf: " + json.encode($v) + " is not a number");
        }
        try {
            return convert.toFloat($s);
        } catch (e) {
            fail("printf: " + $s + " is out of the float range");
        }
    }
    return 0.0;
}

func boolStr(b as bool) {
    if ($b) {
        return "true";
    }
    return "false";
}

func toDigit(c as string) {
    return strings.indexOf("0123456789", $c);
}

# --- value helpers (private) ------------------------------------------------

# nodeToString renders a json.Value as output text (null -> "").
func nodeToString(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "string") {
        return json.asString($v);
    }
    if ($t == "int") {
        return convert.toString(json.asInt($v));
    }
    if ($t == "float") {
        return convert.toString(json.asFloat($v));
    }
    if ($t == "bool") {
        if (json.asBool($v)) {
            return "true";
        }
        return "false";
    }
    if ($t == "null") {
        return "";
    }
    return json.encode($v);
}

# isTruthy reports whether a value counts as true: non-null, non-empty string,
# non-zero number, true, or a non-empty list / map.
func isTruthy(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "null") {
        return false;
    }
    if ($t == "bool") {
        return json.asBool($v);
    }
    if ($t == "string") {
        return len(json.asString($v)) > 0;
    }
    if ($t == "int") {
        return not (json.asInt($v) == 0);
    }
    if ($t == "float") {
        return not (json.asFloat($v) == 0.0);
    }
    if ($t == "list" or $t == "map") {
        return json.length($v) > 0;
    }
    return false;
}

func isNumeric(t as string) {
    return $t == "int" or $t == "float";
}

func numOf(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "int") {
        return convert.toFloat(json.asInt($v));
    }
    if ($t == "float") {
        return json.asFloat($v);
    }
    return 0.0;
}

func lengthOf(v as json.Value) {
    def t as string init json.typeOf($v);
    if ($t == "string") {
        return len(json.asString($v));
    }
    if ($t == "list" or $t == "map") {
        return json.length($v);
    }
    return 0;
}

# truncateStr keeps the first `n` runes, appending "..." when it shortened.
func truncateStr(s as string, n as int) {
    if (len($s) <= $n) {
        return $s;
    }
    return $s[..math.max($n, 0)] + "...";
}

# joinList joins a list value's elements with `sep`; a non-list stringifies as-is.
func joinList(v as json.Value, sep as string) {
    if (not (json.typeOf($v) == "list")) {
        return nodeToString($v);
    }
    def parts as list of string init [];
    for (def i in 0..json.length($v)) {
        $parts[] = nodeToString(json.get($v, "/{$i}"));
    }
    return strings.join($parts, $sep);
}

# --- small helpers (private) ------------------------------------------------

# wordEnd returns the index of the first whitespace character in s (space,
# tab, CR or LF), or -1: an action's keyword ends there, so `{{if\t.x}}` is an
# if, not an output of `if\t.x`.
func wordEnd(s as string) {
    def best as int init -1;
    for (def w in [" ", "\t", "\r", "\n"]) {
        def i as int init strings.indexOf($s, $w);
        if ($i >= 0 and ($best < 0 or $i < $best)) {
            $best = $i;
        }
    }
    return $best;
}

func firstWord(s as string) {
    def i as int init wordEnd($s);
    if ($i < 0) {
        return $s;
    }
    return $s[..$i];
}

func afterFirstWord(s as string) {
    def i as int init wordEnd($s);
    if ($i < 0) {
        return "";
    }
    return $s[$i + 1..];
}

# parseNameArg parses the `"name" arg` tail of a template / block / define
# action: a quoted, non-empty name, then an optional argument pipeline.
func parseNameArg(kw as string, rest as string) {
    if (len($rest) == 0 or not isQuote($rest[..1])) {
        fail("{$kw} needs a quoted template name");
    }
    def cs as list of string init strings.chars($rest);
    def e as int init quoteEnd($cs, 0);
    def name as string init unquote(tSlice($cs, 0, $e));
    if (len($name) == 0) {
        fail("{$kw} needs a template name");
    }
    return NameArg{name: $name, arg: strings.trim(tSlice($cs, $e, len($cs)))};
}

# trimMarkers normalizes `{{-` / `-}}` whitespace-trim markers: `{{-` drops the
# whitespace before the action, `-}}` the whitespace after it. The returned
# source carries plain `{{ }}` actions.
func trimMarkers(src as string) {
    # Pieces accumulate and join once: growing `out` with `+` per action is
    # O(N^2) over the action count of a large template.
    def ops as list of int init openPositions($src);
    if (len($ops) == 0) {
        return $src;
    }
    def pieces as list of string init [];
    def cs as list of string init strings.chars($src);
    def n as int init len($cs);
    def pos as int init 0;
    def oc as int init 0;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            $pieces[] = tSlice($cs, $pos, $n);
            break;
        }
        def pre as string init tSlice($cs, $pos, $i);
        def actionStart as int init $i + 2;
        def j as int init closeActionAt($cs, $actionStart);
        if ($j < 0) {
            throw Error{kind: "tengine", message: "tengine: unterminated action"};
        }
        def inner as string init tSlice($cs, $actionStart, $j);
        def tailStart as int init $j + 2;
        def trimLeft as bool init strings.startsWith($inner, "-");
        def trimRight as bool init strings.endsWith($inner, "-");
        def clean as string init $inner;
        if ($trimLeft) {
            $clean = $clean[1..];
        }
        if ($trimRight and len($clean) > 0) {
            $clean = $clean[..len($clean) - 1];
        }
        if ($trimLeft) {
            $pre = strings.trimRight($pre);
        }
        $pieces[] = $pre + '{{' + $clean + '}}';
        $pos = $tailStart;
        if ($trimRight) {
            while ($pos < $n and
                ($cs[$pos] == " " or $cs[$pos] == "\t" or $cs[$pos] == "\r" or $cs[$pos] == "\n")) {
                $pos = $pos + 1;
            }
        }
    }
    return strings.join($pieces, "");
}

# escapeHtml replaces the five HTML-significant characters with entities.
func escapeHtml(s as string) {
    def r as string init strings.replace($s, "&", "&amp;");
    $r = strings.replace($r, "<", "&lt;");
    $r = strings.replace($r, ">", "&gt;");
    $r = strings.replace($r, "\"", "&quot;");
    $r = strings.replace($r, "'", "&#39;");
    return $r;
}

# titleCase upper-cases the first letter of each space-separated word.
func titleCase(s as string) {
    def out as string init "";
    def first as bool init true;
    for (def w in strings.split($s, " ")) {
        if (not $first) {
            $out = $out + " ";
        }
        $first = false;
        if (len($w) > 0) {
            $out = $out + strings.upper($w[..1]) +
                $w[1..];
        }
    }
    return $out;
}

# urlize slugifies a string: lower-case, alphanumerics kept, spaces / dashes /
# underscores collapsed to single dashes. Chars collect and join once (per-char
# `+` is O(N^2) over the string).
func urlize(s as string) {
    def parts as list of string init [];
    for (def c in strings.chars(strings.lower($s))) {
        if (isAlnum($c)) {
            $parts[] = $c;
        } elseif ($c == " " or $c == "-" or $c == "_") {
            $parts[] = "-";
        }
    }
    def out as string init strings.join($parts, "");
    while (strings.contains($out, "--")) {
        $out = strings.replace($out, "--", "-");
    }
    return $out;
}

func isAlnum(c as string) {
    return strings.contains("abcdefghijklmnopqrstuvwxyz0123456789", $c);
}

func isDigit(c as string) {
    return strings.contains("0123456789", $c);
}

# isNumber reports whether a term is a JSON-style integer / float literal.
func isNumber(s as string) {
    return regex.matches('^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$', $s);
}

# strVal / numVal / boolVal / nullVal build json.Values for literals.
func strVal(s as string) {
    return json.decode(json.encode($s));
}

func numVal(n as int) {
    return json.decode(convert.toString($n));
}

func boolVal(b as bool) {
    if ($b) {
        return json.decode("true");
    }
    return json.decode("false");
}

func nullVal() {
    return json.decode("null");
}

func emptyVars() {
    def v as map of string to json.Value init {};
    return $v;
}
