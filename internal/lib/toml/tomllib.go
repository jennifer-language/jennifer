// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package tomllib implements the `toml` system library: RFC-conformant TOML
// 1.0.0 decode / encode onto the same opaque, library-owned Value that `json`
// uses. `toml.decode(text)` returns a `toml.Value` (a KindObject holding the
// shared compact document tree, internal/lib/doctree); the read accessors
// (`typeOf` / `get` / `has` / `keys` / `length` / `as*`, addressed by JSON
// Pointer) and the non-mutating write surface (`map` / `list` / `set` /
// `insert` / `append` / `remove` / `move`) are doctree's, the same as `json`'s
// and `yaml`'s, so the libraries read the same. The one thing TOML has that
// JSON does not - the four date-time forms - is a datetime node, surfaced
// through `toml.asDatetime` (the offset form, as a `time.Time`) and
// `toml.asLocal` (the three local forms, as a `toml.Local`).
package tomllib

import (
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`toml.decode`, `toml.get`, ...).
const LibraryName = "toml"

// lib is the toml library's handle on the shared surface: TOML has no null,
// a stored time.Time becomes an offset date-time, and typeOf names the local
// forms.
var lib = &doctree.Lib{Name: LibraryName, Display: display, TimeNode: timeNode, AsTime: asTime, DatetimeType: datetimeType}

// datetimeType names a datetime node's form for typeOf: "datetime" for an
// offset date-time (what asDatetime reads), else TOML 1.0's name of the local
// form.
func datetimeType(n node) string {
	if n.Form() == formOffsetDatetime {
		return "datetime"
	}
	return formName(n.Form())
}

// display renders a toml.Value inline (`{ a = 1 }`), for `%v` and the REPL.
func display(n node) (string, error) {
	var sb strings.Builder
	if err := encodeInline(&sb, n); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// timeNode stores a time.Time as an offset date-time.
func timeNode(v runtime.Value) (node, bool, error) {
	text, ok, err := doctree.TimeRFC3339(v)
	if !ok || err != nil {
		return node{}, ok, err
	}
	return doctree.Datetime(text, formOffsetDatetime), true, nil
}

// asTime reads an offset date-time as a Go time. A local form names no
// instant (it has no offset), so it is refused rather than read as UTC.
func asTime(n node) (stdtime.Time, error) {
	if n.Form() != formOffsetDatetime {
		return stdtime.Time{}, fmt.Errorf("node is a %s, which has no UTC offset; read it with toml.asLocal", formName(n.Form()))
	}
	return parseDatetimeText(n.Str(), n.Form())
}

// asLocalFn implements `toml.asLocal(v[, ptr]) -> toml.Local`: the fields of a
// local date-time, date or time; the parts the form lacks are 0.
func asLocalFn(args []runtime.Value) (runtime.Value, error) {
	const fn = "toml.asLocal"
	n, err := lib.NodeAt(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.Kind() != doctree.KindDatetime || n.Form() == formOffsetDatetime {
		hint := ""
		if n.Kind() == doctree.KindDatetime {
			hint = "; read it with toml.asDatetime"
		}
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not a local-datetime, local-date or local-time%s", fn, lib.NodeType(n), hint)
	}
	t, err := parseDatetimeText(n.Str(), n.Form())
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	var y, mo, d, h, mi, sec, ns int
	if n.Form() != formLocalTime {
		y, mo, d = t.Year(), int(t.Month()), t.Day()
	}
	if n.Form() != formLocalDate {
		h, mi, sec, ns = t.Hour(), t.Minute(), t.Second(), t.Nanosecond()
	}
	iv := func(v int) runtime.Value { return runtime.IntVal(int64(v)) }
	return runtime.NamespacedStructVal(LibraryName, "Local", []runtime.StructField{
		{Name: "year", Value: iv(y)}, {Name: "month", Value: iv(mo)}, {Name: "day", Value: iv(d)},
		{Name: "hour", Value: iv(h)}, {Name: "minute", Value: iv(mi)}, {Name: "second", Value: iv(sec)},
		{Name: "nanosecond", Value: iv(ns)},
	}), nil
}

func inf(neg bool) float64 {
	if neg {
		return math.Inf(-1)
	}
	return math.Inf(1)
}

func nan() float64 { return math.NaN() }

// Install registers the toml library on in.
func Install(in runtime.Registry) {
	// The toml.Value type, its accessors (with isDatetime / asDatetime) and
	// its write surface (internal/lib/doctree).
	lib.Install(in)

	intField := func(name string) types.Field {
		return types.Field{Name: name, Type: types.PrimitiveType(types.TypeInt)}
	}
	// A local date-time, date or time (no offset), as toml.asLocal reads it.
	in.RegisterNamespacedStruct(LibraryName, "Local", []types.Field{
		intField("year"), intField("month"), intField("day"),
		intField("hour"), intField("minute"), intField("second"), intField("nanosecond"),
	})
	in.RegisterNamespacedOwned(LibraryName, "asLocal", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return asLocalFn(args)
	})

	in.RegisterNamespaced(LibraryName, "decode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) == 2 {
			tree, err := decodeOptsFn("toml.decode", args)
			if err != nil {
				return runtime.Null(), err
			}
			return lib.Wrap(tree), nil
		}
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("toml.decode expects 1 or 2 arguments (text, toml.DecodeOptions?), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("toml.decode: argument must be string, got %s", args[0].Kind)
		}
		tree, err := decodeToml(args[0].Str())
		if err != nil {
			return runtime.Null(), err
		}
		return lib.Wrap(tree), nil
	})
	// Options of decode (and its deprecated alias decodeWith): caps, each at most toml.decode's and 0 for that default.
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decodeWith", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		tree, err := decodeWithFn(args)
		if err != nil {
			return runtime.Null(), err
		}
		return lib.Wrap(tree), nil
	})

	in.RegisterNamespaced(LibraryName, "encode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, false)
	})
	in.RegisterNamespaced(LibraryName, "encodePretty", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, true)
	})
}

// decodeWithFn implements `toml.decodeWith`, the deprecated alias of
// decode with options.
func decodeWithFn(args []runtime.Value) (node, error) {
	return decodeOptsFn("toml.decodeWith", args)
}

// decodeOptsFn implements `toml.decode(text, toml.DecodeOptions)` (fn names
// the call): decode under lower caps than toml.decode's.
func decodeOptsFn(fn string, args []runtime.Value) (node, error) {
	if len(args) != 2 {
		return node{}, fmt.Errorf("%s expects 2 arguments (string, toml.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return node{}, fmt.Errorf("%s: argument 1 must be string, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return node{}, err
	}
	return decodeTomlCaps(fn, args[0].Str(), caps)
}

// parseDatetimeText parses stored RFC 3339 text into a Go time.Time, choosing
// the layout by the recorded form. Zone-less forms parse as UTC: a local date
// is taken at midnight, a local time on the Unix epoch date.
func parseDatetimeText(text string, form uint8) (stdtime.Time, error) {
	// A leap second (second 60) is valid RFC 3339, which TOML follows, and Go's
	// layouts refuse it: parse it as second 59 and add the second, which
	// lands on the next minute as POSIX time counts it. RFC 3339 allows it only
	// at 23:59 UTC, so only an offset date-time can carry one: a local form has
	// no offset to check it against.
	start := 11 // after YYYY-MM-DD and the separator
	if form == formLocalTime {
		start = 0
	}
	if form != formLocalDate && len(text) >= start+8 && text[start+6:start+8] == "60" {
		if form != formOffsetDatetime {
			return stdtime.Time{}, fmt.Errorf("second 60 (a leap second) needs an offset, to be checked against 23:59 UTC")
		}
		t, err := parseDatetimeText(text[:start+6]+"59"+text[start+8:], form)
		if err != nil {
			return t, err
		}
		if u := t.UTC(); u.Hour() != 23 || u.Minute() != 59 {
			return stdtime.Time{}, fmt.Errorf("second 60 (a leap second) is valid only at 23:59 UTC")
		}
		return t.Add(stdtime.Second), nil
	}
	switch form {
	case formOffsetDatetime:
		return stdtime.Parse(stdtime.RFC3339Nano, text)
	case formLocalDatetime:
		return stdtime.Parse("2006-01-02T15:04:05.999999999", text)
	case formLocalDate:
		return stdtime.Parse("2006-01-02", text)
	case formLocalTime:
		t, err := stdtime.Parse("15:04:05.999999999", text)
		if err != nil {
			return stdtime.Time{}, err
		}
		// A time-only layout parses onto year 0, whose UnixNano overflows int64
		// (~-6.2e19). Anchor to the Unix epoch date so the clock is preserved
		// and the stored nanos are representable.
		return stdtime.Date(1970, 1, 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), stdtime.UTC), nil
	default:
		return stdtime.Time{}, fmt.Errorf("unknown datetime form %d", form)
	}
}

// ----- encode --------------------------------------------------------------

func encodeFn(args []runtime.Value, pretty bool) (runtime.Value, error) {
	verb := "toml.encode"
	if pretty {
		verb = "toml.encodePretty"
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (value), got %d", verb, len(args))
	}
	s, err := encodeToml(args[0], pretty)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", verb, err)
	}
	return runtime.StringVal(s), nil
}

// encodeToml renders a document: a toml.Value, or any value that converts to
// one (a map / struct; `bytes` as a base64 string, a time.Time as an offset
// date-time). The root must be a table; TOML has no top-level array or scalar
// form.
func encodeToml(v runtime.Value, pretty bool) (string, error) {
	// A toml.Value is written as it is: decode holds it to the depth cap below
	// its implicit root table, one level more than ToNode takes.
	root, ok := lib.AsNode(v)
	if !ok {
		var err error
		if root, err = lib.ToNode(v, false); err != nil {
			return "", err
		}
	}
	if root.Kind() != doctree.KindMap {
		return "", fmt.Errorf("a TOML document root must be a table, got %s", root.TypeName())
	}
	var sb strings.Builder
	if err := emitTable(&sb, root, nil, pretty); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// maxEncodeBytes caps the text one encode may build: every [header] repeats its
// whole path, so a small document with a long key can ask for gigabytes. A
// variable so a test can lower it.
var maxEncodeBytes = limits.MaxStringBytes

// checkSize refuses text over maxEncodeBytes; asked per element written.
func checkSize(sb *strings.Builder) error {
	if sb.Len() > maxEncodeBytes {
		return limits.Capf("encoded text exceeds the %d-byte limit", maxEncodeBytes)
	}
	return nil
}

// isArrayOfTables reports whether n is a non-empty list whose every element is
// a table (so it renders as [[header]] sections rather than an inline array).
func isArrayOfTables(n node) bool {
	if n.Kind() != doctree.KindList || n.Len() == 0 {
		return false
	}
	for _, e := range n.Elems() {
		if e.Kind() != doctree.KindMap {
			return false
		}
	}
	return true
}

// emitTable writes a table's contents: leaf keys first (so they attach to this
// table, not a following header), then sub-tables as [header] sections, then
// arrays of tables as [[header]] sections.
func emitTable(sb *strings.Builder, t node, path []string, pretty bool) error {
	if err := checkSize(sb); err != nil {
		return err
	}
	for i, v := range t.Elems() {
		if v.Kind() == doctree.KindMap || isArrayOfTables(v) {
			continue // passes 2 and 3
		}
		sb.WriteString(renderKey(t.Key(i)))
		sb.WriteString(" = ")
		if err := encodeInline(sb, v); err != nil {
			return err
		}
		sb.WriteByte('\n')
	}
	for i, v := range t.Elems() {
		if v.Kind() != doctree.KindMap {
			continue
		}
		childPath := append(append([]string{}, path...), t.Key(i))
		if pretty && sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteByte('[')
		sb.WriteString(renderPath(childPath))
		sb.WriteString("]\n")
		if err := emitTable(sb, v, childPath, pretty); err != nil {
			return err
		}
	}
	for i, v := range t.Elems() {
		if !isArrayOfTables(v) {
			continue
		}
		childPath := append(append([]string{}, path...), t.Key(i))
		for _, elem := range v.Elems() {
			if pretty && sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString("[[")
			sb.WriteString(renderPath(childPath))
			sb.WriteString("]]\n")
			if err := emitTable(sb, elem, childPath, pretty); err != nil {
				return err
			}
		}
	}
	return nil
}

// encodeInline renders a node in inline form: a scalar literal, a datetime
// bare, an inline array, or an inline table.
func encodeInline(sb *strings.Builder, n node) error {
	if err := checkSize(sb); err != nil {
		return err
	}
	switch n.Kind() {
	case doctree.KindNull:
		return fmt.Errorf("TOML has no null type")
	case doctree.KindBool:
		if n.BoolVal() {
			sb.WriteString("true")
		} else {
			sb.WriteString("false")
		}
	case doctree.KindInt:
		sb.WriteString(strconv.FormatInt(n.IntVal(), 10))
	case doctree.KindBigInt:
		return fmt.Errorf("TOML integers are 64-bit; %s does not fit (encode it as a string)", doctree.ShortNumber(n.Str()))
	case doctree.KindFloat:
		sb.WriteString(formatTomlFloat(n.FloatVal()))
	case doctree.KindString:
		encodeBasicString(sb, n.Str())
	case doctree.KindBytes:
		encodeBasicString(sb, base64.StdEncoding.EncodeToString([]byte(n.Str())))
	case doctree.KindDatetime:
		sb.WriteString(n.Str())
	case doctree.KindMap:
		sb.WriteByte('{')
		for i, v := range n.Elems() {
			if i > 0 {
				sb.WriteString(", ")
			} else {
				sb.WriteByte(' ')
			}
			sb.WriteString(renderKey(n.Key(i)))
			sb.WriteString(" = ")
			if err := encodeInline(sb, v); err != nil {
				return err
			}
		}
		if n.Len() > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteByte('}')
	case doctree.KindList:
		sb.WriteByte('[')
		for i, e := range n.Elems() {
			if i > 0 {
				sb.WriteString(", ")
			}
			if err := encodeInline(sb, e); err != nil {
				return err
			}
		}
		sb.WriteByte(']')
	}
	return nil
}

// formatTomlFloat renders a float in TOML syntax: inf / -inf / nan spelled
// out, else doctree.FormatFloat (`1000000.0`, `1e-7`).
func formatTomlFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	return doctree.FormatFloat(f)
}

// renderKey emits a bare key when it is a legal bare key, else a quoted basic
// string.
func renderKey(k string) string {
	if k == "" {
		return "\"\""
	}
	for i := 0; i < len(k); i++ {
		if !isBareKeyChar(k[i]) {
			var sb strings.Builder
			encodeBasicString(&sb, k)
			return sb.String()
		}
	}
	return k
}

// renderPath joins dotted-header segments, quoting any that need it.
func renderPath(segs []string) string {
	parts := make([]string, len(segs))
	for i, s := range segs {
		parts[i] = renderKey(s)
	}
	return strings.Join(parts, ".")
}

// encodeBasicString writes s as a quoted, escaped TOML basic string.
func encodeBasicString(sb *strings.Builder, s string) {
	sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case '\b':
			sb.WriteString(`\b`)
		case '\f':
			sb.WriteString(`\f`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(sb, `\u%04x`, r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	sb.WriteByte('"')
}
