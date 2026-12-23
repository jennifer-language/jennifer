# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# Suite v5 (M32.24), included by benchmark.j: workloads a program does, each
# scaled to about TARGET_MS per run and reported as nanoseconds per
# operation, the median of RUNS runs with their minimum and maximum. The
# calibration runs double as the warm-up. FROZEN once v5 has reference
# numbers (0.31.0): a workload's operation and sizes never change; new
# coverage (web routing, with M33.4's in-memory requests) goes in v6.

# --- v5 inputs: built once, outside every timed run ---------------------

func v5Words() {
    return [
        "alpha",
        "beta",
        "gamma",
        "delta",
        "epsilon",
        "zeta",
        "eta",
        "theta",
        "iota",
        "kappa",
        "lambda",
        "mu",
        "nu",
        "xi",
        "omicron",
        "pi"
    ];
}

# v5Text is about 6 KB of space-separated words with a number every eighth.
func v5Text() {
    def words as list of string init v5Words();
    def parts as list of string init [];
    def i as int init 0;
    while ($i < 1000) {
        $parts[] = $words[$i % 16];
        if ($i % 8 == 0) {
            $parts[] = convert.toString($i);
        }
        $i = $i + 1;
    }
    return strings.join($parts, " ");
}

# v5Json is a 100-record JSON array, about 7 KB.
func v5Json() {
    def parts as list of string init [];
    def i as int init 0;
    while ($i < 100) {
        $parts[] = '{"id":' + convert.toString($i) + ',"name":"item ' + convert.toString($i) +
            '","tags":["a","b","c"],"price":' + convert.toString($i * 3) + '.5,"active":true}';
        $i = $i + 1;
    }
    return "[" + strings.join($parts, ",") + "]";
}

# v5MarkdownDoc is a 20-section document: headings, paragraphs with inline
# markup, a list and a code block in each.
func v5MarkdownDoc() {
    def parts as list of string init [];
    def i as int init 0;
    while ($i < 20) {
        $parts[] = "## Section " + convert.toString($i) + "\n\n" +
            "Some *emphasis*, some **strong** text and a [link](https://example.org/" +
            convert.toString($i) + ") with `code`.\n\n" +
            "- one\n- two\n- three\n\n```\nlet x = " + convert.toString($i) + ";\n```\n";
        $i = $i + 1;
    }
    return strings.join($parts, "\n");
}

def struct V5Item {
    name as string,
    score as int
};

func v5Items() {
    def items as list of V5Item init [];
    def i as int init 0;
    while ($i < 1000) {
        $items[] = V5Item{name: "item" + convert.toString($i), score: ($i * 7919) % 1000};
        $i = $i + 1;
    }
    return $items;
}

def const V5_TEXT as string init v5Text();
def const V5_JSON as string init v5Json();
def const V5_DOC as json.Value init json.decode(V5_JSON);
def const V5_MARKDOWN as string init v5MarkdownDoc();
def const V5_ITEMS as list of V5Item init v5Items();

# --- v5 workloads: each does n operations and returns a checksum --------

func v5FibRec(k as int) as int {
    if ($k < 2) {
        return $k;
    }
    return v5FibRec($k - 1) + v5FibRec($k - 2);
}

# One operation: fib(15), recursive (pure interpreter calls).
func v5Fib(n as int) as int {
    def sum as int init 0;
    for (def i in 0..$n) {
        $sum = $sum + v5FibRec(15);
    }
    return $sum;
}

# One operation: count the primes below 2000 by trial division (pure
# interpreter loops and arithmetic).
func v5Primes(n as int) as int {
    def found as int init 0;
    for (def r in 0..$n) {
        def p as int init 2;
        while ($p < 2000) {
            def d as int init 2;
            def prime as bool init true;
            while ($d * $d <= $p) {
                if ($p % $d == 0) {
                    $prime = false;
                    break;
                }
                $d = $d + 1;
            }
            if ($prime) {
                $found = $found + 1;
            }
            $p = $p + 1;
        }
    }
    return $found;
}

# One operation: decode the 7 KB JSON document.
func v5JsonDecode(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        $acc = $acc + json.length(json.decode(V5_JSON), "");
    }
    return $acc;
}

# One operation: encode the decoded document back to text.
func v5JsonEncode(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        $acc = $acc + len(json.encode(V5_DOC));
    }
    return $acc;
}

# One operation: the markdown document to HTML through doctree.
func v5Markdown(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        $acc = $acc + len(doctree.renderHtml(markdown.parse(V5_MARKDOWN)));
    }
    return $acc;
}

# One operation: every number in the 6 KB text, by regex.
func v5Regex(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        $acc = $acc + len(regex.findAll("[0-9]+", V5_TEXT));
    }
    return $acc;
}

func v5Score(item as V5Item) as int {
    return $item.score;
}

# One operation: sort 1000 structs by a key function.
func v5SortStructs(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        def sorted as list of V5Item init lists.sortBy(V5_ITEMS, v5Score);
        $acc = $acc + $sorted[999].score;
    }
    return $acc;
}

# One operation: count the words of the 6 KB text in a map.
func v5WordCount(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        def counts as map of string to int init {};
        for (def w in strings.split(V5_TEXT, " ")) {
            if (maps.has($counts, $w)) {
                $counts[$w] = $counts[$w] + 1;
            } else {
                $counts[$w] = 1;
            }
        }
        $acc = $acc + len($counts);
    }
    return $acc;
}

# One operation: build a 1000-part string with join.
func v5StringBuild(n as int) as int {
    def acc as int init 0;
    for (def i in 0..$n) {
        def parts as list of string init [];
        for (def k in 0..1000) {
            $parts[] = "row " + convert.toString($k);
        }
        $acc = $acc + len(strings.join($parts, "\n"));
    }
    return $acc;
}

# --- v5 harness ---------------------------------------------------------

def struct V5Workload {
    name as string,
    work as func(int) as int,
    perOp as int
};

def struct V5Row {
    name as string,
    nsPerOp as int,
    minNs as int,
    maxNs as int,
    runs as int,
    opsPerRun as int
};

def struct V5Report {
    schema as string,
    suite as string,
    build as string,
    version as string,
    toolchain as string,
    cpu as string,
    ncpu as int,
    platform as string,
    arch as string,
    virt as string,
    targetMs as int,
    workloads as list of V5Row
};

func v5Nanos() as int {
    return time.unixNanos(time.now());
}

# v5Time runs w.work(n) once and returns its nanoseconds, checking the
# checksum: a build that got faster by computing the wrong answer stops here.
func v5Time(w as V5Workload, n as int) as int {
    def start as int init v5Nanos();
    def got as int init $w.work($n);
    def ns as int init v5Nanos() - $start;
    if ($got != $w.perOp * $n) {
        throw Error{
            kind: "benchmark",
            message: io.sprintf("v5 %s: checksum %d, want %d", $w.name, $got, $w.perOp * $n),
            file: "",
            line: 0,
            col: 0
        };
    }
    return $ns;
}

# v5Measure doubles the operation count until one run takes TARGET_MS (the
# calibration, which warms the run up), then times RUNS runs at that count.
func v5Measure(w as V5Workload) as V5Row {
    def n as int init 1;
    while (v5Time($w, $n) < TARGET_MS * 1000000 and $n < 1073741824) {
        $n = $n * 2;
    }
    def perOp as list of int init [];
    for (def r in 0..RUNS) {
        $perOp[] = v5Time($w, $n) // $n;
    }
    def sorted as list of int init lists.sort($perOp);
    return V5Row{
        name: $w.name,
        nsPerOp: $sorted[len($sorted) // 2],
        minNs: $sorted[0],
        maxNs: $sorted[len($sorted) - 1],
        runs: RUNS,
        opsPerRun: $n
    };
}

func v5Workloads() as list of V5Workload {
    return [
        V5Workload{name: "fib(15), recursive", work: v5Fib, perOp: 610},
        V5Workload{name: "primes below 2000", work: v5Primes, perOp: 303},
        V5Workload{name: "json decode, 7 KB", work: v5JsonDecode, perOp: 100},
        V5Workload{name: "json encode, 7 KB", work: v5JsonEncode, perOp: len(json.encode(V5_DOC))},
        V5Workload{
            name: "markdown to HTML, 20 sections",
            work: v5Markdown,
            perOp: len(doctree.renderHtml(markdown.parse(V5_MARKDOWN)))
        },
        V5Workload{name: "regex findAll, 6 KB", work: v5Regex, perOp: 125},
        V5Workload{name: "sortBy, 1000 structs", work: v5SortStructs, perOp: 999},
        V5Workload{name: "word count in a map, 6 KB", work: v5WordCount, perOp: 141},
        V5Workload{name: "join 1000 parts", work: v5StringBuild, perOp: len(v5JoinOnce())}
    ];
}

func v5JoinOnce() as string {
    def parts as list of string init [];
    for (def k in 0..1000) {
        $parts[] = "row " + convert.toString($k);
    }
    return strings.join($parts, "\n");
}

func runV5() {
    def rows as list of V5Row init [];
    for (def w in v5Workloads()) {
        $rows[] = v5Measure($w);
    }
    def out as V5Report init V5Report{
        schema: "jennifer-benchmark/v5",
        suite: "v5",
        build: meta.BUILD,
        version: meta.VERSION,
        toolchain: meta.TOOLCHAIN,
        cpu: cpuModel(),
        ncpu: os.NCPU,
        platform: os.PLATFORM,
        arch: os.ARCH,
        virt: detectVirt(),
        targetMs: TARGET_MS,
        workloads: $rows
    };
    if (FORMAT == "json") {
        io.printf("%s\n", json.encode($out));
        return;
    }
    io.printf("=== Jennifer benchmark suite v5 ===\n");
    io.printf("build:    %s %s\n", $out.build, $out.version);
    io.printf("compiler: %s\n", $out.toolchain);
    io.printf("cpu:      %s (%d cores)\n", $out.cpu, $out.ncpu);
    io.printf("platform: %s/%s\n", $out.platform, $out.arch);
    io.printf("host:     %s\n", $out.virt);
    io.printf("runs:     %d per workload, about %d ms each\n\n", RUNS, TARGET_MS);
    io.printf(
        "%s|pad=32|align=left %s|pad=12|align=right %s|pad=12|align=right %s|pad=12|align=right\n",
        "Workload",
        "ns/op",
        "min",
        "max"); # lint-disable: L203
    for (def r in $rows) {
        io.printf(
            "%s|pad=32|align=left %d|pad=12|align=right " +
                "%d|pad=12|align=right %d|pad=12|align=right\n",
            $r.name,
            $r.nsPerOp,
            $r.minNs,
            $r.maxNs); # lint-disable: L203
    }
    return;
}
