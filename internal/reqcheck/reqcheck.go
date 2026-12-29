// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package reqcheck validates a Jennifer source file's requirement header against
// the running interpreter, at read time (before lex / parse). A file declares what
// it needs with typed `# pragma-jennifer-<key>: <value>` directives in its leading
// header block:
//
//	# pragma-jennifer-version: >=0.25.0
//	# pragma-jennifer-capability: net
//
// The version is a floor, optionally with an exclusive upper bound for code that
// a later release breaks: `>=0.25.0 <0.26.0`. No other range forms.
//
// The single shared entry point, CheckRequirements, is called at every first-read
// seam (the CLI run path, the `include` preprocessor, and module loading), so a
// program, a module, and each `include`d file self-check independently - which is
// why `include` needs no cross-file merge: the effective floor is the max and the
// effective capability set the union, with each file validated on its own.
//
// Multiplicity is per key: `version` is single-valued (a duplicate is a hard error
// - two floors is a contradiction), `capability` is a set (multiple lines, or a
// comma / space list, accumulate). Version is evaluated first, so a module using a
// key only a newer interpreter knows - and correspondingly bumping its version
// floor - fails the version check on an older build before the unknown key is
// reached. Any line that opens `# pragma-jennifer-*` but does not parse, a bad
// version grammar, an unknown key, or an unknown capability is a hard error: a typo
// must never silently disable the guard.
package reqcheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"jennifer-lang.dev/jennifer/internal/capabilities"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/version"
)

// markerRe matches the distinctive directive prefix (post-`#`); a line carrying it
// must be a well-formed pragma or it is malformed. pragmaRe captures the key and
// value of a well-formed directive.
var (
	markerRe = regexp.MustCompile(`^pragma-jennifer-`)
	// The key is length-bounded so an absurdly long run of letters cannot become a
	// megabyte-long "key" echoed in an error; a real key is a short word.
	pragmaRe = regexp.MustCompile(`^pragma-jennifer-([a-zA-Z]{1,32})\s*:\s*(.+?)\s*$`)
	listSep  = regexp.MustCompile(`[,\s]+`)
)

// maxValueLen bounds a directive's value (a version like ">=0.25.0", a capability
// list). A real value is tiny; anything larger is a malformed directive, which
// keeps a pathologically long value from being parsed or echoed downstream.
const maxValueLen = 256

// CanonicalLine rewrites a single `# pragma-jennifer-<key>: <value>` line comment
// (the whole lexeme, leading `#` included) to its canonical single-spaced form and
// reports whether it was a pragma at all. `jennifer fmt` calls it so a pragma
// renders identically no matter what spacing it was written with. A comment that is
// not a well-formed pragma (ordinary prose, or a malformed directive) is returned
// unchanged with ok=false, so fmt leaves it verbatim and the check / lint stay the
// only things that reject it. The value's internal whitespace runs collapse to
// single spaces (a version has none; a capability list keeps `a, b`).
func CanonicalLine(lexeme string) (string, bool) {
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lexeme), "#"))
	m := pragmaRe.FindStringSubmatch(body)
	if m == nil {
		return lexeme, false
	}
	key, val := m[1], m[2]
	switch key {
	case "version":
		// A version range has no internal whitespace except the single space before
		// an upper bound, so collapse it all and put that one back: ">=  0. 5 .0"
		// canonicalizes to ">=0.5.0", ">=0.25.0   <0.26.0" to ">=0.25.0 <0.26.0".
		val = strings.Join(strings.Fields(val), "")
		if i := strings.Index(val, "<"); i > 0 {
			val = val[:i] + " " + val[i:]
		}
	case "capability":
		// A capability set is comma/space-separated; render a clean comma-space list
		// (splitting on the same separator the check uses, so names never merge).
		var names []string
		for _, c := range listSep.Split(strings.TrimSpace(val), -1) {
			if c != "" {
				names = append(names, c)
			}
		}
		val = strings.Join(names, ", ")
	default:
		// An unrecognised key: collapse whitespace runs to a single space without
		// assuming any inner structure.
		val = strings.Join(strings.Fields(val), " ")
	}
	return "# pragma-jennifer-" + key + ": " + val, true
}

// VersionRangeForm names the accepted `version` pragma values, for messages.
const VersionRangeForm = "`>=major.minor.patch` or `>=major.minor.patch <major.minor.patch`"

// ParseVersionRange splits a `version` pragma value into its floor and its
// optional exclusive upper bound ("" when absent). The only accepted forms are
// `>=X.Y.Z` and `>=X.Y.Z <A.B.C` (one space), with the bound above the floor; a
// caret, tilde, `||` or `<=` range is an error, as is a malformed version or
// one with a pre-release or build suffix (`>=0.25.0-rc1`, `>=0.25.0+junk`).
// Whitespace is ignored, as `jennifer fmt` normalises it. The
// error text is a complete sentence fragment for a diagnostic.
func ParseVersionRange(val string) (min, max string, err error) {
	// Whitespace is not significant (fmt renders `>=X.Y.Z <A.B.C`), the form is.
	compact := strings.Join(strings.Fields(val), "")
	if !strings.HasPrefix(compact, ">=") {
		return "", "", fmt.Errorf("version pragma must be %s, got %q", VersionRangeForm, trunc(val))
	}
	rest := compact[2:]
	min = rest
	if i := strings.Index(rest, "<"); i >= 0 {
		min = rest[:i]
		max = rest[i+1:]
		// `<` with nothing after it is no bound, not "no upper bound".
		if max == "" || strings.HasPrefix(max, "=") {
			return "", "", fmt.Errorf("version pragma must be %s, got %q", VersionRangeForm, trunc(val))
		}
	}
	// A pre-release or build suffix is refused, not dropped: `>=0.25.0+junk`
	// would otherwise pass as `>=0.25.0`.
	bounds := []string{min}
	if max != "" {
		bounds = append(bounds, max)
	}
	for _, v := range bounds {
		if err := version.CheckConstraint(v); err != nil {
			if strings.ContainsAny(v, "-+") {
				return "", "", fmt.Errorf("malformed version pragma %q: %q has a pre-release or build suffix; a constraint is a plain major.minor.patch", trunc(val), trunc(v))
			}
			return "", "", fmt.Errorf("malformed version pragma %q", trunc(val))
		}
	}
	if max != "" {
		c, _ := version.Compare(min, max)
		if c >= 0 {
			return "", "", fmt.Errorf("version pragma %q has an upper bound that is not above its floor", trunc(val))
		}
	}
	return min, max, nil
}

// trunc bounds a string echoed in an error message so a pathologically long pragma
// line cannot produce a diagnostic larger than the source. The rune loop stops at
// the cap, so it never materialises a big []rune.
func trunc(s string) string {
	const max = 120
	n := 0
	for i := range s {
		if n == max {
			return s[:i] + "..."
		}
		n++
	}
	return s
}

// Directive is one parsed `# pragma-jennifer-<key>: <value>` line.
type Directive struct {
	Key  string // "version", "capability", or an unrecognised key
	Val  string // the value text (a version like ">=0.25.0", or a capability name)
	Line int    // 1-based source line
}

// MalformedError is a structurally-broken directive (a line that opens
// `# pragma-jennifer-*` but does not parse). It carries the line so lint can position
// it; the read-time check wraps it with the file name.
type MalformedError struct {
	Line   int
	Detail string
}

func (e *MalformedError) Error() string { return e.Detail }

// Parse scans the leading header block of rawSource (tolerant of the shebang, the
// SPDX block, and a `/** */` docblock) and returns its `# pragma-jennifer-*`
// directives in order, stopping at the first line of actual code; one further
// down is an error (misplaced). A `capability`
// value that is a comma / space list is split into one Directive per name. A line
// that opens the marker but does not parse stops the scan with a *MalformedError.
// Parse does no validation against the running build - it is the shared front end
// for both the read-time check and lint.
//
// The scan agrees with the lexer on what is a comment: a leading UTF-8 BOM is
// skipped (the lexer strips it, so a BOM must not end the header and switch the
// guard off), and block comments nest, so a `# pragma-jennifer-*` line inside a
// still-open `/* /* */` is commentary, not a directive.
func Parse(rawSource string) ([]Directive, *MalformedError) {
	var out []Directive
	depth := 0 // block-comment nesting carried across lines
	rest := strings.TrimPrefix(rawSource, "\uFEFF")
	// Iterate line by line rather than strings.Split(rawSource, "\n"): Parse returns
	// at the first line of code, so a full split would eagerly allocate a header for
	// every line of a possibly-huge file (up to O(size)) only to discard the bulk.
	// IndexByte advances one line at a time and stops the moment the header ends.
	for lineNo := 1; len(rest) > 0; lineNo++ {
		raw := rest
		if idx := strings.IndexByte(rest, '\n'); idx >= 0 {
			raw, rest = rest[:idx], rest[idx+1:]
		} else {
			rest = ""
		}
		line := strings.TrimSpace(raw)
		// Consume any block comments on this line: one still open from earlier
		// lines, then any that open (and maybe close) here.
		for {
			if depth > 0 {
				depth, line = skipBlockComment(line, depth)
				if depth > 0 {
					break // the comment runs on past this line
				}
				line = strings.TrimSpace(line)
			}
			if !strings.HasPrefix(line, "/*") {
				break
			}
			depth, line = skipBlockComment(line[2:], 1)
			line = strings.TrimSpace(line)
		}
		switch {
		case depth > 0, line == "":
			continue
		case !strings.HasPrefix(line, "#"):
			return out, misplaced(rawSource, lineNo) // first code line: header block is over
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "#"))
		if !markerRe.MatchString(body) {
			continue // an ordinary comment (shebang, SPDX, description)
		}
		m := pragmaRe.FindStringSubmatch(body)
		if m == nil {
			return out, &MalformedError{Line: lineNo, Detail: fmt.Sprintf("malformed `# pragma-jennifer-*` directive: %q", trunc(line))}
		}
		key, val := m[1], strings.TrimSpace(m[2])
		if len(val) > maxValueLen {
			return out, &MalformedError{Line: lineNo, Detail: fmt.Sprintf("`%s` pragma value is too long (%d bytes; limit %d)", key, len(val), maxValueLen)}
		}
		if key == "capability" {
			for _, c := range listSep.Split(val, -1) {
				if c != "" {
					out = append(out, Directive{Key: key, Val: c, Line: lineNo})
				}
			}
			continue
		}
		out = append(out, Directive{Key: key, Val: val, Line: lineNo})
	}
	return out, nil
}

// misplaced returns an error for the first line past the header, which ends
// before the 1-based line from, that is a comment opening the pragma marker: it
// would look like a requirement and check nothing. Only the lexer can tell such
// a comment from a line of a string or block comment, so a source that holds the
// marker there is tokenised; one that does not lex reports that by itself.
func misplaced(rawSource string, from int) *MalformedError {
	candidate := false
	lineNo := 1
	for rest := rawSource; rest != "" && !candidate; lineNo++ {
		// Jump to the next line holding the marker's text.
		i := strings.Index(rest, "pragma-jennifer-")
		if i < 0 {
			return nil
		}
		lineNo += strings.Count(rest[:i], "\n")
		start := strings.LastIndexByte(rest[:i], '\n') + 1
		candidate = lineNo >= from && strings.HasPrefix(strings.TrimSpace(rest[start:i]), "#")
		end := strings.IndexByte(rest[i:], '\n')
		if end < 0 {
			break
		}
		rest = rest[i+end+1:]
	}
	if !candidate {
		return nil
	}
	toks, err := lexer.Tokenize(rawSource)
	if err != nil {
		return nil
	}
	codeLine := 0 // the line the last code token ends on
	for k := range toks {
		t := &toks[k]
		switch t.Type {
		case lexer.TOKEN_COMMENT_LINE:
			body := strings.TrimSpace(strings.TrimPrefix(t.Lexeme, "#"))
			if t.Line >= from && t.Line != codeLine && markerRe.MatchString(body) {
				return &MalformedError{Line: t.Line, Detail: "`# pragma-jennifer-*` directive outside the header block; move it above the first statement"}
			}
		case lexer.TOKEN_COMMENT_BLOCK, lexer.TOKEN_COMMENT_SHEBANG, lexer.TOKEN_BLANK_LINE:
		default:
			codeLine = t.EndLine
		}
	}
	return nil
}

// skipBlockComment scans s from inside a block comment nested depth deep, the
// way the lexer does (`/*` deepens, `*/` closes one level). It returns the depth
// at the end of s, and - once the comment has closed - the text after it.
func skipBlockComment(s string, depth int) (int, string) {
	for i := 0; i+1 < len(s); {
		switch {
		case s[i] == '/' && s[i+1] == '*':
			depth++
			i += 2
		case s[i] == '*' && s[i+1] == '/':
			depth--
			i += 2
			if depth == 0 {
				return 0, s[i:]
			}
		default:
			i++
		}
	}
	return depth, ""
}

// CheckRequirements scans the leading header of rawSource for `# pragma-jennifer-*`
// directives and validates them against this interpreter. It returns a descriptive
// error (naming the file) when a version floor is unmet, a capability is
// unavailable, or a directive is malformed; nil when the header is satisfied or
// absent. path is used only for the file name in messages. Version is evaluated
// first, so an unmet floor reports before an unknown key an older interpreter would
// not recognise.
func CheckRequirements(rawSource, path string) error {
	name := filepath.Base(path)
	if name == "." || name == "" {
		name = path
	}
	dirs, mErr := Parse(rawSource)
	if mErr != nil {
		return fmt.Errorf("%s:%d: %s", name, mErr.Line, mErr.Detail)
	}

	var versions, caps, unknown []Directive
	for _, d := range dirs {
		switch d.Key {
		case "version":
			versions = append(versions, d)
		case "capability":
			caps = append(caps, d)
		default:
			unknown = append(unknown, d)
		}
	}

	if len(versions) > 1 {
		return fmt.Errorf("%s:%d: duplicate `version` pragma (a file states one version range)", name, versions[1].Line)
	}
	if len(versions) == 1 {
		v := versions[0]
		min, max, err := ParseVersionRange(v.Val)
		if err != nil {
			return fmt.Errorf("%s:%d: %v", name, v.Line, err)
		}
		ok, _ := version.AtLeast(min)
		if ok && max != "" {
			ok, _ = version.Below(max)
		}
		if !ok {
			want := ">=" + min
			if max != "" {
				want += " <" + max
			}
			return fmt.Errorf("%s: requires jennifer %s, but this build is %s", name, want, version.Version)
		}
	}
	for _, c := range caps {
		if !capabilities.Known(c.Val) {
			return fmt.Errorf("%s:%d: unknown capability %q (known: %s)", name, c.Line, trunc(c.Val), strings.Join(capabilities.KnownNames(), ", "))
		}
		if !capabilities.Has(c.Val) {
			return fmt.Errorf("%s: needs capability %q, unavailable in this build (%s)", name, c.Val, buildName())
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("%s:%d: unknown pragma key %q", name, unknown[0].Line, unknown[0].Key)
	}
	return nil
}

// buildName names the running binary for a capability-unavailable message.
func buildName() string {
	if runtime.Compiler == "tinygo" {
		return "jennifer-tiny"
	}
	return "jennifer"
}
