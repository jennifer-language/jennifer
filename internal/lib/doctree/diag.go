// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"
)

// Diag renders a tree in the diagnostic notation of RFC 8949 section 8, the
// display form of the binary formats (cbor, msgpack), which have no text of
// their own: `{1: -7, "a": [1.5, h'0102', null]}`. A map's integer keys are
// unquoted; datetime renders a datetime node. Recursion is bounded by the
// tree's nesting cap.
func Diag(n Node, datetime func(Node) string) string {
	var sb strings.Builder
	diag(&sb, n, datetime)
	return sb.String()
}

func diag(sb *strings.Builder, n Node, datetime func(Node) string) {
	switch n.k {
	case KindNull:
		sb.WriteString("null")
	case KindBool:
		sb.WriteString(strconv.FormatBool(n.BoolVal()))
	case KindInt:
		sb.WriteString(strconv.FormatInt(n.IntVal(), 10))
	case KindBigInt:
		sb.WriteString(n.str)
	case KindFloat:
		f := n.FloatVal()
		switch {
		case math.IsNaN(f):
			sb.WriteString("NaN")
		case math.IsInf(f, 1):
			sb.WriteString("Infinity")
		case math.IsInf(f, -1):
			sb.WriteString("-Infinity")
		default:
			sb.WriteString(FormatFloat(f))
		}
	case KindString:
		DiagString(sb, n.str)
	case KindBytes:
		sb.WriteString("h'")
		sb.WriteString(hex.EncodeToString([]byte(n.str)))
		sb.WriteByte('\'')
	case KindDatetime:
		sb.WriteString(datetime(n))
	case KindList:
		sb.WriteByte('[')
		for i, e := range n.c.elems {
			if i > 0 {
				sb.WriteString(", ")
			}
			diag(sb, e, datetime)
		}
		sb.WriteByte(']')
	case KindMap:
		sb.WriteByte('{')
		for i, k := range n.c.keys {
			if i > 0 {
				sb.WriteString(", ")
			}
			if n.IntKey(i) {
				sb.WriteString(k)
			} else {
				DiagString(sb, k)
			}
			sb.WriteString(": ")
			diag(sb, n.c.elems[i], datetime)
		}
		sb.WriteByte('}')
	}
}

// DiagString writes s as a JSON-style quoted string: `"` and `\` escaped,
// control characters as \uXXXX, everything else verbatim.
func DiagString(sb *strings.Builder, s string) {
	const hexDigits = "0123456789abcdef"
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '\t':
			sb.WriteString(`\t`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c < 0x20 || c == 0x7f:
			sb.WriteString(`\u00`)
			sb.WriteByte(hexDigits[c>>4])
			sb.WriteByte(hexDigits[c&15])
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('"')
}
