// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package encodinglib

// Request-text parsers: form-urlencoded bodies / query strings
// (`parseForm`), a Cookie header lookup (`cookieValue`) and
// multipart/form-data bodies (`parseMultipart`). They are the Go
// halves of web.parseForm / web.parseCookie, uri.parseQuery and
// multipart.parse, which split untrusted input into single-character or
// single-pair Jennifer values: a 3 MB `&&&...` body or a 1 MiB part header
// cost gigabytes there. Here the scan walks the input in place and only the
// results are allocated, so memory is a small multiple of the input, and the
// result count is capped. Pure parsing: both builds, no capability.
//
// Malformed input raises kind "encoding" (the modules rethrow it under their
// own kind), a reached cap kind "limit". There is no lenient mode.

import (
	"bytes"
	"fmt"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

const (
	// MaxFormFields caps the non-empty `&`-separated pairs parseForm decodes
	// (Go's net/url default). Empty pairs are skipped without cost.
	MaxFormFields = 10000
	// MaxMultipartParts caps the parts parseMultipart returns.
	MaxMultipartParts = 1000
	// MaxPartHeaderBytes caps one part's header block (before CRLFCRLF).
	MaxPartHeaderBytes = 16 << 10
	// MaxPartParamBytes caps a part's decoded name and filename.
	MaxPartParamBytes = 1024
)

// inputErrf is malformed input: raised as Error{kind: "encoding"}, the
// library's own kind for bad data.
func inputErrf(format string, a ...any) error {
	return dataerr.New(dataKind, format, a...)
}

// named puts the function's name in front of a malformed-input message.
func named(fn string, err error) error {
	if de, ok := err.(*dataerr.Error); ok {
		return dataerr.New(dataKind, "%s: %s", fn, de.Error())
	}
	return err
}

var stringType = types.PrimitiveType(types.TypeString)

// installForm registers the parsers and their result struct.
func installForm(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "FormPart", []types.Field{
		{Name: "name", Type: stringType},
		{Name: "filename", Type: stringType},
		{Name: "contentType", Type: stringType},
		{Name: "data", Type: types.PrimitiveType(types.TypeBytes)},
	})
	in.RegisterNamespacedOwned(LibraryName, "parseForm", parseFormFn)
	in.RegisterNamespacedOwned(LibraryName, "parseCookies", parseCookiesFn)
	in.RegisterNamespacedOwned(LibraryName, "parseMultipart", parseMultipartFn)
}

// ----- application/x-www-form-urlencoded ----------------------------------

// parseFormFn: parseForm(text) -> map of string to string.
func parseFormFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("encoding.parseForm expects 1 argument (text), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.parseForm: argument must be string, got %s", args[0].Kind)
	}
	return ParseForm("encoding.parseForm", args[0].Str())
}

// ParseForm is encoding.parseForm for another library; fn names the caller in
// errors.
func ParseForm(fn, text string) (runtime.Value, error) {
	v, err := parseForm(fn, text)
	return v, named(fn, err)
}

// parseForm splits text on `&`, skips empty pairs, splits each pair at its
// first `=` (no `=`: the value is ""), and form-decodes both halves. A
// repeated key keeps its first position and its last value.
func parseForm(fn, text string) (runtime.Value, error) {
	out := runtime.MapVal(stringType, stringType, nil)
	fields := 0
	for rest := text; ; {
		amp := strings.IndexByte(rest, '&')
		pair := rest
		if amp >= 0 {
			pair = rest[:amp]
		}
		if pair != "" {
			fields++
			if fields > MaxFormFields {
				return runtime.Null(), limits.Capf("%s: more than %d fields", fn, MaxFormFields)
			}
			k, v := pair, ""
			if eq := strings.IndexByte(pair, '='); eq >= 0 {
				k, v = pair[:eq], pair[eq+1:]
			}
			dk, err := formComponent(k)
			if err != nil {
				return runtime.Null(), err
			}
			dv, err := formComponent(v)
			if err != nil {
				return runtime.Null(), err
			}
			out.UpsertKey(runtime.StringVal(dk), runtime.StringVal(dv))
		}
		if amp < 0 {
			return out, nil
		}
		rest = rest[amp+1:]
	}
}

// formComponent decodes one key or value: `+` is a space, `%XX` a byte. Any
// other `%` and a result that is not UTF-8 are errors.
func formComponent(s string) (string, error) {
	if strings.IndexByte(s, '%') < 0 && strings.IndexByte(s, '+') < 0 {
		if utf8.ValidString(s) {
			return s, nil
		}
		return "", inputErrf("text is not valid UTF-8")
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '+':
			out = append(out, ' ')
			i++
			continue
		case '%':
			if i+2 < len(s) {
				hi, ok1 := pctHexVal(s[i+1])
				lo, ok2 := pctHexVal(s[i+2])
				if ok1 && ok2 {
					out = append(out, hi<<4|lo)
					i += 3
					continue
				}
			}
			return "", inputErrf("invalid %% escape \"%s\"", escapeAt(s, i))
		}
		out = append(out, c)
		i++
	}
	if !utf8.Valid(out) {
		return "", inputErrf("decoded bytes are not valid UTF-8")
	}
	return string(out), nil
}

// escapeAt is the bad escape at s[i] for an error message: the `%` and up to
// two following runes, stopping at the next `%`.
func escapeAt(s string, i int) string {
	end := i + 1
	for n := 0; n < 2 && end < len(s) && s[end] != '%'; n++ {
		_, size := utf8.DecodeRuneInString(s[end:])
		end += size
	}
	return s[i:end]
}

// ----- Cookie header ------------------------------------------------------

// MaxCookies caps the cookies parseCookies returns.
const MaxCookies = 1000

// parseCookiesFn: parseCookies(header) -> map of string to string. The header
// is split on `;`, each piece trimmed of white space; a piece with a name
// before its first `=` gives name -> the text after it, as sent (no
// decoding). The first of a repeated name wins, as browsers send the most
// specific cookie first. Pieces without a name are skipped. An absent cookie
// is an absent key: test with maps.has.
func parseCookiesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("encoding.parseCookies expects 1 argument (header), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.parseCookies: argument must be string, got %s", args[0].Kind)
	}
	return parseCookies(args[0].Str())
}

// trimOWS trims the space and tab a header allows around a part (RFC 9110
// 5.6.3). Unicode's other white space is content: a cookie whose name starts
// with one is not the cookie without it, and a browser lets any page set it
// even where the bare name is protected (`__Host-`).
func trimOWS(s string) string { return strings.Trim(s, " \t") }

func parseCookies(header string) (runtime.Value, error) {
	out := runtime.MapVal(stringType, stringType, nil)
	seen := map[string]bool{}
	for rest := header; ; {
		semi := strings.IndexByte(rest, ';')
		piece := rest
		if semi >= 0 {
			piece = rest[:semi]
		}
		kv := trimOWS(piece)
		if eq := strings.IndexByte(kv, '='); eq > 0 && !seen[kv[:eq]] {
			if len(seen) == MaxCookies {
				return runtime.Null(), limits.Capf("encoding.parseCookies: more than %d cookies", MaxCookies)
			}
			seen[kv[:eq]] = true
			out.UpsertKey(runtime.StringVal(kv[:eq]), runtime.StringVal(kv[eq+1:]))
		}
		if semi < 0 {
			return out, nil
		}
		rest = rest[semi+1:]
	}
}

// ----- multipart/form-data ------------------------------------------------

type formPart struct {
	name, filename, contentType string
	data                        []byte
}

// parseMultipartFn: parseMultipart(contentType, body) -> list of
// encoding.FormPart.
func parseMultipartFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("encoding.parseMultipart expects 2 arguments (contentType, body), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("encoding.parseMultipart: first argument must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("encoding.parseMultipart: second argument must be bytes, got %s", args[1].Kind)
	}
	m, err := ParseMultipartView(args[0].Str(), args[1].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	return m.Value(), nil
}

// Multipart is a parsed multipart/form-data body. Its parts' data are views
// of the body it was parsed from, which must not change while it is in use.
type Multipart struct {
	parts []formPart
}

// multipartParses counts the bodies ParseMultipartView has parsed, for tests
// that pin how often a request body is parsed.
var multipartParses atomic.Int64

// MultipartParsesForTest returns how many multipart bodies have been parsed.
func MultipartParsesForTest() int64 { return multipartParses.Load() }

// ParseMultipartView parses a multipart/form-data body as
// encoding.parseMultipart does, with the same errors, its parts' data left
// as views of body. httpd parses a request's body with it once and hands out
// copies (httpd.formParts).
func ParseMultipartView(contentType string, body []byte) (Multipart, error) {
	multipartParses.Add(1)
	parts, err := parseMultipartView(contentType, body)
	if err != nil {
		return Multipart{}, named("encoding.parseMultipart", err)
	}
	return Multipart{parts: parts}, nil
}

// Value returns the parts as a fresh list of encoding.FormPart, each part's
// data a copy, so the caller may change it.
func (m Multipart) Value() runtime.Value {
	out := make([]runtime.Value, len(m.parts))
	for i, p := range m.parts {
		out[i] = runtime.NamespacedStructVal(LibraryName, "FormPart", []runtime.StructField{
			{Name: "name", Value: runtime.StringVal(p.name)},
			{Name: "filename", Value: runtime.StringVal(p.filename)},
			{Name: "contentType", Value: runtime.StringVal(p.contentType)},
			{Name: "data", Value: runtime.BytesVal(bytes.Clone(p.data))},
		})
	}
	return runtime.ListVal(types.NamespacedStructType(LibraryName, "FormPart"), out)
}

// parseMultipart is parseMultipartView with each part's data copied out of
// body.
func parseMultipart(contentType string, body []byte) ([]formPart, error) {
	parts, err := parseMultipartView(contentType, body)
	for i := range parts {
		parts[i].data = bytes.Clone(parts[i].data)
	}
	return parts, err
}

// parseMultipartView splits body on "\r\n--boundary" as if body were preceded by
// a CRLF (so a body opening with the delimiter line matches). The segment
// before the first delimiter (the preamble) is dropped; each later one is a
// close delimiter ("--", required: a torn body is malformed, the epilogue after
// it is dropped), a part (optional SP / HT padding, CRLF, then the part), or
// else a line that only starts with the boundary, which RFC 2046 forbids.
// Each part's data is a view of body.
func parseMultipartView(contentType string, body []byte) ([]formPart, error) {
	boundary := ""
	if semi := strings.IndexByte(contentType, ';'); semi >= 0 {
		b, _, err := headerParam(contentType[semi+1:], "boundary")
		if err != nil {
			return nil, err
		}
		boundary = b
	}
	if boundary == "" {
		return nil, inputErrf("no boundary in Content-Type")
	}
	delim := []byte("\r\n--" + boundary)
	var start int
	if lead := delim[2:]; bytes.HasPrefix(body, lead) {
		start = len(lead)
	} else if m := bytes.Index(body, delim); m >= 0 {
		start = m + len(delim)
	} else {
		return nil, inputErrf("missing closing boundary (truncated body)")
	}
	var parts []formPart
	for {
		seg := body[start:]
		m := bytes.Index(seg, delim)
		if m >= 0 {
			seg = seg[:m]
		}
		if len(seg) >= 2 && seg[0] == '-' && seg[1] == '-' {
			return parts, nil
		}
		i := 0
		for i < len(seg) && (seg[i] == ' ' || seg[i] == '\t') {
			i++
		}
		if !(i+1 < len(seg) && seg[i] == '\r' && seg[i+1] == '\n') {
			return nil, inputErrf("a line starts with the boundary but is no delimiter")
		}
		if len(parts) >= MaxMultipartParts {
			return nil, limits.Capf("encoding.parseMultipart: more than %d parts", MaxMultipartParts)
		}
		p, err := parsePart(seg[i+2:])
		if err != nil {
			return nil, err
		}
		parts = append(parts, p)
		if m < 0 {
			return nil, inputErrf("missing closing boundary (truncated body)")
		}
		start += m + len(delim)
	}
}

// parsePart decodes one part (headers, CRLFCRLF, data). RFC 7578 4.2: every
// part carries `Content-Disposition: form-data` with a `name` parameter;
// `name` and `filename` are read from that header only.
func parsePart(pb []byte) (formPart, error) {
	hEnd := bytes.Index(pb, []byte("\r\n\r\n"))
	if hEnd < 0 {
		return formPart{}, inputErrf("malformed part: no header terminator")
	}
	if hEnd > MaxPartHeaderBytes {
		return formPart{}, limits.Capf("encoding.parseMultipart: part header over %d bytes", MaxPartHeaderBytes)
	}
	if !utf8.Valid(pb[:hEnd]) {
		return formPart{}, inputErrf("part header is not valid UTF-8")
	}
	headers := string(pb[:hEnd])
	disp, err := partHeader(headers, "content-disposition")
	if err != nil {
		return formPart{}, err
	}
	dtype, params := disp, ""
	if semi := strings.IndexByte(disp, ';'); semi >= 0 {
		dtype, params = disp[:semi], disp[semi+1:]
	}
	if strings.ToLower(trimOWS(dtype)) != "form-data" {
		return formPart{}, inputErrf("part without Content-Disposition: form-data")
	}
	name, found, err := headerParam(params, "name")
	if err != nil {
		return formPart{}, err
	}
	if !found {
		return formPart{}, inputErrf("part without a name parameter")
	}
	filename, _, err := headerParam(params, "filename")
	if err != nil {
		return formPart{}, err
	}
	if len(name) > MaxPartParamBytes || len(filename) > MaxPartParamBytes {
		return formPart{}, limits.Capf("encoding.parseMultipart: part name or filename over %d bytes", MaxPartParamBytes)
	}
	ct, err := partHeader(headers, "content-type")
	if err != nil {
		return formPart{}, err
	}
	return formPart{
		name:        name,
		filename:    filename,
		contentType: strings.Clone(ct),
		data:        pb[hEnd+4 : len(pb) : len(pb)],
	}, nil
}

// partHeader is the trimmed value of the first `Name: value` line whose
// trimmed, lower-cased name is name (lower case), or "". A line without a
// colon before that one is malformed.
func partHeader(headers, name string) (string, error) {
	for rest := headers; ; {
		end := strings.Index(rest, "\r\n")
		line := rest
		if end >= 0 {
			line = rest[:end]
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			return "", inputErrf("malformed part header line (no colon)")
		}
		if strings.ToLower(trimOWS(line[:colon])) == name {
			return trimOWS(line[colon+1:]), nil
		}
		if end < 0 {
			return "", nil
		}
		rest = rest[end+2:]
	}
}

// headerParam finds a `key="value"` (or bare `key=value`) parameter in a
// `;`-separated list, matching the whole key case-insensitively (`name` is
// not found inside `filename`), honouring quotes (a `;` inside one is no
// separator) and backslash escapes. found is false when the key is absent. An
// unterminated quoted value met before the key is malformed. The value is
// returned trimmed, quoted or not.
func headerParam(h, key string) (value string, found bool, err error) {
	target := strings.ToLower(key)
	n := len(h)
	i := 0
	for i < n {
		for i < n && (h[i] == ';' || h[i] == ' ' || h[i] == '\t') {
			i++
		}
		ks := i
		for i < n && h[i] != '=' && h[i] != ';' {
			i++
		}
		k := h[ks:i]
		if i >= n || h[i] != '=' {
			continue
		}
		i++
		var v string
		if i < n && h[i] == '"' {
			i++
			var sb []byte
			for i < n && h[i] != '"' {
				if h[i] == '\\' && i+1 < n {
					i++
				}
				sb = append(sb, h[i])
				i++
			}
			if i >= n {
				return "", false, inputErrf("unterminated quoted parameter value")
			}
			i++
			v = string(sb)
		} else {
			vs := i
			for i < n && h[i] != ';' {
				i++
			}
			v = h[vs:i]
		}
		if strings.ToLower(trimOWS(k)) == target {
			return strings.Clone(trimOWS(v)), true, nil
		}
	}
	return "", false, nil
}
