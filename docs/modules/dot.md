# `dot` - Graphviz DOT graph description

Import with `import "dot.j" as dot;`. Builds a graph of nodes and edges with
attributes and renders it to `.dot` text for an external Graphviz tool to lay
out and draw. Pure Jennifer, so it runs on either binary. It emits the text
description only; graph **layout** is left to Graphviz. Every builder returns a fresh `Graph`; the graph you pass in is never
mutated.

```jennifer
use io;
import "dot.j" as dot;

def g as dot.Graph init dot.digraph("pipeline");
$g = dot.graphAttr($g, "rankdir", "LR");
$g = dot.nodeAttr($g, "shape", "box");
$g = dot.attributedNode($g, "lexer", {"label": "Lexer"});
$g = dot.attributedEdge($g, "lexer", "parser", {"label": "tokens"});
io.printf("%s", dot.render($g));
```

Pipe the rendered text to Graphviz to produce an image:

```sh
jennifer run graph.j | dot -Tsvg > graph.svg
```

Runnable: [`examples/modules/dot_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/dot_demo.j).

## Surface

| Call                                | Returns | Notes                                                                              |
| ----------------------------------- | ------- | ---------------------------------------------------------------------------------- |
| `dot.digraph(name)`                 | `Graph` | A new directed graph: renders `digraph`, edges `a -> b`.                           |
| `dot.graph(name)`                   | `Graph` | A new undirected graph: renders `graph`, edges `a -- b`.                           |
| `dot.node(g, id)`                   | `Graph` | Add a bare node (optional: an id first seen on an edge is created implicitly).     |
| `dot.attributedNode(g, id, attrs)`       | `Graph` | Add a node with a `map of string to string` of DOT attributes (`{"shape": "box"}`).|
| `dot.edge(g, src, dst)`             | `Graph` | Add a bare edge between two node ids.                                              |
| `dot.attributedEdge(g, src, dst, attrs)` | `Graph` | Add an edge with its own attributes (`{"label": "calls"}`).                        |
| `dot.graphAttr(g, key, value)`      | `Graph` | Set a graph-level attribute (`rankdir` = LR, a graph `label`, ...).               |
| `dot.nodeAttr(g, key, value)`       | `Graph` | Set a default node attribute, rendered once as `node [ ... ]`.                     |
| `dot.edgeAttr(g, key, value)`       | `Graph` | Set a default edge attribute, rendered once as `edge [ ... ]`.                     |
| `dot.render(g)`                     | `string`| Render the graph to DOT text (with a trailing newline).                           |

**Build a large graph inside a function.** There, `$g = dot.edge($g, ...)` on
a local updates the graph in place, so each call costs the same whatever the
graph's size. In top-level code (whose variables are globals), on a global, inside
a `try`, or into another variable, every builder call copies the whole graph, so
thousands of calls in a loop are quadratic (8000 top-level `dot.edge` calls take
about 18 s, the same loop in a function 0.1 s):

```jennifer
use io;
import "dot.j" as dot;

func chain(n as int) as dot.Graph {
    def g as dot.Graph init dot.digraph("big");
    $g = dot.attributedNode($g, "n0", {"shape": "box"});
    for (def i in 0..$n) {
        $g = dot.edge($g, "n{$i}", "n{$i + 1}");
    }
    return $g;
}

def big as dot.Graph init chain(2000);
def text as string init dot.render($big);
io.printf("%d edges, %d characters\n", len($big.edges), len($text));   # 2000 edges, 41823 characters
```

Appending to the fields directly (`$g.edges[] = dot.Edge{...};`) is in place at
top level too; `render` checks such fields.

Attribute maps keep insertion order, so the rendered attribute list is stable.
String values (labels, the graph name, attribute values) are DOT-escaped: a
backslash and a double-quote are backslash-escaped (so Graphviz's own `\N` /
`\l` label escapes cannot be written), and a newline or CR becomes the
two-character `\n` DOT escape. DOT has no escape for the other control
characters (a NUL ends a Graphviz string), so `render` throws
`Error{kind: "dot"}` for an id, graph name or value holding one; a tab is kept
as it is. Attribute names are written unquoted, so a name that is not a DOT
identifier (`[A-Za-z_][A-Za-z0-9_]*`) is an `Error{kind: "dot"}`, from the
setter, or from `render` for a map passed to `attributedNode` / `attributedEdge`.

## Types

| Struct | Fields |
| ------ | ------ |
| `Graph` | `directed as bool` (`digraph` vs `graph`), `name as string`, `nodes as list of Node`, `edges as list of Edge`, `graphAttrs` / `nodeAttrs` / `edgeAttrs as map of string to string` |
| `Node` | `id as string`, `attrs as map of string to string` |
| `Edge` | `from as string`, `to as string`, `attrs as map of string to string` |

The builders (`digraph` / `graph` / `node*` / `edge*` / `*Attr`) validate
attribute names as they go; fields filled directly are checked by `render`.

## Deprecated

Still working; `jennifer lint` reports a call (L301).

| Call | Use instead | Removed in |
| ---- | ----------- | ---------- |
| `dot.nodeWith(g, id, attrs)` | `dot.attributedNode` | 0.30.0 |
| `dot.edgeWith(g, src, dst, attrs)` | `dot.attributedEdge` | 0.30.0 |

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Numbers and data: decimal, stats, linalg, ml, plot and dot](https://academy.jennifer-lang.dev/talks/mplx/numbers/) | a Graphviz graph built from data |

## API reference

Every exported function, struct and constant of `dot`, with its signature, generated
from the module's doc comments: [the `dot` API reference](../api/dot.md).
