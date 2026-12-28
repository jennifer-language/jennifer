// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package types holds the static type descriptors: the kind of a declared
// type, the Type value itself and a function type's signature. It sits below
// both the parser, which builds them from source, and the runtime and the
// libraries, which carry and compare them, so neither of those needs the AST
// to know a type (M32.3).
package types

// TypeKind tags the static kind of a declared type. Primitive kinds
// (TypeInt..TypeNull) don't need any payload; compound kinds (TypeList,
// TypeMap) carry their element / key+value type via the pointers on the
// surrounding Type struct.
type TypeKind int

const (
	TypeInvalid TypeKind = iota
	TypeInt
	TypeFloat
	TypeString
	TypeBool
	TypeNull
	TypeBytes // mutable byte sequence; elements are int in [0, 255]
	TypeList
	TypeMap
	TypeStruct  // user-defined record; carries the struct's name in Type.StructName
	TypeTask    // `task of T` - a pending or completed spawned computation
	TypeFunc    // `func` - a first-class function value (an immutable handle to a top-level method)
	TypeChannel // `channel of T` - a CSP channel carrying values of type T between goroutines
	// TypeVar is a type parameter of a generic function (M33.1), its name in
	// StructName. It occurs only in declared types: a call runs an instance of
	// the function in which each one is replaced by a concrete type.
	TypeVar
)

func (k TypeKind) String() string {
	switch k {
	case TypeInt:
		return "int"
	case TypeFloat:
		return "float"
	case TypeString:
		return "string"
	case TypeBool:
		return "bool"
	case TypeNull:
		return "null"
	case TypeBytes:
		return "bytes"
	case TypeList:
		return "list"
	case TypeMap:
		return "map"
	case TypeStruct:
		return "struct"
	case TypeTask:
		return "task"
	case TypeFunc:
		return "func"
	case TypeChannel:
		return "channel"
	case TypeVar:
		return "type parameter"
	default:
		return "<invalid>"
	}
}

// Type is the declared static type of a variable, constant, or method
// parameter. For primitives only `Kind` matters; for compound kinds the
// pointer fields are non-nil and themselves point at full Type values,
// which is how `list of list of int` and `map of string to list of int`
// fall out without special casing.
type Type struct {
	Kind       TypeKind
	Element    *Type  // TypeList: element type
	KeyType    *Type  // TypeMap:  key type
	ValType    *Type  // TypeMap:  value type
	StructName string // TypeStruct: name of the struct definition
	StructNS   string // TypeStruct: display namespace prefix (library name or a
	//                  module's file stem). Empty for user-defined structs
	//                  (`def struct Name`); set for library-registered structs
	//                  (`os.Result`) and stamped module structs.
	ModPath string // TypeStruct: module identity (the module's canonical path)
	//                stamped onto a module-struct type by resolveDeclaredStructNS;
	//                empty for library / user structs. Keeps two same-stem module
	//                types distinct while StructNS stays the readable stem.
	// Resolved is an interpreter annotation, not parser output: set once
	// resolveDeclaredStructNS has stamped a declared type's namespace
	// (importer alias -> module stem, or library alias -> canonical). It makes
	// re-resolution an idempotent no-op, so a shared type node reached from
	// concurrent spawn / method-call goroutines is only read, never re-stamped
	// (the write-write race that would otherwise be), and distinguishes a
	// stamped node from a user-written canonical-when-aliased name. Equal()
	// ignores it.
	Resolved bool
	// Sig is a TypeFunc's optional signature, `func(string, int) as bool`
	// (M30.21): a call through a binding of this type checks the arguments
	// and the result. nil for a plain `func`. Equal() ignores it: any
	// function value matches any func type, the check is at the call.
	Sig *FuncSig
}

// FuncSig is the signature a `func` type may carry: the parameter types and,
// when it has `as T`, the result type (nil: not checked).
type FuncSig struct {
	Params []Type
	Result *Type
	// Optional marks the last parameter optional (`func(string, T?)`, M32.13):
	// a call through the binding passes it or leaves it out.
	Optional bool
	// Variadic marks the last parameter variadic (`func(string, ...list of
	// int)`, M33.2); its type is the list.
	Variadic bool
}

// IsPrimitive reports whether t is a declared scalar or bytes type. A list / map
// stamped with one can hold only values of that kind (every element write is
// checked against it), so a walk looking for a struct among its elements, or
// measuring their nesting, need not visit them.
func IsPrimitive(t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TypeInt, TypeFloat, TypeString, TypeBool, TypeBytes, TypeNull:
		return true
	}
	return false
}

func (t Type) String() string {
	switch t.Kind {
	case TypeList:
		if t.Element == nil {
			return "list of <?>"
		}
		return "list of " + t.Element.String()
	case TypeMap:
		if t.KeyType == nil || t.ValType == nil {
			return "map of <?> to <?>"
		}
		return "map of " + t.KeyType.String() + " to " + t.ValType.String()
	case TypeStruct:
		if t.StructName == "" {
			return "struct"
		}
		if t.StructNS != "" {
			return t.StructNS + "." + t.StructName
		}
		return t.StructName
	case TypeTask:
		if t.Element == nil {
			return "task of <?>"
		}
		return "task of " + t.Element.String()
	case TypeChannel:
		if t.Element == nil {
			return "channel of <?>"
		}
		return "channel of " + t.Element.String()
	case TypeVar:
		return t.StructName
	case TypeFunc:
		if t.Sig == nil {
			return "func"
		}
		s := "func("
		for k, p := range t.Sig.Params {
			if k > 0 {
				s += ", "
			}
			if t.Sig.Variadic && k == len(t.Sig.Params)-1 {
				s += "..."
			}
			s += p.String()
		}
		if t.Sig.Optional {
			s += "?"
		}
		s += ")"
		if t.Sig.Result != nil {
			s += " as " + t.Sig.Result.String()
		}
		return s
	}
	return t.Kind.String()
}

// Equal reports whether two types are structurally identical (same kind
// and, for compound kinds, recursively equal element / key / value types).
// Used by the type-mismatch checks at assignment and call sites.
func (t Type) Equal(o Type) bool {
	if t.Kind != o.Kind {
		return false
	}
	switch t.Kind {
	case TypeList:
		if (t.Element == nil) != (o.Element == nil) {
			return false
		}
		if t.Element == nil {
			return true
		}
		return t.Element.Equal(*o.Element)
	case TypeMap:
		if (t.KeyType == nil) != (o.KeyType == nil) || (t.ValType == nil) != (o.ValType == nil) {
			return false
		}
		if t.KeyType == nil {
			return true
		}
		return t.KeyType.Equal(*o.KeyType) && t.ValType.Equal(*o.ValType)
	case TypeStruct:
		return t.StructName == o.StructName && t.StructNS == o.StructNS && t.ModPath == o.ModPath
	case TypeVar:
		return t.StructName == o.StructName
	case TypeTask, TypeChannel:
		if (t.Element == nil) != (o.Element == nil) {
			return false
		}
		if t.Element == nil {
			return true
		}
		return t.Element.Equal(*o.Element)
	}
	return true
}

// Primitive type-value constructors. Compound types are built from these
// at parse time: `Type{Kind: TypeList, Element: &elem}`,
// `Type{Kind: TypeMap, KeyType: &k, ValType: &v}`.
func PrimitiveType(k TypeKind) Type { return Type{Kind: k} }
func ListType(elem Type) Type       { return Type{Kind: TypeList, Element: &elem} }
func MapType(k, v Type) Type        { return Type{Kind: TypeMap, KeyType: &k, ValType: &v} }
func StructType(name string) Type   { return Type{Kind: TypeStruct, StructName: name} }
func TaskType(elem Type) Type       { return Type{Kind: TypeTask, Element: &elem} }
func ChannelType(elem Type) Type    { return Type{Kind: TypeChannel, Element: &elem} }

// NamespacedStructType is a struct type registered by a
// library and reachable behind that library's namespace prefix
// (`os.Result`). `ns` is the library prefix at the use site; the
// interpreter resolves aliases (`use os as o;` -> `o.Result`) when
// looking the type up.
func NamespacedStructType(ns, name string) Type {
	return Type{Kind: TypeStruct, StructNS: ns, StructName: name}
}

// Field is one field of a struct type a library registers: its name and type.
type Field struct {
	Name string
	Type Type
	// Default is the field's declared default as Jennifer source (`","`, `6`,
	// `json.Mode.Strict`), the constant forms a `def struct` field takes after
	// `init` (M32.12); "" for the zero value.
	Default string
}
