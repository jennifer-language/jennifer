#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A plugin host: load modules by a path built at run time (`plugin` library),
 * ask each what it exports, and call into it. The struct types the two sides
 * exchange live in contract.j, which the host and every plugin import. Runs on
 * both binaries.
 * Run: jennifer run examples/plugin/main.j
 * @module plugin_main
 */
use io;
use plugin;
use strings;
import "./contract.j";

def names as list of string init ["banner", "circle", "square", "missing"];
for (def name in $names) {
    def m as plugin.Module init plugin.Module{name: "", path: ""};
    try {
        $m = plugin.load("./plugins/" + $name + ".j");
    } catch (e) {
        if ($e.kind != "plugin") {
            throw $e;
        }
        io.printf("%s: not loaded\n", $name);
        continue;
    }
    def title as string init plugin.constant($m, "TITLE");
    io.printf("%s: exports %s\n", $title, strings.join(plugin.exports($m), ", "));
    if (not plugin.has($m, "measure")) {
        continue;
    }
    def measure as func(float) as contract.Report init plugin.function($m, "measure");
    def r as contract.Report init $measure(2.0);
    io.printf("%s: area(2) = %f|prec=2\n", $r.name, $r.area);
    try {
        plugin.call($m, "measure", -1.0);
    } catch (e) {
        def se as contract.ShapeError init $e;
        io.printf("%s: refused %f|prec=1: %s\n", $r.name, $se.size, $se.message);
    }
}
