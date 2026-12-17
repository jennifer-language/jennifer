// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	goruntime "runtime"
	"testing"
)

// TestLibraryFieldDefaults: an options field of a built-in library whose zero
// used to stand for a value declares that value as its default (M32.12).
// `def x as T;` and a literal leaving the field out get it, the call with T{}
// behaves as the call without options, and an explicit zero is an invalid
// value (archive.Entry.mode: mode 0).
func TestLibraryFieldDefaults(t *testing.T) {
	cases := []struct {
		name      string
		linuxOnly bool
		body      string
		want      string
	}{
		{"heap", false, `
def o as heap.Options;
io.printf("%s %s\n", $o.order, heap.Options{}.order);
try { heap.new(id, heap.Options{order: ""}); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", $e.message); }`,
			"min min\nheap.new: order \"\" is not \"min\" or \"max\"\n"},
		{"decimal", false, `
def o as decimal.RoundOptions;
io.printf("%s %v %v\n", $o.mode, decimal.round("2.5", 0, decimal.RoundOptions{}), decimal.round("2.5", 0));
try { decimal.round("2.5", 0, decimal.RoundOptions{mode: ""}); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", $e.message); }`,
			"half-even 2 2\ndecimal.round: unknown rounding mode \"\"; known: \"half-even\", \"half-up\", \"half-down\", \"up\", \"down\", \"ceiling\", \"floor\"\n"},
		{"images", false, `
def m as images.Image init images.create(8, 6);
io.printf("%s %d\n", images.ResizeOptions{}.filter, images.width(images.resize($m, 4, 3, images.ResizeOptions{})));
try { images.resize($m, 4, 3, images.ResizeOptions{filter: ""}); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", $e.message); }`,
			"catmullrom 4\nimages.resize: unknown filter \"\"; known: \"nearest\", \"bilinear\", \"catmullrom\"\n"},
		{"ml", false, `
def x as list of list of float init [[1.0, 1.0], [1.0, 2.0], [8.0, 8.0], [8.0, 9.0]];
def y as list of int init [0, 0, 1, 1];
def o as ml.LogisticOptions;
io.printf("%v %d %d\n", $o.learningRate, $o.epochs, ml.ForestOptions{}.nTrees);
ml.logisticRegression($x, $y, ml.LogisticOptions{});
ml.randomForest($x, $y, ml.ForestOptions{});
try { ml.logisticRegression($x, $y, ml.LogisticOptions{learningRate: 0.0}); } catch (e) { io.printf("%s\n", $e.message); }
# epochs and nTrees are cost caps: 0 is the default.
ml.logisticRegression($x, $y, ml.LogisticOptions{epochs: 0});
ml.randomForest($x, $y, ml.ForestOptions{nTrees: 0});
io.printf("caps ok\n");`,
			"0.1 0 0\n" +
				"ml.logisticRegression: learningRate must be a positive finite number, got 0\n" +
				"caps ok\n"},
		{"fs", false, `
def w as fs.Watcher init fs.watch(".", fs.WatchOptions{});
fs.close($w);
io.printf("%d\n", fs.WatchOptions{}.intervalMs);
try { fs.watch(".", fs.WatchOptions{intervalMs: 0}); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", $e.message); }`,
			"300\nfs.watch: intervalMs must be >= 20, got 0\n"},
		{"serial", true, `
def o as serial.Options;
io.printf("%d %d %s %d %s\n", $o.baud, $o.dataBits, $o.parity, $o.stopBits, $o.flowControl);
for (def bad in [serial.Options{}, serial.Options{baud: 0}, serial.Options{dataBits: 0}, serial.Options{parity: ""}, serial.Options{stopBits: 0}, serial.Options{flowControl: ""}]) {
    try { serial.openWith("/no/such/tty", $bad); } catch (e) { io.printf("%s\n", $e.message); }
}`,
			"9600 8 none 1 none\n" +
				"serial.openWith: /no/such/tty: no such file or directory\n" +
				"serial.openWith: unsupported baud rate 0 (use a standard rate, e.g. 9600 / 19200 / 115200)\n" +
				"serial.openWith: data bits must be 5, 6, 7, or 8, got 0\n" +
				"serial.openWith: parity must be \"none\", \"even\", or \"odd\", got \"\"\n" +
				"serial.openWith: stop bits must be 1 or 2, got 0\n" +
				"serial.openWith: flowControl must be \"none\", \"rtscts\", or \"xonxoff\", got \"\"\n"},
		{"spi", true, `
io.printf("%d %d %d\n", spi.Options{}.mode, spi.Options{}.speedHz, spi.Options{}.bitsPerWord);
for (def o in [spi.Options{}, spi.Options{speedHz: 0}, spi.Options{bitsPerWord: 0}]) {
    try { spi.open("/no/such/spidev", $o); } catch (e) { io.printf("%s\n", $e.message); }
}`,
			"0 500000 8\n" +
				"spi.open: /no/such/spidev: no such file or directory\n" +
				"spi.open: speedHz must be in 1..4294967295, got 0\n" +
				"spi.open: bitsPerWord must be 1..32, got 0\n"},
		{"archive", false, `
def es as list of archive.Entry init [archive.Entry{name: "a", data: binary.make(1, 0)}, archive.Entry{name: "b", data: binary.make(1, 0), mode: 0}];
for (def format in ["tar", "zip"]) {
    for (def e in archive.unpack($format, archive.pack($format, $es))) {
        io.printf("%s %d ", $e.name, $e.mode);
    }
}
io.printf("\n");`,
			"a 420 b 0 a 420 b 0 \n"},
		{"os", false, `
def o as os.SpawnOptions;
io.printf("%s %s\n", $o.stdout, os.SpawnOptions{}.stderr);
for (def bad in [os.SpawnOptions{stdout: ""}, os.SpawnOptions{stderr: ""}]) {
    try { os.spawn(["true"], $bad); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", strings.split($e.message, ";")[0]); }
}`,
			"capture capture\nos.spawn: unknown stdout mode \"\"\nos.spawn: unknown stderr mode \"\"\n"},
		{"compress", false, `
def raw as bytes init binary.make(64, 7);
io.printf("%s %t %t\n", compress.PackOptions{}.level,
    compress.pack("gzip", $raw, compress.PackOptions{}) == compress.pack("gzip", $raw),
    compress.pack("lzw", $raw, compress.PackOptions{level: "default"}) == compress.pack("lzw", $raw));
for (def algo in ["gzip", "lzw"]) {
    try { compress.pack($algo, $raw, compress.PackOptions{level: ""}); io.printf("accepted\n"); } catch (e) { io.printf("%s\n", $e.message); }
}
try { compress.pack("lzw", $raw, compress.PackOptions{level: "best"}); } catch (e) { io.printf("%s\n", $e.message); }`,
			"default true true\n" +
				"compress.pack: unknown level \"\"; known: \"fast\", \"default\", \"best\"\n" +
				"compress.pack: unknown level \"\"; known: \"fast\", \"default\", \"best\"\n" +
				"compress.pack: lzw has only the level \"default\", got \"best\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.linuxOnly && goruntime.GOOS != "linux" {
				t.Skip("the device libraries run on Linux only")
			}
			src := `use io; use strings; use binary; use heap; use decimal; use images; use ml; use fs;
use serial; use spi; use archive; use os; use compress;
func id(x as int) as int {
    return $x;
}
` + c.body + "\n"
			out, err := runProgramOutput("defaults.j", src)
			if err != nil {
				t.Fatalf("run: %v\noutput: %s", err, out)
			}
			if out != c.want {
				t.Errorf("got\n%s\nwant\n%s", out, c.want)
			}
		})
	}
}
