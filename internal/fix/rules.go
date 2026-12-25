// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package fix holds the rewrite rules of `jennifer fix` (M31.12): one table of
// the deprecated call shapes, module functions and struct fields, each with
// the release that deprecated it and added its replacement (Since) and the
// release that removes it (Removed). Lint reads the same table: L301 for a
// form still deprecated, L302 for one this interpreter no longer has
// (Gone). The rewrite itself works on source text with the node positions
// the parser records (M31.30), and applies to removed forms too.
package fix

import (
	"strconv"
	"strings"
)

// Kind names what a rule does to a call or a field.
type Kind string

const (
	// KindRename renames the function; the arguments stay.
	KindRename Kind = "rename"
	// KindOptions renames the function and moves its trailing argument into
	// a field of an options struct literal.
	KindOptions Kind = "options"
	// KindSnippet replaces the call with a snippet built from its arguments.
	KindSnippet Kind = "snippet"
	// KindField renames or moves a struct field, in literals and accesses.
	KindField Kind = "field"
)

// Rule is one rewrite. A call rule matches a qualified call into a builtin
// library (Lib) or a bundled module (Module) by its function name, and when
// Shape is set by its argument count too (the deprecated shape of a function
// that stays). A field rule matches a field of a bundled module's struct.
type Rule struct {
	Lib, Module string
	Name        string // the function, or the struct of a field rule
	Field       string // the field of a field rule
	Arity       int    // the argument count of the deprecated call
	Shape       bool   // Arity tells the deprecated shape from a current one
	// Opts is set on a shape rule whose arity the current form shares, its
	// last argument then being the library's options struct of this name
	// (M32.13): the shape is the deprecated one only when that argument is
	// certainly something else, which the caller tells by its static type.
	Opts string
	// OldStruct is set when the deprecated shape's last argument is itself a
	// struct of the library, this one (net.startTLS's TLSOptions, M32.26): the
	// shape matches only when that argument certainly is one.
	OldStruct string
	Since     string // deprecated, and the replacement available
	Removed   string // the deprecated form removed
	Kind      Kind
	To        string // the replacement, as Help shows it
	// Old and Use spell a call-shape rule's deprecated shape and its
	// replacement for lint's message; `{p}` stands for the prefix the call is
	// written with.
	Old, Use string
	plan     func(*planCtx) ([]Edit, error)
}

// removedReleases are the releases whose removals this interpreter has made:
// a rule whose Removed is one of them is Gone.
var removedReleases = map[string]bool{v030: true}

// Gone reports whether this interpreter no longer has the old form: lint
// reports it as removed (L302) rather than deprecated (L301).
func (r *Rule) Gone() bool {
	return removedReleases[r.Removed]
}

// ID names the rule as fix reports it: `csv.parseWith`, `net.readAll/2`,
// `websocket.Options.caCert`.
func (r *Rule) ID() string {
	ns := r.Lib
	if ns == "" {
		ns = r.Module
	}
	switch {
	case ns == "":
		return r.Name
	case r.Field != "":
		return ns + "." + r.Name + "." + r.Field
	case r.Shape:
		return ns + "." + r.Name + "/" + strconv.Itoa(r.Arity)
	}
	return ns + "." + r.Name
}

// Message is lint's message for a use of the old form written with prefix:
// L301's while it is deprecated, L302's once it is Gone.
func (r *Rule) Message(prefix string) string {
	old, use := r.Old, r.Use
	switch {
	case r.Field != "":
		old, use = "`{p}."+r.Name+"."+r.Field+"`", "`"+r.To+"`"
	case !r.Shape:
		old, use = "`{p}."+r.Name+"`", "`"+r.To+"`"
	}
	verb := " is deprecated and removed in "
	if r.Gone() {
		verb = " was removed in "
	}
	return strings.ReplaceAll(old+verb+r.Removed+"; use "+use, "{p}", prefix)
}

const (
	v029 = "0.29.0"
	v030 = "0.30.0"
	v031 = "0.31.0"
	v032 = "0.32.0"
)

// ShadowingParam renames a function parameter that shares its name with a
// global (M32.25: the parameter exception to no-shadowing, deprecated in 0.31.0,
// removed in 0.32.0). The rename needs no newer release, so it has no Since and
// raises no floor. Not in Rules: lint's FixSites places it.
var ShadowingParam = &Rule{Name: "parameter", Removed: v032, Kind: KindRename,
	To: "the parameter renamed to `<name>Arg`", plan: planRenameParam}

// Rules is every rewrite fix knows, in the order the docs list them.
var Rules = concatRules(rules030, libWithRules, libShapeRules031, moduleWithRules, moduleDropRules, moduleOrmRules, moduleOrderRules)

func concatRules(sets ...[]*Rule) []*Rule {
	var out []*Rule
	for _, s := range sets {
		out = append(out, s...)
	}
	return out
}

// libWith is a 0.31.0 rename (M32.13): the builtin xWith becomes x, which
// takes the options struct as an optional last argument.
func libWith(lib, name, to string) *Rule {
	return &Rule{Lib: lib, Name: name, Since: v031, Removed: v032, Kind: KindRename,
		To: "{p}." + to, plan: planRename(to)}
}

// moduleWith is libWith for a bundled module's function of arity arguments.
func moduleWith(module, name string, arity int, to string) *Rule {
	return &Rule{Module: module, Name: name, Arity: arity, Since: v031, Removed: v032, Kind: KindRename,
		To: "{p}." + to, plan: planRename(to)}
}

// rules030 are the forms 0.29.0 deprecated and 0.30.0 removed.
var rules030 = []*Rule{
	// csv: the delimiter moves into a dialect.
	csvDialect("parseWith", "parseDialect"),
	csvDialect("formatWith", "formatDialect"),
	csvDialect("formatSafeWith", "formatSafeDialect"),
	csvDialect("readerWith", "readerDialect"),
	csvDialect("writerWith", "writerDialect"),
	// Module renames with the same arguments.
	moduleRename("dot", "nodeWith", 3, "attributedNode"),
	moduleRename("dot", "edgeWith", 4, "attributedEdge"),
	moduleRename("multipart", "buildWith", 2, "buildBoundary"),
	moduleRename("oauth", "authorizeWith", 3, "authorizeParams"),
	moduleRename("oauth", "exchangeCodeWith", 4, "exchangeCodeRaw"),
	moduleRename("soap", "handleWith", 4, "handleUnderstood"),
	moduleRename("webapi", "failWith", 4, "failFields"),
	moduleRename("websocket", "connectOptions", 2, "connectWith"),
	// Module snippets.
	{Module: "ical", Name: "calendarWith", Arity: 1, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}.Calendar{prodid: ...}", plan: planCalendar},
	{Module: "imap", Name: "appendWith", Arity: 4, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}.appendFlagged(session, folder, message, flags)", plan: planAppendFlagged},
	{Module: "jsonrpc", Name: "clientWith", Arity: 2, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}.withHeader({p}.client(endpoint), name, value) per header", plan: planHeaders("client")},
	{Module: "mcp", Name: "connectWith", Arity: 2, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}.withHeader({p}.connect(endpoint), name, value) per header", plan: planHeaders("connect")},
	{Module: "mqtt", Name: "connectWith", Arity: 3, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}.connect({p}.Options{..., will: ..., resumeSession: ...})", plan: planMqttConnect},
	// Struct fields.
	{Module: "http", Name: "Options", Field: "allowCrossOriginRedirect", Since: v029, Removed: v030, Kind: KindField,
		To: "allowInsecureCrossOriginRedirect", plan: planFieldRename("allowInsecureCrossOriginRedirect")},
	{Module: "websocket", Name: "Options", Field: "caCert", Since: v029, Removed: v030, Kind: KindField,
		To: "tlsOptions.caCert", plan: planTLSField},
	{Module: "websocket", Name: "Options", Field: "skipVerify", Since: v029, Removed: v030, Kind: KindField,
		To: "tlsOptions.skipVerify", plan: planTLSField},
	// Builtin renames.
	{Lib: "channel", Name: "len", Arity: 1, Since: v029, Removed: v030, Kind: KindRename,
		To: "{p}.size", plan: planRename("size")},
	// Call shapes (M30.53): a trailing tuning argument moves into options.
	{Lib: "net", Name: "readAll", Arity: 2, Shape: true, Since: v029, Removed: v030, Kind: KindOptions,
		To: "{p}.readAll(conn, {p}.ReadOptions{maxBytes: ...})", Opts: "ReadOptions",
		Old:  "`{p}.readAll(conn, maxBytes)`",
		Use:  "`{p}.readAll(conn, {p}.ReadOptions{maxBytes: ...})` (`math.MAX_INT` for no cap, where a negative value meant none)",
		plan: planReadAll},
	libOptions("compress", "pack", 3, "pack", "PackOptions", "level", "algo, data"),
	libOptions("compress", "stream", 2, "stream", "PackOptions", "level", "algo"),
	libOptions("images", "encode", 3, "encode", "EncodeOptions", "quality", "format, img"),
	libOptions("images", "resize", 4, "resize", "ResizeOptions", "filter", "img, w, h"),
	libOptions("images", "fit", 4, "fit", "ResizeOptions", "filter", "img, w, h"),
	{Lib: "decimal", Name: "div", Arity: 3, Shape: true, Since: v029, Removed: v030, Kind: KindRename,
		To:   "{p}.divRound(a, b, scale)",
		Old:  "`{p}.div(a, b, scale)`",
		Use:  "`{p}.divRound(a, b, scale)`",
		plan: planRename("divRound")},
	libOptions("decimal", "div", 4, "divRound", "RoundOptions", "mode", "a, b, scale"),
	libOptions("decimal", "round", 3, "round", "RoundOptions", "mode", "d, scale"),
}

func csvDialect(name, to string) *Rule {
	return &Rule{Module: "csv", Name: name, Arity: 2, Since: v029, Removed: v030, Kind: KindSnippet,
		To: "{p}." + to + "(x, {p}.dialect(delim))", plan: planDialect(to)}
}

func moduleRename(module, name string, arity int, to string) *Rule {
	return &Rule{Module: module, Name: name, Arity: arity, Since: v029, Removed: v030, Kind: KindRename,
		To: "{p}." + to, plan: planRename(to)}
}

// libOptions is a call-shape rule whose trailing argument field moves into
// an opts literal of the function to; args names the arguments that stay.
// When to is name itself, its current form has the same arity (Rule.Opts).
func libOptions(lib, name string, arity int, to, opts, field, args string) *Rule {
	r := &Rule{Lib: lib, Name: name, Arity: arity, Shape: true, Since: v029, Removed: v030, Kind: KindOptions,
		To:   "{p}." + to + "(..., {p}." + opts + "{" + field + ": ...})",
		Old:  "`{p}." + name + "(" + args + ", " + field + ")`",
		Use:  "`{p}." + to + "(" + args + ", {p}." + opts + "{" + field + ": ...})`",
		plan: planOptions(to, opts, field)}
	if to == name {
		r.Opts = opts
	}
	return r
}

// CallRule returns the rule for a call of name with nargs arguments into the
// builtin library lib or the bundled module module (one of them set), or nil.
// A module or renamed-builtin rule matches any argument count, so a call of
// the wrong arity is reported rather than passed over; a shape rule matches
// its own count only; one with Opts also matches the current form of that
// count, which the caller tells apart by the last argument's type.
func CallRule(lib, module, name string, nargs int) *Rule {
	for _, r := range Rules {
		if r.Field != "" || r.Name != name || r.Lib != lib || r.Module != module {
			continue
		}
		if r.Shape && r.Arity != nargs {
			continue
		}
		return r
	}
	return nil
}

// RefRule returns the rule for the function name used as a value instead of
// called: a rule for the name itself, not for one of its call shapes.
func RefRule(lib, module, name string) *Rule {
	return CallRule(lib, module, name, -1)
}

// FieldRule returns the rule for field of the struct structName of the bundled
// module module, or nil.
func FieldRule(module, structName, field string) *Rule {
	for _, r := range Rules {
		if r.Field == field && r.Name == structName && r.Module == module {
			return r
		}
	}
	return nil
}
