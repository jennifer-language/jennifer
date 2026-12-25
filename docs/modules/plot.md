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
tooltips. `gantt` draws a schedule: tasks as bars along a date axis, grouped
by section, with arrows for what each waits for. `save` writes the SVG to a file. Pure Jennifer, so it runs on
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
plot.writeFile("fit.svg", plot.chart([$measured, $model], $opts));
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
| `plot.gantt(tasks, opts?)`        | `string`        | A schedule of `Task`s, one row each, over a date axis (see [`gantt`](#gantt)). |
| `plot.hline(value, label)`        | `RefLine`       | A horizontal reference line (append to `opts.refLines`).                 |
| `plot.vline(value, label)`        | `RefLine`       | A vertical reference line.                                               |
| `plot.floats(xs)`                 | `list of float` | Lift a `list of int` to `list of float`.                                 |
| `plot.writeFile(path, svg)`       | `string`        | Write an SVG string to a file with `fs`; returns the path. `plot.save(svg, path)` is deprecated, removed in 0.32.0. |

Chart data is `list of float` (use `plot.floats` or float literals). Each render
returns a complete SVG document. These throw a catchable `Error{kind: "plot"}`:

- empty or mismatched input, a ragged `bars` series, `histogram` `bins` outside 1
  to 10000;
- a non-positive value or reference line on a log axis, a value over 1e300 in
  magnitude, values so close together for their size that floats cannot tell the
  ticks apart (`1e16` and `1e16 + 4`);
- an unknown `mark` / `shape` (in `chart`), a `yErr` of another length than `ys` or
  with a negative error;
- an unknown `legendPos` / `barMode`, an empty `background`, a `width` / `height` or
  `fontSize` below 1, a negative margin, margins that leave no plot area;
- `xLog`, `yLog` or `xDate` in `bar`, `bars` or `histogram`;
- a ref line's `axis` other than `"x"` / `"y"`, an empty ref line `color`, a ref
  line with axis `"x"` in `bar` / `bars`.

A refused `gantt` schedule throws `Error{kind: "value"}` (see
[`gantt`](#gantt)). Jennifer values have no methods, so saving is `plot.writeFile(path, $svg)`, not `$svg.save(path)`.

The output is safe to build from untrusted data: text is XML-escaped, and every
caller-supplied attribute value (`color` / `background` / `fontFamily`, series and
ref-line colours) is attribute-escaped, so a hostile string cannot break out and
inject markup. A string holding a character XML 1.0 forbids even escaped (a C0
control other than TAB, LF and CR, U+FFFE, U+FFFF) throws `Error{kind: "plot"}` instead of producing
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
| `yErr` | `list of float` | `[]` | symmetric error bars, one error of 0 or more per value (drawn on a linear y axis only; `[]` = none) |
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
| `background` | `"#ffffff"` | the canvas background; `""` is refused |
| `fontFamily`, `fontSize` | `"sans-serif"`, `11` | CSS font family; base tick-label size (title and captions scale off it; below 1 is refused) |
| `grid` | `true` | gridlines (`false` = short tick marks) |
| `legend`, `legendPos` | `true`, `"top-right"` | legend on/off; `"top-right"` / `"top-left"` / `"bottom-right"` / `"bottom-left"` (`""` is refused) |
| `xLog`, `yLog` | `false` | log10 scale, decade ticks (every second, third, ... one above 12 decades), positive values only; `chart`, `line` and `scatter` only |
| `xDate`, `dateFormat` | `false`, `""` | x values are Unix seconds, labelled as dates (UTC) with calendar-boundary ticks: whole seconds to days, Mondays, the starts of months, quarters, years up to centuries (`chart`, `line` and `scatter` only; an x value outside the years 1678 to 2262 throws `"plot"`); strftime pattern (`""` = chosen by tick spacing; one `time.format` refuses throws `"plot"`) |
| `marginLeft`, `marginRight`, `marginTop`, `marginBottom` | `55`, `18`, `38`, `46` | margins in px |
| `barMode` | `"grouped"` | `"grouped"` or `"stacked"` (`""` is refused) for a multi-series `bars`; negative values diverge below a zero baseline |
| `barLabels` | `false` | draw each grouped bar's value |
| `hover` | `true` | attach a `<title>` to every mark for native browser hover text |
| `refLines` | `[]` | a `list of RefLine` from `hline` / `vline`; the axis widens to each |

| `RefLine` field | Default | |
| --------------- | ------- | - |
| `axis` | none | `"y"` (from `hline`) or `"x"` (from `vline`); anything else, `""` too, is refused |
| `value` | `0.0` | the data value the line sits at |
| `label` | `""` | a caption (`""` = none) |
| `color` | `"#cc0000"` | the line colour; `""` is refused |
| `dash` | `false` | dashed; `true` from both constructors |

## `gantt`

`plot.gantt(tasks as list of Task, opts? as Options) as string` draws one row
per task, in the order given, along a date axis chosen as for `xDate`
(`opts.dateFormat` applies). Each run of rows with the same `section` is a
band, every other one shaded, with the section's name in a column on the
left; each section takes the next palette colour. A task is a bar from
`start` to `end`, its `done` part opaque over a lighter whole, or, with
`milestone`, a diamond at `start`. Each `after` link is an arrow from the end
of the task it names to the start of the task that waits. The links move no
dates: a task that starts before the one it waits for ends is drawn where its
dates say.

```jennifer
use convert;
import "plot.j" as plot;

def const T0 as float init 1799020800.0; # 2027-01-04 00:00 UTC

func day(n as int) as float {
    return T0 + convert.toFloat($n) * 86400.0;
}

def tasks as list of plot.Task init [
    plot.Task{id: "spec", section: "Design", start: day(0), end: day(4), done: 1.0},
    plot.Task{id: "code", section: "Code", start: day(4), end: day(16), done: 0.3, after: ["spec"]},
    plot.Task{id: "docs", section: "Code", start: day(10), end: day(18), after: ["spec"]},
    plot.Task{id: "rc", section: "Ship", start: day(21), milestone: true, after: ["code", "docs"]}
];
def opts as plot.Options init plot.Options{title: "0.31.0"};
$opts.refLines = [plot.vline(day(8), "today")];
plot.writeFile("plan.svg", plot.gantt($tasks, $opts));
```

| `Task` field | Type | Default | |
| ------------ | ---- | ------- | - |
| `id` | `string` | `""` | the task's identifier; `""` or a repeat is refused |
| `name` | `string` | `""` | the label drawn by the bar (`""` = the id) |
| `section` | `string` | `""` | the group named in the left column (`""` = none) |
| `start`, `end` | `float` | `0.0` | Unix seconds, as an `xDate` chart takes x; an `end` before `start`, or a date outside the years 1678 to 2262, is refused |
| `done` | `float` | `0.0` | the part finished, 0.0 to 1.0; outside it is refused |
| `milestone` | `bool` | `false` | a diamond at `start`; `end` is ignored |
| `after` | `list of string` | `[]` | the ids of the tasks it waits for; an id naming no task, or a cycle of links, is refused |
| `color` | `string` | `""` | the bar colour (`""` = the section's palette colour) |

| Option | In a `gantt` |
| ------ | ------------ |
| `height` | left at `400` (the default), it follows the rows: `marginTop + rows * (fontSize + 13) + marginBottom`; any other value is kept and the rows share it |
| `marginLeft` | left at `55` (the default), it widens to the longest section name, up to a third of `width` |
| `refLines` | `vline(date, label)` marks a date (today, a deadline) and widens the axis to it; an `hline` (axis `"y"`) is refused (`"plot"`) |
| `hover` | each task's tooltip holds its label, dates and progress (`"code: 2027-01-08 to 2027-01-20, 30% done"`); the dates use `dateFormat`, else the day, with the time when any date is not at midnight UTC |
| `dateFormat` | the axis and tooltip date pattern (`""` = chosen by tick spacing) |
| `color`, `xLog`, `yLog`, `xDate`, `legend`, `legendPos`, `barMode`, `barLabels` | unused: any of them set to other than its default throws `"plot"` naming it (the rest apply as in the other charts) |

Each label goes right of its mark; the axis leaves room on the right, up to
half the span, so the last tasks' labels fit, and a label that still does not
fit goes left of its mark. The refusals of tasks above throw
`Error{kind: "value"}`; invalid options, an `hline`, and an unused option set
throw `"plot"` as for the other charts.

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
