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
    testing.assertTrue($o == defaults());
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
    def ret as string init save($svg, $p);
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

func testDF006RefLineLogSkipped() {
    def o as Options;
    $o.yLog = true;
    $o.refLines = [hline(0.0, "z")];
    def svg as string init line([1.0, 2.0], [10.0, 100.0], $o);
    testing.assertTrue(strings.startsWith($svg, "<svg xmlns="));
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
