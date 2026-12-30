# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# plot_test.j - white-box tests for plot.j. Run with:
#
#     jennifer test modules/plot_test.j
#
# The overlay splices plot.j in front of this file, so the tests reach its
# private helpers (niceNum, niceTicks, minOf, maxOf, num, svgEsc) by bare
# identifier as well as its exported chart functions.
use testing;
use strings;
use fs;
use os;
use path;
use time;
use convert;
use regex;

# base is the default Options, `plot.Options{}` to a caller; here the overlay
# makes Options a local struct, whose literal must name its fields.
func base() as Options {
    def o as Options;
    return $o;
}

# occurrences counts how many times needle appears in haystack.
func occurrences(haystack as string, needle as string) {
    return len(strings.split($haystack, $needle)) - 1;
}

func testDefaults() {
    def o as Options;
    testing.assertEqual($o.width, 640);
    testing.assertEqual($o.height, 400);
    testing.assertEqual($o.title, "");
}

# The fields declare the defaults: a zero Options is what the deprecated
# defaults() returns, a zero Series a solid circle-marked line, a zero RefLine
# red.
func testFieldDefaults() {
    def o as Options;
    testing.assertEqual($o.width, 640);
    testing.assertEqual($o.height, 400);
    testing.assertEqual($o.fontSize, 11);
    testing.assertEqual($o.legendPos, "top-right");
    testing.assertEqual($o.barMode, "grouped");
    testing.assertEqual($o.marginLeft, 55);
    testing.assertTrue($o.grid and $o.legend and $o.hover);
    def s as Series;
    testing.assertEqual($s.mark, "line");
    testing.assertEqual($s.shape, "circle");
    def r as RefLine;
    testing.assertEqual($r.color, "#cc0000");
}

func chartWithRef(r as RefLine) {
    def o as Options;
    $o.refLines = [$r];
    chart([sample()], $o);
}

# A reference line's axis must be x or y and its colour not empty.
func testRefLineRefusesBadAxisAndColor() {
    def r as RefLine init hline(1.0, "");
    testing.assertEqual(chart([sample()]) != "", true);
    chartWithRef($r);
    $r.axis = "";
    testing.assertThrowsArgs("chartWithRef", [$r], "plot");
    $r.axis = "z";
    testing.assertThrowsArgs("chartWithRef", [$r], "plot");
    $r = vline(2.0, "");
    $r.color = "";
    testing.assertThrowsArgs("chartWithRef", [$r], "plot");
}

func testFloatsConverts() {
    def f as list of float init floats([1, 2, 3]);
    testing.assertEqual(len($f), 3);
    testing.assertEqual($f[1], 2.0);
}

func testNiceNum() {
    testing.assertEqual(niceNum(2.0, true), 2.0);
    testing.assertEqual(niceNum(1.0, true), 1.0);
    testing.assertEqual(niceNum(0.9, true), 1.0);
    testing.assertEqual(niceNum(6.0, true), 5.0);
}

func testNiceTicksZeroToTen() {
    def t as list of float init niceTicks(0.0, 10.0, 6);
    testing.assertEqual(len($t), 6);
    testing.assertEqual($t[0], 0.0);
    testing.assertEqual($t[1], 2.0);
    testing.assertEqual($t[5], 10.0);
}

func testNiceTicksDegenerate() {
    # A flat range must not divide by zero; it expands to a unit span.
    def t as list of float init niceTicks(5.0, 5.0, 6);
    testing.assertTrue(len($t) >= 2);
}

func testNumFormatting() {
    testing.assertEqual(num(3.0), "3");
    testing.assertEqual(num(10.0), "10");
    testing.assertEqual(num(1.5), "1.50");
}

func testSvgEscape() {
    testing.assertEqual(svgEsc("a & b < c > d"), "a &amp; b &lt; c &gt; d");
}

func testLineWellFormed() {
    def o as Options;
    $o.title = "growth <n>";
    def svg as string init line([1.0, 2.0, 3.0], [1.0, 4.0, 9.0], $o);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
    testing.assertTrue(strings.contains($svg, 'viewBox="0 0 640 400"'));
    testing.assertTrue(strings.contains($svg, "<polyline"));
    testing.assertTrue(strings.endsWith($svg, "</svg>" + "\n"));
    # the title is escaped
    testing.assertTrue(strings.contains($svg, "growth &lt;n&gt;"));
}

func testScatterOneCirclePerPoint() {
    def svg as string init scatter([1.0, 2.0, 3.0, 4.0], [2.0, 3.0, 1.0, 5.0]);
    testing.assertEqual(occurrences($svg, "<circle"), 4);
}

func testBarOneRectPerBarPlusFrame() {
    # frameCommon draws 2 rects (background + border); each bar adds one.
    def svg as string init bar(["a", "b", "c"], [3.0, 7.0, 5.0]);
    testing.assertEqual(occurrences($svg, "<rect"), 5);
    testing.assertTrue(strings.contains($svg, ">a</text>"));
}

func testHistogramBarCountMatchesBins() {
    def data as list of float init [1.0, 1.0, 2.0, 2.0, 2.0, 3.0, 9.0, 9.0];
    def svg as string init histogram($data, 4);
    # 2 frame rects + 4 bin bars
    testing.assertEqual(occurrences($svg, "<rect"), 6);
}

func testLineRejectsMismatchedLengths() {
    def threw as bool init false;
    try {
        line([1.0], [1.0, 2.0]);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testHistogramRejectsZeroBins() {
    def threw as bool init false;
    try {
        histogram([1.0, 2.0], 0);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

# --- multi-series + legend ---

func testChartMultiSeriesTwoLinesAndLegend() {
    def a as Series init series("actual", [1.0, 2.0, 3.0], [1.0, 4.0, 9.0]);
    def b as Series init series("model", [1.0, 2.0, 3.0], [2.0, 3.0, 8.0]);
    def svg as string init chart([$a, $b]);
    testing.assertEqual(occurrences($svg, "<polyline"), 2);
    testing.assertTrue(strings.contains($svg, ">actual</text>"));
    testing.assertTrue(strings.contains($svg, ">model</text>"));
    testing.assertTrue(strings.contains($svg, 'fill-opacity="0.85"'));
}

func testSeriesMarkBoth() {
    def s as Series init series("s", [1.0, 2.0, 3.0], [1.0, 2.0, 3.0]);
    $s.mark = "both";
    def svg as string init chart([$s]);
    testing.assertEqual(occurrences($svg, "<polyline"), 1);
    testing.assertEqual(occurrences($svg, "<circle"), 3);
}

func testPointsConstructor() {
    def s as Series init points("p", [1.0], [1.0]);
    testing.assertEqual($s.mark, "points");
}

func testPaletteDistinctAndWraps() {
    testing.assertTrue(paletteColor(0) != paletteColor(1));
    testing.assertEqual(paletteColor(0), paletteColor(8));
}

func testSingleUnnamedSeriesNoLegend() {
    def svg as string init line([1.0, 2.0], [1.0, 2.0]);
    testing.assertFalse(strings.contains($svg, 'fill-opacity="0.85"'));
}

# --- log scales ---

func testLogAxisDecades() {
    def ax as Axis init logAxis(1.0, 1000.0);
    testing.assertTrue($ax.isLog);
    testing.assertEqual($ax.lo, 1.0);
    testing.assertEqual($ax.hi, 1000.0);
    testing.assertEqual($ax.ticks[0], 1.0);
    testing.assertEqual($ax.ticks[len($ax.ticks) - 1], 1000.0);
}

func testLogAxisRejectsNonPositive() {
    def threw as bool init false;
    try {
        logAxis(0.0, 100.0);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testYLogChartRenders() {
    def o as Options;
    $o.yLog = true;
    def svg as string init line([1.0, 2.0, 3.0], [10.0, 100.0, 1000.0], $o);
    testing.assertTrue(strings.contains($svg, "<polyline"));
    testing.assertTrue(strings.contains($svg, ">100</text>"));
}

# --- date axis ---

func testDateAxisLabels() {
    # 2024-06-15 12:00 UTC .. one day later
    def ax as Axis init dateAxis(1718452800.0, 1718539200.0, 6, "");
    testing.assertTrue(len($ax.ticks) >= 2);
    testing.assertTrue(
        strings.contains($ax.labels[0], ":") or strings.contains($ax.labels[0], "-"));
}

func testXDateChartUsesDateLabels() {
    def o as Options;
    $o.xDate = true;
    $o.dateFormat = "%Y-%m-%d";
    def svg as string init line([1718452800.0, 1718539200.0, 1718625600.0], [1.0, 2.0, 3.0], $o);
    testing.assertTrue(strings.contains($svg, "2024-06-"));
}

# --- fonts + grid ---

func testFontOptionsApplied() {
    def o as Options;
    $o.fontFamily = "Georgia, serif";
    $o.fontSize = 14;
    def svg as string init line([1.0, 2.0], [1.0, 2.0], $o);
    testing.assertTrue(strings.contains($svg, 'font-family="Georgia, serif"'));
    testing.assertTrue(strings.contains($svg, 'font-size="14"'));
}

func testGridToggleOff() {
    def o as Options;
    $o.grid = false;
    def withGrid as string init line([1.0, 2.0, 3.0], [1.0, 2.0, 3.0]);
    def noGrid as string init line([1.0, 2.0, 3.0], [1.0, 2.0, 3.0], $o);
    testing.assertTrue(occurrences($withGrid, "#eeeeee") > occurrences($noGrid, "#eeeeee"));
}

# --- grouped / stacked bars ---

func testGroupedBarsRectCount() {
    def a as Series init series("a", [], [3.0, 5.0]);
    def b as Series init series("b", [], [4.0, 2.0]);
    def o as Options;
    $o.legend = false;
    def svg as string init bars(["c1", "c2"], [$a, $b], $o);
    # 2 frame rects + 2 categories x 2 series = 6
    testing.assertEqual(occurrences($svg, "<rect"), 6);
    testing.assertEqual(occurrences($svg, "<polyline"), 0);
}

func testStackedBarsRenders() {
    def a as Series init series("a", [], [3.0, 5.0]);
    def b as Series init series("b", [], [4.0, 2.0]);
    def o as Options;
    $o.legend = false;
    $o.barMode = "stacked";
    def svg as string init bars(["c1", "c2"], [$a, $b], $o);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
    testing.assertEqual(occurrences($svg, "<rect"), 6);
}

func testBarsLegendFromNames() {
    def a as Series init series("north", [], [3.0]);
    def b as Series init series("south", [], [4.0]);
    def svg as string init bars(["q1"], [$a, $b]);
    testing.assertTrue(strings.contains($svg, ">north</text>"));
    testing.assertTrue(strings.contains($svg, ">south</text>"));
}

func testBarsRejectsRaggedSeries() {
    def a as Series init series("a", [], [1.0, 2.0]);
    def b as Series init series("b", [], [3.0]);
    def threw as bool init false;
    try {
        bars(["x", "y"], [$a, $b]);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

# --- reference lines ---

func testHorizontalRefLine() {
    def o as Options;
    $o.refLines = [hline(5.0, "target")];
    def svg as string init line([1.0, 2.0, 3.0], [1.0, 4.0, 9.0], $o);
    testing.assertTrue(strings.contains($svg, 'stroke="#cc0000"'));
    testing.assertTrue(strings.contains($svg, 'stroke-dasharray="5,4"'));
    testing.assertTrue(strings.contains($svg, ">target</text>"));
}

func testRefLineConstructors() {
    def h as RefLine init hline(3.0, "h");
    def v as RefLine init vline(7.0, "v");
    testing.assertEqual($h.axis, "y");
    testing.assertEqual($v.axis, "x");
    testing.assertTrue($h.dash);
}

# --- area fill + dashed lines ---

func testAreaFillPolygon() {
    def s as Series init series("s", [1.0, 2.0, 3.0], [1.0, 3.0, 2.0]);
    $s.mark = "area";
    def svg as string init chart([$s]);
    testing.assertEqual(occurrences($svg, "<polygon"), 1);
    testing.assertEqual(occurrences($svg, "<polyline"), 1);
}

func testDashedLine() {
    def s as Series init series("s", [1.0, 2.0, 3.0], [1.0, 2.0, 3.0]);
    $s.dash = true;
    def svg as string init chart([$s]);
    testing.assertTrue(strings.contains($svg, 'stroke-dasharray="6,4"'));
}

# --- configurable margins ---

func testConfigurableMargins() {
    def o as Options;
    $o.marginLeft = 100;
    def svg as string init line([1.0, 2.0], [1.0, 2.0], $o);
    # the plot border rect sits at the left margin
    testing.assertTrue(strings.contains($svg, '<rect x="100" y='));
}

# --- save ---

func testSaveWritesFile() {
    def p as string init path.join(os.tempDir(), "jennifer-plot-test.svg");
    def svg as string init line([1.0, 2.0], [1.0, 2.0]);
    def ret as string init writeFile($p, $svg);
    testing.assertEqual($ret, $p);
    testing.assertTrue(fs.exists($p));
    testing.assertEqual(fs.readString($p), $svg);
    fs.remove($p);
}

# --- negative / diverging bars ---

func testNegativeBarsDiverge() {
    def s as Series init series("x", [], [5.0, -3.0, 2.0]);
    def o as Options;
    $o.legend = false;
    def svg as string init bars(["a", "b", "c"], [$s], $o);
    # no invalid negative-height rects, and the y-axis includes a negative tick
    testing.assertFalse(strings.contains($svg, 'height="-'));
    testing.assertTrue(strings.contains($svg, ">-2</text>"));
}

func testStackedNegativeBarsRender() {
    def a as Series init series("a", [], [4.0, -2.0]);
    def b as Series init series("b", [], [-1.0, 3.0]);
    def o as Options;
    $o.barMode = "stacked";
    def svg as string init bars(["p", "q"], [$a, $b], $o);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
    testing.assertFalse(strings.contains($svg, 'height="-'));
}

# --- legend positioning ---

func testLegendPosTopLeft() {
    def a as Series init series("a", [1.0, 2.0], [1.0, 2.0]);
    def b as Series init series("b", [1.0, 2.0], [2.0, 3.0]);
    def o as Options;
    $o.legendPos = "top-left";
    def svg as string init chart([$a, $b], $o);
    # legend box at the left margin: x0(55)+6 = 61, y0(38)+8 = 46
    testing.assertTrue(strings.contains($svg, '<rect x="61" y="46"'));
}

# --- error bars ---

func testErrorBarsHelper() {
    def s as Series init points("m", [1.0], [10.0]);
    $s.yErr = [2.0];
    def g as Geom init Geom{x0: 55, y0: 38, x1: 620, y1: 354};
    def ax as Axis init linearAxis(0.0, 20.0);
    def out as list of string init errorBars($g, $s, "#000000", $ax, $ax);
    testing.assertEqual(len($out), 3);
}

func testErrorBarsExtendDomain() {
    # y+err reaches 22, so the axis tops out above 20 (a ">25" tick appears).
    def s as Series init points("m", [1.0, 2.0, 3.0], [10.0, 20.0, 15.0]);
    $s.yErr = [1.0, 2.0, 1.5];
    def svg as string init chart([$s]);
    testing.assertTrue(strings.contains($svg, ">25</text>"));
}

# --- hover tooltips ---

func testHoverTitlesOn() {
    def s as Series init points("m", [1.0, 2.0], [3.0, 4.0]);
    testing.assertTrue(strings.contains(chart([$s]), "<title>"));
}

func testHoverTitlesOff() {
    def s as Series init points("m", [1.0, 2.0], [3.0, 4.0]);
    def o as Options;
    $o.hover = false;
    testing.assertFalse(strings.contains(chart([$s], $o), "<title>"));
}

# --- data labels ---

func testBarDataLabels() {
    def s as Series init series("x", [], [7.0, 3.0]);
    def o as Options;
    $o.barLabels = true;
    $o.legend = false;
    def svg as string init bars(["a", "b"], [$s], $o);
    # 7 and 3 are not axis ticks here, so these come from the bar labels
    testing.assertTrue(strings.contains($svg, ">7</text>"));
    testing.assertTrue(strings.contains($svg, ">3</text>"));
}

# --- marker shapes ---

func testMarkerSquare() {
    def s as Series init points("m", [1.0, 2.0, 3.0], [1.0, 2.0, 3.0]);
    $s.shape = "square";
    def svg as string init chart([$s]);
    testing.assertEqual(occurrences($svg, "<circle"), 0);
    testing.assertTrue(occurrences($svg, "<rect") >= 3);
}

func testMarkerTriangle() {
    def s as Series init points("m", [1.0, 2.0], [1.0, 2.0]);
    $s.shape = "triangle";
    def svg as string init chart([$s]);
    testing.assertEqual(occurrences($svg, "<polygon"), 2);
    testing.assertEqual(occurrences($svg, "<circle"), 0);
}

# --- DF-plot-report hardening ---

func testDF001AttrEscHelper() {
    testing.assertEqual(attrEsc('a"b<c>&'), "a&quot;b&lt;c&gt;&amp;");
}

func testDF001InjectionNeutralized() {
    def o as Options;
    $o.color = 'red"><script>x()</script><a b="';
    $o.background = 'w"><script>y()</script><a b="';
    $o.fontFamily = 's"><script>z()</script><a b="';
    def svg as string init line([1.0, 2.0], [1.0, 2.0], $o);
    testing.assertFalse(strings.contains($svg, "<script>"));
    testing.assertTrue(strings.contains($svg, "&quot;"));
}

func testDF002NumScientificFallback() {
    # math.round overflows int range at 1e19; num falls back to scientific.
    testing.assertEqual(num(1e19), "1e+19");
}

func testDF002ExtremeMagnitudeRenders() {
    def svg as string init line([1.0, 2.0, 3.0], [1e19, 2e19, 3e19]);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
    testing.assertTrue(strings.contains($svg, "e+"));
}

func testDF002ConstantHugeRenders() {
    # A ULP-collapsed range must not feed log10(0).
    def svg as string init line([1.0, 2.0, 3.0], [1e19, 1e19, 1e19]);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
}

func testDF003HistogramBinsCapped() {
    def threw as bool init false;
    try {
        histogram([1.0, 2.0], 999999);
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testDF004CapNameHelper() {
    testing.assertEqual(len(capName(strings.replicate("x", 5000))), MAX_TOOLTIP + 3);
    testing.assertEqual(capName("short"), "short");
}

func testDF004TooltipNameCapped() {
    # Legend off, so the only place the long name could appear is the per-mark
    # tooltips - which are capped. (The legend shows a name once, not per mark,
    # so it is not the quadratic amplifier this test targets.)
    def o as Options;
    $o.legend = false;
    def s as Series init points(strings.replicate("A", 5000), [1.0, 2.0], [1.0, 2.0]);
    def svg as string init chart([$s], $o);
    testing.assertFalse(strings.contains($svg, strings.replicate("A", 200)));
    testing.assertTrue(strings.contains($svg, "..."));
}

func testDF005EmptyFirstSeriesFriendly() {
    def threw as bool init false;
    def msg as string init "";
    try {
        chart([series("a", [], [])]);
    } catch (e) {
        $threw = true;
        $msg = $e.message;
    }
    testing.assertTrue($threw);
    testing.assertTrue(strings.contains($msg, "non-empty"));
}

# A log axis has no place for a line at or below 0.
func testRefLineOnLogAxisMustBePositive() {
    def o as Options;
    $o.yLog = true;
    $o.refLines = [hline(0.0, "z")];
    testing.assertThrowsArgs("lineOpts", [$o], "plot");
    $o.refLines = [vline(-1.0, "z")]; # the x axis is linear
    lineOpts($o);
}

# throwsPlot returns "kind|message" of what calling fnName with the given options
# threw, or "" when it did not throw.
func throwsPlot(fnName as string, data as list of Series, opts as Options) {
    try {
        if ($fnName == "bars") {
            bars(["a", "b", "c"], $data, $opts);
        } elseif ($fnName == "histogram") {
            histogram([1.0, 2.0, 3.0], 3, $opts);
        } else {
            chart($data, $opts);
        }
    } catch (e) {
        return $e.kind + "|" + $e.message;
    }
    return "";
}

func sample() {
    return series("s", [1.0, 2.0, 3.0], [1.0, 4.0, 9.0]);
}

func testUnknownMarkAndShapeThrow() {
    def s as Series init sample();
    $s.mark = "lines";
    def r as string init throwsPlot("chart", [$s], base());
    testing.assertTrue(strings.startsWith($r, "plot|"));
    testing.assertTrue(strings.contains($r, "unknown mark"));
    $s = sample();
    $s.shape = "hexagon";
    $r = throwsPlot("chart", [$s], base());
    testing.assertTrue(strings.contains($r, "unknown shape"));
}

func testUnknownLegendPosAndBarModeThrow() {
    def o as Options;
    $o.legendPos = "middle";
    testing.assertTrue(strings.contains(throwsPlot("chart", [sample()], $o), "unknown legendPos"));
    $o = base();
    $o.barMode = "weird";
    def r as string init throwsPlot("bars", [sample()], $o);
    testing.assertTrue(strings.startsWith($r, "plot|"));
    testing.assertTrue(strings.contains($r, "unknown barMode"));
}

func testBadGeometryThrows() {
    def o as Options;
    $o.width = -100;
    testing.assertTrue(strings.startsWith(throwsPlot("chart", [sample()], $o), "plot|"));
    $o = base();
    $o.height = 0;
    testing.assertTrue(strings.startsWith(throwsPlot("histogram", [], $o), "plot|"));
    $o = base();
    $o.marginLeft = 1000;
    testing.assertTrue(strings.contains(throwsPlot("chart", [sample()], $o), "no plot area"));
    $o = base();
    $o.marginTop = -5;
    testing.assertTrue(strings.contains(throwsPlot("bars", [sample()], $o), "negative"));
    $o = base();
    $o.fontSize = -3;
    testing.assertTrue(strings.contains(throwsPlot("chart", [sample()], $o), "fontSize"));
    $o = base();
    $o.legendPos = "bottom-left";
    $o.barMode = "stacked";
    testing.assertEqual(throwsPlot("bars", [sample()], $o), "");
}

# bars appended each category with lists.concat on the growing output, which is
# quadratic: 6000 categories took about 12 s. The check compares 1500 with 6000
# categories rather than a wall-clock bound, which an emulated CI arch misses:
# linear, four times the bars take about four times as long; quadratic, sixteen.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testBarLinearInCategories() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init barMillis(1500);
        def big as int init barMillis(6000);
        if ($big < 8 * $small + 200) {
            break;
        }
        $tries[] = "1500 in {$small} ms, 6000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# barMillis draws n one-unit bars, checks the rect count and returns the time taken.
func barMillis(n as int) {
    def labels as list of string init [];
    def ys as list of float init [];
    for (def i in 0..$n) {
        $labels[] = "c";
        $ys[] = 1.0;
    }
    def t0 as int init time.unixMilliseconds(time.now());
    def svg as string init bar($labels, $ys);
    def ms as int init time.unixMilliseconds(time.now()) - $t0;
    testing.assertEqual(occurrences($svg, "<rect "), $n + 2);
    return $ms;
}

# XML 1.0 forbids the C0 controls other than TAB, LF and CR, even escaped: a
# title, label or attribute holding one is refused instead of producing an SVG no
# XML parser accepts.
func controlInTitle() {
    def o as Options;
    $o.title = "a\u0001b";
    line([1.0, 2.0], [1.0, 2.0], $o);
}
func controlInColour() {
    def o as Options;
    $o.color = "red\u001b";
    line([1.0, 2.0], [1.0, 2.0], $o);
}
func controlInBarLabel() {
    bar(["ok", "x\u0000"], [1.0, 2.0]);
}
func testControlCharactersRefused() {
    testing.assertThrows("controlInTitle", "plot");
    testing.assertThrows("controlInColour", "plot");
    testing.assertThrows("controlInBarLabel", "plot");
    # TAB, LF and CR are legal XML characters and still pass.
    testing.assertEqual(svgEsc("a\tb\nc\rd"), "a\tb\nc\rd");
    testing.assertEqual(attrEsc("x\ty"), "x\ty");
}

# A bin narrower than the one-unit gap between bars gets a zero-width bar, not a
# negative width (which SVG rejects).
func testHistogramNarrowBinsHaveNoNegativeWidth() {
    def data as list of float init [];
    for (def i in 0..2000) {
        $data[] = convert.toFloat($i);
    }
    def svg as string init histogram($data, 1000);
    testing.assertFalse(strings.contains($svg, 'width="-'));
    testing.assertTrue(strings.contains($svg, 'width="0"'));
}

# The options argument is optional: every chart call without it equals the
# call with a zero Options (`plot.Options{}` to a caller).
func testOptionsArgumentOptional() {
    def o as Options;
    def xs as list of float init [1.0, 2.0, 3.0];
    def ys as list of float init [2.0, 1.0, 4.0];
    testing.assertEqual(chart([sample()]), chart([sample()], $o));
    testing.assertEqual(line($xs, $ys), line($xs, $ys, $o));
    testing.assertEqual(scatter($xs, $ys), scatter($xs, $ys, $o));
    testing.assertEqual(bars(["a", "b", "c"], [sample()]), bars(["a", "b", "c"], [sample()], $o));
    testing.assertEqual(bar(["a", "b", "c"], $ys), bar(["a", "b", "c"], $ys, $o));
    testing.assertEqual(histogram($ys, 2), histogram($ys, 2, $o));
}

# --- gantt ---

def const DAY as float init 86400.0;
# 2027-01-04 00:00 UTC
def const T0 as float init 1799020800.0;

# mkTask is a Task naming every field, as the overlay makes Task local.
func mkTask(id as string, section as string, startDay as float, endDay as float) as Task {
    def t as Task;
    $t.id = $id;
    $t.name = $id;
    $t.section = $section;
    $t.start = T0 + $startDay * DAY;
    $t.end = T0 + $endDay * DAY;
    return $t;
}

# ganttSample is a small schedule: two sections, progress, a milestone, after
# links (one forward, one starting before its predecessor ends) and a
# reference line.
func ganttSample() {
    def spec as Task init mkTask("spec", "Design", 0.0, 3.0);
    $spec.name = "Write the spec";
    $spec.done = 1.0;
    def code as Task init mkTask("code", "Build", 3.0, 11.0);
    $code.done = 0.25;
    $code.after = ["spec"];
    def docs as Task init mkTask("docs", "Build", 7.0, 14.0);
    $docs.after = ["code"];
    def rc as Task init mkTask("rc", "Build", 14.0, 0.0);
    $rc.milestone = true;
    $rc.after = ["docs"];
    def o as Options;
    $o.title = "plan";
    $o.refLines = [vline(T0 + 5.0 * DAY, "today")];
    return gantt([$spec, $code, $docs, $rc], $o);
}

# goldenPath finds a file in modules/testdata: next to this file when the
# command line names it (`jennifer test .../plot_test.j`), else from the repo
# root, from modules/ or from cmd/jennifer (the Go overlay test).
func goldenPath(name as string) {
    def dirs as list of string init [];
    for (def a in os.ARGS) {
        if (strings.endsWith($a, "plot_test.j")) {
            $dirs[] = path.join(path.dir($a), "testdata");
        }
    }
    for (def d in ["modules/testdata", "testdata", "../../modules/testdata"]) {
        $dirs[] = $d;
    }
    for (def dir in $dirs) {
        if (fs.exists(path.join($dir, $name))) {
            return path.join($dir, $name);
        }
    }
    throw Error{kind: "plot", message: "golden file " + $name + " not found"};
}

# The SVG of ganttSample is modules/testdata/plot_gantt.svg. After a change
# to the drawing, PLOT_UPDATE_GOLDEN=1 rewrites it; look at the result before
# keeping it.
func testGanttGolden() {
    def svg as string init ganttSample();
    def p as string init goldenPath("plot_gantt.svg");
    if (os.hasEnv("PLOT_UPDATE_GOLDEN")) {
        fs.writeString($p, $svg);
    }
    testing.assertEqual($svg, fs.readString($p));
}

func testGanttSameOutputTwice() {
    testing.assertEqual(ganttSample(), ganttSample());
}

# The golden schedule holds each part the entry names.
func testGanttDrawsEachPart() {
    def svg as string init ganttSample();
    testing.assertEqual(occurrences($svg, "<path "), 3);
    testing.assertEqual(occurrences($svg, 'fill-opacity="0.45"'), 3);
    testing.assertEqual(occurrences($svg, "<polygon points"), 4);
    testing.assertTrue(strings.contains($svg, ">Design</text>"));
    testing.assertTrue(strings.contains($svg, ">Build</text>"));
    testing.assertTrue(strings.contains($svg, ">today</text>"));
    testing.assertTrue(
        strings.contains($svg, "<title>code: 2027-01-07 to 2027-01-15, 25% done</title>"));
    testing.assertTrue(strings.contains($svg, "<title>rc: 2027-01-18</title>"));
}

# Rows follow the list, not the dates: a later task given first is row 0.
func testGanttRowsInGivenOrder() {
    def late as Task init mkTask("late", "", 10.0, 12.0);
    def early as Task init mkTask("early", "", 0.0, 2.0);
    def svg as string init gantt([$late, $early]);
    def a as int init strings.indexOf($svg, "<title>late:");
    def b as int init strings.indexOf($svg, "<title>early:");
    testing.assertTrue($a > 0 and $b > $a);
    # Row 0's bar sits in the first row (38 + 24 * 0.2), row 1's in the second.
    testing.assertTrue(strings.contains($svg[$a..$b], 'y="42.80"'));
    testing.assertTrue(strings.contains($svg[$b..], 'y="66.80"'));
}

# With the default height the canvas grows with the rows; a height the
# caller sets is kept and the rows share it.
func testGanttHeightFollowsRows() {
    def tasks as list of Task init [];
    for (def i in 0..30) {
        $tasks[] = mkTask(
            "t" + convert.toString($i),
            "s",
            convert.toFloat($i),
            convert.toFloat($i + 2));
    }
    testing.assertTrue(strings.contains(gantt($tasks), 'height="804"'));
    def o as Options;
    $o.height = 300;
    def svg as string init gantt($tasks, $o);
    testing.assertTrue(strings.contains($svg, 'height="300"'));
    testing.assertFalse(strings.contains($svg, 'height="804"'));
}

func ganttOf(tasks as list of Task) {
    gantt($tasks);
}

func ganttWithRef(r as RefLine) {
    def o as Options;
    $o.refLines = [$r];
    gantt([mkTask("a", "", 0.0, 1.0)], $o);
}

func testGanttRefusesEmpty() {
    testing.assertThrowsArgs("ganttOf", [[]], "value");
}

func testGanttRefusesBadId() {
    def a as Task init mkTask("a", "", 0.0, 1.0);
    def blank as Task init mkTask("", "", 0.0, 1.0);
    ganttOf([$a]);
    testing.assertThrowsArgs("ganttOf", [[$a, $blank]], "value");
    testing.assertThrowsArgs("ganttOf", [[$a, $a]], "value");
}

# An end before its start is refused, except on a milestone, whose end is
# ignored.
func testGanttRefusesEndBeforeStart() {
    def t as Task init mkTask("a", "", 2.0, 1.0);
    testing.assertThrowsArgs("ganttOf", [[$t]], "value");
    $t.milestone = true;
    ganttOf([$t]);
}

func testGanttRefusesDoneOutOfRange() {
    def t as Task init mkTask("a", "", 0.0, 1.0);
    $t.done = 1.0;
    ganttOf([$t]);
    $t.done = 1.01;
    testing.assertThrowsArgs("ganttOf", [[$t]], "value");
    $t.done = -0.01;
    testing.assertThrowsArgs("ganttOf", [[$t]], "value");
}

func testGanttRefusesUnknownAfter() {
    def a as Task init mkTask("a", "", 0.0, 1.0);
    def b as Task init mkTask("b", "", 1.0, 2.0);
    $b.after = ["a"];
    ganttOf([$a, $b]);
    $b.after = ["c"];
    testing.assertThrowsArgs("ganttOf", [[$a, $b]], "value");
}

# A cycle is refused however long, and whatever waits behind it; a task
# waiting for itself is one.
func testGanttRefusesCycle() {
    def a as Task init mkTask("a", "", 0.0, 1.0);
    def b as Task init mkTask("b", "", 1.0, 2.0);
    def c as Task init mkTask("c", "", 2.0, 3.0);
    def d as Task init mkTask("d", "", 3.0, 4.0);
    $b.after = ["a", "c"];
    $c.after = ["b"];
    $d.after = ["c"];
    testing.assertThrowsArgs("ganttOf", [[$a, $b, $c, $d]], "value");
    $a.after = ["a"];
    testing.assertThrowsArgs("ganttOf", [[$a]], "value");
}

# The links move no dates: a task starting before the one it waits for ends
# is drawn where its dates say.
func testGanttLinksMoveNoDates() {
    def a as Task init mkTask("a", "", 0.0, 4.0);
    def b as Task init mkTask("b", "", 1.0, 2.0);
    def alone as string init gantt([$a, $b]);
    $b.after = ["a"];
    def linked as string init gantt([$a, $b]);
    def i as int init strings.indexOf($linked, "<title>b:");
    def j as int init strings.indexOf($alone, "<title>b:");
    testing.assertEqual(
        $linked[$i..strings.indexOf($linked, "</g>", $i)],
        $alone[$j..strings.indexOf($alone, "</g>", $j)]);
    testing.assertEqual(occurrences($linked, "<path "), 1);
}

# A reference line marks a date: one on the y axis is refused.
func testGanttRefusesYRefLine() {
    ganttWithRef(vline(T0, "now"));
    testing.assertThrowsArgs("ganttWithRef", [hline(1.0, "")], "plot");
}

func testGanttOptionsArgumentOptional() {
    def o as Options;
    def ts as list of Task init [mkTask("a", "x", 0.0, 1.0), mkTask("b", "y", 1.0, 3.0)];
    testing.assertEqual(gantt($ts), gantt($ts, $o));
}

# Each option a gantt draws nothing with is refused once set, naming it; at its
# default it passes.
func testGanttRefusesUnusedOptions() {
    def ts as list of Task init [mkTask("a", "x", 0.0, 1.0)];
    def cases as map of string to Options;
    def o as Options init base();
    $o.color = "#000000";
    $cases["color"] = $o;
    $o = base();
    $o.xLog = true;
    $cases["xLog"] = $o;
    $o = base();
    $o.yLog = true;
    $cases["yLog"] = $o;
    $o = base();
    $o.xDate = true;
    $cases["xDate"] = $o;
    $o = base();
    $o.legend = false;
    $cases["legend"] = $o;
    $o = base();
    $o.legendPos = "bottom-left";
    $cases["legendPos"] = $o;
    $o = base();
    $o.barMode = "stacked";
    $cases["barMode"] = $o;
    $o = base();
    $o.barLabels = true;
    $cases["barLabels"] = $o;
    testing.assertEqual(len($cases), 8);
    for (def name in maps.keys($cases)) {
        def kind as string init "";
        def msg as string init "";
        try {
            gantt($ts, $cases[$name]);
        } catch (e) {
            $kind = $e.kind;
            $msg = $e.message;
        }
        testing.assertEqual($kind, "plot");
        testing.assertContains($msg, "plot.gantt: ");
        testing.assertContains($msg, "does not use option " + $name + ";");
    }
    gantt($ts, base());
}

# A date a time axis cannot label (time.fromUnix holds 1678 to 2262) is
# refused up front: a gantt task's with "value", a reference line's and an
# xDate chart's x with "plot"; the widest range still draws.
func testDatesOutsideRangeRefused() {
    def far as Task init mkTask("a", "", 0.0, 1.0);
    $far.end = 1.0e13;
    testing.assertThrowsArgs("ganttOf", [[$far]], "value");
    $far.start = -1.0e13;
    $far.milestone = true;
    testing.assertThrowsArgs("ganttOf", [[$far]], "value");
    def wide as Task init mkTask("w", "", 0.0, 1.0);
    $wide.start = -9.2e9;
    $wide.end = 9.2e9;
    ganttOf([$wide]);
    testing.assertThrowsArgs("ganttWithRef", [vline(1.0e13, "")], "plot");
    testing.assertThrowsArgs("dateLine", [1.0e15], "plot");
    dateLine(9.2e9);
}

func dateLine(x as float) {
    def o as Options;
    $o.xDate = true;
    line([0.0, $x], [1.0, 2.0], $o);
}

# A dateFormat time.format refuses is refused as an option, by gantt and by an
# xDate chart.
func testBadDateFormatRefused() {
    def o as Options;
    $o.dateFormat = "%Q";
    testing.assertThrowsArgs("ganttOpts", [$o], "plot");
    $o.xDate = true;
    testing.assertThrowsArgs("lineOpts", [$o], "plot");
    $o.dateFormat = "%Y";
    lineOpts($o);
}

func ganttOpts(o as Options) {
    gantt([mkTask("a", "", 0.0, 1.0)], $o);
}

func lineOpts(o as Options) {
    line([0.0, DAY], [1.0, 2.0], $o);
}

# textsOf lists the texts of an SVG document, in order.
func textsOf(svg as string) {
    def out as list of string init [];
    for (def m in regex.findAll('<text [^>]*>[^<]*</text>', $svg)) {
        $out[] = regex.replace('<[^>]*>', $m.text, "");
    }
    return $out;
}

func labelsOf(lo as float, hi as float) {
    return strings.join(linearAxis($lo, $hi).labels, " ");
}

# A label carries the decimals the tick spacing needs, so no two are alike.
func testTickLabelsKeepSmallSpacings() {
    testing.assertEqual(labelsOf(0.0, 0.0045), "0 0.001 0.002 0.003 0.004 0.005");
    testing.assertEqual(labelsOf(1.0, 1.0009), "1.0000 1.0002 1.0004 1.0006 1.0008 1.0010");
    testing.assertEqual(labelsOf(0.0, 0.000045), "0 1e-05 2e-05 3e-05 4e-05 5e-05");
    testing.assertEqual(labelsOf(-0.00002, 0.00002), "-2e-05 -1e-05 0 1e-05 2e-05");
    # Spacings two decimals suffice for keep their form.
    testing.assertEqual(labelsOf(0.0, 10.0), "0 2 4 6 8 10");
    testing.assertEqual(labelsOf(0.0, 1.0), "0 0.20 0.40 0.60 0.80 1");
    testing.assertEqual(
        strings.join(logAxis(0.00001, 1.0).labels, " "),
        "1e-05 0.0001 0.001 0.01 0.10 1");
}

func testSmallValuesInTooltips() {
    def ax as Axis init linearAxis(1.0, 1.0009);
    testing.assertEqual(valueText(1.00045, $ax), "1.00045");
    testing.assertEqual(valueText(1.0009, $ax), "1.0009");
    testing.assertEqual(valueText(0.0000021, linearAxis(0.0, 0.000004)), "2.1e-06");
    testing.assertEqual(valueText(0.00012, logAxis(0.0001, 10.0)), "0.00012");
    testing.assertEqual(valueText(2.5, linearAxis(0.0, 10.0)), "2.50");
}

# A log axis over many decades labels some of them, not each.
func testLogAxisLabelCount() {
    def ax as Axis init logAxis(1e-200, 1e200);
    testing.assertTrue(len($ax.ticks) <= 13);
    testing.assertTrue($ax.hi >= 1e200);
}

# refLineAt is the attribute `name` of the dashed line an SVG holds.
func refLineAt(svg as string, name as string) {
    def m as regex.Match init regex.find('<line [^>]*stroke-dasharray[^>]*>', $svg);
    def v as string init regex.find($name + '="[^"]*"', $m.text).text;
    return convert.toFloat($v[len($name) + 2..len($v) - 1]);
}

# Every chart widens its axis to a reference line beyond the data.
func testRefLinesWidenTheAxis() {
    def o as Options;
    $o.refLines = [hline(100.0, "target")];
    for (def svg in [
        bar(["a", "b"], [10.0, 20.0], $o),
        histogram([1.0, 2.0, 3.0], 3, $o),
        line([0.0, 1.0], [10.0, 20.0], $o)
    ]) {
        testing.assertTrue(refLineAt($svg, "y1") >= 38.0);
    }
    $o.refLines = [vline(100.0, "limit")];
    testing.assertTrue(refLineAt(histogram([1.0, 2.0, 3.0], 3, $o), "x1") <= 622.0);
    $o.refLines = [hline(-5.0, "")];
    testing.assertTrue(refLineAt(histogram([1.0, 2.0, 3.0], 3, $o), "y1") <= 354.0);
    # A log and a date axis widen too.
    $o.refLines = [hline(1000000.0, "")];
    $o.yLog = true;
    testing.assertTrue(refLineAt(line([0.0, 1.0], [1.0, 10.0], $o), "y1") >= 38.0);
    $o.refLines = [vline(10.0 * DAY, "")];
    $o.yLog = false;
    $o.xDate = true;
    testing.assertTrue(refLineAt(line([0.0, DAY], [1.0, 10.0], $o), "x1") <= 622.0);
}

func barOpts(o as Options) {
    bar(["a", "b"], [1.0, 1000.0], $o);
}
func histogramOpts(o as Options) {
    histogram([1.0, 2.0], 2, $o);
}

# A bar chart and a histogram refuse options that would change nothing.
func testBarsAndHistogramRefuseAxisModes() {
    def x as Options;
    $x.xLog = true;
    def y as Options;
    $y.yLog = true;
    def d as Options;
    $d.xDate = true;
    for (def o in [$x, $y, $d]) {
        testing.assertThrowsArgs("barOpts", [$o], "plot");
        testing.assertThrowsArgs("histogramOpts", [$o], "plot");
    }
    def v as Options;
    $v.refLines = [vline(1.0, "")];
    testing.assertThrowsArgs("barOpts", [$v], "plot");
}

func lineOf(lo as float, hi as float) {
    return line([0.0, 1.0], [$lo, $hi]);
}
func histogramOf(lo as float, hi as float) {
    return histogram([$lo, $hi], 3);
}
func barOf(a as float, b as float) {
    def o as Options;
    $o.barMode = "stacked";
    return bars(["x"], [series("a", [], [$a]), series("b", [], [$b])], $o);
}

func testExtremeRanges() {
    # Equal values, at any size, are a range of their own.
    def big as float init 18014398509481984.0;
    testing.assertContains(histogramOf($big, $big), "<rect");
    testing.assertContains(lineOf(0.0, 1e300), "<polyline");
    testing.assertThrowsArgs("lineOf", [-1e308, 1e308], "plot");
    testing.assertThrowsArgs("histogramOf", [-1e308, 1e308], "plot");
    testing.assertThrowsArgs("barOf", [1e308, 1e308], "plot");
    testing.assertThrowsArgs("lineOf", [1e16, 1e16 + 4.0], "plot");
    testing.assertThrowsArgs("histogramOf", [1e16, 1e16 + 4.0], "plot");
    testing.assertThrowsArgs("lineOf", [0.0, 1e-310], "plot");
}

func dateLabels(lo as string, hi as string) {
    def a as float init convert.toFloat(time.unix(time.fromIso($lo)));
    def b as float init convert.toFloat(time.unix(time.fromIso($hi)));
    return strings.join(dateAxis($a, $b, 6, "").labels, " ");
}

# Date ticks lie on calendar boundaries and no two labels are alike.
func testDateTicksAreCalendarBoundaries() {
    testing.assertEqual(
        dateLabels("2026-01-01T00:00:00Z", "2028-12-31T00:00:00Z"),
        "2026-01 2026-07 2027-01 2027-07 2028-01 2028-07");
    testing.assertEqual(
        dateLabels("2023-12-15T00:00:00Z", "2024-05-10T00:00:00Z"),
        "2024-01 2024-02 2024-03 2024-04 2024-05");
    testing.assertEqual(
        dateLabels("2026-01-01T00:00:00Z", "2026-01-01T00:00:30Z"),
        "00:00:00 00:00:05 00:00:10 00:00:15 00:00:20 00:00:25 00:00:30");
    # Weeks start on Mondays.
    testing.assertEqual(
        dateLabels("2026-01-01T00:00:00Z", "2026-02-02T00:00:00Z"),
        "2026-01-05 2026-01-12 2026-01-19 2026-01-26 2026-02-02");
    testing.assertEqual(
        dateLabels("1700-01-01T00:00:00Z", "2250-01-01T00:00:00Z"),
        "1700-01 1800-01 1900-01 2000-01 2100-01 2200-01");
}

func testMonthStart() {
    for (def d in [
        "1678-03-01",
        "1900-02-01",
        "1970-01-01",
        "2000-03-01",
        "2024-02-01",
        "2100-12-01"
    ]) {
        def at as time.Time init time.fromIso($d + "T00:00:00Z");
        testing.assertEqual(monthStart(time.year($at) * 12 + time.month($at) - 1), time.unix($at));
    }
}

# XML 1.0 forbids U+FFFE and U+FFFF as it does the C0 controls.
func titled(title as string) {
    def o as Options;
    $o.title = $title;
    lineOpts($o);
}
func testNoncharactersRefused() {
    testing.assertThrowsArgs("titled", ["a\ufffeb"], "plot");
    testing.assertThrowsArgs("titled", ["a\uffffb"], "plot");
    titled("a\ufffdb");
}

func chartErr(yErr as list of float) {
    def s as Series init series("s", [1.0, 2.0], [1.0, 2.0]);
    $s.yErr = $yErr;
    chart([$s]);
}

func testBadErrorsAndBackgroundRefused() {
    testing.assertThrowsArgs("chartErr", [[1.0]], "plot");
    testing.assertThrowsArgs("chartErr", [[1.0, -5.0]], "plot");
    chartErr([0.0, 1.0]);
    def o as Options;
    $o.background = "";
    testing.assertThrowsArgs("lineOpts", [$o], "plot");
}

# An oversized option is refused before any arithmetic on it.
func chartSized(name as string, v as int) {
    def o as Options;
    match ($name) {
        when "width" { $o.width = $v; }
        when "height" { $o.height = $v; }
        when "marginLeft" { $o.marginLeft = $v; }
        when "marginBottom" { $o.marginBottom = $v; }
        else { $o.fontSize = $v; }
    }
    return line([1.0, 2.0], [1.0, 2.0], $o);
}
func testOptionUpperBounds() {
    for (def name in ["width", "height", "marginLeft", "marginBottom", "fontSize"]) {
        testing.assertThrowsArgs("chartSized", [$name, 9223372036854775807], "plot");
    }
    testing.assertThrowsArgs("chartSized", ["width", 100001], "plot");
    testing.assertThrowsArgs("chartSized", ["fontSize", 1001], "plot");
    testing.assertContains(chartSized("width", 100000), 'width="100000"');
}
