# `plot` - data plotting to SVG

Import with `import "plot.j" as plot;`. Turns numbers into a self-contained
`<svg>` chart string you can write to a `.svg` file or drop into HTML. A unified
`chart` renders one or more series (line, points, both, or filled area,
solid or dashed, with error bars and selectable marker shapes) on shared
axes with a positioned legend; `line` / `scatter` / `bar` / `bars` /
`histogram` are focused wrappers, and `bars` groups or stacks multiple
series (negative values diverge from a zero baseline). Charts
support log scales, a date axis, fonts, configurable margins,
reference lines, data labels on bars, and native `<title>` hover
tooltips. `save` writes the SVG to a file. Pure Jennifer, so it runs on
either binary; the visual companion to the `stats` / `ml` numeric stack.

```jennifer
import "plot.j" as plot;

def opts as plot.Options init plot.Options{};
$opts.title = "measured vs model";
$opts.refLines = [plot.hline(20.0, "target")];

def measured as plot.Series init plot.points("measured", [1.0, 2.0, 3.0], [1.1, 4.2, 8.8]);
$measured.yErr = [0.4, 0.5, 0.6];             # symmetric error bars
$measured.shape = "square";                    # marker shape
def model as plot.Series init plot.series("model", [1.0, 2.0, 3.0], [1.0, 4.0, 9.0]);
plot.save(plot.chart([$measured, $model], $opts), "fit.svg");
```

Runnable: [`examples/modules/plot_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/plot_demo.j).

## Surface

| Call                              | Returns         | Notes                                                                    |
| --------------------------------- | --------------- | ------------------------------------------------------------------------ |
| `plot.series(name, xs, ys)`       | `Series`        | A line series (set `.mark` / `.color` / `.dash` / `.yErr` / `.shape`).   |
| `plot.points(name, xs, ys)`       | `Series`        | A points (scatter) series.                                               |
| `plot.chart(series, opts?)`       | `string`        | Render a `list of Series` on shared axes, with a legend for named series.|
| `plot.line(xs, ys, opts?)`        | `string`        | One line series in `opts.color`.                                         |
| `plot.scatter(xs, ys, opts?)`     | `string`        | One points series in `opts.color`.                                       |
| `plot.bar(labels, values, opts?)` | `string`        | A single-series bar chart, one bar per category (negatives diverge).     |
| `plot.bars(labels, series, opts?)`| `string`        | A multi-series bar chart - **grouped** or **stacked** per `opts.barMode`.|
| `plot.histogram(data, bins, opts?)`| `string`        | A histogram of `data` into `bins` equal-width buckets.                   |
| `plot.hline(value, label)`        | `RefLine`       | A horizontal reference line (append to `opts.refLines`).                 |
| `plot.vline(value, label)`        | `RefLine`       | A vertical reference line.                                               |
| `plot.floats(xs)`                 | `list of float` | Lift a `list of int` to `list of float`.                                 |
| `plot.save(svg, path)`            | `string`        | Write an SVG string to a file with `fs`; returns the path.               |

Chart data is `list of float` (use `plot.floats` or float literals). Each render
returns a complete SVG document. Empty / mismatched input, a ragged `bars`
series, a non-positive value on a log axis, an unknown `mark` / `shape` (in
`chart`) or `legendPos` / `barMode`, a ref line's `axis` other than `"x"` / `"y"` or
an empty ref line `color`, a `width` / `height` or `fontSize` below 1,
a negative margin, margins that leave no plot area, or `histogram` `bins`
outside 1 to 10000 throw a catchable `Error{kind: "plot"}`. Jennifer values have no
methods, so saving is `plot.save($svg, path)`, not `$svg.save(path)`.

The output is safe to build from untrusted data: text is XML-escaped, and every
caller-supplied attribute value (`color` / `background` / `fontFamily`, series and
ref-line colours) is attribute-escaped, so a hostile string cannot break out and
inject markup. A string holding a C0 control other than TAB, LF and CR, which
XML 1.0 forbids even escaped, throws `Error{kind: "plot"}` instead of producing
an SVG no XML parser accepts. Per-mark tooltip names are truncated to keep output bounded, and
data magnitudes past the int range (>= 2^63) render in scientific notation rather
than failing.

## `Series`

Build with `plot.series` (line), `plot.points` or a literal, then set the fields.

| Field | Type | Default | |
| ----- | ---- | ------- | - |
| `name` | `string` | `""` | the legend label (`""` = not listed) |
| `xs` | `list of float` | `[]` | the x coordinates (unused by `bars`) |
| `ys` | `list of float` | `[]` | the y coordinates / bar values |
| `color` | `string` | `""` | the series colour (`""` = a palette colour) |
| `mark` | `string` | `"line"` | `"line"`, `"points"`, `"both"` or `"area"`; anything else, `""` too, is refused |
| `dash` | `bool` | `false` | draw the line dashed |
| `yErr` | `list of float` | `[]` | symmetric error bars when the same length as `ys` (linear y axis only; `[]` = none) |
| `shape` | `string` | `"circle"` | the scatter marker: `"circle"`, `"square"`, `"triangle"` or `"diamond"`; anything else, `""` too, is refused |

## `Options`

`plot.Options{}` holds the defaults below, and a chart call that leaves `opts`
out uses them; a literal names the fields that differ
(`plot.Options{title: "t", grid: false}`). `plot.defaults()` returns
`plot.Options{}`; it is deprecated and removed in 0.32.0.

| Field | Default | |
| ----- | ------- | - |
| `width`, `height` | `640`, `400` | canvas size in px; below 1 (`0` too) is refused |
| `title`, `xLabel`, `yLabel` | `""` | captions (`""` = none; `yLabel` is rotated) |
| `color` | `"#3366cc"` | the default data colour (single-series line / scatter / bar) |
| `background` | `"#ffffff"` | the canvas background |
| `fontFamily`, `fontSize` | `"sans-serif"`, `11` | CSS font family; base tick-label size (title and captions scale off it; below 1 is refused) |
| `grid` | `true` | gridlines (`false` = short tick marks) |
| `legend`, `legendPos` | `true`, `"top-right"` | legend on/off; `"top-right"` / `"top-left"` / `"bottom-right"` / `"bottom-left"` (`""` is refused) |
| `xLog`, `yLog` | `false` | log10 scale, decade ticks, positive values only |
| `xDate`, `dateFormat` | `false`, `""` | x values are Unix seconds, labelled as dates with calendar-boundary ticks; strftime pattern (`""` = chosen by tick spacing) |
| `marginLeft`, `marginRight`, `marginTop`, `marginBottom` | `55`, `18`, `38`, `46` | margins in px |
| `barMode` | `"grouped"` | `"grouped"` or `"stacked"` (`""` is refused) for a multi-series `bars`; negative values diverge below a zero baseline |
| `barLabels` | `false` | draw each grouped bar's value |
| `hover` | `true` | attach a `<title>` to every mark for native browser hover text |
| `refLines` | `[]` | a `list of RefLine` from `hline` / `vline` |

| `RefLine` field | Default | |
| --------------- | ------- | - |
| `axis` | none | `"y"` (from `hline`) or `"x"` (from `vline`); anything else, `""` too, is refused |
| `value` | `0.0` | the data value the line sits at |
| `label` | `""` | a caption (`""` = none) |
| `color` | `"#cc0000"` | the line colour; `""` is refused |
| `dash` | `false` | dashed; `true` from both constructors |

## Scope

Data charts only. Not supported: a secondary y-axis,
per-series point size, and log bases other than 10. For graph / network diagrams
(nodes and edges) rather than data charts, see [`dot`](dot.md).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Numbers and data: decimal, stats, linalg, ml, plot and dot](https://academy.jennifer-lang.dev/talks/mplx/numbers/) | line and grouped bar charts as SVG |
| [Sequencing data with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/sequencing/) | plotting a Sanger trace as SVG |

## API reference

Every exported function, struct and constant of `plot`, with its signature, generated
from the module's doc comments: [the `plot` API reference](../api/plot.md).
