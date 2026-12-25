# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# dot_test.j - white-box tests for dot.j. Run with:
#
#     jennifer test modules/dot_test.j
#
# The overlay splices dot.j in front of this file, so the tests reach its
# private helpers (esc, attrList) by bare identifier as well as its exports.
use testing;
use strings;

func testDigraphRendersDirected() {
    def g as Graph init digraph("deps");
    $g = edge($g, "parser", "lexer");
    def out as string init render($g);
    testing.assertTrue(strings.contains($out, 'digraph "deps" {'));
    testing.assertTrue(strings.contains($out, '"parser" -> "lexer";'));
    testing.assertTrue(strings.endsWith($out, '}' + "\n"));
}

func testGraphRendersUndirected() {
    def g as Graph init graph("net");
    $g = edge($g, "a", "b");
    def out as string init render($g);
    testing.assertTrue(strings.startsWith($out, 'graph "net" {'));
    testing.assertTrue(strings.contains($out, '"a" -- "b";'));
    testing.assertFalse(strings.contains($out, "->"));
}

func testNodeAndEdgeAttrs() {
    def g as Graph init digraph("g");
    $g = attributedNode($g, "p", {"label": "Parser", "shape": "box"});
    $g = attributedEdge($g, "p", "l", {"label": "calls"});
    def out as string init render($g);
    testing.assertTrue(strings.contains($out, '"p" [label="Parser", shape="box"];'));
    testing.assertTrue(strings.contains($out, '"p" -> "l" [label="calls"];'));
}

# nodeWith and edgeWith were removed in 0.30.0: calling one is an error.
func testWithFormsRemoved() {
    for (def name in ["nodeWith", "edgeWith"]) {
        def msg as string init "defined";
        try {
            testing.assertThrowsArgs($name, [], "dot");
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertContains($msg, "function \"{$name}\" is not defined");
    }
}

func testDefaultBlocks() {
    def g as Graph init digraph("g");
    $g = nodeAttr($g, "shape", "box");
    $g = edgeAttr($g, "color", "gray");
    $g = graphAttr($g, "rankdir", "LR");
    def out as string init render($g);
    testing.assertTrue(strings.contains($out, 'rankdir="LR";'));
    testing.assertTrue(strings.contains($out, 'node [shape="box"];'));
    testing.assertTrue(strings.contains($out, 'edge [color="gray"];'));
}

func testEscaping() {
    # A label carrying a quote, a backslash, and a newline must be escaped so the
    # DOT stays well-formed.
    testing.assertEqual(esc('say "hi"'), 'say \"hi\"');
    testing.assertEqual(esc("a\\b"), "a\\\\b");
    testing.assertEqual(esc("l1\nl2"), "l1\\nl2");
    def g as Graph init digraph("g");
    $g = attributedNode($g, "n", {"label": 'a "b"'});
    testing.assertTrue(strings.contains(render($g), 'label="a \"b\""'));
}

# DOT cannot carry a control character other than tab, LF and CR (a NUL ends a
# Graphviz string), so render throws rather than emit it.
func nulInLabel() {
    def g as Graph init digraph("g");
    $g = attributedNode($g, "c", {"label": "x\u0000y"});
    return render($g);
}
func escInNodeId() {
    return render(edge(digraph("g"), "a\u001Bb", "c"));
}
func testControlCharactersThrow() {
    testing.assertThrows("nulInLabel", "dot");
    testing.assertThrows("escInNodeId", "dot");
    testing.assertEqual(esc("a\tb"), "a\tb");
}

func testAttrListOrderPreserved() {
    def m as map of string to string init {"first": "1", "second": "2", "third": "3"};
    testing.assertEqual(attrList($m), 'first="1", second="2", third="3"');
}

func testValueSemanticsNoMutation() {
    # Building on a graph must not change the original (value semantics).
    def base as Graph init digraph("g");
    def more as Graph init edge($base, "a", "b");
    testing.assertEqual(len($base.edges), 0);
    testing.assertEqual(len($more.edges), 1);
}

func testImplicitNodesFromEdgesOnly() {
    # Edges alone are enough; no explicit node block is required.
    def g as Graph init digraph("g");
    $g = edge($g, "x", "y");
    def out as string init render($g);
    testing.assertEqual(len($g.nodes), 0);
    testing.assertTrue(strings.contains($out, '"x" -> "y";'));
}

# An attribute name is written unquoted, so one that is not a DOT identifier is
# refused rather than injected into the graph.
func badNodeKey() {
    return render(attributedNode(digraph("g"), "a", {"label=\"x\"]; \"evil\" -> \"b": "v"}));
}
func badGraphKey() {
    return graphAttr(digraph("g"), "rank dir", "LR");
}
func testAttributeNamesValidated() {
    testing.assertThrows("badNodeKey", "dot");
    testing.assertThrows("badGraphKey", "dot");
    testing.assertContains(render(graphAttr(digraph("g"), "rankdir", "LR")), "rankdir=\"LR\";");
    # A CR in a value becomes the \n escape, like a newline.
    testing.assertContains(
        render(attributedNode(digraph("g"), "a", {"label": "x\r\ny"})),
        "label=\"x\\ny\"");
}

func keywordGraphKey() {
    return graphAttr(digraph("g"), "node", "x");
}
func keywordAnyCase() {
    return render(attributedNode(digraph("g"), "a", {"SubGraph": "x"}));
}
func testAttributeNameKeywordRefused() {
    testing.assertThrows("keywordGraphKey", "dot");
    testing.assertThrows("keywordAnyCase", "dot");
    testing.assertContains(render(graphAttr(digraph("g"), "nodesep", "1")), "nodesep=\"1\";");
}
