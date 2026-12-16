// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package protobuflib

import (
	"bytes"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	encodinglib "jennifer-lang.dev/jennifer/internal/lib/encoding"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func runProg(t *testing.T, src string) string {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	encodinglib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v\noutput so far:\n%s", err, buf.String())
	}
	return buf.String()
}

const prelude = `
use io;
use encoding;
use protobuf;
func hex(b as bytes) as string { return encoding.toText("hex", $b); }
func unhex(s as string) as bytes { return encoding.fromText("hex", $s); }
`

// TestReadersAndMakers: every maker writes the protoc golden, and the typed
// reader reads it back.
func TestReadersAndMakers(t *testing.T) {
	out := runProg(t, prelude+`
io.printf("%s\n", hex(protobuf.encode([protobuf.varintField(1, 150)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.varintField(1, -1)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.sintField(6, -9223372036854775807 - 1)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.fixed32Field(12, -2), protobuf.fixed64Field(13, -3)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.floatField(8, 1.5), protobuf.doubleField(9, -2.25)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.boolField(7, true), protobuf.stringField(14, "héllo")])));
io.printf("%s\n", hex(protobuf.encode([protobuf.messageField(16, [protobuf.stringField(1, "x"), protobuf.varintField(2, 7)])])));
io.printf("%s\n", hex(protobuf.encode([protobuf.packedField("int32", 17, [3, 270, 86942, -1])])));
io.printf("%s\n", hex(protobuf.encode([protobuf.packedField("sint64", 19, [-1, 1, -64])])));
io.printf("%s\n", hex(protobuf.encode([protobuf.packedField("double", 20, [1.0, -0.5])])));
io.printf("%s\n", hex(protobuf.encode([protobuf.packedField("bool", 22, [true, false, true])])));

def fs as list of protobuf.Field init protobuf.decode(unhex("28ffffffff0f" + "3801" + "450000c03f" + "4900000000000002c0" + "65feffffff" + "69fdffffffffffffff" + "720668c3a96c6c6f" + "20ffffffffffffffff7f"));
io.printf("%d %t %v %v %d %d %s %d\n",
    protobuf.asSint($fs[0]), protobuf.asBool($fs[1]), protobuf.asFloat($fs[2]), protobuf.asDouble($fs[3]),
    protobuf.asSint($fs[4]), protobuf.asSint($fs[5]), protobuf.asString($fs[6]), protobuf.asUint64($fs[7]));
io.printf("%s %d %d\n", $fs[0].wire, $fs[0].number, $fs[0].value);

def p as protobuf.Field init protobuf.first(protobuf.decode(unhex("8a0110038e029ea705ffffffffffffffffff01")), 17);
io.printf("%v\n", protobuf.asPacked("int32", $p));
io.printf("%v\n", protobuf.asPacked("int32", protobuf.varintField(18, 5)));
io.printf("%v\n", protobuf.asPacked("bool", protobuf.decode(unhex("b20103010001"))[0]));
io.printf("%v\n", protobuf.asPacked("fixed32", protobuf.decode(unhex("aa010801000000ffffffff"))[0]));

def inner as list of protobuf.Field init protobuf.decode(protobuf.first(protobuf.decode(unhex("8201050a01781007")), 16).data);
io.printf("%s %d\n", protobuf.asString($inner[0]), $inner[1].value);

def rep as list of protobuf.Field init protobuf.find(protobuf.decode(unhex("900101" + "089601" + "900102")), 18);
io.printf("%d %d %d\n", len($rep), $rep[0].value, $rep[1].value);
io.printf("%t\n", protobuf.decode(protobuf.encode($fs)) == $fs);
`)
	want := strings.Join([]string{
		"089601",
		"08ffffffffffffffffff01",
		"30ffffffffffffffffff01",
		"65feffffff69fdffffffffffffff",
		"450000c03f4900000000000002c0",
		"3801720668c3a96c6c6f",
		"8201050a01781007",
		"8a0110038e029ea705ffffffffffffffffff01",
		"9a010301027f",
		"a20110000000000000f03f000000000000e0bf",
		"b20103010001",
		"-2147483648 true 1.5 -2.25 -2 -3 héllo 9223372036854775807",
		"varint 5 4294967295",
		"[3, 270, 86942, -1]",
		"[5]",
		"[true, false, true]",
		"[1, 4294967295]",
		"x 7",
		"2 1 2",
		"true",
	}, "\n") + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestVarintAndDelimited: the framing helpers.
func TestVarintAndDelimited(t *testing.T) {
	out := runProg(t, prelude+`
io.printf("%s %s %s\n", hex(protobuf.varintBytes(0)), hex(protobuf.varintBytes(300)), hex(protobuf.varintBytes(-1)));
def r as protobuf.VarintRead init protobuf.readVarint(unhex("00ac02"), 1);
io.printf("%d %d\n", $r.value, $r.next);
def stream as bytes init unhex(hex(protobuf.delimited(unhex("0801"))) + hex(protobuf.delimited(unhex(""))));
io.printf("%s\n", hex($stream));
def d as protobuf.DelimitedRead init protobuf.readDelimited($stream, 0);
io.printf("%s %d\n", hex($d.data), $d.next);
$d = protobuf.readDelimited($stream, $d.next);
io.printf("[%s] %d\n", hex($d.data), $d.next);
`)
	want := "00 ac02 ffffffffffffffffff01\n300 3\n02080100\n0801 3\n[] 4\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestErrorsAreProtobufError: malformed data throws a protobuf.ProtobufError
// of kind "protobuf" with the failing field's offset; misuse is "runtime".
func TestErrorsAreProtobufError(t *testing.T) {
	out := runProg(t, prelude+`
func try1(label as string, data as bytes) {
    try {
        protobuf.decode($data);
        io.printf("%s: ok\n", $label);
    } catch (e) {
        def pe as protobuf.ProtobufError init $e;
        io.printf("%s: %s %d %s\n", $label, $pe.kind, $pe.offset, $pe.message);
    }
}
try1("group", unhex("0896010b"));
try1("zero", unhex("0001"));
try1("past", unhex("0a05ab"));
try1("overlong", unhex("08ffffffffffffffffff8001"));
try {
    protobuf.asString(protobuf.bytesField(1, unhex("ff")));
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("utf8: %s %d %s\n", $pe.kind, $pe.offset, $pe.message);
}
try {
    protobuf.asUint64(protobuf.varintField(1, -1));
} catch (e) {
    io.printf("uint64: %s %s\n", $e.kind, $e.message);
}
try {
    protobuf.asBool(protobuf.varintField(1, 2));
} catch (e) {
    io.printf("bool: %s\n", $e.kind);
}
try {
    protobuf.asFloat(protobuf.varintField(1, 2));
} catch (e) {
    io.printf("wire: %s %s\n", $e.kind, $e.message);
}
try {
    protobuf.first([protobuf.varintField(1, 2)], 2);
} catch (e) {
    io.printf("first: %s %s\n", $e.kind, $e.message);
}
try {
    protobuf.asPacked("float", protobuf.bytesField(1, unhex("0000c0")));
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("packed: %s %d %s\n", $pe.kind, $pe.offset, $pe.message);
}
try {
    protobuf.asPacked("int32", protobuf.bytesField(1, unhex("8080808010")));
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("int32: %s %d %s\n", $pe.kind, $pe.offset, $pe.message);
}
try {
    protobuf.asPacked("uint64", protobuf.bytesField(1, unhex("ffffffffffffffffff01")));
} catch (e) {
    io.printf("uint64: %s\n", $e.kind);
}
try {
    protobuf.readVarint(unhex("0196"), 1);
} catch (e) {
    def pe as protobuf.ProtobufError init $e;
    io.printf("readVarint: %s %d\n", $pe.kind, $pe.offset);
}
try {
    protobuf.varintField(0, 1);
} catch (e) {
    io.printf("misuse: %s %s\n", $e.kind, $e.message);
}
try {
    protobuf.encode([protobuf.Field{number: 1, wire: "group", value: 0, data: unhex("")}]);
} catch (e) {
    io.printf("misuse: %s %s\n", $e.kind, $e.message);
}
try {
    protobuf.packedField("uint32", 1, [-1]);
} catch (e) {
    io.printf("misuse: %s %s\n", $e.kind, $e.message);
}
`)
	want := strings.Join([]string{
		"group: protobuf 3 protobuf.decode: field 1 at offset 3 uses the group wire type 3 (deprecated proto2 groups are not supported)",
		"zero: protobuf 0 protobuf.decode: field number 0 at offset 0",
		"past: protobuf 0 protobuf.decode: field 1 at offset 0: length 5 is past the end of the input (1 bytes left)",
		"overlong: protobuf 0 protobuf.decode: field 1 at offset 0: varint at offset 1 is longer than 10 bytes",
		"utf8: protobuf -1 protobuf.asString: field 1 is not valid UTF-8",
		"uint64: runtime protobuf.asUint64: field 1: 18446744073709551615 is above the int range",
		"bool: protobuf",
		`wire: runtime protobuf.asFloat: field 1 is "varint", not "fixed32"`,
		"first: runtime protobuf.first: no field 2",
		"packed: protobuf 0 protobuf.asPacked: field 1 (float): 3 bytes is not a whole number of 4-byte values",
		"int32: protobuf 0 protobuf.asPacked: field 1 (int32): value at offset 0: 4294967296 is outside the int32 range",
		"uint64: runtime",
		"readVarint: protobuf 1",
		"misuse: runtime protobuf.varintField: field number 0 is outside [1, 536870911]",
		`misuse: runtime element 0: protobuf.encode: field 1: unknown wire "group"; known: "varint", "fixed64", "bytes", "fixed32"`,
		"misuse: runtime protobuf.packedField: uint32 element 0: -1 is outside the uint32 range",
	}, "\n") + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestLimitKind: the field budget throws a plain Error of kind "limit".
func TestLimitKind(t *testing.T) {
	saved, savedPacked := maxFields, maxPackedValues
	maxFields, maxPackedValues = 2, 2
	defer func() { maxFields, maxPackedValues = saved, savedPacked }()
	out := runProg(t, prelude+`
try {
    protobuf.decode(unhex("080108020803"));
} catch (e) {
    def err as Error init $e;
    io.printf("%s %s\n", $err.kind, $err.message);
}
try {
    protobuf.asPacked("int32", protobuf.bytesField(1, unhex("010203")));
} catch (e) {
    io.printf("%s\n", $e.kind);
}
`)
	if out != "limit protobuf.decode: more than 2 fields (offset 4)\nlimit\n" {
		t.Errorf("got %q", out)
	}
}

// allocated is how many heap bytes fn allocates (the least of three runs, so
// a stray allocation elsewhere does not count).
func allocated(fn func()) uint64 {
	var best uint64
	for i := 0; i < 3; i++ {
		var a, b goruntime.MemStats
		goruntime.GC()
		goruntime.ReadMemStats(&a)
		fn()
		goruntime.ReadMemStats(&b)
		if n := b.TotalAlloc - a.TotalAlloc; i == 0 || n < best {
			best = n
		}
	}
	return best
}

// TestDecodeAllocatesOnce: decode builds the result list at its final size,
// with no intermediate field list grown by append. A Field is a 48-byte list
// element plus four 64-byte struct fields; growing lists cost hundreds of
// bytes more per field.
func TestDecodeAllocatesOnce(t *testing.T) {
	const n = 20000
	msg := runtime.BytesVal(bytes.Repeat([]byte{0x08, 0x01}, n))
	got := allocated(func() {
		if _, err := decodeFn(runtime.BuiltinCtx{}, []runtime.Value{msg}); err != nil {
			t.Fatal(err)
		}
	})
	if perField := got / n; perField > 320 {
		t.Errorf("decode allocates %d bytes per field, want at most 320", perField)
	}
}

// TestDecodeCapBeforeAllocating: an input over the field cap is refused by
// the counting pass, before any field is built.
func TestDecodeCapBeforeAllocating(t *testing.T) {
	saved := maxFields
	maxFields = 1000
	defer func() { maxFields = saved }()
	msg := runtime.BytesVal(bytes.Repeat([]byte{0x08, 0x01}, 1001))
	got := allocated(func() {
		if _, err := decodeFn(runtime.BuiltinCtx{}, []runtime.Value{msg}); err == nil {
			t.Fatal("1001 fields under a cap of 1000 decoded")
		}
	})
	if got > 8192 {
		t.Errorf("refusing 1001 fields allocated %d bytes, want at most 8192", got)
	}
}

// TestFieldCostsTwoNodes: a Field counts as two nodes of the decode node
// budget, so the default cap is half of it, and it still throws "limit".
func TestFieldCostsTwoNodes(t *testing.T) {
	want := limits.MaxDecodedNodes / 2
	msg := runtime.BytesVal(bytes.Repeat([]byte{0x08, 0x01}, want+1))
	_, err := decodeFn(runtime.BuiltinCtx{}, []runtime.Value{msg})
	if err == nil || !strings.Contains(err.Error(), "more than "+strconv.Itoa(want)+" fields (offset "+strconv.Itoa(2*want)+")") {
		t.Fatalf("%d fields: %v", want+1, err)
	}
	if kind := dataerr.KindOf(err); kind != "limit" {
		t.Errorf("kind %q, want limit", kind)
	}
}

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	msg := runtime.BytesVal(unhexMust("0a0361626308960112020102"))
	ownedtest.Check(t, "decode", ownedtest.Func(t, decodeFn, msg), msg)
	opts := runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxFields", Value: runtime.IntVal(0)}})
	ownedtest.Check(t, "decodeWith", ownedtest.Func(t, decodeWithFn, msg, opts), msg)
	fields := ownedtest.Call(t, decodeFn, msg)
	ownedtest.Check(t, "encode", ownedtest.Func(t, encodeFn, fields), fields)
	packed := fields.List()[2]
	ownedtest.Check(t, "asPacked", ownedtest.Func(t, asPackedFn, runtime.StringVal("int32"), packed), packed)
	n := runtime.IntVal(3)
	s := runtime.StringVal("hello")
	ownedtest.Check(t, "stringField", ownedtest.Func(t, stringFieldFn, n, s), s)
	b := runtime.BytesVal([]byte("abc"))
	ownedtest.Check(t, "bytesField", ownedtest.Func(t, bytesFieldFn, n, b), b)
	ownedtest.Check(t, "messageField", ownedtest.Func(t, messageFieldFn, n, fields), fields)
	ints := runtime.ListVal(intType, []runtime.Value{runtime.IntVal(1), runtime.IntVal(-2)})
	ownedtest.Check(t, "packedField", ownedtest.Func(t, packedFieldFn, runtime.StringVal("sint32"), n, ints), ints)
	ownedtest.Check(t, "varintBytes", ownedtest.Func(t, varintBytesFn, runtime.IntVal(300)))
	stream := runtime.BytesVal(unhexMust("03616263"))
	ownedtest.Check(t, "readDelimited", ownedtest.Func(t, readDelimitedFn, stream, runtime.IntVal(0)), stream)
	ownedtest.Check(t, "delimited", ownedtest.Func(t, delimitedFn, b), b)
}

// TestDecodeWith: decode's optional protobuf.DecodeOptions: maxFields lowers
// the field budget for one call ("limit" when reached); 0 keeps the default;
// a negative value or one above the default is misuse ("runtime"). The
// deprecated alias decodeWith does the same under its own name.
func TestDecodeWith(t *testing.T) {
	out := runProg(t, prelude+`
def msg as bytes init unhex("080108020803");
io.printf("%d\n", len(protobuf.decode($msg, protobuf.DecodeOptions{maxFields: 3})));
io.printf("%d\n", len(protobuf.decode($msg, protobuf.DecodeOptions{maxFields: 0})));
io.printf("%d\n", len(protobuf.decode($msg, protobuf.DecodeOptions{})));
io.printf("%d\n", len(protobuf.decodeWith($msg, protobuf.DecodeOptions{maxFields: 3})));
try {
    protobuf.decode($msg, protobuf.DecodeOptions{maxFields: 2});
} catch (e) {
    def err as Error init $e;
    io.printf("%s %s\n", $err.kind, $err.message);
}
for (def n in [-1, 2000000000]) {
    try {
        protobuf.decode($msg, protobuf.DecodeOptions{maxFields: $n});
    } catch (e) {
        def err as Error init $e;
        io.printf("%s %s\n", $err.kind, $err.message);
    }
}
`)
	max := strconv.Itoa(maxFields)
	want := "3\n3\n3\n3\n" +
		"limit protobuf.decode: more than 2 fields (offset 4)\n" +
		"runtime protobuf.decode: maxFields must be 0 (the default) to " + max + ", got -1\n" +
		"runtime protobuf.decode: maxFields must be 0 (the default) to " + max + ", got 2000000000\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestTextReaders: asText and asPackedText hold what asUint64 / asFloat /
// asDouble / asPacked refuse (a uint64 of 2^63 and up, NaN, the infinities),
// and give the shortest round-trip digits of a float32.
func TestTextReaders(t *testing.T) {
	out := runProg(t, prelude+`
# uint64 max (ten 0xff..0x01 varint) and 2^63 as fixed64; float32 0.1, NaN, -Inf; double +Inf, -0
def m as list of protobuf.Field init protobuf.decode(unhex(
    "08ffffffffffffffffff01" + "110000000000000080" + "1dcdcccc3d" + "250000c07f" + "2d000080ff" +
    "31000000000000f07f" + "390000000000000080"));
io.printf("%s\n", protobuf.asText("uint64", protobuf.first($m, 1)));
io.printf("%s\n", protobuf.asText("fixed64", protobuf.first($m, 2)));
io.printf("%s\n", protobuf.asText("float", protobuf.first($m, 3)));
io.printf("%s\n", protobuf.asText("float", protobuf.first($m, 4)));
io.printf("%s\n", protobuf.asText("float", protobuf.first($m, 5)));
io.printf("%s\n", protobuf.asText("double", protobuf.first($m, 6)));
io.printf("%s\n", protobuf.asText("double", protobuf.first($m, 7)));
io.printf("%s\n", protobuf.asText("sint64", protobuf.varintField(1, 3)));
io.printf("%s\n", protobuf.asText("bool", protobuf.boolField(1, true)));
io.printf("%s\n", protobuf.asText("sfixed32", protobuf.fixed32Field(1, -2)));
# packed: uint64 max and 1; double NaN and 2.5
def p as protobuf.Field init protobuf.bytesField(1, unhex("ffffffffffffffffff0101"));
io.printf("%v\n", protobuf.asPackedText("uint64", $p));
def d as protobuf.Field init protobuf.bytesField(2, unhex("010000000000f87f" + "0000000000000440"));
io.printf("%v\n", protobuf.asPackedText("double", $d));
`)
	want := `18446744073709551615
9223372036854775808
0.1
NaN
-Infinity
Infinity
-0
-2
true
-2
["18446744073709551615", "1"]
["NaN", "2.5"]
`
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestTextReaderErrors: malformed data stays "protobuf", a wrong wire type or
// kind stays "runtime".
func TestTextReaderErrors(t *testing.T) {
	out := runProg(t, prelude+`
func kindOf(step as int) as string {
    try {
        if ($step == 0) {
            protobuf.asText("int32", protobuf.varintField(1, 4294967296));
        } elseif ($step == 1) {
            protobuf.asText("double", protobuf.varintField(1, 1));
        } elseif ($step == 2) {
            protobuf.asText("uint128", protobuf.varintField(1, 1));
        } else {
            protobuf.asPackedText("fixed64", protobuf.bytesField(1, unhex("0102")));
        }
    } catch (e) {
        return $e.kind;
    }
    return "none";
}
for (def i in 0..4) {
    io.printf("%s\n", kindOf($i));
}
`)
	if want := "protobuf\nruntime\nruntime\nprotobuf\n"; out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestFloatMakerRoundsToMaxFloat32: 3.4028235e38 (FLT_MAX as protoc prints it)
// lies just above MaxFloat32 and rounds to it, as protoc writes it; only a
// value that rounds to infinity is refused.
func TestFloatMakerRoundsToMaxFloat32(t *testing.T) {
	out := runProg(t, prelude+`
io.printf("%s\n", hex(protobuf.encode([protobuf.floatField(1, 3.4028235e38)])));
io.printf("%s\n", hex(protobuf.encode([protobuf.packedField("float", 2, [-3.4028235e38])])));
io.printf("%s\n", protobuf.asText("float", protobuf.floatField(1, 3.4028235e38)));
`)
	if want := "0dffff7f7f\n1204ffff7fff\n3.4028235e+38\n"; out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	prog, err := parser.Parse(prelude + `protobuf.floatField(1, 3.5e38);`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	iolib.Install(in)
	encodinglib.Install(in)
	Install(in)
	if err := in.Run(prog); err == nil || !strings.Contains(err.Error(), "outside the float32 range") {
		t.Fatalf("3.5e38: got %v, want a float32 range error", err)
	}
}
