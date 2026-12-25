# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Data plotting to SVG: turn numbers into a self-contained `<svg>` chart string
 * you can write to a `.svg` file or drop into HTML. A unified `chart` renders
 * one or more `Series` (line / points / both / area, solid or dashed, with
 * optional error bars and marker shapes) with a legend; `line` / `scatter` /
 * `bar` / `bars` / `histogram` are focused wrappers. `bars` groups or stacks
 * multiple series and supports negative (diverging) values. Charts support log
 * scales, a date axis, fonts, configurable margins, positioned legends,
 * reference lines, data labels, and native `<title>` hover tooltips. `gantt`
 * draws a schedule of `Task`s over a date axis. `save` writes the SVG to a
 * file. Pure Jennifer over `math` and `time` / `fs` / `strings` / `lists` /
 * `convert`; both binaries; the visual companion to the `stats` / `ml`
 * numeric stack.
 * @module plot
 * @example
 * import "plot.j" as plot;
 * def opts as plot.Options init plot.Options{};
 * $opts.title = "growth";
 * def a as plot.Series init plot.series("actual", [1.0, 2.0, 3.0], [1.0, 4.0, 9.0]);
 * def b as plot.Series init plot.series("model", [1.0, 2.0, 3.0], [1.2, 3.6, 9.4]);
 * plot.writeFile("growth.svg", plot.chart([$a, $b], $opts));
 */
use io;
use math;
use time;
use fs;
use convert;
use strings;
use lists;
use maps;
use stats;
use regex;

# --- reference lines -----------------------------------------------

/**
 * A reference line drawn across the plot at a constant value on one axis - a
 * threshold, target, or marker.
 * @field axis {string} "y" for a horizontal line, "x" for a vertical one; any
 *   other value, "" too, is refused
 * @field value {float} the data value the line sits at
 * @field label {string} an optional caption drawn by the line ("" = none)
 * @field color {string} the line colour (default "#cc0000"; "" is refused)
 * @field dash {bool} dashed (true) or solid
 */
export def struct RefLine {
    axis as string,
    value as float,
    label as string,
    color as string init "#cc0000",
    dash as bool
};

/**
 * A horizontal reference line at y = value (a threshold / target).
 * @param value {float} the y value
 * @param label {string} an optional caption ("" = none)
 * @return {RefLine} the reference line
 */
export func hline(value as float, label as string) as RefLine {
    return RefLine{axis: "y", value: $value, label: $label, dash: true};
}

/**
 * A vertical reference line at x = value (a marker in time / along x).
 * @param value {float} the x value
 * @param label {string} an optional caption ("" = none)
 * @return {RefLine} the reference line
 */
export func vline(value as float, label as string) as RefLine {
    return RefLine{axis: "x", value: $value, label: $label, dash: true};
}

# --- options + series ----------------------------------------------

def const ML as int init 55;
def const MR as int init 18;
def const MT as int init 38;
def const MB as int init 46;
def const DEFAULT_HEIGHT as int init 400;

/**
 * Chart options: canvas size, captions, colours, fonts, margins, axis modes,
 * legend placement, data labels, tooltips, and reference lines. `Options{}`
 * is the defaults; a literal names the fields that differ.
 * @field width {int} canvas width in pixels
 * @field height {int} canvas height in pixels
 * @field title {string} chart title, centred at the top ("" = none)
 * @field xLabel {string} x-axis caption ("" = none)
 * @field yLabel {string} y-axis caption, rotated ("" = none)
 * @field color {string} the default data colour (single-series line / scatter / bar)
 * @field background {string} the canvas background colour
 * @field fontFamily {string} the CSS font-family for all text
 * @field fontSize {int} the base tick-label size; the title and captions scale off it
 * @field grid {bool} draw gridlines (false = short tick marks instead)
 * @field legend {bool} draw a legend for named / multiple series
 * @field legendPos {string} "top-right" / "top-left" / "bottom-right" / "bottom-left"
 * @field xLog {bool} log10 x scale (values must be positive); `chart`, `line` and
 *   `scatter` only
 * @field yLog {bool} log10 y scale (values must be positive); `chart`, `line` and
 *   `scatter` only
 * @field xDate {bool} treat x values as Unix seconds and label them as dates;
 *   `chart`, `line` and `scatter` only
 * @field dateFormat {string} strftime pattern for date labels ("" = chosen by tick spacing)
 * @field marginLeft {int} left margin (room for y labels)
 * @field marginRight {int} right margin
 * @field marginTop {int} top margin (room for the title)
 * @field marginBottom {int} bottom margin (room for x labels)
 * @field barMode {string} "grouped" or "stacked" for a multi-series `bars` chart
 * @field barLabels {bool} draw the value above each grouped bar
 * @field hover {bool} attach `<title>` tooltips to marks (native browser hover)
 * @field refLines {list of RefLine} reference lines drawn over the data
 */
export def struct Options {
    width as int init 640,
    height as int init DEFAULT_HEIGHT,
    title as string,
    xLabel as string,
    yLabel as string,
    color as string init "#3366cc",
    background as string init "#ffffff",
    fontFamily as string init "sans-serif",
    fontSize as int init 11,
    grid as bool init true,
    legend as bool init true,
    legendPos as string init "top-right",
    xLog as bool,
    yLog as bool,
    xDate as bool,
    dateFormat as string,
    marginLeft as int init ML,
    marginRight as int init MR,
    marginTop as int init MT,
    marginBottom as int init MB,
    barMode as string init "grouped",
    barLabels as bool,
    hover as bool init true,
    refLines as list of RefLine
};

/**
 * Sensible defaults: a 640x400 canvas, no title / labels, blue data on white, a
 * sans-serif 11px base font, gridlines and a top-right legend on, linear scales,
 * grouped bars, tooltips on, no data labels, no reference lines: `Options{}`.
 * @return {Options} the default options
 * @deprecated use `plot.Options{}`; removed in 0.32.0
 */
export func defaults() as Options {
    def o as Options;
    return $o;
}

/**
 * One plotted data series. For line / scatter / area `xs` and `ys` are the
 * coordinates; for `bars` only `ys` (the per-category values) is used. `yErr`,
 * one error per value, draws symmetric error bars (linear y only);
 * `shape` picks the scatter marker.
 * @field name {string} the legend label ("" = not listed)
 * @field xs {list of float} the x coordinates (unused by `bars`)
 * @field ys {list of float} the y coordinates / bar values
 * @field color {string} the series colour ("" = auto from the palette)
 * @field mark {string} "line" (the default) / "points" / "both" / "area"
 * @field dash {bool} draw the line dashed
 * @field yErr {list of float} symmetric +/- error per point, none negative ([] = none)
 * @field shape {string} marker for points: "circle" (the default) / "square" /
 *   "triangle" / "diamond"
 */
export def struct Series {
    name as string,
    xs as list of float,
    ys as list of float,
    color as string,
    mark as string init "line",
    dash as bool,
    yErr as list of float,
    shape as string init "circle"
};

/**
 * A line series (mark "line"). Set `.mark` / `.color` / `.dash` / `.yErr` /
 * `.shape` on the result.
 * @param name {string} the legend label
 * @param xs {list of float} the x coordinates
 * @param ys {list of float} the y coordinates
 * @return {Series} the series
 */
export func series(name as string, xs as list of float, ys as list of float) as Series {
    return Series{
        name: $name,
        xs: $xs,
        ys: $ys,
        color: "",
        mark: "line",
        dash: false,
        yErr: [],
        shape: "circle"
    };
}

/**
 * A points (scatter) series (mark "points").
 * @param name {string} the legend label
 * @param xs {list of float} the x coordinates
 * @param ys {list of float} the y coordinates
 * @return {Series} the series
 */
export func points(name as string, xs as list of float, ys as list of float) as Series {
    return Series{
        name: $name,
        xs: $xs,
        ys: $ys,
        color: "",
        mark: "points",
        dash: false,
        yErr: [],
        shape: "circle"
    };
}

/**
 * Convert a `list of int` to a `list of float`, since the chart functions take
 * float data and an int list does not match a float parameter.
 * @param xs {list of int} the integers
 * @return {list of float} the same values as floats
 */
export func floats(xs as list of int) as list of float {
    def out as list of float init [];
    for (def x in $xs) {
        $out[] = convert.toFloat($x);
    }
    return $out;
}

# --- geometry + palette (private) ----------------------------------

def struct Geom {
    x0 as int,
    y0 as int,
    x1 as int,
    y1 as int
};

func geomOf(opts as Options) {
    return Geom{
        x0: $opts.marginLeft,
        y0: $opts.marginTop,
        x1: $opts.width - $opts.marginRight,
        y1: $opts.height - $opts.marginBottom
    };
}

func paletteColor(i as int) {
    def pal as list of string init [
        "#3366cc",
        "#dc3912",
        "#109618",
        "#ff9900",
        "#990099",
        "#0099c6",
        "#dd4477",
        "#66aa00"
    ];
    return $pal[$i % len($pal)];
}

func sx(g as Geom, v as float, lo as float, hi as float, isLog as bool) {
    # tfm is inlined here (and in sy) instead of called: these two are the
    # per-point geometry hot path, and a linear axis makes the call a no-op.
    def tlo as float init $lo;
    def thi as float init $hi;
    if ($isLog) {
        $tlo = math.log10($lo);
        $thi = math.log10($hi);
    }
    if ($thi == $tlo) {
        return convert.toFloat($g.x0 + $g.x1) / 2.0;
    }
    def tv as float init $v;
    if ($isLog) {
        $tv = math.log10($v);
    }
    return convert.toFloat($g.x0) + ($tv - $tlo) / ($thi - $tlo) * convert.toFloat($g.x1 - $g.x0);
}

func sy(g as Geom, v as float, lo as float, hi as float, isLog as bool) {
    def tlo as float init $lo;
    def thi as float init $hi;
    if ($isLog) {
        $tlo = math.log10($lo);
        $thi = math.log10($hi);
    }
    if ($thi == $tlo) {
        return convert.toFloat($g.y0 + $g.y1) / 2.0;
    }
    def tv as float init $v;
    if ($isLog) {
        $tv = math.log10($v);
    }
    return convert.toFloat($g.y0) + ($thi - $tv) / ($thi - $tlo) * convert.toFloat($g.y1 - $g.y0);
}

# --- numeric + string helpers (private) ----------------------------

func num(x as float) {
    # A magnitude at or beyond 2^63 overflows math.round (int range); render it in
    # the float's own compact scientific form instead of crashing.
    def r as int init 0;
    try {
        $r = math.round($x);
    } catch (e) {
        return convert.toString($x);
    }
    if (math.abs($x - convert.toFloat($r)) < 0.001) {
        return convert.toString($r);
    }
    return io.sprintf("%f|prec=2", $x);
}

# VALUE_TEXT_STEP and TICK_TEXT_STEP are the smallest tick spacings num's two
# decimals suffice for, in a data value and in a tick label.
def const VALUE_TEXT_STEP as float init 0.1;
def const TICK_TEXT_STEP as float init 0.01;

# SMALL_FIXED is the magnitude below which a value is written in scientific form.
def const SMALL_FIXED as float init 0.0001;

# exponentOf is the decimal exponent of x > 0: the e of the largest 10^e <= x.
# The nudge keeps an exact power of ten, whose logarithm may fall just short.
func exponentOf(x as float) {
    return math.floor(math.log10($x) + 0.000000001);
}

# valueText formats a data value of an axis for a tooltip or a bar label, with one
# digit more than the tick labels where the ticks are closer than num can tell
# apart. On a log axis the value's own magnitude counts.
func valueText(v as float, ax as Axis) {
    def step as float init $ax.step;
    if ($ax.isLog) {
        $step = $v / 10.0;
    }
    if ($step >= VALUE_TEXT_STEP or $v == 0.0) {
        return num($v);
    }
    if (math.abs($v) < SMALL_FIXED) {
        return convert.toString($v);
    }
    def digits as int init 1 - exponentOf($step);
    def text as string init io.sprintf("%f|prec={$digits}", $v);
    # Drop trailing zeros; a value that rounds to nothing is a plain 0.
    def short as string init regex.replace('\.?0+$', $text, "");
    if ($short == "-0") {
        return "0";
    }
    return $short;
}

# tickText formats a linear axis' tick with the decimals its spacing needs.
func tickText(v as float, step as float, largest as float) {
    if ($step >= TICK_TEXT_STEP) {
        return num($v);
    }
    # The tick as a whole count of 10^e, free of the rounding of its sum.
    def e as int init exponentOf($step);
    def units as int init math.round($v / math.pow(10.0, convert.toFloat($e)));
    if ($units == 0) {
        return "0";
    }
    if ($largest < SMALL_FIXED) {
        return convert.toString(convert.toFloat("{$units}e{$e}"));
    }
    def digits as int init -$e;
    return io.sprintf("%f|prec={$digits}", $v);
}

# XML_CONTROL matches the characters XML 1.0 forbids in a document: the C0
# controls (all but TAB, LF and CR), U+FFFE and U+FFFF; not even an escaped
# character reference can carry one.
def const XML_CONTROL as string init '[\x00-\x08\x0b\x0c\x0e-\x1f\x{fffe}\x{ffff}]';

# checkXmlText refuses a string holding a character XML 1.0 forbids:
# written into the SVG it would leave a document no XML parser accepts.
func checkXmlText(s as string) {
    if (regex.matches(XML_CONTROL, $s)) {
        throw Error{
            kind: "plot",
            message: "plot: text contains a character that SVG (XML) cannot hold"
        };
    }
}

func svgEsc(s as string) {
    checkXmlText($s);
    # Fast path: most strings (colours, tooltips) carry no special char, and the
    # three replaces below would otherwise scan and reallocate for each one.
    # indexOf skips the allocation when there is nothing to escape.
    if (strings.indexOf($s, "&") < 0 and strings.indexOf($s, "<") < 0 and
        strings.indexOf($s, ">") < 0) {
        return $s;
    }
    def out as string init strings.replace($s, "&", "&amp;");
    $out = strings.replace($out, "<", "&lt;");
    $out = strings.replace($out, ">", "&gt;");
    return $out;
}

# attrEsc escapes a string for use inside a double-quoted SVG attribute value:
# svgEsc plus the double-quote, so a user-supplied colour / font-family / label
# can never break out of the attribute and inject markup. Applied to
# every attribute slot fed a caller-controlled value; a palette / literal colour
# passes through unchanged.
func attrEsc(s as string) {
    checkXmlText($s);
    if (strings.indexOf($s, "&") < 0 and strings.indexOf($s, "<") < 0 and
        strings.indexOf($s, ">") < 0 and strings.indexOf($s, '"') < 0) {
        return $s;
    }
    return strings.replace(svgEsc($s), '"', "&quot;");
}

# capName bounds a per-mark tooltip string so a pathological series name cannot
# amplify output by (name-length x mark-count).
def const MAX_TOOLTIP as int init 64;

func capName(s as string) {
    if (len($s) > MAX_TOOLTIP) {
        return $s[..MAX_TOOLTIP] + "...";
    }
    return $s;
}

# The upper bound on histogram buckets: one int argument drives both the bucket
# list allocation and the bar-element count, so it is capped to keep a stray
# large value from a fatal, uncatchable OOM.
def const MAX_BINS as int init 10000;

def const MARKS as list of string init ["line", "points", "both", "area"];
def const SHAPES as list of string init ["circle", "square", "triangle", "diamond"];
def const LEGEND_POS as list of string init [
    "top-right",
    "top-left",
    "bottom-right",
    "bottom-left"
];
def const BAR_MODES as list of string init ["grouped", "stacked"];

# titleChild returns a <title> child (a native browser tooltip) or "" when hover
# is off or the text is empty.
func titleChild(hover as bool, text as string) {
    if ($hover and $text != "") {
        return '<title>' + svgEsc($text) + '</title>';
    }
    return "";
}

# elemWithTitle emits a shape element, self-closing when it has no <title> child.
func elemWithTitle(tag as string, attrs as string, title as string) {
    if ($title == "") {
        return '<' + $tag + ' ' + $attrs + '/>';
    }
    return '<' + $tag + ' ' + $attrs + '>' + $title + '</' + $tag + '>';
}

func lineEl(x1 as float, y1 as float, x2 as float, y2 as float, stroke as string, w as string) {
    return '<line x1="' + num($x1) + '" y1="' + num($y1) + '" x2="' + num($x2) + '" y2="' +
        num($y2) + '" stroke="' + attrEsc($stroke) + '" stroke-width="' + $w + '"/>';
}

func labelText(
    opts as Options,
    x as float,
    y as float,
    anchor as string,
    size as int,
    weight as string,
    fill as string,
    s as string) {
    return '<text x="' + num($x) + '" y="' + num($y) + '" text-anchor="' + $anchor +
        '" font-family="' + attrEsc($opts.fontFamily) + '" font-size="' + convert.toString($size) +
        '" font-weight="' + $weight + '" fill="' + attrEsc($fill) + '">' + svgEsc($s) + '</text>';
}

# markerEl draws a scatter marker, with an optional tooltip. cxs / cys are the
# centre coordinates already run through num() by the caller - the marker loop
# would otherwise format each point twice (once for the line, once here).
func markerEl(
    shape as string,
    cxs as string,
    cys as string,
    cx as float,
    cy as float,
    r as float,
    col as string,
    title as string) {
    if ($shape == "square") {
        return elemWithTitle(
            "rect",
            'x="' + num($cx - $r) + '" y="' + num($cy - $r) + '" width="' + num($r * 2.0) +
                '" height="' + num($r * 2.0) + '" fill="' + attrEsc($col) + '"',
            $title);
    }
    if ($shape == "triangle") {
        def p as string init $cxs + ',' + num($cy - $r) + ' ' + num($cx - $r) + ',' +
            num($cy + $r) + ' ' + num($cx + $r) + ',' + num($cy + $r);
        return elemWithTitle("polygon", 'points="' + $p + '" fill="' + attrEsc($col) + '"', $title);
    }
    if ($shape == "diamond") {
        def p as string init $cxs + ',' + num($cy - $r) + ' ' + num($cx + $r) + ',' + $cys + ' ' +
            $cxs + ',' + num($cy + $r) + ' ' + num($cx - $r) + ',' + $cys;
        return elemWithTitle("polygon", 'points="' + $p + '" fill="' + attrEsc($col) + '"', $title);
    }
    return elemWithTitle(
        "circle",
        'cx="' + $cxs + '" cy="' + $cys + '" r="' + num($r) + '" fill="' + attrEsc($col) + '"',
        $title);
}

func barRect(x as float, yTop as float, w as float, h as float, col as string, title as string) {
    return elemWithTitle(
        "rect",
        'x="' + num($x) + '" y="' + num($yTop) + '" width="' + num($w) + '" height="' + num($h) +
            '" fill="' + attrEsc($col) + '"',
        $title);
}

# --- axes ----------------------------------------------------------

def struct Axis {
    ticks as list of float,
    labels as list of string,
    lo as float,
    hi as float,
    isLog as bool,
    step as float # the tick spacing of a linear axis
};

func niceNum(x as float, round as bool) {
    def expv as int init math.floor(math.log10($x));
    def base as float init math.pow(10.0, convert.toFloat($expv));
    def f as float init $x / $base;
    def nf as float init 10.0;
    if ($round) {
        if ($f < 1.5) {
            $nf = 1.0;
        } elseif ($f < 3.0) {
            $nf = 2.0;
        } elseif ($f < 7.0) {
            $nf = 5.0;
        }
    } else {
        if ($f <= 1.0) {
            $nf = 1.0;
        } elseif ($f <= 2.0) {
            $nf = 2.0;
        } elseif ($f <= 5.0) {
            $nf = 5.0;
        }
    }
    return $nf * $base;
}

# flatTop is hi, or the end of the range a flat one (hi <= lo) is widened to. At
# a large magnitude a `+ 1.0` bump is below the float ULP and collapses back to
# `lo` (feeding log10(0) downstream), so it scales with the magnitude.
func flatTop(lo as float, hi as float) {
    if ($hi > $lo) {
        return $hi;
    }
    if (math.abs($lo) > 1000.0) {
        return $lo + math.abs($lo) * 0.001;
    }
    return $lo + 1.0;
}

# MIN_SPAN is the smallest range an axis draws, and MIN_STEP the smallest tick
# spacing relative to the values: below about two units in the last place,
# adding the spacing no longer moves a tick.
def const MIN_SPAN as float init 1e-300;
def const MIN_STEP as float init 4.5e-16;

# niceStep is the tick spacing for lo..top. A range too narrow for the size of
# its values to be told apart as floats is refused.
func niceStep(lo as float, top as float, count as int) {
    def span as float init $top - $lo;
    if ($span >= MIN_SPAN) {
        def step as float init niceNum(niceNum($span, false) / convert.toFloat($count - 1), true);
        if ($step >= math.max(math.abs($lo), math.abs($top)) * MIN_STEP) {
            return $step;
        }
    }
    throw Error{
        kind: "plot",
        message: "plot: the values lie too close together for their size to draw an axis"
    };
}

func niceTicks(lo as float, hi as float, count as int) {
    def top as float init flatTop($lo, $hi);
    def spacing as float init niceStep($lo, $top, $count);
    def niceMin as float init convert.toFloat(math.floor($lo / $spacing)) * $spacing;
    def niceMax as float init convert.toFloat(math.ceil($top / $spacing)) * $spacing;
    def ticks as list of float init [];
    def t as float init $niceMin;
    def guard as int init 0;
    while ($t <= $niceMax + $spacing * 0.001 and $guard < 1000) {
        $ticks[] = $t;
        $t = $t + $spacing;
        $guard = $guard + 1;
    }
    return $ticks;
}

func linearAxis(dmin as float, dmax as float) {
    def step as float init niceStep($dmin, flatTop($dmin, $dmax), 6);
    def ticks as list of float init niceTicks($dmin, $dmax, 6);
    def lo as float init $ticks[0];
    def hi as float init $ticks[len($ticks) - 1];
    def largest as float init math.max(math.abs($lo), math.abs($hi));
    def labels as list of string init [];
    for (def t in $ticks) {
        $labels[] = tickText($t, $step, $largest);
    }
    return Axis{ticks: $ticks, labels: $labels, lo: $lo, hi: $hi, isLog: false, step: $step};
}

# LOG_TICKS bounds the labelled decades of a log axis: a longer one labels every
# second, third, ... decade.
def const LOG_TICKS as int init 12;

# decadeText labels the tick 10^k, exactly where num would round it away.
func decadeText(k as int) {
    if ($k >= -2) {
        return num(math.pow(10.0, convert.toFloat($k)));
    }
    return convert.toString(convert.toFloat("1e{$k}"));
}

func logAxis(dmin as float, dmax as float) {
    if ($dmin <= 0.0) {
        throw Error{kind: "plot", message: "plot: a log axis needs strictly positive values"};
    }
    if ($dmin < MIN_SPAN) {
        throw Error{kind: "plot", message: "plot: a log axis needs values of at least 1e-300"};
    }
    def loExp as int init math.floor(math.log10($dmin));
    def hiExp as int init math.ceil(math.log10($dmax));
    if ($hiExp <= $loExp) {
        $hiExp = $loExp + 1;
    }
    def ticks as list of float init [];
    def labels as list of string init [];
    def every as int init math.ceil(($hiExp - $loExp) / LOG_TICKS);
    for (def k as int init $loExp; $k <= $hiExp; $k = $k + $every) {
        $ticks[] = math.pow(10.0, convert.toFloat($k));
        $labels[] = decadeText($k);
    }
    return Axis{
        ticks: $ticks,
        labels: $labels,
        lo: math.pow(10.0, convert.toFloat($loExp)),
        hi: math.pow(10.0, convert.toFloat($hiExp)),
        isLog: true,
        step: 0.0
    };
}

# DATE_STEPS are the tick spacings of a date axis up to a week, in seconds, and
# MONTH_STEPS those above, in months (up to 100 years).
def const DATE_STEPS as list of int init [
    1,
    2,
    5,
    10,
    15,
    30,
    60,
    120,
    300,
    600,
    900,
    1800,
    3600,
    7200,
    10800,
    21600,
    43200,
    86400,
    172800,
    604800
];
def const MONTH_STEPS as list of int init [1, 2, 3, 6, 12, 24, 60, 120, 240, 600, 1200];

# WEEK is a week, MONTH the mean month, both in seconds; MONDAY is 1970-01-05,
# the first Monday of Unix time, which week ticks count from.
def const WEEK as int init 604800;
def const MONTH as int init 2629746;
def const MONDAY as int init 345600;

# dateStep is the spacing for about count ticks over span seconds: the first of
# DATE_STEPS and MONTH_STEPS that is long enough, the latter in mean months.
func dateStep(span as int, count as int) {
    def target as int init $span // $count;
    for (def step in DATE_STEPS) {
        if ($step >= $target) {
            return $step;
        }
    }
    for (def months in MONTH_STEPS) {
        if ($months * MONTH >= $target) {
            return $months * MONTH;
        }
    }
    return MONTH_STEPS[len(MONTH_STEPS) - 1] * MONTH;
}

func datePattern(step as int) {
    if ($step < 60) {
        return "%H:%M:%S";
    }
    if ($step < 3600) {
        return "%H:%M";
    }
    if ($step < 86400) {
        return "%m-%d %H:%M";
    }
    if ($step <= WEEK) {
        return "%Y-%m-%d";
    }
    return "%Y-%m";
}

# monthStart is the Unix time at which month m begins, counted from year 0
# (m = year * 12 + month - 1): the days-from-civil formula, whose year starts in
# March, for the first of a month.
func monthStart(m as int) {
    def y as int init ($m - 2) // 12;
    def fromMarch as int init ($m - 2) % 12;
    def days as int init $y * 365 + $y // 4 - $y // 100 + $y // 400 +
        (153 * $fromMarch + 2) // 5 - 719468;
    return $days * 86400;
}

# dateTicks lists the ticks within lo..hi (Unix seconds): the starts of every
# n-th month, n dividing or a multiple of the year, for a spacing of months; the
# multiples of the spacing, week ticks being Mondays, for a shorter one.
func dateTicks(lo as int, hi as int, step as int) {
    def ticks as list of int init [];
    if ($step > WEEK) {
        def months as int init $step // MONTH;
        def at as time.Time init time.fromUnix($lo);
        def m as int init (time.year($at) * 12 + time.month($at) - 1) // $months * $months;
        while (monthStart($m) <= $hi) {
            if (monthStart($m) >= $lo) {
                $ticks[] = monthStart($m);
            }
            $m = $m + $months;
        }
        return $ticks;
    }
    def base as int init 0;
    if ($step == WEEK) {
        $base = MONDAY;
    }
    def t as int init ($lo - $base + $step - 1) // $step * $step + $base;
    while ($t <= $hi) {
        $ticks[] = $t;
        $t = $t + $step;
    }
    return $ticks;
}

func dateAxis(dmin as float, dmax as float, count as int, fmt as string) {
    def loSec as int init math.trunc($dmin);
    def hiSec as int init math.trunc($dmax);
    def step as int init dateStep(math.max($hiSec - $loSec, 1), $count);
    def pattern as string init $fmt;
    if ($pattern == "") {
        $pattern = datePattern($step);
    }
    def ticks as list of float init [];
    def labels as list of string init [];
    for (def t in dateTicks($loSec, $hiSec, $step)) {
        $ticks[] = convert.toFloat($t);
        $labels[] = time.format(time.fromUnix($t), $pattern);
    }
    return Axis{
        ticks: $ticks,
        labels: $labels,
        lo: $dmin,
        hi: $dmax,
        isLog: false,
        step: convert.toFloat($step)
    };
}

func makeAxis(dmin as float, dmax as float, isLog as bool, isDate as bool, fmt as string) {
    if ($isDate) {
        return dateAxis($dmin, $dmax, 6, $fmt);
    }
    if ($isLog) {
        return logAxis($dmin, $dmax);
    }
    return linearAxis($dmin, $dmax);
}

# --- frame + axis drawing (private) --------------------------------

func frameCommon(g as Geom, opts as Options) {
    def out as list of string init [];
    $out[] = '<rect x="0" y="0" width="' + convert.toString($opts.width) + '" height="' +
        convert.toString($opts.height) + '" fill="' + attrEsc($opts.background) + '"/>';
    $out[] = '<rect x="' + convert.toString($g.x0) + '" y="' + convert.toString($g.y0) +
        '" width="' + convert.toString($g.x1 - $g.x0) + '" height="' +
        convert.toString($g.y1 - $g.y0) + '" fill="none" stroke="#cccccc" stroke-width="1"/>';
    if ($opts.title != "") {
        $out[] = labelText(
            $opts,
            convert.toFloat($opts.width // 2),
            22.0,
            "middle",
            $opts.fontSize + 4,
            "bold",
            "#222222",
            $opts.title);
    }
    if ($opts.xLabel != "") {
        $out[] = labelText(
            $opts,
            convert.toFloat(($g.x0 + $g.x1) // 2),
            convert.toFloat($opts.height - 8),
            "middle",
            $opts.fontSize + 1,
            "normal",
            "#333333",
            $opts.xLabel);
    }
    if ($opts.yLabel != "") {
        def cy as int init ($g.y0 + $g.y1) // 2;
        $out[] = '<text x="14" y="' + convert.toString($cy) +
            '" text-anchor="middle" font-family="' + attrEsc($opts.fontFamily) + '" font-size="' +
            convert.toString($opts.fontSize + 1) + '" fill="#333333" transform="rotate(-90 14 ' +
            convert.toString($cy) + ')">' + svgEsc($opts.yLabel) + '</text>';
    }
    return $out;
}

func drawYAxis(g as Geom, opts as Options, ax as Axis) {
    def out as list of string init [];
    for (def i in 0..len($ax.ticks)) {
        def y as float init sy($g, $ax.ticks[$i], $ax.lo, $ax.hi, $ax.isLog);
        if ($opts.grid) {
            $out[] = lineEl(convert.toFloat($g.x0), $y, convert.toFloat($g.x1), $y, "#eeeeee", "1");
        } else {
            $out[] = lineEl(
                convert.toFloat($g.x0 - 4),
                $y,
                convert.toFloat($g.x0),
                $y,
                "#999999",
                "1");
        }
        $out[] = labelText(
            $opts,
            convert.toFloat($g.x0 - 6),
            $y + 4.0,
            "end",
            $opts.fontSize,
            "normal",
            "#333333",
            $ax.labels[$i]);
    }
    return $out;
}

func drawXAxis(g as Geom, opts as Options, ax as Axis) {
    def out as list of string init [];
    for (def i in 0..len($ax.ticks)) {
        def x as float init sx($g, $ax.ticks[$i], $ax.lo, $ax.hi, $ax.isLog);
        if ($opts.grid) {
            $out[] = lineEl($x, convert.toFloat($g.y0), $x, convert.toFloat($g.y1), "#eeeeee", "1");
        } else {
            $out[] = lineEl(
                $x,
                convert.toFloat($g.y1),
                $x,
                convert.toFloat($g.y1 + 4),
                "#999999",
                "1");
        }
        $out[] = labelText(
            $opts,
            $x,
            convert.toFloat($g.y1 + 16),
            "middle",
            $opts.fontSize,
            "normal",
            "#333333",
            $ax.labels[$i]);
    }
    return $out;
}

func svgWrap(opts as Options, body as list of string) {
    def head as string init '<svg xmlns="http://www.w3.org/2000/svg" width="' +
        convert.toString($opts.width) + '" height="' + convert.toString($opts.height) +
        '" viewBox="0 0 ' + convert.toString($opts.width) + ' ' + convert.toString($opts.height) +
        '">';
    def parts as list of string init [$head];
    $parts = lists.concat($parts, $body);
    $parts[] = '</svg>';
    return strings.join($parts, "\n") + "\n";
}

# --- series + legend + reference lines (private) -------------------

func dashAttr(dash as bool, pattern as string) {
    if ($dash) {
        return ' stroke-dasharray="' + $pattern + '"';
    }
    return "";
}

# pointTitle is the tooltip text for a data point: "name: y" for a named series,
# else "(x, y)".
func pointTitle(s as Series, x as float, y as float, xa as Axis, ya as Axis) {
    if ($s.name != "") {
        return capName($s.name) + ": " + valueText($y, $ya);
    }
    return "(" + valueText($x, $xa) + ", " + valueText($y, $ya) + ")";
}

func errorBars(g as Geom, s as Series, col as string, xa as Axis, ya as Axis) {
    def out as list of string init [];
    for (def i in 0..len($s.ys)) {
        def x as float init sx($g, $s.xs[$i], $xa.lo, $xa.hi, $xa.isLog);
        def e as float init $s.yErr[$i];
        def yHi as float init sy($g, $s.ys[$i] + $e, $ya.lo, $ya.hi, false);
        def yLo as float init sy($g, $s.ys[$i] - $e, $ya.lo, $ya.hi, false);
        $out[] = lineEl($x, $yLo, $x, $yHi, $col, "1");
        $out[] = lineEl($x - 3.0, $yLo, $x + 3.0, $yLo, $col, "1");
        $out[] = lineEl($x - 3.0, $yHi, $x + 3.0, $yHi, $col, "1");
    }
    return $out;
}

func drawSeries(g as Geom, s as Series, col as string, xa as Axis, ya as Axis, opts as Options) {
    # One pass over the points computes each coordinate pair once and formats it
    # once; the "both" / "area" marks do not re-run sx/sy and num() in a second
    # loop, which would double the per-point work (the hot path of every line
    # chart).
    def out as list of string init [];
    def n as int init len($s.xs);
    def haveLine as bool init $s.mark == "line" or $s.mark == "both" or $s.mark == "area";
    def havePts as bool init $s.mark == "points" or $s.mark == "both";
    def coords as list of string init [];
    def markers as list of string init [];
    if ($haveLine) {
        for (def i in 0..$n) {
            def cx as float init sx($g, $s.xs[$i], $xa.lo, $xa.hi, $xa.isLog);
            def cy as float init sy($g, $s.ys[$i], $ya.lo, $ya.hi, $ya.isLog);
            def cxs as string init num($cx);
            def cys as string init num($cy);
            $coords[] = $cxs + ',' + $cys;
            if ($havePts) {
                def mt as string init "";
                if ($opts.hover) {
                    $mt = titleChild(true, pointTitle($s, $s.xs[$i], $s.ys[$i], $xa, $ya));
                }
                $markers[] = markerEl($s.shape, $cxs, $cys, $cx, $cy, 3.5, $col, $mt);
            }
        }
        if ($s.mark == "area") {
            def base as float init sy($g, $ya.lo, $ya.lo, $ya.hi, $ya.isLog);
            def poly as list of string init [
                num(sx($g, $s.xs[0], $xa.lo, $xa.hi, $xa.isLog)) + ',' + num($base)
            ];
            $poly = lists.concat($poly, $coords);
            $poly[] = num(sx($g, $s.xs[$n - 1], $xa.lo, $xa.hi, $xa.isLog)) + ',' + num($base);
            $out[] = '<polygon fill="' + attrEsc($col) +
                '" fill-opacity="0.25" stroke="none" points="' + strings.join($poly, " ") + '"/>';
        }
        $out[] = '<polyline fill="none" stroke="' + attrEsc($col) + '" stroke-width="2"' +
            dashAttr($s.dash, "6,4") + ' points="' + strings.join($coords, " ") + '">' +
            titleChild($opts.hover, $s.name) + '</polyline>';
    } elseif ($havePts) {
        for (def i in 0..$n) {
            def cx as float init sx($g, $s.xs[$i], $xa.lo, $xa.hi, $xa.isLog);
            def cy as float init sy($g, $s.ys[$i], $ya.lo, $ya.hi, $ya.isLog);
            def cxs as string init num($cx);
            def cys as string init num($cy);
            def mt as string init "";
            if ($opts.hover) {
                $mt = titleChild(true, pointTitle($s, $s.xs[$i], $s.ys[$i], $xa, $ya));
            }
            $markers[] = markerEl($s.shape, $cxs, $cys, $cx, $cy, 3.5, $col, $mt);
        }
    }
    if (len($markers) > 0) {
        $out = lists.concat($out, $markers);
    }
    if (len($s.yErr) > 0 and not $ya.isLog) {
        $out = lists.concat($out, errorBars($g, $s, $col, $xa, $ya));
    }
    return $out;
}

func wantsLegend(data as list of Series) {
    if (len($data) > 1) {
        return true;
    }
    if (len($data) == 1 and $data[0].name != "") {
        return true;
    }
    return false;
}

func legendBox(g as Geom, data as list of Series, opts as Options) {
    def out as list of string init [];
    def maxLen as int init 0;
    for (def i in 0..len($data)) {
        if (len($data[$i].name) > $maxLen) {
            $maxLen = len($data[$i].name);
        }
    }
    def lw as int init 28 +
        math.trunc(convert.toFloat($maxLen) * convert.toFloat($opts.fontSize) * 0.6);
    def lh as int init len($data) * ($opts.fontSize + 7) + 8;
    def bx as int init $g.x1 - $lw - 6;
    def by as int init $g.y0 + 8;
    if ($opts.legendPos == "top-left") {
        $bx = $g.x0 + 6;
    } elseif ($opts.legendPos == "bottom-right") {
        $by = $g.y1 - $lh - 6;
    } elseif ($opts.legendPos == "bottom-left") {
        $bx = $g.x0 + 6;
        $by = $g.y1 - $lh - 6;
    }
    $out[] = '<rect x="' + convert.toString($bx) + '" y="' + convert.toString($by) + '" width="' +
        convert.toString($lw) + '" height="' + convert.toString($lh) +
        '" fill="#ffffff" fill-opacity="0.85" stroke="#cccccc"/>';
    for (def i in 0..len($data)) {
        def col as string init $data[$i].color;
        if ($col == "") {
            $col = paletteColor($i);
        }
        def rowY as int init $by + 8 + $i * ($opts.fontSize + 7);
        $out[] = '<rect x="' + convert.toString($bx + 8) + '" y="' + convert.toString($rowY) +
            '" width="' + convert.toString($opts.fontSize) + '" height="' +
            convert.toString($opts.fontSize) + '" fill="' + attrEsc($col) + '"/>';
        $out[] = labelText(
            $opts,
            convert.toFloat($bx + 12 + $opts.fontSize),
            convert.toFloat($rowY + $opts.fontSize - 1),
            "start",
            $opts.fontSize,
            "normal",
            "#333333",
            $data[$i].name);
    }
    return $out;
}

# drawRefLines draws the reference lines; each lies within its axis, which
# withRefLines widened to it.
func drawRefLines(g as Geom, opts as Options, xa as Axis, ya as Axis) {
    def out as list of string init [];
    for (def i in 0..len($opts.refLines)) {
        def r as RefLine init $opts.refLines[$i];
        def col as string init $r.color;
        def dash as string init dashAttr($r.dash, "5,4");
        if ($r.axis == "y") {
            def y as float init sy($g, $r.value, $ya.lo, $ya.hi, $ya.isLog);
            $out[] = '<line x1="' + convert.toString($g.x0) + '" y1="' + num($y) + '" x2="' +
                convert.toString($g.x1) + '" y2="' + num($y) + '" stroke="' + attrEsc($col) +
                '" stroke-width="1"' + $dash + '/>';
            if ($r.label != "") {
                $out[] = labelText(
                    $opts,
                    convert.toFloat($g.x1 - 4),
                    $y - 3.0,
                    "end",
                    $opts.fontSize,
                    "normal",
                    $col,
                    $r.label);
            }
        } else {
            def x as float init sx($g, $r.value, $xa.lo, $xa.hi, $xa.isLog);
            $out[] = '<line x1="' + num($x) + '" y1="' + convert.toString($g.y0) + '" x2="' +
                num($x) + '" y2="' + convert.toString($g.y1) + '" stroke="' + attrEsc($col) +
                '" stroke-width="1"' + $dash + '/>';
            if ($r.label != "") {
                $out[] = labelText(
                    $opts,
                    $x + 3.0,
                    convert.toFloat($g.y0 + 10),
                    "start",
                    $opts.fontSize,
                    "normal",
                    $col,
                    $r.label);
            }
        }
    }
    return $out;
}

# --- charts (exported) ---------------------------------------------

func plotErr(fn as string, msg as string) {
    throw Error{kind: "plot", message: "plot." + $fn + ": " + $msg};
}

# checkOptions rejects options that would write an invalid or empty SVG: a
# non-positive canvas, negative margins, margins that leave no plot area, a
# font size below 1, an empty background, and an unknown legendPos / barMode.
# DATE_MIN and DATE_MAX bound the Unix seconds a date axis can label: the
# years time.fromUnix represents (1678 to 2262).
def const DATE_MIN as float init -9223372036.0;
def const DATE_MAX as float init 9223372036.0;

# dateInRange reports whether Unix seconds lie where a date axis can label them.
func dateInRange(v as float) {
    return $v >= DATE_MIN and $v <= DATE_MAX;
}

func checkOptions(fn as string, opts as Options) {
    if ($opts.width < 1 or $opts.height < 1) {
        plotErr($fn, "width and height must be at least 1");
    }
    if ($opts.dateFormat != "") {
        def bad as bool init false;
        try {
            time.format(time.fromUnix(0), $opts.dateFormat);
        } catch (e) {
            $bad = true;
        }
        if ($bad) {
            plotErr(
                $fn,
                "dateFormat \"" + capName($opts.dateFormat) + "\" is no time.format layout");
        }
    }
    if ($opts.marginLeft < 0 or $opts.marginRight < 0 or $opts.marginTop < 0 or
        $opts.marginBottom < 0) {
        plotErr($fn, "margins must not be negative");
    }
    if ($opts.marginLeft + $opts.marginRight >= $opts.width or
        $opts.marginTop + $opts.marginBottom >= $opts.height) {
        plotErr($fn, "the margins leave no plot area");
    }
    if ($opts.fontSize < 1) {
        plotErr($fn, "fontSize must be at least 1");
    }
    if ($opts.background == "") {
        plotErr($fn, "background must not be empty");
    }
    if (not lists.contains(LEGEND_POS, $opts.legendPos)) {
        plotErr($fn, "unknown legendPos \"" + capName($opts.legendPos) + "\"");
    }
    if (not lists.contains(BAR_MODES, $opts.barMode)) {
        plotErr($fn, "unknown barMode \"" + capName($opts.barMode) + "\"");
    }
    for (def r in $opts.refLines) {
        if ($r.axis != "x" and $r.axis != "y") {
            plotErr(
                $fn,
                "a reference line's axis must be x or y, got \"" + capName($r.axis) + "\"");
        }
        if ($r.color == "") {
            plotErr($fn, "a reference line's color must not be empty");
        }
        checkMagnitude($fn, [$r.value]);
    }
}

# checkMark rejects a series whose mark or shape would draw nothing, and error
# bars that do not match its points or are negative.
func checkMark(fn as string, s as Series) {
    if (not lists.contains(MARKS, $s.mark)) {
        plotErr($fn, "unknown mark \"" + capName($s.mark) + "\"");
    }
    if (not lists.contains(SHAPES, $s.shape)) {
        plotErr($fn, "unknown shape \"" + capName($s.shape) + "\"");
    }
    if (len($s.yErr) == 0) {
        return;
    }
    if (len($s.yErr) != len($s.ys)) {
        plotErr($fn, "yErr must be empty or hold one error per point");
    }
    if (stats.min($s.yErr) < 0.0) {
        plotErr($fn, "a yErr error must not be negative");
    }
    checkMagnitude($fn, $s.yErr);
}

# MAX_VALUE bounds a value's magnitude, so that sums and spans of values stay
# finite floats.
def const MAX_VALUE as float init 1e300;

# checkMagnitude refuses values too large to draw.
func checkMagnitude(fn as string, xs as list of float) {
    if (stats.max($xs) > MAX_VALUE or stats.min($xs) < -MAX_VALUE) {
        plotErr($fn, "values must lie within -1e300 to 1e300");
    }
}

# Span is the range of values an axis has to cover.
def struct Span {
    lo as float,
    hi as float
};

# withRefLines widens a span to the reference lines on `axis`, so each is drawn
# inside the plot. A log axis has no place for a line at or below 0.
func withRefLines(fn as string, opts as Options, axis as string, isLog as bool, span as Span) {
    for (def r in $opts.refLines) {
        if ($r.axis != $axis) {
            continue;
        }
        if ($isLog and $r.value <= 0.0) {
            plotErr($fn, "a reference line on a log axis must be above 0");
        }
        $span.lo = math.min($span.lo, $r.value);
        $span.hi = math.max($span.hi, $r.value);
    }
    return $span;
}

# refuseAxisModes refuses the axis modes a chart of categories or counts has no
# use for: ignored, they would leave a linear axis read as a log or date one.
func refuseAxisModes(fn as string, opts as Options) {
    if ($opts.xLog or $opts.yLog or $opts.xDate) {
        plotErr($fn, "xLog, yLog and xDate apply to chart, line and scatter only");
    }
}

func requireXY(kind as string, xs as list of float, ys as list of float) {
    if (len($xs) == 0 or len($xs) != len($ys)) {
        throw Error{
            kind: "plot",
            message: "plot." + $kind + ": xs and ys must be non-empty and the same length"
        };
    }
}

/**
 * Render one or more `Series` on shared axes, with a legend for named series.
 * Each series draws per its `mark` (line / points / both / area), with optional
 * dashing, marker shapes, and error bars. The domain spans every series, its
 * error bars, and any reference line.
 * @param data {list of Series} the series to plot (each non-empty, xs / ys equal length)
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when data is empty, a series is malformed (lengths, an
 *   unknown mark / shape, a `yErr` of another length or below 0), the options are
 *   invalid (a `dateFormat` time.format refuses too), a log axis sees a
 *   non-positive value, an `xDate` x value lies outside 1678 to 2262, a value is
 *   over 1e300, or the values are too close together for their size to be drawn
 */
export func chart(data as list of Series, opts? as Options) as string {
    if (len($data) == 0) {
        throw Error{kind: "plot", message: "plot.chart: no series to plot"};
    }
    checkOptions("chart", $opts);
    # Validate the first series before seeding the extrema from its [0] elements,
    # so a malformed first series gives the friendly message, not a raw index
    # error. The per-series loop re-checks every series.
    requireXY("chart", $data[0].xs, $data[0].ys);
    def xmin as float init $data[0].xs[0];
    def xmax as float init $data[0].xs[0];
    def ymin as float init $data[0].ys[0];
    def ymax as float init $data[0].ys[0];
    for (def si in 0..len($data)) {
        requireXY("chart", $data[$si].xs, $data[$si].ys);
        checkMark("chart", $data[$si]);
        checkMagnitude("chart", $data[$si].xs);
        checkMagnitude("chart", $data[$si].ys);
        def a as float init stats.min($data[$si].xs);
        def b as float init stats.max($data[$si].xs);
        if ($a < $xmin) {
            $xmin = $a;
        }
        if ($b > $xmax) {
            $xmax = $b;
        }
        for (def j in 0..len($data[$si].ys)) {
            def lo as float init $data[$si].ys[$j];
            def hi as float init $data[$si].ys[$j];
            if (len($data[$si].yErr) > 0 and not $opts.yLog) {
                $lo = $lo - $data[$si].yErr[$j];
                $hi = $hi + $data[$si].yErr[$j];
            }
            if ($lo < $ymin) {
                $ymin = $lo;
            }
            if ($hi > $ymax) {
                $ymax = $hi;
            }
        }
    }
    def xr as Span init withRefLines("chart", $opts, "x", $opts.xLog, Span{lo: $xmin, hi: $xmax});
    def yr as Span init withRefLines("chart", $opts, "y", $opts.yLog, Span{lo: $ymin, hi: $ymax});
    if ($opts.xDate and (not dateInRange($xr.lo) or not dateInRange($xr.hi))) {
        plotErr(
            "chart",
            "an xDate chart's x values must be dates from 1678 to 2262 (Unix seconds)");
    }
    def g as Geom init geomOf($opts);
    def xa as Axis init makeAxis($xr.lo, $xr.hi, $opts.xLog, $opts.xDate, $opts.dateFormat);
    def ya as Axis init makeAxis($yr.lo, $yr.hi, $opts.yLog, false, "");
    def out as list of string init frameCommon($g, $opts);
    $out = lists.concat($out, drawYAxis($g, $opts, $ya));
    $out = lists.concat($out, drawXAxis($g, $opts, $xa));
    for (def si in 0..len($data)) {
        def col as string init $data[$si].color;
        if ($col == "") {
            $col = paletteColor($si);
        }
        $out = lists.concat($out, drawSeries($g, $data[$si], $col, $xa, $ya, $opts));
    }
    $out = lists.concat($out, drawRefLines($g, $opts, $xa, $ya));
    if ($opts.legend and wantsLegend($data)) {
        $out = lists.concat($out, legendBox($g, $data, $opts));
    }
    return svgWrap($opts, $out);
}

/**
 * A line chart of a single series. A convenience over `chart`.
 * @param xs {list of float} the x coordinates
 * @param ys {list of float} the y coordinates
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when xs / ys are empty or unequal length, or the
 *   options are invalid
 */
export func line(xs as list of float, ys as list of float, opts? as Options) as string {
    requireXY("line", $xs, $ys);
    def s as Series init Series{
        name: "",
        xs: $xs,
        ys: $ys,
        color: $opts.color,
        mark: "line",
        dash: false,
        yErr: [],
        shape: "circle"
    };
    return chart([$s], $opts);
}

/**
 * A scatter plot of a single series. A convenience over `chart`.
 * @param xs {list of float} the x coordinates
 * @param ys {list of float} the y coordinates
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when xs / ys are empty or unequal length, or the
 *   options are invalid
 */
export func scatter(xs as list of float, ys as list of float, opts? as Options) as string {
    requireXY("scatter", $xs, $ys);
    def s as Series init Series{
        name: "",
        xs: $xs,
        ys: $ys,
        color: $opts.color,
        mark: "points",
        dash: false,
        yErr: [],
        shape: "circle"
    };
    return chart([$s], $opts);
}

# barSpan returns [posSum, negSum] of one category across the series.
func barSpan(data as list of Series, i as int) {
    def pos as float init 0.0;
    def neg as float init 0.0;
    for (def si in 0..len($data)) {
        def v as float init $data[$si].ys[$i];
        if ($v >= 0.0) {
            $pos = $pos + $v;
        } else {
            $neg = $neg + $v;
        }
    }
    return [$pos, $neg];
}

# barGrouped draws one category's series bars side by side, from the zero
# baseline (up for positive values, down for negative).
func barGrouped(
    g as Geom,
    data as list of Series,
    ya as Axis,
    opts as Options,
    label as string,
    cx as float,
    slot as float,
    i as int) {
    def out as list of string init [];
    def m as int init len($data);
    def baseline as float init sy($g, 0.0, $ya.lo, $ya.hi, false);
    def gw as float init $slot * 0.7;
    def sub as float init $gw / convert.toFloat($m);
    for (def si in 0..$m) {
        def col as string init $data[$si].color;
        if ($col == "") {
            $col = paletteColor($si);
        }
        def v as float init $data[$si].ys[$i];
        def yv as float init sy($g, $v, $ya.lo, $ya.hi, false);
        def yTop as float init $baseline;
        def h as float init $yv - $baseline;
        if ($yv < $baseline) {
            $yTop = $yv;
            $h = $baseline - $yv;
        }
        def bx as float init $cx - $gw / 2.0 + $sub * convert.toFloat($si);
        def nm as string init $data[$si].name;
        if ($nm == "") {
            $nm = $label;
        }
        $out[] = barRect(
            $bx,
            $yTop,
            $sub * 0.9,
            $h,
            $col,
            titleChild($opts.hover, capName($nm) + ": " + valueText($v, $ya)));
        if ($opts.barLabels) {
            def ly as float init $yTop - 3.0;
            if ($v < 0.0) {
                $ly = $yTop + $h + convert.toFloat($opts.fontSize);
            }
            $out[] = labelText(
                $opts,
                $bx + $sub * 0.45,
                $ly,
                "middle",
                $opts.fontSize - 1,
                "normal",
                "#333333",
                valueText($v, $ya));
        }
    }
    return $out;
}

# barStacked draws one category's series stacked from zero: positive segments up,
# negative segments down.
func barStacked(
    g as Geom,
    data as list of Series,
    ya as Axis,
    opts as Options,
    label as string,
    cx as float,
    slot as float,
    i as int) {
    def out as list of string init [];
    def gw as float init $slot * 0.7;
    def accPos as float init 0.0;
    def accNeg as float init 0.0;
    for (def si in 0..len($data)) {
        def col as string init $data[$si].color;
        if ($col == "") {
            $col = paletteColor($si);
        }
        def v as float init $data[$si].ys[$i];
        def top as float init 0.0;
        def h as float init 0.0;
        if ($v >= 0.0) {
            def yTop as float init sy($g, $accPos + $v, $ya.lo, $ya.hi, false);
            $top = $yTop;
            $h = sy($g, $accPos, $ya.lo, $ya.hi, false) - $yTop;
            $accPos = $accPos + $v;
        } else {
            def yTop as float init sy($g, $accNeg, $ya.lo, $ya.hi, false);
            $top = $yTop;
            $h = sy($g, $accNeg + $v, $ya.lo, $ya.hi, false) - $yTop;
            $accNeg = $accNeg + $v;
        }
        def nm as string init $data[$si].name;
        if ($nm == "") {
            $nm = $label;
        }
        $out[] = barRect(
            $cx - $gw / 2.0,
            $top,
            $gw,
            $h,
            $col,
            titleChild($opts.hover, capName($nm) + ": " + valueText($v, $ya)));
    }
    return $out;
}

/**
 * A multi-series bar chart: one group of bars per labelled category. Each
 * `Series` contributes its `ys` (one value per category) as a colour; series
 * are drawn side by side ("grouped", `opts.barMode`) or on top of each other
 * ("stacked"). Values may be negative (bars diverge from a zero baseline). A
 * named series is listed in the legend.
 * @param labels {list of string} the category labels, drawn under each group
 * @param data {list of Series} the series (each `ys` the same length as `labels`)
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when labels / data are empty, a series length differs,
 *   a value is over 1e300, or the options are invalid: `xLog`, `yLog` and `xDate`
 *   do not apply, nor does a reference line with axis "x"
 */
export func bars(labels as list of string, data as list of Series, opts? as Options) as string {
    if (len($labels) == 0 or len($data) == 0) {
        throw Error{kind: "plot", message: "plot.bars: labels and data must be non-empty"};
    }
    checkOptions("bars", $opts);
    refuseAxisModes("bars", $opts);
    for (def r in $opts.refLines) {
        if ($r.axis == "x") {
            plotErr("bars", "the x axis holds labels, so a reference line's axis must be \"y\"");
        }
    }
    def n as int init len($labels);
    for (def si in 0..len($data)) {
        if (len($data[$si].ys) != $n) {
            throw Error{
                kind: "plot",
                message: "plot.bars: every series must have one value per label"
            };
        }
        checkMagnitude("bars", $data[$si].ys);
    }
    def stacked as bool init $opts.barMode == "stacked";
    def yMax as float init 0.0;
    def yMin as float init 0.0;
    for (def i in 0..$n) {
        def span as list of float init barSpan($data, $i);
        if ($stacked) {
            if ($span[0] > $yMax) {
                $yMax = $span[0];
            }
            if ($span[1] < $yMin) {
                $yMin = $span[1];
            }
        } else {
            for (def si in 0..len($data)) {
                def v as float init $data[$si].ys[$i];
                if ($v > $yMax) {
                    $yMax = $v;
                }
                if ($v < $yMin) {
                    $yMin = $v;
                }
            }
        }
    }
    def yr as Span init withRefLines("bars", $opts, "y", false, Span{lo: $yMin, hi: $yMax});
    def g as Geom init geomOf($opts);
    def ya as Axis init linearAxis($yr.lo, $yr.hi);
    def out as list of string init frameCommon($g, $opts);
    $out = lists.concat($out, drawYAxis($g, $opts, $ya));
    def slot as float init convert.toFloat($g.x1 - $g.x0) / convert.toFloat($n);
    for (def i in 0..$n) {
        def cx as float init convert.toFloat($g.x0) + $slot * (convert.toFloat($i) + 0.5);
        # Append element by element: concatenating the growing $out with each
        # category's few elements copied it every time (quadratic in categories).
        def cat as list of string init [];
        if ($stacked) {
            $cat = barStacked($g, $data, $ya, $opts, $labels[$i], $cx, $slot, $i);
        } else {
            $cat = barGrouped($g, $data, $ya, $opts, $labels[$i], $cx, $slot, $i);
        }
        for (def el in $cat) {
            $out[] = $el;
        }
        $out[] = labelText(
            $opts,
            $cx,
            convert.toFloat($g.y1 + 16),
            "middle",
            $opts.fontSize,
            "normal",
            "#333333",
            $labels[$i]);
    }
    $out = lists.concat($out, drawRefLines($g, $opts, $ya, $ya));
    if ($opts.legend and wantsLegend($data)) {
        $out = lists.concat($out, legendBox($g, $data, $opts));
    }
    return svgWrap($opts, $out);
}

/**
 * A single-series vertical bar chart: one bar per labelled category, from zero
 * (negative values diverge below). A convenience over `bars`.
 * @param labels {list of string} the category labels
 * @param values {list of float} the bar heights
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when labels / values are empty or unequal length, or
 *   as `bars` throws
 */
export func bar(labels as list of string, values as list of float, opts? as Options) as string {
    if (len($labels) == 0 or len($labels) != len($values)) {
        throw Error{
            kind: "plot",
            message: "plot.bar: labels and values must be non-empty and the same length"
        };
    }
    def s as Series init Series{
        name: "",
        xs: [],
        ys: $values,
        color: $opts.color,
        mark: "line",
        dash: false,
        yErr: [],
        shape: "circle"
    };
    return bars($labels, [$s], $opts);
}

/**
 * A histogram of `data` into `bins` equal-width buckets over the data range,
 * drawing the bucket counts as adjacent bars.
 * @param data {list of float} the samples
 * @param bins {int} the number of buckets (>= 1)
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "plot" when data is empty, bins is outside 1..10000, a value
 *   is over 1e300, the values are too close together for their size to be drawn, or
 *   the options are invalid (`xLog`, `yLog` and `xDate` do not apply)
 */
export func histogram(data as list of float, bins as int, opts? as Options) as string {
    if (len($data) == 0 or $bins < 1 or $bins > MAX_BINS) {
        throw Error{
            kind: "plot",
            message: "plot.histogram: data must be non-empty and bins in 1.." +
                convert.toString(MAX_BINS)
        };
    }
    checkOptions("histogram", $opts);
    refuseAxisModes("histogram", $opts);
    checkMagnitude("histogram", $data);
    def lo as float init stats.min($data);
    def hi as float init flatTop($lo, stats.max($data));
    # The axis first: it refuses values too close together to divide into bins.
    def xr as Span init withRefLines("histogram", $opts, "x", false, Span{lo: $lo, hi: $hi});
    niceStep($lo, $hi, 6);
    def xa as Axis init linearAxis($xr.lo, $xr.hi);
    def bw as float init ($hi - $lo) / convert.toFloat($bins);
    def counts as list of int init [];
    for (def i in 0..$bins) {
        $counts[] = 0;
    }
    for (def v in $data) {
        def idx as int init math.floor(($v - $lo) / $bw);
        if ($idx >= $bins) {
            $idx = $bins - 1;
        }
        if ($idx < 0) {
            $idx = 0;
        }
        $counts[$idx] = $counts[$idx] + 1;
    }
    def cmax as int init 0;
    for (def c in $counts) {
        if ($c > $cmax) {
            $cmax = $c;
        }
    }
    def g as Geom init geomOf($opts);
    def yr as Span init withRefLines(
        "histogram",
        $opts,
        "y",
        false,
        Span{lo: 0.0, hi: convert.toFloat($cmax)});
    def ya as Axis init linearAxis($yr.lo, $yr.hi);
    def out as list of string init frameCommon($g, $opts);
    $out = lists.concat($out, drawYAxis($g, $opts, $ya));
    $out = lists.concat($out, drawXAxis($g, $opts, $xa));
    def base as float init sy($g, 0.0, $ya.lo, $ya.hi, false);
    for (def i in 0..$bins) {
        def left as float init sx($g, $lo + convert.toFloat($i) * $bw, $xa.lo, $xa.hi, false);
        def right as float init sx($g, $lo + convert.toFloat($i + 1) * $bw, $xa.lo, $xa.hi, false);
        def top as float init sy($g, convert.toFloat($counts[$i]), $ya.lo, $ya.hi, false);
        def tt as string init valueText($lo + convert.toFloat($i) * $bw, $xa) + ".." +
            valueText($lo + convert.toFloat($i + 1) * $bw, $xa) + ": {$counts[$i]}";
        # A one-unit gap separates adjacent bars; a bin narrower than the gap
        # gets a zero-width bar, never a negative width (invalid SVG).
        $out[] = barRect(
            $left + 0.5,
            $top,
            math.max($right - $left - 1.0, 0.0),
            $base - $top,
            $opts.color,
            titleChild($opts.hover, $tt));
    }
    $out = lists.concat($out, drawRefLines($g, $opts, $xa, $ya));
    return svgWrap($opts, $out);
}

# --- gantt ---------------------------------------------------------

# ganttUnused refuses the options a gantt draws nothing with: each one set to
# other than its default throws "plot", naming it.
func ganttUnused(o as Options) {
    def d as Options;
    def unused as list of string init [];
    if ($o.color != $d.color) {
        $unused[] = "color";
    }
    if ($o.xLog != $d.xLog) {
        $unused[] = "xLog";
    }
    if ($o.yLog != $d.yLog) {
        $unused[] = "yLog";
    }
    if ($o.xDate != $d.xDate) {
        $unused[] = "xDate";
    }
    if ($o.legend != $d.legend) {
        $unused[] = "legend";
    }
    if ($o.legendPos != $d.legendPos) {
        $unused[] = "legendPos";
    }
    if ($o.barMode != $d.barMode) {
        $unused[] = "barMode";
    }
    if ($o.barLabels != $d.barLabels) {
        $unused[] = "barLabels";
    }
    if (len($unused) > 0) {
        plotErr("gantt", "a gantt does not use option " + $unused[0] + "; leave it at its default");
    }
}

/**
 * One task of a `gantt` schedule: a bar from `start` to `end`, or a milestone.
 * @field id {string} the task's identifier, not empty and unique in the list;
 *   `after` names tasks by it
 * @field name {string} the label drawn by the bar ("" = the id)
 * @field section {string} the group named in the left column ("" = none);
 *   each section takes the next palette colour
 * @field start {float} the start, Unix seconds (as an `xDate` chart takes x)
 * @field end {float} the end, Unix seconds, not before `start` (ignored for a
 *   milestone)
 * @field done {float} the part finished, 0.0 to 1.0, drawn as the darker part
 *   of the bar
 * @field milestone {bool} a diamond at `start` instead of a bar
 * @field after {list of string} the ids of the tasks this one waits for, each
 *   drawn as an arrow
 * @field color {string} the bar colour ("" = the section's palette colour)
 */
export def struct Task {
    id as string,
    name as string,
    section as string,
    start as float,
    end as float,
    done as float,
    milestone as bool,
    after as list of string,
    color as string
};

func ganttErr(msg as string) {
    throw Error{kind: "value", message: "plot.gantt: " + $msg};
}

func quoted(s as string) {
    return "\"" + capName($s) + "\"";
}

# ganttIndex checks the tasks and returns each id's row. It refuses an empty
# list, an empty or duplicate id, an end before its start, done outside 0..1,
# an after naming no task, and a cycle of after links (Kahn's algorithm: the
# rows left with a waited-for predecessor after the sort lie on or behind a
# cycle; walking predecessors from one of them for n steps lands on it).
func ganttIndex(tasks as list of Task) {
    def n as int init len($tasks);
    if ($n == 0) {
        ganttErr("no tasks to draw");
    }
    def index as map of string to int;
    for (def i in 0..$n) {
        def t as Task init $tasks[$i];
        if ($t.id == "") {
            ganttErr("task " + convert.toString($i + 1) + " has an empty id");
        }
        if (maps.has($index, $t.id)) {
            ganttErr("duplicate id " + quoted($t.id));
        }
        if (not $t.milestone and $t.end < $t.start) {
            ganttErr("task " + quoted($t.id) + " ends before it starts");
        }
        if ($t.done < 0.0 or $t.done > 1.0) {
            ganttErr("task " + quoted($t.id) + ": done must be within 0.0 to 1.0");
        }
        if (not dateInRange($t.start) or (not $t.milestone and not dateInRange($t.end))) {
            ganttErr("task " + quoted($t.id) + ": dates must lie from 1678 to 2262 (Unix seconds)");
        }
        $index[$t.id] = $i;
    }
    def indeg as list of int init [];
    def next as list of list of int init [];
    for (def i in 0..$n) {
        $indeg[] = 0;
        $next[] = [];
    }
    for (def i in 0..$n) {
        for (def a in $tasks[$i].after) {
            if (not maps.has($index, $a)) {
                ganttErr("task " + quoted($tasks[$i].id) + " waits for " + quoted($a) +
                    ", which is no task");
            }
            $next[$index[$a]][] = $i;
            $indeg[$i] = $indeg[$i] + 1;
        }
    }
    def queue as list of int init [];
    for (def i in 0..$n) {
        if ($indeg[$i] == 0) {
            $queue[] = $i;
        }
    }
    def head as int init 0;
    while ($head < len($queue)) {
        def j as int init $queue[$head];
        $head = $head + 1;
        for (def k in $next[$j]) {
            $indeg[$k] = $indeg[$k] - 1;
            if ($indeg[$k] == 0) {
                $queue[] = $k;
            }
        }
    }
    if (len($queue) < $n) {
        ganttErr("the after links form a cycle through " +
            quoted($tasks[onCycle($tasks, $index, $indeg)].id));
    }
    return $index;
}

# onCycle returns a row on a cycle of after links, given the in-degrees Kahn's
# sort left: n steps back along predecessors that are still waiting.
func onCycle(tasks as list of Task, index as map of string to int, indeg as list of int) {
    def at as int init 0;
    while ($indeg[$at] == 0) {
        $at = $at + 1;
    }
    for (def step in 0..len($tasks)) {
        $at = waitingPredecessor($tasks[$at], $index, $indeg);
    }
    return $at;
}

func waitingPredecessor(t as Task, index as map of string to int, indeg as list of int) {
    for (def a in $t.after) {
        if ($indeg[$index[$a]] > 0) {
            return $index[$a];
        }
    }
    return -1;
}

# ganttDateFormat is the tooltip date pattern: dateFormat when set, else the
# day, with the time of day when any date is not at midnight UTC.
func ganttDateFormat(tasks as list of Task, fmt as string) {
    if ($fmt != "") {
        return $fmt;
    }
    for (def t in $tasks) {
        if (math.trunc($t.start) % 86400 != 0 or
            (not $t.milestone and math.trunc($t.end) % 86400 != 0)) {
            return "%Y-%m-%d %H:%M";
        }
    }
    return "%Y-%m-%d";
}

func ganttDate(v as float, fmt as string) {
    return time.format(time.fromUnix(math.trunc($v)), $fmt);
}

# ganttTitle is a task's tooltip: its label, dates and progress.
func ganttTitle(t as Task, label as string, fmt as string) {
    if ($t.milestone) {
        return capName($label) + ": " + ganttDate($t.start, $fmt);
    }
    return capName($label) + ": " + ganttDate($t.start, $fmt) + " to " + ganttDate($t.end, $fmt) +
        ", " + convert.toString(math.round($t.done * 100.0)) + "% done";
}

# textWidth estimates the width in pixels of a label of n characters, as
# legendBox does.
func textWidth(n as int, size as int) {
    return convert.toFloat($n) * convert.toFloat($size) * 0.6;
}

# ganttArrow draws an after link from the end of row `from` to the start of
# row `to2`: from the bottom (or top) corner of the bar's end, or the tip of
# the diamond, down (or up) to the waiting row and right into its start; when
# the start lies less than 8 px right of the end, around through the edge of
# the waiting row. The links move no dates.
func ganttArrow(
    g as Geom,
    xa as Axis,
    tasks as list of Task,
    from as int,
    to2 as int,
    rowH as float) {
    def src as Task init $tasks[$from];
    def dst as Task init $tasks[$to2];
    def r as float init $rowH * 0.3;
    def x1 as float init sx($g, $src.end, $xa.lo, $xa.hi, false);
    if ($src.milestone) {
        $x1 = sx($g, $src.start, $xa.lo, $xa.hi, false);
    }
    def x2 as float init sx($g, $dst.start, $xa.lo, $xa.hi, false);
    if ($dst.milestone) {
        $x2 = $x2 - $r;
    }
    def y1 as float init convert.toFloat($g.y0) + (convert.toFloat($from) + 0.5) * $rowH;
    def y2 as float init convert.toFloat($g.y0) + (convert.toFloat($to2) + 0.5) * $rowH;
    # yb is the edge of the waiting row facing the task it waits for.
    def yb as float init convert.toFloat($g.y0) + convert.toFloat($to2) * $rowH;
    if ($to2 > $from) {
        $y1 = $y1 + $r;
    } else {
        $y1 = $y1 - $r;
        $yb = $yb + $rowH;
    }
    def d as string init "M" + num($x1) + " " + num($y1);
    if ($x2 >= $x1 + 8.0) {
        $d = $d + " V" + num($y2) + " H" + num($x2);
    } else {
        $d = $d + " V" + num($yb) + " H" + num($x2 - 8.0) + " V" + num($y2) + " H" + num($x2);
    }
    return '<path d="' + $d + '" fill="none" stroke="#666666" stroke-width="1"/>' +
        '<polygon points="' + num($x2) + ',' + num($y2) + ' ' + num($x2 - 5.0) + ',' +
        num($y2 - 3.0) + ' ' + num($x2 - 5.0) + ',' + num($y2 + 3.0) + '" fill="#666666"/>';
}

# ganttBands draws each run of rows of one section as a band, every other one
# shaded, with the section's name in the left column at its first row.
func ganttBands(g as Geom, o as Options, tasks as list of Task, rowH as float) {
    def out as list of string init [];
    def n as int init len($tasks);
    def run as int init 0;
    for (def i in 0..$n) {
        if ($i > 0 and $tasks[$i].section == $tasks[$i - 1].section) {
            continue;
        }
        def j as int init $i + 1;
        while ($j < $n and $tasks[$j].section == $tasks[$i].section) {
            $j = $j + 1;
        }
        def top as float init convert.toFloat($g.y0) + convert.toFloat($i) * $rowH;
        if ($run % 2 == 0) {
            $out[] = '<rect x="0" y="' + num($top) + '" width="' + convert.toString($o.width) +
                '" height="' + num(convert.toFloat($j - $i) * $rowH) + '" fill="#f4f6f8"/>';
        }
        if ($i > 0) {
            $out[] = lineEl(0.0, $top, convert.toFloat($o.width), $top, "#dddddd", "1");
        }
        if ($tasks[$i].section != "") {
            $out[] = labelText(
                $o,
                8.0,
                $top + $rowH / 2.0 + convert.toFloat($o.fontSize) * 0.35,
                "start",
                $o.fontSize,
                "bold",
                "#333333",
                capName($tasks[$i].section));
        }
        $run = $run + 1;
    }
    return $out;
}

# ganttTask draws row i's mark: the bar, its done part opaque over a lighter
# whole, or the milestone diamond, in a group carrying the tooltip.
func ganttTask(
    g as Geom,
    o as Options,
    xa as Axis,
    t as Task,
    col as string,
    i as int,
    rowH as float,
    fmt as string) {
    def cy as float init convert.toFloat($g.y0) + (convert.toFloat($i) + 0.5) * $rowH;
    def x1 as float init sx($g, $t.start, $xa.lo, $xa.hi, false);
    def el as string init '<g>' + titleChild($o.hover, ganttTitle($t, ganttLabel($t), $fmt));
    if ($t.milestone) {
        return $el + markerEl("diamond", num($x1), num($cy), $x1, $cy, $rowH * 0.3, $col, "") +
            '</g>';
    }
    def x2 as float init sx($g, $t.end, $xa.lo, $xa.hi, false);
    def bh as float init $rowH * 0.6;
    def by as string init num($cy - $bh / 2.0);
    $el = $el + '<rect x="' + num($x1) + '" y="' + $by + '" width="' + num($x2 - $x1) +
        '" height="' + num($bh) + '" fill="' + attrEsc($col) + '" fill-opacity="0.45"/>';
    if ($t.done > 0.0) {
        $el = $el + '<rect x="' + num($x1) + '" y="' + $by + '" width="' +
            num(($x2 - $x1) * $t.done) + '" height="' + num($bh) + '" fill="' + attrEsc($col) +
            '"/>';
    }
    return $el + '</g>';
}

func ganttLabel(t as Task) {
    if ($t.name == "") {
        return $t.id;
    }
    return $t.name;
}

# ganttText draws row i's label right of its mark, or left of it when it would
# run past the plot's right edge and fits on the left. A halo in the
# background colour keeps it legible over the arrows, drawn before it.
func ganttText(g as Geom, o as Options, xa as Axis, t as Task, i as int, rowH as float) {
    def cy as float init convert.toFloat($g.y0) + (convert.toFloat($i) + 0.5) * $rowH;
    def x1 as float init sx($g, $t.start, $xa.lo, $xa.hi, false);
    def right as float init $x1 + $rowH * 0.3 + 4.0;
    def left as float init $x1 - $rowH * 0.3 - 4.0;
    if (not $t.milestone) {
        $right = sx($g, $t.end, $xa.lo, $xa.hi, false) + 4.0;
        $left = $x1 - 4.0;
    }
    def shown as string init capName(ganttLabel($t));
    def w as float init textWidth(len($shown), $o.fontSize);
    def x as float init $right;
    def anchor as string init "start";
    if ($right + $w > convert.toFloat($g.x1) and $left - $w >= convert.toFloat($g.x0)) {
        $x = $left;
        $anchor = "end";
    }
    return '<text x="' + num($x) + '" y="' + num($cy + convert.toFloat($o.fontSize) * 0.35) +
        '" text-anchor="' + $anchor + '" font-family="' + attrEsc($o.fontFamily) +
        '" font-size="' + convert.toString($o.fontSize) + '" fill="#333333" stroke="' +
        attrEsc($o.background) + '" stroke-width="3" paint-order="stroke">' + svgEsc($shown) +
        '</text>';
}

# ganttAxis is the date axis over lo..hi. A margin of a fortieth of the span
# (half a day for a single date) keeps the first mark off the frame; the
# margin on the right grows, up to half the span, until each label fits right
# of its mark, with 2 px to spare: a mark at e with a label needing `extra`
# px lies far enough left when (e - from) / (to - from) * W + extra <= W.
func ganttAxis(
    g as Geom,
    o as Options,
    tasks as list of Task,
    lo as float,
    hi as float,
    rowH as float) {
    def pad as float init ($hi - $lo) / 40.0;
    if ($pad == 0.0) {
        $pad = 43200.0;
    }
    def from as float init $lo - $pad;
    def w as float init convert.toFloat($g.x1 - $g.x0);
    def right as float init $pad;
    for (def t in $tasks) {
        def e as float init $t.end;
        def extra as float init 6.0 + textWidth(len(capName(ganttLabel($t))), $o.fontSize);
        if ($t.milestone) {
            $e = $t.start;
            $extra = $extra + $rowH * 0.3;
        }
        if ($extra < $w) {
            $right = math.max($right, ($e - $from) * $w / ($w - $extra) - ($hi - $from));
        }
    }
    $right = math.min($right, math.max($pad, ($hi - $from) / 2.0));
    # The padding stays within the dates an axis can label.
    return makeAxis(
        math.max($from, DATE_MIN),
        math.min($hi + $right, DATE_MAX),
        false,
        true,
        $o.dateFormat);
}

/**
 * A schedule as a chart: one row per task in the given order, each a bar from
 * `start` to `end` (its `done` part darker) or a milestone diamond, with the
 * section names in a column on the left and a date axis chosen as for `xDate`
 * (`opts.dateFormat` applies). Each `after` link is an arrow from the end of
 * the task it names to the start of the task that waits; the links move no
 * dates. `opts.refLines` with axis "x" mark a date, and `opts.hover` puts each
 * task's dates and progress in its tooltip. With `opts.height` left at 400
 * (the default) the height follows the number of rows, and with
 * `opts.marginLeft` left at its default the left column widens to the
 * longest section name.
 * @param tasks {list of Task} the tasks, one row each
 * @param opts? {Options} chart options; left out, the defaults
 * @return {string} a complete SVG document
 * @throws {Error} kind "value" when tasks is empty, an id is empty or
 *   repeated, an end lies before its start, done is outside 0.0 to 1.0, a
 *   date lies outside 1678 to 2262, an after names no task, or the after
 *   links form a cycle; kind "plot" when the options are invalid (a
 *   `dateFormat` time.format refuses too), a reference line has axis "y" or
 *   a date outside that range, or an option a
 *   gantt does not use (color, xLog, yLog, xDate, legend, legendPos,
 *   barMode, barLabels) differs from its default
 */
export func gantt(tasks as list of Task, opts? as Options) as string {
    def index as map of string to int init ganttIndex($tasks);
    checkOptions("gantt", $opts);
    ganttUnused($opts);
    for (def r in $opts.refLines) {
        if ($r.axis == "y") {
            plotErr("gantt", "a reference line marks a date, so its axis must be \"x\"");
        }
        if (not dateInRange($r.value)) {
            plotErr("gantt", "a reference line's date must lie from 1678 to 2262 (Unix seconds)");
        }
    }
    def n as int init len($tasks);
    def sectionColor as map of string to string;
    def sections as int init 0;
    def longest as int init 0;
    def lo as float init $tasks[0].start;
    def hi as float init $tasks[0].start;
    for (def t in $tasks) {
        if (not maps.has($sectionColor, $t.section)) {
            $sectionColor[$t.section] = paletteColor($sections);
            $sections = $sections + 1;
        }
        if (len(capName($t.section)) > $longest) {
            $longest = len(capName($t.section));
        }
        $lo = math.min($lo, $t.start);
        $hi = math.max($hi, $t.start);
        if (not $t.milestone) {
            $hi = math.max($hi, $t.end);
        }
    }
    for (def r in $opts.refLines) {
        $lo = math.min($lo, $r.value);
        $hi = math.max($hi, $r.value);
    }
    def o as Options init $opts;
    if ($o.height == DEFAULT_HEIGHT) {
        $o.height = $o.marginTop + $n * ($o.fontSize + 13) + $o.marginBottom;
    }
    if ($o.marginLeft == ML and $longest > 0) {
        $o.marginLeft = math.min(
            math.max(ML, math.trunc(textWidth($longest, $o.fontSize)) + 16),
            $o.width // 3);
    }
    def g as Geom init geomOf($o);
    def rowH as float init convert.toFloat($g.y1 - $g.y0) / convert.toFloat($n);
    def xa as Axis init ganttAxis($g, $o, $tasks, $lo, $hi, $rowH);
    def frame as list of string init frameCommon($g, $o);
    def out as list of string init [$frame[0]];
    $out = lists.concat($out, ganttBands($g, $o, $tasks, $rowH));
    $out = lists.concat($out, $frame[1..]);
    $out = lists.concat($out, drawXAxis($g, $o, $xa));
    def fmt as string init ganttDateFormat($tasks, $o.dateFormat);
    for (def i in 0..$n) {
        def col as string init $tasks[$i].color;
        if ($col == "") {
            $col = $sectionColor[$tasks[$i].section];
        }
        $out[] = ganttTask($g, $o, $xa, $tasks[$i], $col, $i, $rowH, $fmt);
    }
    for (def i in 0..$n) {
        for (def a in $tasks[$i].after) {
            $out[] = ganttArrow($g, $xa, $tasks, $index[$a], $i, $rowH);
        }
    }
    def noY as Axis init Axis{ticks: [], labels: [], lo: 0.0, hi: 1.0, isLog: false, step: 1.0};
    $out = lists.concat($out, drawRefLines($g, $o, $xa, $noY));
    for (def i in 0..$n) {
        $out[] = ganttText($g, $o, $xa, $tasks[$i], $i, $rowH);
    }
    return svgWrap($o, $out);
}

# --- output --------------------------------------------------------

/**
 * Write an SVG chart to a file, returning the path: `fs.writeString`, so that
 * `plot.writeFile("chart.svg", plot.line(...))` reads in one line.
 * @param path {string} the destination file path
 * @param svg {string} the SVG document (from any chart function)
 * @return {string} the path written
 */
export func writeFile(path as string, svg as string) as string {
    fs.writeString($path, $svg);
    return $path;
}

/**
 * `writeFile` with the SVG first.
 * @param svg {string} the SVG document (from any chart function)
 * @param path {string} the destination file path
 * @return {string} the path written
 * @deprecated use `plot.writeFile`; removed in 0.32.0
 */
export func save(svg as string, path as string) as string {
    return writeFile($path, $svg);
}
