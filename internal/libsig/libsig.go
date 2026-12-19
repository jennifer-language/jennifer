// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package libsig is the static signature table of the standard-library
// builtins: for each `lib.name` its arity, argument types, and return type, as
// far as they can be stated without running the call. Builtins validate their
// own arguments at runtime and carry no signature of their own, so `jennifer
// lint` reads this table to check a library call's arity (L109) and argument
// types (L110), and to know the type a library call returns (L110 / L111).
//
// The table is a declarative side table rather than part of
// RegisterNamespaced: one file per library, each registering a text block of
// one signature per line, so the registration call stays a name and a function
// and the table compiles into nothing but strings. It depends only on the
// parser's Type, so it costs the tiny binary nothing (only the lint subcommand
// reads it). A test in cmd/jennifer keeps it in lock-step with what InstallAll
// actually registers: every builtin has a signature, every signature names a
// builtin, and every line parses.
//
// Line grammar (blank lines and `#` comments are skipped):
//
//	name(T1, T2?, T3...) R -- summary
//
// Each T is a type in Jennifer's own syntax (`int`, `list of string`, `map of
// string to int`, `time.Time`, `Error`, `func`), `any` for "any value", or
// several such types joined by `|` (`string|bytes`). Inside a collection
// `any` leaves the element type open (`list of any` accepts every list). A
// trailing `?` marks an optional parameter (only trailing parameters may be
// optional); a trailing `...` marks a variadic last parameter taking zero or
// more arguments. R is the return type, `any` when it depends on the
// arguments, `null` when the call returns nothing. A leading `owned` marks a
// builtin registered with RegisterNamespacedOwned (M30.6): its result shares no
// backing with an argument or interpreter state, so a binding site stores it
// without a copy. The coverage test keeps the two in step. A builtin whose accepted
// shapes cannot be one line (it dispatches on its first argument) gets one
// line per shape; a call is accepted when any line accepts it.
//
// The text after ` -- ` is the builtin's one-line summary (M31.21), what
// `jennifer doc --json`, the symbol index and editor hover show. Every builtin
// has one on at least one of its lines (the coverage test refuses a builtin
// without); a `#` inside the summary is text, not a comment.
//
// Two directive lines describe the library itself rather than one builtin
// (M32.14); JENNIFER.md's generated library index prints them:
//
//	-- note: <text>
//	-- full
//
// `-- note:` is a short curated note on a trap or convention of the library;
// several such lines (in one block or across a library's blocks) join with a
// space; the text is Markdown, a `#` in it is text. A raw string cannot hold
// the backticks of a code span, so a note that needs them is its own block, a
// double-quoted string: add("httpd", "-- note: ... `accept` ..."). `-- full` marks a library that only the default binary provides:
// jennifer-tiny registers it as stubs that throw (a test checks the library
// has a TinyGo-only source file). A library only partly available on
// jennifer-tiny says so in its note instead.
//
// A signature must never be stricter than the builtin: lint reports a call
// only when no line could accept it, so an over-narrow type would turn a
// working call into a false finding. When in doubt, widen to `any`.
package libsig

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"jennifer-lang.dev/jennifer/internal/types"
)

// Param is one parameter of a signature. Alts lists the accepted types; nil
// means any value. Optional and Variadic follow the `?` / `...` suffixes.
type Param struct {
	Alts     []types.Type
	Optional bool
	Variadic bool
}

// Sig is one accepted call shape of a builtin. Ret lists the possible return
// types; nil means the return type is not statically known.
type Sig struct {
	Params []Param
	Ret    []types.Type
	// Owned is the line's `owned` marker.
	Owned bool
	// Summary is the line's text after ` -- `; empty when the line has none.
	Summary string
	// Text is the signature as written, `name(params) ret`, without the
	// `owned` marker, the summary and any comment.
	Text string
}

// Accepts reports whether a call with n arguments fits this shape's arity.
func (s Sig) Accepts(n int) bool {
	min, max := 0, 0
	for _, p := range s.Params {
		switch {
		case p.Variadic:
			max = -1
		case p.Optional:
			if max >= 0 {
				max++
			}
		default:
			min++
			if max >= 0 {
				max++
			}
		}
	}
	return n >= min && (max < 0 || n <= max)
}

// ParamFor returns the parameter that the i-th argument binds to (the variadic
// last parameter absorbs every argument past it), or ok=false past the end.
func (s Sig) ParamFor(i int) (Param, bool) {
	if i < len(s.Params) {
		return s.Params[i], true
	}
	if n := len(s.Params); n > 0 && s.Params[n-1].Variadic {
		return s.Params[n-1], true
	}
	return Param{}, false
}

// ArityText renders the accepted argument count for a diagnostic: "2",
// "1 to 3", "at least 1".
func (s Sig) ArityText() string {
	min, max := 0, 0
	for _, p := range s.Params {
		switch {
		case p.Variadic:
			max = -1
		case p.Optional:
			if max >= 0 {
				max++
			}
		default:
			min++
			if max >= 0 {
				max++
			}
		}
	}
	switch {
	case max < 0:
		return fmt.Sprintf("at least %d", min)
	case min == max:
		return fmt.Sprintf("%d", min)
	default:
		return fmt.Sprintf("%d to %d", min, max)
	}
}

// sources holds each library's raw signature text, appended by the per-library
// files' init functions.
var sources = map[string][]string{}

// add registers a library's signature block. Called from init only.
func add(lib, text string) {
	sources[lib] = append(sources[lib], text)
}

var (
	once   sync.Once
	table  map[string]map[string][]Sig
	notes  map[string]string
	fulls  map[string]bool
	errs   []error
	libSet []string
)

// block is one parsed signature text block.
type block struct {
	fns  map[string][]Sig
	note []string
	full bool
	errs []error
}

// parseBlock parses one library's signature text into b, appending to what
// earlier blocks of the same library left there.
func parseBlock(lib, text string, b *block) {
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "-- "); ok || line == "--" {
			directive(lib, n+1, strings.TrimSpace(rest), b)
			continue
		}
		line, summary, hasSummary := strings.Cut(line, " -- ")
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		summary = strings.TrimSpace(summary)
		if hasSummary && summary == "" {
			b.errs = append(b.errs, fmt.Errorf("libsig %s line %d: %q: empty summary after ` -- `", lib, n+1, line))
			continue
		}
		name, sig, err := parseLine(lib, line)
		if err != nil {
			b.errs = append(b.errs, fmt.Errorf("libsig %s line %d: %q: %v", lib, n+1, line, err))
			continue
		}
		sig.Summary = summary
		sig.Text = strings.TrimSpace(strings.TrimPrefix(line, "owned "))
		b.fns[name] = append(b.fns[name], sig)
	}
}

// directive applies a `-- note: <text>` or `-- full` line; anything else
// after a leading `-- ` is an error.
func directive(lib string, line int, d string, b *block) {
	switch {
	case d == "full":
		if b.full {
			b.errs = append(b.errs, fmt.Errorf("libsig %s line %d: `-- full` given twice", lib, line))
		}
		b.full = true
	case strings.HasPrefix(d, "note:"):
		text := strings.TrimSpace(strings.TrimPrefix(d, "note:"))
		if text == "" {
			b.errs = append(b.errs, fmt.Errorf("libsig %s line %d: empty `-- note:`", lib, line))
			return
		}
		b.note = append(b.note, text)
	default:
		b.errs = append(b.errs, fmt.Errorf("libsig %s line %d: %q: unknown directive (want `-- note: <text>` or `-- full`)", lib, line, "-- "+d))
	}
}

func load() {
	once.Do(func() {
		table = map[string]map[string][]Sig{}
		notes = map[string]string{}
		fulls = map[string]bool{}
		for lib, texts := range sources {
			b := &block{fns: map[string][]Sig{}}
			for _, text := range texts {
				parseBlock(lib, text, b)
			}
			errs = append(errs, b.errs...)
			table[lib] = b.fns
			if len(b.note) > 0 {
				notes[lib] = strings.Join(b.note, " ")
			}
			fulls[lib] = b.full
			libSet = append(libSet, lib)
		}
		sort.Strings(libSet)
	})
}

// Note returns lib's curated note (its `-- note:` lines), or "".
func Note(lib string) string {
	load()
	return notes[lib]
}

// Full reports whether lib is marked `-- full`: only the default binary
// provides it.
func Full(lib string) bool {
	load()
	return fulls[lib]
}

// Lookup returns the call shapes of `lib.name`, or nil when the table has no
// entry (an unknown name, or a library the table does not cover).
func Lookup(lib, name string) []Sig {
	load()
	return table[lib][name]
}

// Summary returns the one-line summary of `lib.name`: the first of its lines
// that carries one, or "" for a name the table does not list.
func Summary(lib, name string) string {
	for _, s := range Lookup(lib, name) {
		if s.Summary != "" {
			return s.Summary
		}
	}
	return ""
}

// errorStructs names the library structs that are Error-shaped (string `kind`
// and `message` fields), such as `net.NetError`, so lint's L104 accepts a
// throw of one; keyed "lib.Name".
var errorStructs = map[string]bool{}

// addErrorStruct records an Error-shaped library struct (from a library's
// file, next to its signatures).
func addErrorStruct(lib, name string) {
	errorStructs[lib+"."+name] = true
}

// IsErrorStruct reports whether lib.name is an Error-shaped library struct.
func IsErrorStruct(lib, name string) bool {
	return errorStructs[lib+"."+name]
}

// dataKinds is the kind each library raises for bad input data (M29.21):
// data the program did not write itself, read and found bad (decoding,
// parsing, decompressing, decrypting, verifying). A library not listed raises
// no data kind of its own: its errors are misuse ("runtime") or generic kinds.
var dataKinds = map[string]string{}

// addDataKind records lib's data-error kind (from a library's file, next to
// its signatures).
func addDataKind(lib, kind string) {
	dataKinds[lib] = kind
}

// DataKind returns the kind lib raises for bad input data, or "" if none.
func DataKind(lib string) string {
	return dataKinds[lib]
}

// DataKinds returns every library with a data kind, as lib -> kind.
func DataKinds() map[string]string {
	out := make(map[string]string, len(dataKinds))
	for k, v := range dataKinds {
		out[k] = v
	}
	return out
}

// HasLibrary reports whether the table covers lib.
func HasLibrary(lib string) bool {
	load()
	_, ok := table[lib]
	return ok
}

// Libraries returns the covered library names, sorted.
func Libraries() []string {
	load()
	return libSet
}

// Names returns the builtin names the table lists for lib, sorted.
func Names(lib string) []string {
	load()
	var out []string
	for n := range table[lib] {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Errors returns every malformed line found while loading the table. Empty in
// a correct build; the coverage test asserts it.
func Errors() []error {
	load()
	return errs
}

// Owned reports whether `lib.name` is marked `owned` (on any of its lines;
// the coverage test requires every line of a name to agree).
func Owned(lib, name string) bool {
	for _, s := range Lookup(lib, name) {
		if s.Owned {
			return true
		}
	}
	return false
}

// parseLine parses `[owned] name(params) ret`.
func parseLine(lib, line string) (string, Sig, error) {
	owned := false
	if rest, ok := strings.CutPrefix(line, "owned "); ok {
		owned = true
		line = strings.TrimSpace(rest)
	}
	open := strings.IndexByte(line, '(')
	close := strings.LastIndexByte(line, ')')
	if open <= 0 || close < open {
		return "", Sig{}, fmt.Errorf("want name(params) ret")
	}
	name := strings.TrimSpace(line[:open])
	var sig Sig
	if inner := strings.TrimSpace(line[open+1 : close]); inner != "" {
		parts := strings.Split(inner, ",")
		for i, part := range parts {
			part = strings.TrimSpace(part)
			var p Param
			switch {
			case strings.HasSuffix(part, "..."):
				if i != len(parts)-1 {
					return "", Sig{}, fmt.Errorf("only the last parameter may be variadic")
				}
				p.Variadic = true
				part = strings.TrimSpace(strings.TrimSuffix(part, "..."))
			case strings.HasSuffix(part, "?"):
				p.Optional = true
				part = strings.TrimSpace(strings.TrimSuffix(part, "?"))
			default:
				if i > 0 && (sig.Params[i-1].Optional || sig.Params[i-1].Variadic) {
					return "", Sig{}, fmt.Errorf("a required parameter follows an optional one")
				}
			}
			alts, err := parseAlts(lib, part)
			if err != nil {
				return "", Sig{}, err
			}
			p.Alts = alts
			sig.Params = append(sig.Params, p)
		}
	}
	ret := strings.TrimSpace(line[close+1:])
	if ret == "" {
		return "", Sig{}, fmt.Errorf("missing return type")
	}
	alts, err := parseAlts(lib, ret)
	if err != nil {
		return "", Sig{}, err
	}
	sig.Ret = alts
	sig.Owned = owned
	return name, sig, nil
}

// parseAlts parses `T` or `T1|T2|...`; a top-level `any` anywhere in the
// union makes the whole set nil (any value).
func parseAlts(lib, s string) ([]types.Type, error) {
	var out []types.Type
	anyVal := false
	for _, alt := range strings.Split(s, "|") {
		words := strings.Fields(alt)
		if len(words) == 1 && words[0] == "any" {
			anyVal = true
			continue
		}
		t, rest, err := parseType(lib, words)
		if err != nil {
			return nil, err
		}
		if len(rest) > 0 {
			return nil, fmt.Errorf("unexpected %q after a type", strings.Join(rest, " "))
		}
		if t == nil {
			return nil, fmt.Errorf("`any` is only a whole parameter or an element type")
		}
		out = append(out, *t)
	}
	if anyVal {
		return nil, nil
	}
	return out, nil
}

// parseType parses one type from words and returns the rest. A nil type is
// `any` (only meaningful as a collection element).
func parseType(lib string, words []string) (*types.Type, []string, error) {
	if len(words) == 0 {
		return nil, nil, fmt.Errorf("missing type")
	}
	w, rest := words[0], words[1:]
	prim := map[string]types.TypeKind{
		"int": types.TypeInt, "float": types.TypeFloat, "string": types.TypeString,
		"bool": types.TypeBool, "null": types.TypeNull, "bytes": types.TypeBytes,
		"func": types.TypeFunc,
	}
	if k, ok := prim[w]; ok {
		return &types.Type{Kind: k}, rest, nil
	}
	switch w {
	case "any":
		return nil, rest, nil
	case "list", "task", "channel":
		if len(rest) == 0 || rest[0] != "of" {
			return nil, nil, fmt.Errorf("`%s` needs `of T`", w)
		}
		el, rest2, err := parseType(lib, rest[1:])
		if err != nil {
			return nil, nil, err
		}
		kind := map[string]types.TypeKind{"list": types.TypeList, "task": types.TypeTask, "channel": types.TypeChannel}[w]
		return &types.Type{Kind: kind, Element: el}, rest2, nil
	case "map":
		if len(rest) == 0 || rest[0] != "of" {
			return nil, nil, fmt.Errorf("`map` needs `of K to V`")
		}
		k, rest2, err := parseType(lib, rest[1:])
		if err != nil {
			return nil, nil, err
		}
		if len(rest2) == 0 || rest2[0] != "to" {
			return nil, nil, fmt.Errorf("`map of K` needs `to V`")
		}
		v, rest3, err := parseType(lib, rest2[1:])
		if err != nil {
			return nil, nil, err
		}
		if k == nil || v == nil {
			// An open key or value leaves the whole map open.
			return &types.Type{Kind: types.TypeMap}, rest3, nil
		}
		return &types.Type{Kind: types.TypeMap, KeyType: k, ValType: v}, rest3, nil
	}
	if ns, name, ok := strings.Cut(w, "."); ok {
		if !isIdent(ns) || !isIdent(name) {
			return nil, nil, fmt.Errorf("bad struct type %q", w)
		}
		return &types.Type{Kind: types.TypeStruct, StructNS: ns, StructName: name}, rest, nil
	}
	if w == "Error" {
		return &types.Type{Kind: types.TypeStruct, StructName: "Error"}, rest, nil
	}
	return nil, nil, fmt.Errorf("unknown type %q (write a library type as `%s.%s`)", w, lib, w)
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// Deprecation is a builtin on its way out: what to use instead, and the
// release that removes it. jennifer lint reports a call (L301), and the
// conventions survey lists it.
type Deprecation struct {
	Instead string
	Removed string
}

var deprecations = map[string]Deprecation{}

// deprecate marks lib.name as deprecated.
func deprecate(lib, name, instead, removed string) {
	deprecations[lib+"."+name] = Deprecation{Instead: instead, Removed: removed}
}

// Deprecated reports whether lib.name is deprecated, and how.
func Deprecated(lib, name string) (Deprecation, bool) {
	d, ok := deprecations[lib+"."+name]
	return d, ok
}

// DeprecatedNames lists every deprecated builtin as "lib.name", sorted.
func DeprecatedNames() []string {
	out := make([]string, 0, len(deprecations))
	for k := range deprecations {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Removal is a builtin that is gone: what to use instead, and the release
// that removed it. jennifer lint reports a call (L302), so code written for an
// older release gets the fix rather than an unknown-function error.
type Removal struct {
	Instead string
	Release string
}

var removals = map[string]Removal{}

// removeAPI records lib.name as removed.
func removeAPI(lib, name, instead, release string) {
	removals[lib+"."+name] = Removal{Instead: instead, Release: release}
}

// Removed reports whether lib.name was removed, and what replaces it.
func Removed(lib, name string) (Removal, bool) {
	r, ok := removals[lib+"."+name]
	return r, ok
}

// RemovedNames lists every removed builtin as "lib.name", sorted.
func RemovedNames() []string {
	return sortedKeys(removals)
}

// RemovedModules lists every module removed from the bundle, sorted.
func RemovedModules() []string {
	return sortedKeys(moduleRemovals)
}

// RemovedModuleFuncs lists every removed function of a bundled module as
// "module.name", sorted.
func RemovedModuleFuncs() []string {
	return sortedKeys(moduleFuncRemovals)
}

func sortedKeys(m map[string]Removal) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	moduleRemovals     = map[string]Removal{}
	moduleFuncRemovals = map[string]Removal{}
)

// RemovedModule reports whether the bundled module `name` (the file stem of
// `import "name.j"`) was removed from the bundle, and what replaces it.
func RemovedModule(name string) (Removal, bool) {
	r, ok := moduleRemovals[name]
	return r, ok
}

// RemovedModuleFunc reports whether the bundled module `module` lost its
// exported function `name`, and what replaces it.
func RemovedModuleFunc(module, name string) (Removal, bool) {
	r, ok := moduleFuncRemovals[module+"."+name]
	return r, ok
}

// Removed from the bundle in 0.28.0: the nine single-vendor modules became
// decks with the same surface (M29.33); names deprecated in 0.27.0 went
// (M29.34); the network halves of kvstore and webhook moved (M29.17).
func init() {
	const release = "0.28.0"
	for _, name := range []string{"gotify", "slack", "discord", "telegram", "prometheus", "statsd", "influxdb", "mikrotik", "mactelnet"} {
		moduleRemovals[name] = Removal{
			Instead: fmt.Sprintf("the `@deckyard/%s` deck: add it to deck.toml, `jvc install`, then `import \"@deckyard/%s/\" as %s;`", name, name, name),
			Release: release,
		}
	}
	funcs := []struct{ module, name, instead string }{
		{"orm", "hasOne", "`orm.oneToOne`"},
		{"orm", "hasMany", "`orm.oneToMany`"},
		{"validate", "isInt", "`validate.integer` (its rule kind is \"integer\")"},
		{"validate", "isFloat", "`validate.number` (its rule kind is \"number\")"},
		{"validate", "isBool", "`validate.boolean` (its rule kind is \"boolean\")"},
		{"rest", "insecure", "`rest.withSkipVerify`"},
		{"graphql", "insecure", "`graphql.withSkipVerify`"},
		{"soap", "withInsecure", "`soap.withSkipVerify`"},
		{"webdav", "withInsecure", "`webdav.withSkipVerify`"},
		{"soap", "withCaCert", "`soap.withCA`"},
		{"webdav", "withCaCert", "`webdav.withCA`"},
		{"kvstore", "redisStore", "`redis.kvStore(rc)`"},
		{"kvstore", "memcacheStore", "`memcache.kvStore(mc)`"},
		{"webhook", "send", "`http.post(url, \"application/json\", payload, webhook.signedHeaders(payload, secret))`"},
	}
	for _, f := range funcs {
		moduleFuncRemovals[f.module+"."+f.name] = Removal{Instead: f.instead, Release: release}
	}
}

// Removed in 0.28.0 (M29.35), after a release deprecated (L301). The
// language's slices (`$s[a..b]`, `$xs[..n]`, M21.11) do the slicing jobs on
// strings, lists and bytes, with the same rune indexing and strict bounds.
// Three call shapes went too and are checked by lint itself, as only the
// arguments tell them apart: `lists.range(a, b)`, `convert.toString(n, radix)`
// and `io.printf($v)` with one non-string value.
func init() {
	const release = "0.28.0"
	removeAPI("strings", "substring", "a slice: `$s[a..b]`, `$s[a..]`", release)
	removeAPI("lists", "slice", "a slice: `$xs[a..b]`", release)
	removeAPI("lists", "head", "a slice: `$xs[..n]`", release)
	removeAPI("lists", "tail", "a slice: `$xs[len($xs) - n..]`", release)
	removeAPI("lists", "pop", "a slice: `$xs[..len($xs) - 1]`", release)
	removeAPI("binary", "slice", "a slice: `$b[a..b]`", release)
	removeAPI("strings", "repeat", "`strings.replicate`", release)
	removeAPI("testing", "runWith", "`testing.runArgs`", release)
	removeAPI("testing", "assertThrowsWith", "`testing.assertThrowsArgs`", release)
	removeAPI("convert", "bytesFromString", "`encoding.encode`, same arguments", release)
	removeAPI("convert", "stringFromBytes", "`encoding.decode`, same arguments", release)
	removeAPI("crypto", "hkdf", "`crypto.deriveKey` with `hkdf-sha256`", release)
	removeAPI("crypto", "pbkdf2", "`crypto.deriveKey` with `pbkdf2-sha256`", release)
	removeAPI("crypto", "argon2id", "`crypto.deriveKey` with `argon2id`", release)
	removeAPI("crypto", "scrypt", "`crypto.deriveKey` with `scrypt`", release)
}

// Removed in 0.29.0 (M30.25), after 0.28.0 deprecated them (L301). The call
// shapes removed with them (the trailing timeouts of `net`, positional caps,
// options maps, ...) are checked by lint itself, as only the arguments tell
// them apart.
func init() {
	const release = "0.29.0"
	removeAPI("time", "fromUnixMillis", "`time.fromUnixMilliseconds`", release)
	removeAPI("time", "unixMillis", "`time.unixMilliseconds`", release)
	removeAPI("images", "rgba", "`images.Color{r: ..., g: ..., b: ..., a: ...}`", release)
	removeAPI("stats", "multipleRegression", "`ml.linearRegression` with `ml.intercept` / `ml.coefficients`", release)
	removeAPI("ml", "free", "nothing (drop the call; a model is a value the garbage collector frees)", release)
	removeAPI("decimal", "toString", "`convert.toString` or `%v`", release)
	removeAPI("httpd", "listenTLS", "`httpd.listen(addr, httpd.Options{certPem: ..., keyPem: ...})`", release)
	removeAPI("httpd", "listenTLSWith", "`httpd.listen` with `certPem` / `keyPem` in its `httpd.Options`", release)
	removeAPI("httpd", "serveFileEtag", "`httpd.serveFile` on a server opened with `httpd.Options{etag: true}`", release)
	removeAPI("httpd", "serveDirEtag", "`httpd.serveDir` on a server opened with `httpd.Options{etag: true}`", release)
	removeAPI("spi", "configure", "`spi.open(path, spi.Options{mode: ..., speedHz: ..., bitsPerWord: ...})`", release)
	removeAPI("gpio", "chip", "`gpio.open(path)`, passing the `gpio.Chip` to `setup` / `read` / `write` / `release`", release)
	moduleRemovals["gpio"] = Removal{
		Instead: "the `gpio` library: `use gpio;`, then `gpio.open(path)` -> `gpio.Chip`, passed first to `setup` / `read` / `write` / `release`",
		Release: release,
	}
	removeAPI("net", "eof", "an empty `net.readBytes` (the peer closed)", release)
	removeAPI("os", "hasFlag", "the `args` module: `args.boolFlag`, then `args.asBool`", release)
	removeAPI("os", "flag", "the `args` module: `args.flag`, then `args.asString`", release)
	removeAPI("sql", "setQueryTimeout", "`sql.open(driver, dsn, sql.Options{queryTimeoutMs: ...})`", release)
	httpFuncs := []struct{ name, instead string }{
		{"requestWith", "`http.send` with `http.Options{timeoutMs, maxBytes}`"},
		{"requestTls", "`http.send` with `http.Options{tlsOptions}`"},
		{"requestWithTls", "`http.send` with `http.Options{timeoutMs, maxBytes, tlsOptions}`"},
		{"requestRawBody", "`http.sendBytes` with `http.Options{timeoutMs, maxBytes}`"},
		{"requestRawBodyTls", "`http.sendBytes` with `http.Options{timeoutMs, maxBytes, tlsOptions}`"},
		{"requestBytes", "`http.sendBytes` with `http.defaultOptions()`"},
		{"requestWithBytes", "`http.sendBytes` with `http.Options{timeoutMs, maxBytes, tlsOptions}`"},
	}
	for _, f := range httpFuncs {
		moduleFuncRemovals["http."+f.name] = Removal{Instead: f.instead, Release: release}
	}
}
