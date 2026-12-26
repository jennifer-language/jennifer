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
 * @note Not auto-escaped: pipe HTML through `html`. A trim marker needs white
 *   space (`{{- .x -}}`); a bare word or undefined variable throws.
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

# One `{{ ... }}` read off a source: its text without the trim markers and
# outer white space, whether it trims the text on its left / right, where it
# starts and the index just past its `}}`.
def struct Action {
    text as string,
    trimLeft as bool,
    trimRight as bool,
    start as int,
    next as int
};

# One parsed action or text run. `kind` is "text", "output", "assign", "if",
# "with", "range", "template", "block" or "define"; `text` holds the literal
# text, the assigned variable or the template name; `pipe` the pipeline, one
# token list per stage; `body` / `elseBody` index Prog.bodies (-1 for none);
# `cost` is the steps one evaluation counts.
def struct Node {
    kind as string,
    text as string,
    pipe as list of list of string,
    indexVar as string,
    elemVar as string,
    body as int,
    elseBody as int,
    cost as int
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
# else (`if C` in `{{ else if C }}`), `body` the index of the body just parsed,
# `scope` the variables assigned so far in the open bodies.
def struct Parser {
    items as list of string,
    isText as list of bool,
    pos as int,
    prog as Prog,
    stop as string,
    stopRest as string,
    body as int,
    scope as list of string
};

# Everything a render shares: the set, one Prog per set entry (parsed when the
# render reaches it), and the render-wide budget counters.
def struct Ctx {
    set as Set,
    progs as list of Prog,
    budget as kv.Store
};

# A parsed printf verb spec (`%[-][0][width][.prec]verb`).
def struct Verb {
    verb as string,
    width as int,
    leftAlign as bool,
    zeroPad as bool,
    prec as int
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
# evaluated plus the range iterations. Both are per render. Work inside one
# action counts as further steps: one per STEP_OPERANDS terms, STEP_CHARS
# characters a comparison, pipe or printf reads, and STEP_VARS variables copied
# for a body that assigns one.
def const MAX_BUILD_BYTES as int init 67108864;
def const MAX_STEPS as int init 250000;
def const STEP_OPERANDS as int init 16;
def const STEP_CHARS as int init 4096;
def const STEP_ENCODED as int init 512;
def const STEP_VARS as int init 64;

# MAX_FLOAT_PREC caps a `%f` precision: past 18 digits a float64 carries no
# more information.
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

# countSteps charges `n` steps (evaluated actions, range iterations and the
# work inside them) against MAX_STEPS.
func countSteps(budget as kv.Store, n as int) {
    if (kv.incr($budget, "steps", $n) > MAX_STEPS) {
        throw Error{
            kind: "limit",
            message: "tengine: render exceeds {MAX_STEPS} actions and range iterations"
        };
    }
    return;
}

# countRead charges the steps of reading a string of any length.
func countRead(budget as kv.Store, s as string) {
    def n as int init len($s) // STEP_CHARS;
    if ($n > 0) {
        countSteps($budget, $n);
    }
    return;
}

# readText is nodeToString for a value an operation reads, its length charged;
# a list or map, which is encoded first, counts STEP_ENCODED characters a step.
func readText(v as json.Value, budget as kv.Store) as string {
    def s as string init nodeToString($v);
    def t as string init json.typeOf($v);
    if ($t == "list" or $t == "map") {
        countSteps($budget, len($s) // STEP_ENCODED);
    } else {
        countRead($budget, $s);
    }
    return $s;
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

/**
 * Add a template source under `name`, returning a new Set. Any top-level
 * `{{ define "x" }}...{{ end }}` blocks are pulled out and registered as their
 * own entries `x`, so a page can define the sections its base layout pulls in.
 * A name (or a `define`d name) already in the set is replaced. A source may
 * define a template of its own name `name`, when all it holds besides its
 * `define`s is white space and comments.
 * @param set {Set} the set to extend
 * @param name {string} the template name
 * @param src {string} the template source text
 * @return {Set} a new Set with the template (and any `define`s) added
 * @throws {Error} kind "tengine" on an unterminated action, a trim marker
 *   without its white space, or a malformed `define` (no `end`, an `else`,
 *   anything after its name), or a `define` of `name` itself beside other text
 */
export func add(set as Set, name as string, src as string) as Set {
    def s as Set init $set;
    def ops as list of int init openPositions($src);
    if (len($ops) == 0) {
        return addRaw($s, $name, $src);
    }
    # The source is kept as written, cut only at its defines: each leaves an
    # empty comment that carries the trim markers of its tags, so the text on
    # either side of it is never joined into a new `{{`.
    def residual as list of string init [];
    def cs as list of string init strings.chars($src);
    def n as int init len($cs);
    def pos as int init 0;
    def from as int init 0;
    def oc as int init 0;
    def definesItself as bool init false;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            break;
        }
        def act as Action init readAction($cs, $i);
        $pos = $act.next;
        if (firstWord($act.text) != "define") {
            continue;
        }
        def na as NameArg init parseNameArg("define", strings.trim(afterFirstWord($act.text)));
        if ($na.arg != "") {
            fail("unexpected " + $na.arg + " after the name of a define");
        }
        def ea as Action init blockEnd($ops, $oc, $cs, $act.next);
        def body as string init tSlice($cs, $act.next, $ea.start);
        if ($act.trimRight) {
            $body = trimJoint(false, true) + $body;
        }
        if ($ea.trimLeft) {
            $body = $body + trimJoint(true, false);
        }
        $s = addRaw($s, $na.name, $body);
        $definesItself = $definesItself or $na.name == $name;
        $residual[] = tSlice($cs, $from, $i);
        $residual[] = trimJoint($act.trimLeft, $ea.trimRight);
        $pos = $ea.next;
        $from = $pos;
    }
    if ($from == 0) {
        return addRaw($s, $name, $src);
    }
    $residual[] = tSlice($cs, $from, $n);
    def rest as string init strings.join($residual, "");
    if ($definesItself) {
        # Two templates of one name: as in Go, blank text gives way to the
        # define, anything else is a mistake.
        if (not isBlank($rest)) {
            fail('template "' + $name +
                '" has both a define of its own name and text outside its defines');
        }
        return $s;
    }
    return addRaw($s, $name, $rest);
}

# isBlank reports whether a source is only white space and comments.
func isBlank(src as string) as bool {
    def l as Lexed init lex($src);
    for (def i in 0..len($l.items)) {
        def item as string init $l.items[$i];
        if ($l.isText[$i]) {
            if (strings.trim($item) != "") {
                return false;
            }
        } elseif (not strings.startsWith($item, "/*")) {
            return false;
        }
    }
    return true;
}

# trimJoint is an empty comment action with the given trim markers.
func trimJoint(left as bool, right as bool) as string {
    def out as string init '{{';
    if ($left) {
        $out = $out + "- ";
    }
    $out = $out + "/**/";
    if ($right) {
        $out = $out + " -";
    }
    return $out + '}}';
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
        elseBody: -1,
        cost: 1
    };
}

# withPipe is `n` with its pipeline, and the steps evaluating it costs.
func withPipe(n as Node, pipe as list of list of string) as Node {
    def terms as int init 0;
    for (def stage in $pipe) {
        $terms = $terms + len($stage);
    }
    $n.pipe = $pipe;
    $n.cost = 1 + $terms // STEP_OPERANDS;
    return $n;
}

# TRIM_CHARS is the white space a trim marker removes and needs beside it.
def const TRIM_CHARS as string init " \t\r\n";

# readAction reads the action whose `{{` is at cs[i]. As in Go, `{{-` is a trim
# marker only before white space (`{{-3}}` is a number) and `-}}` only after it.
func readAction(cs as list of string, i as int) as Action {
    def j as int init closeActionAt($cs, $i + 2);
    if ($j < 0) {
        fail("unterminated action");
    }
    def out as Action init Action{
        text: tSlice($cs, $i + 2, $j),
        trimLeft: false,
        trimRight: false,
        start: $i,
        next: $j + 2
    };
    if (strings.startsWith($out.text, "-")) {
        def after as string init $cs[$i + 3];
        if ($j == $i + 3 or strings.contains(TRIM_CHARS, $after)) {
            $out.trimLeft = true;
            $out.text = $out.text[1..];
        } elseif (not isDigit($after)) {
            fail('{{- needs white space after it, in {{' + $out.text + '}}');
        }
    }
    if (strings.endsWith($out.text, "-")) {
        if (not strings.contains(TRIM_CHARS, $cs[$j - 2])) {
            fail('-}} needs white space before it, in {{' + $out.text + '}}');
        }
        $out.trimRight = true;
        $out.text = $out.text[..len($out.text) - 1];
    }
    $out.text = strings.trim($out.text);
    return $out;
}

# lex splits a template source into its text runs, trimmed as the actions
# beside them ask, and its actions.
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
    def trimNext as bool init false;
    def done as bool init false;
    while (not $done) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        def act as Action;
        if ($i < 0) {
            $i = $n;
            $done = true;
        } else {
            $act = readAction($cs, $i);
        }
        if ($i > $pos) {
            def text as string init tSlice($cs, $pos, $i);
            if ($trimNext) {
                $text = strings.trimLeftSet($text, TRIM_CHARS);
            }
            if ($act.trimLeft) {
                $text = strings.trimRightSet($text, TRIM_CHARS);
            }
            if ($text != "") {
                $items[] = $text;
                $isText[] = true;
            }
        }
        if (not $done) {
            $items[] = $act.text;
            $isText[] = false;
            $trimNext = $act.trimRight;
            $pos = $act.next;
        }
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
        body: -1,
        scope: []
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

# parseScoped is parseBody for a body whose variables are `scope` plus what it
# assigns itself, which ends with it.
func parseScoped(p as Parser, scope as list of string) {
    def outer as list of string init $p.scope;
    $p.scope = $scope;
    $p = parseBody($p, false);
    $p.scope = $outer;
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
            def sn as Node init simpleNode($item, $text, $kw, $p.scope);
            if ($kw == "template") {
                $p.prog.refs[] = $sn.text;
            }
            if ($sn.kind == "assign" and not lists.contains($p.scope, $sn.text)) {
                $p.scope[] = $sn.text;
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
func simpleNode(item as string, text as bool, kw as string, scope as list of string) {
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
            $n = withPipe($n, parsePipeline($na.arg, $scope));
        }
        return $n;
    }
    if (regex.matches('^\$[^\s|()"\x27`]*\s*:=', $item)) {
        return parseAssign($item, $scope);
    }
    return withPipe(newNode("output"), parsePipeline($item, $scope));
}

# parseAssign parses `$name := PIPELINE`.
func parseAssign(action as string, scope as list of string) {
    if (not regex.matches('^\$[A-Za-z_][A-Za-z0-9_]*\s*:=', $action)) {
        fail('bad variable name in {{ ' + $action + ' }}');
    }
    def eq as int init strings.indexOf($action, ":=");
    def n as Node init newNode("assign");
    $n.text = strings.trim($action[1..$eq]);
    return withPipe($n, parsePipeline($action[$eq + 2..], $scope));
}

# parseControl parses an if / with / range / block / define action, its body,
# and its else chain (`{{ else }}`, or `{{ else if C }}` / `else with` /
# `else range`, which nest one control node as the whole else body and share
# the closing `{{ end }}`), adding the node to body `b`.
func parseControl(p as Parser, b as int, kw as string, rest as string) {
    def n as Node init newNode($kw);
    def scope as list of string init $p.scope;
    if ($kw == "if" or $kw == "with") {
        $n = withPipe($n, parsePipeline($rest, $p.scope));
    } elseif ($kw == "range") {
        def rv as RangeVars init parseRange($rest);
        $n.indexVar = $rv.indexVar;
        $n.elemVar = $rv.elemVar;
        $n = withPipe($n, parsePipeline($rv.source, $p.scope));
        for (def v in [$rv.indexVar, $rv.elemVar]) {
            if ($v != "") {
                $scope[] = $v;
            }
        }
    } else {
        def na as NameArg init parseNameArg($kw, $rest);
        $n.text = $na.name;
        if (len($na.arg) > 0) {
            $n = withPipe($n, parsePipeline($na.arg, $p.scope));
        }
        if ($kw == "block") {
            $p.prog.refs[] = $na.name;
        }
        # A named template starts without the variables around it.
        $scope = [];
    }
    $p = parseScoped($p, $scope);
    $n.body = $p.body;
    if ($p.stop == "else") {
        if ($kw == "block" or $kw == "define") {
            fail('{{ else }} inside {{ ' + $kw + ' }}');
        }
        def tail as string init $p.stopRest;
        if (len($tail) == 0) {
            $p = parseScoped($p, $p.scope);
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

# TOKEN_RE matches one token of a pipeline: a quoted string (up to the end of
# the text when it is unterminated, which unquote refuses), `(`, `)`, `|` or a
# run of anything else.
def const TOKEN_RE as string init '(?s)"(?:\\.|[^"\\])*(?:"|\\?$)|\x27[^\x27]*(?:\x27|$)|' +
    '`[^`]*(?:`|$)|[()|]|[^ \t\r\n()|"\x27`]+';

# parsePipeline splits and tokenises a pipeline and checks its shape: the first
# stage is one expression, each later stage a known pipe with the right number
# of arguments, and every variable one of `scope`. A `|` in a string is text.
func parsePipeline(src as string, scope as list of string) {
    if (len(strings.trim($src)) == 0) {
        fail("missing value in action");
    }
    if (not regex.matches('[ \t\r\n()|"\x27`]', $src)) {
        # One token: a path, a variable, a number.
        def one as list of string init [$src];
        checkExpr($one, 0);
        checkVars($one, $scope);
        return [$one];
    }
    def stages as list of list of string init [[]];
    def depth as int init 0;
    for (def m in regex.findAll(TOKEN_RE, $src)) {
        if ($m.text == "|" and $depth == 0) {
            $stages[] = [];
            continue;
        }
        if ($m.text == "(") {
            $depth = $depth + 1;
        } elseif ($m.text == ")" and $depth > 0) {
            $depth = $depth - 1;
        }
        $stages[len($stages) - 1][] = $m.text;
    }
    def out as list of list of string init [];
    for (def toks in $stages) {
        if (len($toks) == 0) {
            fail("empty pipeline stage in " + $src);
        }
        if (len($out) == 0) {
            def end as int init checkExpr($toks, 0);
            if ($end < len($toks)) {
                fail("unexpected " + $toks[$end] + " in " + $src);
            }
        } else {
            checkStage($toks);
        }
        checkVars($toks, $scope);
        $out[] = decodeLiterals($toks);
    }
    return $out;
}

# checkVars refuses a variable that is not one of `scope`.
func checkVars(toks as list of string, scope as list of string) {
    for (def t in $toks) {
        if (strings.startsWith($t, "$") and $t != "$" and not strings.startsWith($t, "$.")) {
            def name as string init strings.split($t[1..], ".")[0];
            if (not lists.contains($scope, $name)) {
                fail("undefined variable $" + $name);
            }
        }
    }
    return;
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
    if ($tok == ")" or $tok == ":=" or $tok == "|") {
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

# checkTerm rejects a token that is no term: a bad string, number or variable
# name, or a bare word other than `true` / `false`.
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
        return;
    }
    if ($c == "$") {
        if (not regex.matches('^\$(?:[A-Za-z_][A-Za-z0-9_]*)?(?:\.|$)', $tok)) {
            fail("bad variable name " + $tok);
        }
        return;
    }
    if ($c != "." and $tok != "true" and $tok != "false") {
        fail("unknown word " + $tok + " (a string needs quotes, a key a leading dot)");
    }
    return;
}

# --- rendering (private) -----------------------------------------------------

# exec renders body `b` of template `ti` against the current node (`.`), the
# root (`$`), and the variable environment, returning the output. `depth` counts
# nesting levels (control blocks, template / block includes, range bodies) and
# trips MAX_NESTING so an include cycle throws instead of overflowing the stack.
# `vars` is only read here: a body that assigns goes on in execAssigning.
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
    for (def at in 0..len($ctx.progs[$ti].bodies[$b])) {
        def ni as int init $ctx.progs[$ti].bodies[$b][$at];
        if ($ctx.progs[$ti].nodes[$ni].kind == "assign") {
            $parts[] = execAssigning($ctx, $ti, $b, $at, $node, $root, $vars, $depth);
            break;
        }
        $parts[] = execNode($ctx, $ti, $ni, $node, $root, $vars, $depth);
    }
    return strings.join($parts, "");
}

# execAssigning is exec from entry `from` of a body on, with a copy of the
# variables that the body's assignments change.
func execAssigning(
    ctx as Ctx,
    ti as int,
    b as int,
    from as int,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    depth as int) {
    countSteps($ctx.budget, len($vars) // STEP_VARS);
    def env as map of string to json.Value init $vars;
    def parts as list of string init [];
    for (def ni in $ctx.progs[$ti].bodies[$b][$from..]) {
        if ($ctx.progs[$ti].nodes[$ni].kind == "assign") {
            countSteps($ctx.budget, $ctx.progs[$ti].nodes[$ni].cost);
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
        } else {
            $parts[] = execNode($ctx, $ti, $ni, $node, $root, $env, $depth);
        }
    }
    return strings.join($parts, "");
}

# execNode renders one node other than an assignment.
func execNode(
    ctx as Ctx,
    ti as int,
    ni as int,
    node as json.Value,
    root as json.Value,
    vars as map of string to json.Value,
    depth as int) as string {
    def kind as string init $ctx.progs[$ti].nodes[$ni].kind;
    if ($kind == "text") {
        def t as string init $ctx.progs[$ti].nodes[$ni].text;
        countOut($ctx.budget, $t);
        return $t;
    }
    if ($kind == "define") {
        return "";
    }
    countSteps($ctx.budget, $ctx.progs[$ti].nodes[$ni].cost);
    if ($kind == "output") {
        def s as string init nodeToString(
            evalPipe($ctx.progs[$ti].nodes[$ni].pipe, $node, $root, $vars, $ctx.budget));
        countOut($ctx.budget, $s);
        return $s;
    }
    return execControl($ctx, $ti, $ctx.progs[$ti].nodes[$ni], $node, $root, $vars, $depth);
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
    def binds as bool init $n.indexVar != "" or $n.elemVar != "";
    def env as map of string to json.Value init {};
    if ($binds) {
        countSteps($ctx.budget, len($vars) // STEP_VARS);
        $env = $vars;
    }
    def empty as bool init len($ctx.progs[$ti].bodies[$n.body]) == 0;
    for (def i in 0..$count) {
        countSteps($ctx.budget, 1);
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
            if ($binds) {
                $parts[] = exec($ctx, $ti, $n.body, $elem, $root, $env, $depth + 1);
            } else {
                $parts[] = exec($ctx, $ti, $n.body, $elem, $root, $vars, $depth + 1);
            }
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

# blockEnd is the `{{ end }}` that closes the block whose content starts at
# `start`. `from` is the caller's cursor into `ops`, at or before `start`.
func blockEnd(ops as list of int, from as int, cs as list of string, start as int) as Action {
    def depth as int init 0;
    def pos as int init $start;
    def oc as int init $from;
    while (true) {
        $oc = seekOpen($ops, $oc, $pos);
        def i as int init openAt($ops, $oc);
        if ($i < 0) {
            fail('missing {{ end }}');
        }
        def act as Action init readAction($cs, $i);
        def fw as string init firstWord($act.text);
        if ($fw == "if" or $fw == "range" or $fw == "with" or $fw == "block" or $fw == "define") {
            $depth = $depth + 1;
        } elseif ($act.text == "end") {
            if ($depth == 0) {
                return $act;
            }
            $depth = $depth - 1;
        } elseif ($fw == "else" and $depth == 0) {
            fail('{{ else }} inside {{ define }}');
        }
        $pos = $act.next;
    }
}

# --- expression evaluation (private) ----------------------------------------

# resolveTerm resolves one term to a json.Value: `.` / `.a.b` (against the node),
# `$` / `$.a.b` (root), `$var` / `$var.a.b` (variable), a "quoted" string, a
# number, or `true` / `false`.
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
    # a number: checkTerm admits no other word
    return json.decode($term);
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
    return Eval{value: boolVal(compareValues($name, $a.value, $b.value, $budget)), pos: $b.pos};
}

# compareValues applies a comparison function to two values.
func compareValues(op as string, a as json.Value, b as json.Value, budget as kv.Store) {
    if ($op == "eq") {
        return valuesEqual($a, $b, $budget);
    }
    if ($op == "ne") {
        return not valuesEqual($a, $b, $budget);
    }
    def order as int init compareOrder($a, $b, $budget);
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
func valuesEqual(a as json.Value, b as json.Value, budget as kv.Store) {
    def ta as string init json.typeOf($a);
    def tb as string init json.typeOf($b);
    if (isNumeric($ta) and isNumeric($tb)) {
        return numOrder($a, $b) == 0;
    }
    if ($ta == "string" and $tb == "string") {
        return readText($a, $budget) == readText($b, $budget);
    }
    if ($ta == "bool" and $tb == "bool") {
        return json.asBool($a) == json.asBool($b);
    }
    return $ta == "null" and $tb == "null";
}

# compareOrder returns -1 / 0 / 1: numeric when both are numbers, else lexical.
func compareOrder(a as json.Value, b as json.Value, budget as kv.Store) {
    if (isNumeric(json.typeOf($a)) and isNumeric(json.typeOf($b))) {
        return numOrder($a, $b);
    }
    def sa as string init readText($a, $budget);
    def sb as string init readText($b, $budget);
    if ($sa < $sb) {
        return -1;
    }
    if ($sa > $sb) {
        return 1;
    }
    return 0;
}

# numOrder compares two numbers exactly, returning -1 / 0 / 1: each stays an
# int or a float, since a 64-bit int does not fit a float.
func numOrder(a as json.Value, b as json.Value) as int {
    if (json.typeOf($a) == "int") {
        def x as int init json.asInt($a);
        if (json.typeOf($b) == "int") {
            def y as int init json.asInt($b);
            return orderOf($x < $y, $x > $y);
        }
        def f as float init json.asFloat($b);
        return orderOf($x < $f, $x > $f);
    }
    def g as float init json.asFloat($a);
    if (json.typeOf($b) == "int") {
        def z as int init json.asInt($b);
        return orderOf($g < $z, $g > $z);
    }
    def h as float init json.asFloat($b);
    return orderOf($g < $h, $g > $h);
}

func orderOf(less as bool, more as bool) as int {
    if ($less) {
        return -1;
    }
    if ($more) {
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
        return built($budget, strings.upper(readText($val, $budget)));
    }
    if ($name == "lower") {
        return built($budget, strings.lower(readText($val, $budget)));
    }
    if ($name == "title") {
        return built($budget, titleCase(readText($val, $budget)));
    }
    if ($name == "trim") {
        return built($budget, strings.trim(readText($val, $budget)));
    }
    if ($name == "html") {
        return built($budget, escapeHtml(readText($val, $budget)));
    }
    if ($name == "urlize") {
        return built($budget, urlize(readText($val, $budget)));
    }
    if ($name == "len") {
        return numVal(lengthOf($val, $budget));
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
        def keep as int init json.asInt($arg);
        if ($keep < 0) {
            fail("truncate needs a length of 0 or more, got {$keep}");
        }
        return built($budget, truncateStr(readText($val, $budget), $keep));
    }
    # join (checkStage admits no other name)
    return strVal(joinList($val, readText($arg, $budget), $budget));
}

# --- printf (private) -------------------------------------------------------

# VERB_RE is what follows the `%` of a verb: flags, width, precision, verb.
def const VERB_RE as string init '(?s)^([-0]*)([0-9]*)(?:(\.)([0-9]*))?(.?)';

# sprintfValues formats `args` per a printf format string. Verbs: %s %v (string),
# %d (integer), %f (float), %t (bool), %% (literal). Flags `-` (left-align) and
# `0` (zero-pad), a width, and `.prec` (float decimals, or a string's max length).
# Each formatted piece is charged against MAX_BUILD_BYTES before the pieces are
# joined; a lone `%`, another verb, and a verb count other than the argument
# count throw.
func sprintfValues(format as string, args as list of json.Value, budget as kv.Store) {
    countRead($budget, $format);
    # The text before the first `%`, then what follows each one.
    def segs as list of string init strings.split($format, "%");
    def pieces as list of string init [$segs[0]];
    countBuilt($budget, len($segs[0]));
    def ai as int init 0;
    def k as int init 1;
    while ($k < len($segs)) {
        def piece as string init "%";
        def lit as string init $segs[$k];
        $k = $k + 1;
        if ($lit == "" and $k < len($segs)) {
            # `%%`: the text after it is the next segment
            $lit = $segs[$k];
            $k = $k + 1;
        } else {
            def m as regex.Match init regex.find(VERB_RE, $lit);
            def spec as Verb init parseVerb($m);
            if ($ai >= len($args)) {
                fail("printf: no argument for %" + $m.text);
            }
            $piece = formatVerb($spec, $args[$ai], $budget);
            $ai = $ai + 1;
            $lit = $lit[$m.end..];
        }
        countBuilt($budget, len($piece) + len($lit));
        $pieces[] = $piece;
        $pieces[] = $lit;
    }
    if ($ai < len($args)) {
        fail("printf: {len($args)} arguments for {$ai} verbs");
    }
    return strings.join($pieces, "");
}

# parseVerb reads a verb spec from a match of VERB_RE.
func parseVerb(m as regex.Match) {
    def prec as int init -1;
    if ($m.groups[2] != "") {
        $prec = verbNumber($m.groups[3]);
    }
    return Verb{
        verb: $m.groups[4],
        width: verbNumber($m.groups[1]),
        leftAlign: strings.contains($m.groups[0], "-"),
        zeroPad: strings.contains($m.groups[0], "0"),
        prec: $prec
    };
}

# verbNumber reads a width / precision ("" is 0). Past MAX_OUTPUT_BYTES it
# throws: the padding would be allocated before the output budget sees it.
func verbNumber(digits as string) as int {
    def s as string init strings.trimLeftSet($digits, "0");
    if ($s == "") {
        return 0;
    }
    if (len($s) > 8 or convert.toInt($s) > MAX_OUTPUT_BYTES) {
        throw Error{
            kind: "limit",
            message: "tengine: printf width / precision exceeds {MAX_OUTPUT_BYTES}"
        };
    }
    return convert.toInt($s);
}

# formatVerb renders one argument per a parsed verb spec.
func formatVerb(spec as Verb, arg as json.Value, budget as kv.Store) {
    if (len($spec.verb) == 0 or not strings.contains("sdftv", $spec.verb)) {
        fail("printf: bad verb %" + $spec.verb);
    }
    if (($spec.verb == "d" or $spec.verb == "f") and json.typeOf($arg) == "string") {
        countRead($budget, json.asString($arg));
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
            io.sprintf("%f|prec={$p}", floatValueOf($arg)),
            $spec.width,
            $spec.leftAlign,
            $spec.zeroPad);
    }
    if ($spec.verb == "t") {
        return padStr(boolStr(isTruthy($arg)), $spec.width, $spec.leftAlign);
    }
    def s as string init readText($arg, $budget);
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

def const EMPTY_STRING as json.Value init json.decode('""');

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
        # not json.asString, which walks the whole string
        return $v != EMPTY_STRING;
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

func lengthOf(v as json.Value, budget as kv.Store) {
    def t as string init json.typeOf($v);
    if ($t == "string") {
        def n as int init len(json.asString($v));
        countSteps($budget, $n // STEP_CHARS);
        return $n;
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
    return $s[..$n] + "...";
}

# joinList joins a list value's elements with `sep`; a non-list stringifies
# as-is. The result is charged against MAX_BUILD_BYTES before it is built.
func joinList(v as json.Value, sep as string, budget as kv.Store) {
    if (not (json.typeOf($v) == "list")) {
        def s as string init readText($v, $budget);
        countBuilt($budget, len($s));
        return $s;
    }
    def parts as list of string init [];
    def sepLen as int init len($sep);
    for (def i in 0..json.length($v)) {
        def part as string init nodeToString(json.get($v, "/{$i}"));
        countBuilt($budget, len($part) + $sepLen);
        $parts[] = $part;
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
    def out as list of string init [];
    for (def w in strings.split($s, " ")) {
        if ($w == "") {
            $out[] = "";
        } else {
            $out[] = strings.upper($w[..1]) + $w[1..];
        }
    }
    return strings.join($out, " ");
}

# urlize slugifies a string: lower-case, alphanumerics kept, spaces / dashes /
# underscores collapsed to single dashes.
func urlize(s as string) {
    def kept as string init regex.replace('[^a-z0-9 _-]+', strings.lower($s), "");
    return regex.replace('[ _-]+', $kept, "-");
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
