// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// runProgram writes app.j (plus files) into a temp dir, runs it, and fails the
// test on a non-zero exit, showing stderr.
func runProgram(t *testing.T, files map[string]string) {
	t.Helper()
	dir := writeFiles(t, files)
	var code int
	stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
	if code != 0 {
		t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
	}
}

// TOML: path keys holding the old separator byte stay apart; a lone CR after a
// line-ending backslash is refused; a leap second is a valid date-time only at
// 23:59 UTC, with an offset.
func TestTomlKeysCRAndLeapSecond(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use toml;
use testing;
func dupTable() { toml.decode("[[a.b]]\n[\"a\\u0000b\".c]\n[[a.b]]\n[\"a\\u0000b\".c]\n[\"a\\u0000b\".c]\n"); }
func loneCR() { toml.decode("a = \"\"\"x\\  \r  \n  y\"\"\"\n"); }
toml.decode("[a.b]\n[\"a\\u0000b\"]\nx = 1\n");
testing.assertThrows("dupTable", "toml");
testing.assertThrows("loneCR", "toml");
def v as toml.Value init toml.decode("t = 2016-12-31T23:59:60Z\nu = 2017-01-01T00:59:60+01:00\n");
testing.assertTrue(toml.isDatetime(toml.get($v, "/t")));
testing.assertTrue(toml.isDatetime(toml.get($v, "/u")));
func midMinute() { toml.decode("t = 2024-03-05T12:00:60Z\n"); }
func localDT() { toml.decode("t = 2016-12-31T23:59:60\n"); }
func localT() { toml.decode("t = 23:59:60\n"); }
testing.assertThrows("midMinute", "toml");
testing.assertThrows("localDT", "toml");
testing.assertThrows("localT", "toml");
`})
}

// YAML: a key with a line break round-trips; a value deeper than decode reads
// is refused at encode; a time.Time offset past 24 hours has no RFC 3339 form.
func TestYamlKeysDepthAndOffsets(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use yaml;
use toml;
use time;
use testing;
def m as map of string to int init {"\n": 1, "\na": 2, "\t\n": 3};
def back as yaml.Value init yaml.decode(yaml.encodePretty($m));
testing.assertEqual(yaml.asInt(yaml.get($back, "/\n")), 1);
testing.assertEqual(yaml.asInt(yaml.get($back, "/\na")), 2);
testing.assertEqual(yaml.asInt(yaml.get($back, "/\t\n")), 3);
func deep() {
    def v as yaml.Value init yaml.list();
    for (def i in 0..200) { $v = yaml.append(yaml.list(), "", $v); }
    yaml.encode($v);
}
testing.assertThrows("deep", "limit");
def struct Row { t as time.Time };
func offsetYaml() { yaml.encode(Row{t: time.Time{nanos: 0, offset: 360000}}); }
func offsetToml() { toml.encode(Row{t: time.Time{nanos: 0, offset: 360000}}); }
testing.assertThrows("offsetYaml", "runtime");
testing.assertThrows("offsetToml", "runtime");
`})
}

// kv: a store file holding a key twice, non-canonical base64 or a signed
// expiry does not open.
func TestKvStoreFileStrict(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"dup":    "YQ== MQ== 0\nYQ== Mg== 0\n",
		"crlf":   "YQ==\r MQ== 0\n",
		"pad":    "YR== MQ== 0\n",
		"signed": "YQ== MQ== +0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	src := "use kv;\nuse testing;\n"
	for _, name := range []string{"dup", "crlf", "pad", "signed"} {
		src += "func open" + name + "() { kv.openFile(\"" + filepath.Join(dir, name) + "\"); }\n"
		src += "testing.assertThrows(\"open" + name + "\", \"kv\");\n"
	}
	runProgram(t, map[string]string{"app.j": src})
}

// archive: a member name that is not UTF-8 and a name given twice are refused
// in both formats, and pack refuses to write a name twice.
func TestArchiveNamesStrict(t *testing.T) {
	dir := t.TempDir()
	writeTar := func(name string, members ...string) {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, m := range members {
			_ = tw.WriteHeader(&tar.Header{Name: m, Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte("x"))
		}
		_ = tw.Close()
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeZip := func(name string, members ...string) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, m := range members {
			w, _ := zw.Create(m)
			_, _ = w.Write([]byte("x"))
		}
		_ = zw.Close()
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeTar("bad.tar", "a\xff.txt")
	writeTar("dup.tar", "a.txt", "./a.txt")
	writeZip("bad.zip", "a\xff.txt")
	writeZip("dup.zip", "a.txt", "a.txt")
	src := "use archive;\nuse fs;\nuse testing;\n"
	for _, f := range []string{"bad.tar", "dup.tar", "bad.zip", "dup.zip"} {
		format := filepath.Ext(f)[1:]
		fn := "unpack" + f[:len(f)-4] + format
		src += "func " + fn + "() { archive.unpack(\"" + format + "\", fs.readBytes(\"" + filepath.Join(dir, f) + "\")); }\n"
		src += "testing.assertThrows(\"" + fn + "\", \"archive\");\n"
	}
	src += `func packDup() {
    def e as archive.Entry init archive.Entry{name: "a.txt", data: fs.readBytes("` + filepath.Join(dir, "dup.tar") + `"), mode: 420, mtime: 0};
    archive.pack("zip", [$e, $e]);
}
testing.assertThrows("packDup", "runtime");
`
	runProgram(t, map[string]string{"app.j": src})
}

// ascii85: a group past 2^32-1 is refused instead of wrapping; valid groups,
// short final groups included, still decode.
func TestASCII85Overflow(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use encoding;
use testing;
func over() { encoding.fromText("ascii85", "s8W-\""); }
func uuuuu() { encoding.fromText("ascii85", "uuuuu"); }
func ctrlFirst() { encoding.fromText("ascii85", "\u0001uuuuu"); }
testing.assertThrows("over", "encoding");
testing.assertThrows("uuuuu", "encoding");
testing.assertThrows("ctrlFirst", "encoding");
testing.assertEqual(len(encoding.fromText("ascii85", "s8W-!")), 4);
for (def n in 1..9) {
    def b as bytes init encoding.fromText("hex", "ffffffffffffffff");
    def part as bytes init $b[0..$n];
    testing.assertEqual(encoding.fromText("ascii85", encoding.toText("ascii85", $part)), $part);
}
`})
}

// time: one offset range (whole minutes within 23:59) for zone, %z, literals
// and the encoders; fromIso takes only the documented shape; a long digit
// run in time.parse is an error instead of wrapping.
func TestTimeOffsetsAndParsing(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use time;
use testing;
func zoneSeconds() { time.zone(90, ""); }
func zoneWide() { time.zone(90000, ""); }
func percentZ() { time.parse("+2500", "%z"); }
func literalWide() { time.iso(time.Time{nanos: 0, offset: 360000}); }
func oneDigitHour() { time.fromIso("2024-01-01T1:02:03Z"); }
func commaFraction() { time.fromIso("2024-01-01T01:02:03,5Z"); }
func tenDigits() { time.fromIso("2024-01-01T01:02:03.1234567891Z"); }
func wrapYear() { time.parse("18446744073709553586", "%Y|pad=20"); }
testing.assertThrows("zoneSeconds", "runtime");
testing.assertThrows("zoneWide", "runtime");
testing.assertThrows("percentZ", "time");
testing.assertThrows("literalWide", "runtime");
testing.assertThrows("oneDigitHour", "time");
testing.assertThrows("commaFraction", "time");
testing.assertThrows("tenDigits", "time");
testing.assertThrows("wrapYear", "time");
def z as time.Zone init time.zone(86340, "");
testing.assertEqual(time.iso(time.inZone(time.fromUnix(0), $z)), "1970-01-01T23:59:00+23:59");
testing.assertEqual(time.unix(time.fromIso("2024-01-01T00:00:00.123456789+05:30")), 1704047400);
`})
}

// ml: class labels are integers; a fractional one is refused by the
// classifiers and confusionMatrix instead of being rounded into another class.
func TestMlLabelsIntegral(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use ml;
use testing;
func knn() { ml.kNN([[0.0], [1.0], [2.0]], [0.4, 0.6, 1.5], 1); }
func matrix() { ml.confusionMatrix([0.4, 0.6, 1.2], [0.0, 1.0, 1.0]); }
testing.assertThrows("knn", "runtime");
testing.assertThrows("matrix", "runtime");
def m as ml.Model init ml.kNN([[0.0], [1.0]], [0.0, 1.0], 1);
testing.assertEqual(len(ml.predict($m, [[0.1]])), 1);
def r as ml.Model init ml.kNNRegressor([[0.0], [1.0]], [0.5, 1.5], 1);
testing.assertEqual(len(ml.predict($r, [[0.1]])), 1);
`})
}

// crypto.jwkToPem reads members by their exact names, once each, and takes
// only an odd exponent of at least 3 and an odd modulus of 1024 bits or more.
func TestJwkToPemStrict(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use crypto;
use testing;
func upper() { crypto.jwkToPem('{"KTY":"RSA","N":"AQAB","E":"AQAB"}'); }
func tiny() { crypto.jwkToPem('{"kty":"RSA","n":"Aw","e":"BA"}'); }
func twice() { crypto.jwkToPem('{"kty":"RSA","kty":"EC","n":"Aw","e":"AQAB"}'); }
testing.assertThrows("upper", "crypto");
testing.assertThrows("tiny", "crypto");
testing.assertThrows("twice", "crypto");
`})
}

// Error messages quote a bounded amount of the input: an XML entity or name of
// a megabyte, and a decimal of a million digits, used to be quoted whole.
func TestErrorMessagesBounded(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use xml;
use decimal;
use strings;
use testing;
def long as string init strings.replicate("a", 1000000);
def m1 as string init "";
try { xml.decode("<r>&" + $long + ";</r>"); } catch (e) { $m1 = $e.message; }
def m2 as string init "";
try { xml.decode("<" + $long + "/>x"); } catch (e) { $m2 = $e.message; }
def m3 as string init "";
try { decimal.toInt(decimal.parse("1e999999")); } catch (e) { $m3 = $e.message; }
testing.assertTrue(len($m1) > 0 and len($m1) < 1000);
testing.assertTrue(len($m2) > 0 and len($m2) < 1000);
testing.assertTrue(len($m3) > 0 and len($m3) < 1000);
`})
}

// A long ml fit stops when its task is cancelled, with kind "cancelled".
func TestMlFitCancellable(t *testing.T) {
	runProgram(t, map[string]string{"app.j": `use ml;
use task;
use time;
use convert;
use channel;
use testing;
def x as list of list of float init [];
def y as list of float init [];
for (def i in 0..2000) { $x[] = [convert.toFloat($i % 7), convert.toFloat($i % 5)]; $y[] = convert.toFloat($i % 2); }
def started as channel of bool init channel.make(1);
def t as task of ml.Model init spawn { channel.send($started, true); return ml.logisticRegressionWith($x, $y, ml.LogisticOptions{learningRate: 0.01, epochs: 1000000}); };
channel.recv($started);
task.cancel($t);
def kind as string init "";
try { task.wait($t); } catch (e) { $kind = $e.kind; }
testing.assertEqual($kind, "cancelled");
`})
}
