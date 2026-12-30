// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"encoding/base64"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	decimallib "jennifer-lang.dev/jennifer/internal/lib/decimal"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// Lib is one document library (`json`, `toml`, `yaml`) over the shared tree:
// its name, and the few behaviours that differ between the formats. Install
// registers the opaque `NAME.Value` type and the accessor and write surface the
// three libraries share; the library registers its own decode / encode.
//
// A Lib is a package-level value of its library, with every field set in its
// composite literal (not in an init function: package-level variables, such as
// a test's Builtin bindings, are initialised before init runs).
type Lib struct {
	// Name is the namespace (`json`) - the prefix of every builtin and of
	// the `NAME.Value` type.
	Name string
	// HasNull registers `isNull` (a format with a null value: json, yaml).
	HasNull bool
	// Display renders a document for `%v`, the REPL echo and
	// convert.toString (normally the compact encoding).
	Display func(Node) (string, error)
	// TimeNode, when set, stores a `time.Time` struct as a datetime node
	// (toml, yaml); without it a time.Time is an ordinary struct, stored as a
	// map of its fields (json). It also enables `isDatetime` / `asDatetime`.
	TimeNode func(v runtime.Value) (Node, bool, error)
	// AsTime converts a datetime node to a Go time for `asDatetime`; an error
	// refuses the node (toml's local forms, which have no offset).
	AsTime func(n Node) (stdtime.Time, error)
	// DatetimeType, when set, names a datetime node's type for `typeOf` and
	// the accessors' messages (toml's "local-date", ...). The name
	// "datetime" is the form `asDatetime` reads; nil names every datetime node
	// "datetime".
	DatetimeType func(n Node) string
	// IntKeys enables integer map keys (cbor, msgpack): `keyKinds` and
	// `setIntKey` are registered, and a Jennifer map with int keys converts
	// to a map with integer keys.
	IntKeys bool
	// KeepBytes stores a `bytes` value written with set / insert / append /
	// list / map as a bytes node (a format with a binary type) instead of a
	// base64 string, and registers `asBytes`.
	KeepBytes bool
	// Throw, when set, rewrites an error a shared builtin returns before it is
	// raised: a library whose data errors are a struct (cbor.CborError) turns
	// its own kind into that struct.
	Throw func(ctx runtime.BuiltinCtx, err error) error
}

// nodeType is n's type name as `typeOf` reports it.
func (l *Lib) nodeType(n Node) string {
	if n.k == KindDatetime && l.DatetimeType != nil {
		return l.DatetimeType(n)
	}
	return n.TypeName()
}

// NodeAt unpacks a (NAME.Value[, pointer]) argument list and resolves the
// pointer, for a library's own accessor (toml.asLocal).
func (l *Lib) NodeAt(fnName string, args []runtime.Value) (Node, error) {
	return l.nodeAt(fnName, args)
}

// NodeType is n's type name as `typeOf` reports it.
func (l *Lib) NodeType(n Node) string { return l.nodeType(n) }

// payload is the native payload of a `NAME.Value` handle: one node, the root
// of a document or any sub-tree of one.
type payload struct {
	root Node
	lib  *Lib
}

// EqualNative implements runtime.NativeObject.
func (p *payload) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*payload)
	return ok && o.lib == p.lib && p.root.Equal(o.root)
}

// HashNative implements runtime.NativeHasher.
func (p *payload) HashNative(h *runtime.Hasher) { p.root.hashInto(h) }

// DisplayNative implements runtime.NativeObject.
func (p *payload) DisplayNative() string {
	if p.lib.Display != nil {
		if s, err := p.lib.Display(p.root); err == nil {
			return s
		}
	}
	return "<" + p.lib.Name + ".Value>"
}

// TypeName is the qualified name of the library's value type (`json.Value`).
func (l *Lib) TypeName() string { return l.Name + ".Value" }

// Wrap makes a `NAME.Value` handle over n.
func (l *Lib) Wrap(n Node) runtime.Value {
	return runtime.NativeObjectVal(l.Name, "Value", &payload{root: n, lib: l})
}

// Zero is the value of an uninitialised `def v as NAME.Value;`: null.
func (l *Lib) Zero() runtime.Value { return l.Wrap(Null()) }

// ValueType is the parser type of a `NAME.Value`, stamped on a returned
// `list of NAME.Value` so it binds to a declared one.
func (l *Lib) ValueType() types.Type {
	return types.Type{Kind: types.TypeStruct, StructNS: l.Name, StructName: "Value"}
}

// AsNode returns the node a `NAME.Value` handle holds. A handle with no native
// payload (an uninitialised value built outside the registered zero) reads as
// null, the same as the registered zero.
func (l *Lib) AsNode(v runtime.Value) (Node, bool) {
	if p, ok := v.AsNativeObject(l.Name, "Value"); ok {
		if dp, ok := p.(*payload); ok && dp.lib == l {
			return dp.root, true
		}
		return Node{}, false
	}
	if _, ok := v.AsObject(l.Name, "Value"); ok {
		return Null(), true
	}
	return Node{}, false
}

// Take unwraps a `NAME.Value` argument to its node, or reports a type error
// naming the builtin.
func (l *Lib) Take(fnName string, v runtime.Value) (Node, error) {
	n, ok := l.AsNode(v)
	if !ok {
		return Node{}, fmt.Errorf("%s: argument must be a %s, got %s", fnName, l.TypeName(), v.Kind)
	}
	return n, nil
}

// ToNode converts a Jennifer value into a node so it can be stored or encoded:
// scalars map across, a struct becomes a map (a time.Time becomes a datetime
// where the library has one), an enum its variant name or {Variant: {fields}}, `bytes` becomes a base64 string (or a bytes node
// with keepBytes, for an encoder that has a binary form), and the library's own
// Value contributes its node (shared, not copied - the tree is immutable).
// Any other kind, including another library's opaque value, is an error, as
// is a result nesting deeper than limits.MaxNestingDepth (the recursion is
// bounded before it can overflow the Go stack).
func (l *Lib) ToNode(v runtime.Value, keepBytes bool) (Node, error) {
	return l.toNode(v, keepBytes, 0)
}

// toNode is ToNode below depth enclosing containers.
func (l *Lib) toNode(v runtime.Value, keepBytes bool, depth int) (Node, error) {
	switch v.Kind {
	case runtime.KindNull:
		return Null(), nil
	case runtime.KindBool:
		return Bool(v.Bool()), nil
	case runtime.KindInt:
		return Int(v.Int()), nil
	case runtime.KindFloat:
		return Float(v.Float()), nil
	case runtime.KindString:
		return String(v.Str()), nil
	case runtime.KindObject:
		if n, ok := l.AsNode(v); ok {
			if n.ExceedsDepth(limits.MaxNestingDepth - depth) {
				return Node{}, errTooDeep()
			}
			return n, nil
		}
		return Node{}, fmt.Errorf("cannot convert an opaque %s.%s to a %s", v.StructNS(), v.StructName(), l.TypeName())
	case runtime.KindBytes:
		if keepBytes {
			return Bytes(v.Bytes()), nil
		}
		return String(base64.StdEncoding.EncodeToString(v.Bytes())), nil
	case runtime.KindList:
		if depth >= limits.MaxNestingDepth {
			return Node{}, errTooDeep()
		}
		out := make([]Node, len(v.List()))
		for i, e := range v.List() {
			n, err := l.toNode(e, keepBytes, depth+1)
			if err != nil {
				return Node{}, err
			}
			out[i] = n
		}
		return List(out), nil
	case runtime.KindMap:
		if depth >= limits.MaxNestingDepth {
			return Node{}, errTooDeep()
		}
		keys := make([]string, len(v.Map()))
		elems := make([]Node, len(v.Map()))
		var ikeys []bool
		for i, e := range v.Map() {
			switch {
			case e.Key.Kind == runtime.KindString:
				keys[i] = e.Key.Str()
			case e.Key.Kind == runtime.KindInt && l.IntKeys:
				if ikeys == nil {
					ikeys = make([]bool, len(v.Map()))
				}
				keys[i], ikeys[i] = strconv.FormatInt(e.Key.Int(), 10), true
			case l.IntKeys:
				return Node{}, fmt.Errorf("map key must be string or int, got %s", e.Key.Kind)
			default:
				return Node{}, fmt.Errorf("map key must be string, got %s", e.Key.Kind)
			}
			n, err := l.toNode(e.Value, keepBytes, depth+1)
			if err != nil {
				return Node{}, err
			}
			elems[i] = n
		}
		if ikeys != nil {
			seen := make(map[string]bool, len(keys))
			for _, k := range keys {
				if seen[k] {
					return Node{}, fmt.Errorf("map holds both the integer key %s and the string key %q", k, k)
				}
				seen[k] = true
			}
			return MapIntKeys(keys, ikeys, elems), nil
		}
		return Map(keys, elems), nil
	case runtime.KindStruct:
		if l.TimeNode != nil {
			if dt, ok, err := l.TimeNode(v); err != nil {
				return Node{}, err
			} else if ok {
				return dt, nil
			}
		}
		if depth >= limits.MaxNestingDepth {
			return Node{}, errTooDeep()
		}
		keys := make([]string, len(v.Fields()))
		elems := make([]Node, len(v.Fields()))
		for i, f := range v.Fields() {
			n, err := l.toNode(f.Value, keepBytes, depth+1)
			if err != nil {
				return Node{}, err
			}
			keys[i], elems[i] = f.Name, n
		}
		return Map(keys, elems), nil
	case runtime.KindEnum:
		// Externally tagged, as json.encode writes an enum: a payload-less
		// variant is its name, a payloaded one a single-key map
		// {Variant: {fields}}.
		if len(v.Fields()) == 0 {
			return String(v.Variant()), nil
		}
		if depth+1 >= limits.MaxNestingDepth {
			return Node{}, errTooDeep()
		}
		keys := make([]string, len(v.Fields()))
		elems := make([]Node, len(v.Fields()))
		for i, f := range v.Fields() {
			n, err := l.toNode(f.Value, keepBytes, depth+2)
			if err != nil {
				return Node{}, err
			}
			keys[i], elems[i] = f.Name, n
		}
		return Map([]string{v.Variant()}, []Node{Map(keys, elems)}), nil
	default:
		return Node{}, fmt.Errorf("cannot convert a %s value to a %s", v.Kind, l.TypeName())
	}
}

// errTooDeep is ToNode's nesting error (the same text as json.encode's).
func errTooDeep() error {
	return limits.Capf("value nests deeper than the %d-level limit", limits.MaxNestingDepth)
}

// TimeParts reads a `time.Time` struct's (nanos, offset), or reports that v is
// not one.
func TimeParts(v runtime.Value) (nanos, offset int64, ok bool) {
	if v.Kind != runtime.KindStruct || v.StructNS() != "time" || v.StructName() != "Time" {
		return 0, 0, false
	}
	for _, f := range v.Fields() {
		switch f.Name {
		case "nanos":
			nanos = f.Value.Int()
		case "offset":
			offset = f.Value.Int()
		}
	}
	return nanos, offset, true
}

// TimeRFC3339 renders a `time.Time` struct as RFC 3339 text in its own offset.
// ok is false for a value that is not a time.Time. An offset RFC 3339 cannot
// write (beyond 23:59, or not whole minutes) is an error: the text would be
// one the decoders refuse (`+100:00`), or name another instant.
func TimeRFC3339(v runtime.Value) (text string, ok bool, err error) {
	nanos, offset, ok := TimeParts(v)
	if !ok {
		return "", false, nil
	}
	if offset <= -86400 || offset >= 86400 || offset%60 != 0 {
		return "", true, fmt.Errorf("time.Time offset %d seconds has no RFC 3339 form (whole minutes within 24 hours)", offset)
	}
	loc := stdtime.FixedZone("", int(offset))
	return stdtime.Unix(0, nanos).In(loc).Format(stdtime.RFC3339Nano), true, nil
}

// Install registers the `NAME.Value` type (its zero value is null) and the
// shared surface: the read accessors `typeOf get has keys length asInt asFloat
// asString asBool` (plus `isNull`, and `isDatetime` / `asDatetime` where the
// library has them) and the write verbs `map list set insert append remove
// move`.
func (l *Lib) Install(in runtime.Registry) {
	// The displayer covers a handle with no native payload (a wrapped Value,
	// in practice only a null an older zero path builds); a native payload
	// displays through payload.DisplayNative.
	in.RegisterNamespacedObject(l.Name, "Value", func(inner runtime.Value) string {
		n, err := l.ToNode(inner, true)
		if err == nil {
			return (&payload{root: n, lib: l}).DisplayNative()
		}
		return "<" + l.TypeName() + ">"
	})
	in.SetNativeObjectZero(l.Name, "Value", &payload{root: Null(), lib: l})
	for _, b := range l.surface() {
		if ownedResults[b.name] {
			in.RegisterNamespacedOwned(l.Name, b.name, l.builtin(b.name, b.fn))
		} else {
			in.RegisterNamespaced(l.Name, b.name, l.builtin(b.name, b.fn))
		}
	}
}

// ownedResults names the shared builtins whose result is built per call from
// scalars and strings, sharing nothing with the document (M30.6): a binding
// site stores it without a copy. TestOwnedResults covers each.
var ownedResults = map[string]bool{
	"keys": true, "keyKinds": true, "asBytes": true, "asInts": true, "asFloats": true, "asStrings": true, "asDatetime": true,
}

// accessor is one shared builtin before it is bound to its qualified name.
type accessor struct {
	name string
	fn   func(fnName string, args []runtime.Value) (runtime.Value, error)
}

// surface lists the shared builtins this library registers.
func (l *Lib) surface() []accessor {
	out := []accessor{
		{"typeOf", l.typeOf}, {"get", l.get}, {"has", l.has}, {"keys", l.keys},
		{"length", l.length}, {"asInt", l.asInt}, {"asFloat", l.asFloat},
		{"asString", l.asString}, {"asBool", l.asBool}, {"asDecimal", l.asDecimal},
		{"asFloats", l.asFloats}, {"asInts", l.asInts}, {"asStrings", l.asStrings},
	}
	if l.HasNull {
		out = append(out, accessor{"isNull", l.isNull})
	}
	if l.TimeNode != nil {
		out = append(out, accessor{"isDatetime", l.isDatetime}, accessor{"asDatetime", l.asDatetime})
	}
	if l.KeepBytes {
		out = append(out, accessor{"asBytes", l.asBytes})
	}
	if l.IntKeys {
		out = append(out, accessor{"keyKinds", l.keyKinds}, accessor{"setIntKey", l.setIntKey})
	}
	return append(out,
		accessor{"list", l.list}, accessor{"map", l.mapFn}, accessor{"scalar", l.scalar}, accessor{"set", l.set},
		accessor{"insert", l.insert}, accessor{"append", l.appendFn},
		accessor{"remove", l.remove}, accessor{"move", l.move})
}

func (l *Lib) builtin(name string, fn func(string, []runtime.Value) (runtime.Value, error)) runtime.Builtin {
	fnName := l.Name + "." + name
	return func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		v, err := fn(fnName, args)
		if err != nil && l.Throw != nil {
			return v, l.Throw(ctx, err)
		}
		return v, err
	}
}

// Builtin returns one of the shared builtins by name, bound as Install
// registers it (nil for a name the library does not have) - for a library's
// own tests.
func (l *Lib) Builtin(name string) runtime.Builtin {
	for _, b := range l.surface() {
		if b.name == name {
			return l.builtin(b.name, b.fn)
		}
	}
	return nil
}

// ----- read accessors ------------------------------------------------------
//
// Every accessor is (node, pointer)-shaped: an optional trailing JSON Pointer
// string, relative to the passed node, addressing exactly one sub-node (""
// or omitted means the node itself). `get` returns a child handle (so a walk
// stays opaque); the `as*` extractors return the leaf as an ordinary value.

// nodeAt unpacks (NAME.Value[, pointer]) and resolves the pointer.
func (l *Lib) nodeAt(fnName string, args []runtime.Value) (Node, error) {
	if len(args) < 1 || len(args) > 2 {
		return Node{}, fmt.Errorf("%s expects 1 or 2 arguments (%s[, pointer]), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return Node{}, err
	}
	ptr := ""
	if len(args) == 2 {
		if args[1].Kind != runtime.KindString {
			return Node{}, fmt.Errorf("%s: pointer must be string, got %s", fnName, args[1].Kind)
		}
		ptr = args[1].Str()
	}
	return Resolve(fnName, n, ptr)
}

// typeOf names the addressed node's type, or "missing" when a well-formed
// pointer does not resolve (exactly when `has` is false), so one call both tests
// for a member and says which getter reads it. A malformed pointer is an error.
func (l *Lib) typeOf(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		n, err := l.nodeAt(fnName, args)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.StringVal(l.nodeType(n)), nil
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: pointer must be string, got %s", fnName, args[1].Kind)
	}
	tokens, err := ParsePointer(fnName, args[1].Str())
	if err != nil {
		return runtime.Null(), err
	}
	at, werr := Walk(fnName, n, tokens)
	if werr != nil {
		return runtime.StringVal("missing"), nil
	}
	return runtime.StringVal(l.nodeType(at)), nil
}

// get returns the addressed sub-node as a handle sharing the sub-tree.
func (l *Lib) get(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(n), nil
}

// has reports whether the pointer resolves. A malformed pointer is an error;
// a well-formed pointer that simply doesn't resolve is a plain false.
func (l *Lib) has(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (%s, pointer), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: pointer must be string, got %s", fnName, args[1].Kind)
	}
	tokens, err := ParsePointer(fnName, args[1].Str())
	if err != nil {
		return runtime.Null(), err
	}
	_, werr := Walk(fnName, n, tokens)
	return runtime.BoolVal(werr == nil), nil
}

// keys lists the addressed map's keys, in document order.
func (l *Lib) keys(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.k != KindMap {
		return runtime.Null(), fmt.Errorf("%s: expected a map, got a %s", fnName, l.nodeType(n))
	}
	out := make([]runtime.Value, n.Len())
	for i, k := range n.c.keys {
		out[i] = runtime.StringVal(strings.Clone(k)) // not a slice of the input
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// length is a list's element count or a map's member count.
func (l *Lib) length(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !n.IsContainer() {
		return runtime.Null(), fmt.Errorf("%s: expected a list or map, got a %s", fnName, l.nodeType(n))
	}
	return runtime.IntVal(int64(n.Len())), nil
}

// asInt is strict: a float node is not an int, and an integer outside int64
// (a document's, read from outside) is a data error naming asDecimal.
func (l *Lib) asInt(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.k == KindBigInt {
		return runtime.Null(), l.bigIntErr(fnName, "", n)
	}
	if n.k != KindInt {
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not an int", fnName, l.nodeType(n))
	}
	return n.ScalarValue(), nil
}

// bigIntErr is asInt's error for an integer outside int64; at is "" or
// "element N ".
func (l *Lib) bigIntErr(fnName, at string, n Node) error {
	return dataerr.New(l.Name, "%s: %sinteger %s does not fit int64; read it with %s.asDecimal", fnName, at, ShortNumber(n.str), l.Name)
}

// numberFloat is asFloat's reading of a number node: a float as it is (a
// non-finite one refused: it has no Jennifer value), an integer only when the
// float holds it exactly (above 2^53 most do not), else a data error naming
// asDecimal. ok is false for a node that is not a number.
func (l *Lib) numberFloat(fnName, at string, n Node) (float64, bool, error) {
	switch n.k {
	case KindFloat:
		f := n.FloatVal()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, true, dataerr.New(l.Name, "%s: %s a non-finite float (%v), which has no Jennifer value", fnName, strings.TrimSpace(at+"is"), f)
		}
		return f, true, nil
	case KindInt:
		i := n.IntVal()
		f := float64(i)
		if f != 0x1p63 && int64(f) == i {
			return f, true, nil
		}
		return 0, true, dataerr.New(l.Name, "%s: %sinteger %d has no exact float value; read it with %s.asDecimal", fnName, at, i, l.Name)
	case KindBigInt:
		// Past maxFloatDigits digits the magnitude is beyond float64, so the
		// digits are not parsed (big.Int.SetString is quadratic).
		if b := n.bigIntSmall(); b != nil {
			if f, acc := new(big.Float).SetInt(b).Float64(); acc == big.Exact && !math.IsInf(f, 0) {
				return f, true, nil
			}
		}
		return 0, true, dataerr.New(l.Name, "%s: %sinteger %s has no exact float value; read it with %s.asDecimal", fnName, at, ShortNumber(n.str), l.Name)
	}
	return 0, false, nil
}

// asDecimal reads a number node as a decimal.Decimal, every digit of an
// integer kept (one outside int64 too), and of a float that kept its source
// text (FloatText); any other float goes through its shortest round-trip form,
// as decimal.from takes it.
func (l *Lib) asDecimal(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	var text string
	switch n.k {
	case KindInt:
		text = strconv.FormatInt(n.IntVal(), 10)
	case KindBigInt:
		text = n.str
	case KindFloat:
		f := n.FloatVal()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return runtime.Null(), dataerr.New(l.Name, "%s: node is a non-finite float (%v), which has no Jennifer value", fnName, f)
		}
		if text = n.str; text == "" {
			text = strconv.FormatFloat(f, 'g', -1, 64)
		}
	default:
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not a number", fnName, l.nodeType(n))
	}
	v, err := decimallib.FromText(text)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	return v, nil
}

// asFloat promotes an int node, since the formats' numbers are one family. A
// non-finite float (TOML's `inf` / `nan`, YAML's `.inf` / `.nan`) has no
// Jennifer value, so it is a data error rather than a NaN leaking into arithmetic;
// typeOf still reports it as a float, and it encodes back unchanged.
func (l *Lib) asFloat(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	f, ok, err := l.numberFloat(fnName, "node ", n)
	if err != nil {
		return runtime.Null(), err
	}
	if !ok {
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not a number", fnName, l.nodeType(n))
	}
	return runtime.FloatVal(f), nil
}

// listAt resolves the pointer to a list node and returns its elements: the
// bulk readers (asFloats / asInts / asStrings) read a whole list in one call,
// with no per-element pointer.
func (l *Lib) listAt(fnName string, args []runtime.Value) ([]Node, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return nil, err
	}
	if n.k != KindList {
		return nil, fmt.Errorf("%s: expected a list, got a %s", fnName, l.nodeType(n))
	}
	return n.Elems(), nil
}

// asFloats reads a list of numbers as a list of float, each element as
// asFloat reads it (an int is promoted; a non-finite float is an error).
func (l *Lib) asFloats(fnName string, args []runtime.Value) (runtime.Value, error) {
	elems, err := l.listAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]runtime.Value, len(elems))
	for i, e := range elems {
		f, ok, err := l.numberFloat(fnName, fmt.Sprintf("element %d ", i), e)
		if err != nil {
			return runtime.Null(), err
		}
		if !ok {
			return runtime.Null(), fmt.Errorf("%s: element %d is a %s, not a number", fnName, i, l.nodeType(e))
		}
		out[i] = runtime.FloatVal(f)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeFloat), out), nil
}

// asInts reads a list of int nodes as a list of int, as asInt reads each.
func (l *Lib) asInts(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.scalarList(fnName, args, KindInt, "an int", types.TypeInt)
}

// asStrings reads a list of string nodes as a list of string, as asString
// reads each.
func (l *Lib) asStrings(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.scalarList(fnName, args, KindString, "a string", types.TypeString)
}

func (l *Lib) scalarList(fnName string, args []runtime.Value, k Kind, what string, elem types.TypeKind) (runtime.Value, error) {
	elems, err := l.listAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]runtime.Value, len(elems))
	for i, e := range elems {
		if k == KindInt && e.k == KindBigInt {
			return runtime.Null(), l.bigIntErr(fnName, fmt.Sprintf("element %d ", i), e)
		}
		if e.k != k {
			return runtime.Null(), fmt.Errorf("%s: element %d is a %s, not %s", fnName, i, l.nodeType(e), what)
		}
		out[i] = e.ScalarValue()
	}
	return runtime.ListVal(types.PrimitiveType(elem), out), nil
}

func (l *Lib) asString(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.asKind(fnName, args, KindString, "a string")
}

func (l *Lib) asBool(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.asKind(fnName, args, KindBool, "a bool")
}

// asKind resolves the pointer and returns the node's scalar value when it has
// kind k.
func (l *Lib) asKind(fnName string, args []runtime.Value, k Kind, what string) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.k != k {
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not %s", fnName, l.nodeType(n), what)
	}
	return n.ScalarValue(), nil
}

// asBytes reads a bytes node (a format's binary string) as `bytes`.
func (l *Lib) asBytes(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.asKind(fnName, args, KindBytes, "bytes")
}

func (l *Lib) isNull(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(n.k == KindNull), nil
}

// isDatetime reports whether asDatetime reads the node: a datetime whose type
// is "datetime" (not one of toml's local forms).
func (l *Lib) isDatetime(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(n.k == KindDatetime && l.nodeType(n) == "datetime"), nil
}

// minNanoTime and maxNanoTime bound the instants whose UnixNano fits int64
// (1677-09-21 .. 2262-04-11): the range a `time.Time` can hold.
var (
	minNanoTime = stdtime.Unix(0, math.MinInt64).UTC()
	maxNanoTime = stdtime.Unix(0, math.MaxInt64).UTC()
)

// asDatetime converts a datetime node to a `time.Time` (nanoseconds since the
// Unix epoch plus a zone offset). An instant outside the int64 nanosecond range
// is a data error (the document's, not the caller's), not a wrapped value.
func (l *Lib) asDatetime(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.k != KindDatetime {
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not a datetime", fnName, l.nodeType(n))
	}
	t, err := l.AsTime(n)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	if t.Before(minNanoTime) || t.After(maxNanoTime) {
		return runtime.Null(), dataerr.New(l.Name, "%s: %s is outside the time.Time range (1677-09-21 .. 2262-04-11)",
			fnName, t.Format(stdtime.RFC3339Nano))
	}
	_, offset := t.Zone()
	return runtime.NamespacedStructVal("time", "Time", []runtime.StructField{
		{Name: "nanos", Value: runtime.IntVal(t.UnixNano())},
		{Name: "offset", Value: runtime.IntVal(int64(offset))},
	}), nil
}

// ----- write verbs ---------------------------------------------------------

// list returns a fresh list: empty, or built in one step from a Jennifer list
// whose elements convert as a written value does (scalars, nested lists and
// maps, and this library's Value handles, shared rather than copied).
func (l *Lib) list(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.construct(fnName, args, runtime.KindList, "list", List([]Node{}))
}

// mapFn returns a fresh map: empty, or built in one step from a Jennifer
// `map of string to V` (members in the map's insertion order).
func (l *Lib) mapFn(fnName string, args []runtime.Value) (runtime.Value, error) {
	return l.construct(fnName, args, runtime.KindMap, "map", Map(nil, nil))
}

// scalar returns a Value holding one scalar, converted as a written value
// is (a string, int, float, bool, and where the library has them null, a
// datetime or bytes). A list or map is refused: list and map build those. So
// is a decimal.Decimal: a tree holds floats, and which digits to give up, or
// whether to write a string, is the caller's choice.
func (l *Lib) scalar(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument, got %d", fnName, len(args))
	}
	if args[0].Kind == runtime.KindList || args[0].Kind == runtime.KindMap {
		return runtime.Null(), fmt.Errorf("%s: value must be a scalar, got %s (use %s.%s)", fnName, args[0].Kind, l.Name, args[0].Kind)
	}
	n, err := l.ToNode(args[0], l.KeepBytes)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	if n.IsContainer() {
		return runtime.Null(), fmt.Errorf("%s: value must be a scalar, got a %s", fnName, l.nodeType(n))
	}
	return l.Wrap(n), nil
}

// construct backs list / map: no argument yields empty, one argument of the
// matching kind is converted whole (linear, unlike a chain of appends / sets).
func (l *Lib) construct(fnName string, args []runtime.Value, kind runtime.ValueKind, what string, empty Node) (runtime.Value, error) {
	if len(args) == 0 {
		return l.Wrap(empty), nil
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 0 or 1 arguments, got %d", fnName, len(args))
	}
	if args[0].Kind != kind {
		return runtime.Null(), fmt.Errorf("%s: initial value must be a %s, got %s", fnName, what, args[0].Kind)
	}
	n, err := l.ToNode(args[0], l.KeepBytes)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	if err := CheckDepth(fnName, 0, n); err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, n); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(n), nil
}

// set upserts a map key / replaces an in-range list index; "" replaces the
// whole document.
func (l *Lib) set(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, tokens, raw, err := l.writeArgs(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckDepth(fnName, len(tokens), raw); err != nil {
		return runtime.Null(), err
	}
	out, err := Set(fnName, n, tokens, raw)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, out); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// insert inserts into a list at an index or `-` (the end).
func (l *Lib) insert(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, tokens, raw, err := l.writeArgs(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckDepth(fnName, len(tokens), raw); err != nil {
		return runtime.Null(), err
	}
	out, err := Insert(fnName, n, tokens, raw)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, out); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// appendFn pushes onto the list the pointer addresses (insert at ptr + "/-").
func (l *Lib) appendFn(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, tokens, raw, err := l.writeArgs(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	// append targets the container at `tokens` and adds one level (the `-`
	// position), so the value lands at len(tokens)+1.
	if err := CheckDepth(fnName, len(tokens)+1, raw); err != nil {
		return runtime.Null(), err
	}
	out, err := Insert(fnName, n, append(tokens, "-"), raw)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, out); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// remove drops the addressed member / element.
func (l *Lib) remove(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (%s, pointer), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	tokens, err := pointerArg(fnName, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if len(tokens) == 0 {
		return runtime.Null(), fmt.Errorf("%s: cannot remove the whole document", fnName)
	}
	out, err := Remove(fnName, n, tokens)
	if err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// move relocates the subtree at `from` to `to`: read `from`, remove it, then
// set `to` (upsert a map key / replace an in-range list index). To reorder
// within a list, use remove + insert.
func (l *Lib) move(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 3 arguments (%s, from, to), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	fromTokens, err := pointerArg(fnName, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	toTokens, err := pointerArg(fnName, args[2])
	if err != nil {
		return runtime.Null(), err
	}
	if len(fromTokens) == 0 {
		return runtime.Null(), fmt.Errorf("%s: cannot move the whole document", fnName)
	}
	moved, err := Walk(fnName, n, fromTokens)
	if err != nil {
		return runtime.Null(), err
	}
	// Unlike set/insert/append (which add at most one level), move splices a
	// whole subtree under an arbitrary location, so the result can nest far
	// deeper than either operand - guard it too.
	if err := CheckDepth(fnName, len(toTokens), moved); err != nil {
		return runtime.Null(), err
	}
	removed, err := Remove(fnName, n, fromTokens)
	if err != nil {
		return runtime.Null(), err
	}
	out, err := Set(fnName, removed, toTokens, moved)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, out); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// writeArgs unpacks the (NAME.Value, pointer, value) shape shared by set /
// insert / append, normalizing the value to a node.
func (l *Lib) writeArgs(fnName string, args []runtime.Value) (Node, []string, Node, error) {
	if len(args) != 3 {
		return Node{}, nil, Node{}, fmt.Errorf("%s expects 3 arguments (%s, pointer, value), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return Node{}, nil, Node{}, err
	}
	tokens, err := pointerArg(fnName, args[1])
	if err != nil {
		return Node{}, nil, Node{}, err
	}
	raw, err := l.ToNode(args[2], l.KeepBytes)
	if err != nil {
		return Node{}, nil, Node{}, fmt.Errorf("%s: %w", fnName, err)
	}
	return n, tokens, raw, nil
}

// keyKinds lists the addressed map's key kinds, in document order: "int" for
// an integer key, "string" for a text key.
func (l *Lib) keyKinds(fnName string, args []runtime.Value) (runtime.Value, error) {
	n, err := l.nodeAt(fnName, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.k != KindMap {
		return runtime.Null(), fmt.Errorf("%s: expected a map, got a %s", fnName, l.nodeType(n))
	}
	out := make([]runtime.Value, n.Len())
	for i := range out {
		kind := "string"
		if n.IntKey(i) {
			kind = "int"
		}
		out[i] = runtime.StringVal(kind)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// setIntKey upserts an integer-keyed member of the map the pointer addresses:
// setIntKey(v, ptr, key, value).
func (l *Lib) setIntKey(fnName string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("%s expects 4 arguments (%s, pointer, key, value), got %d", fnName, l.TypeName(), len(args))
	}
	n, err := l.Take(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	tokens, err := pointerArg(fnName, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if args[2].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("%s: key must be int, got %s", fnName, args[2].Kind)
	}
	raw, err := l.ToNode(args[3], l.KeepBytes)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	if err := CheckDepth(fnName, len(tokens)+1, raw); err != nil {
		return runtime.Null(), err
	}
	out, err := SetIntKey(fnName, n, tokens, args[2].Int(), raw)
	if err != nil {
		return runtime.Null(), err
	}
	if err := CheckSize(fnName, out); err != nil {
		return runtime.Null(), err
	}
	return l.Wrap(out), nil
}

// pointerArg validates a string pointer argument and parses it to tokens.
func pointerArg(fnName string, arg runtime.Value) ([]string, error) {
	if arg.Kind != runtime.KindString {
		return nil, fmt.Errorf("%s: pointer must be string, got %s", fnName, arg.Kind)
	}
	return ParsePointer(fnName, arg.Str())
}
