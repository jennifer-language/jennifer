// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"fmt"
	"regexp"
	"strings"
)

// checkMissingReturnType reports (L118, info) an exported function that
// declares no return type (M30.21): the public surface of modules and decks is
// typed first. Info, so a gate keeps passing while code is typed.
func checkMissingReturnType(c *checkCtx) {
	for _, m := range c.prog.Methods {
		if m == nil || !m.Exported || m.ReturnType != nil || m.Filename() != c.sourceFile {
			continue
		}
		c.report("L118", m, fmt.Sprintf("exported function `%s` declares no return type; add `as T` (or `as null`) after its parameters", m.Name))
	}
}

// returnTagRE matches a docblock's `@return {type}` line.
var returnTagRE = regexp.MustCompile(`^@returns?\s*\{([^}]*)\}`)

// checkReturnTag reports (L119) a function whose docblock's `@return {type}`
// names another type than its declared return type.
func checkReturnTag(c *checkCtx) {
	src := strings.Split(c.source, "\n")
	for _, m := range c.prog.Methods {
		if m == nil || m.ReturnType == nil || m.Filename() != c.sourceFile {
			continue
		}
		line, _ := m.Pos()
		tag, ok := returnTag(src, line)
		if !ok {
			continue
		}
		if typeWords(tag) != typeWords(m.ReturnType.String()) {
			c.report("L119", m, fmt.Sprintf("`%s` declares `as %s`, but its `@return` says {%s}", m.Name, m.ReturnType, tag))
		}
	}
}

// returnTag finds the docblock ending on the line above line (1-based) and
// returns the type of its `@return {type}` tag.
func returnTag(src []string, line int) (string, bool) {
	end := line - 2
	if end < 0 || end >= len(src) || strings.TrimSpace(src[end]) != "*/" {
		return "", false
	}
	tag, found := "", false
	for k := end - 1; k >= 0; k-- {
		l := strings.TrimSpace(src[k])
		if strings.HasPrefix(l, "/**") {
			return tag, found
		}
		opens, closes := strings.Contains(l, "/*"), strings.Contains(l, "*/")
		if opens && !strings.HasPrefix(l, "*") || closes && !opens {
			return "", false // a plain comment, which has no tags
		}
		body := strings.TrimSpace(strings.TrimPrefix(l, "*"))
		if m := returnTagRE.FindStringSubmatch(body); m != nil && !found {
			tag, found = strings.TrimSpace(m[1]), true
		}
	}
	return "", false
}

// typeWords normalises a type's spelling for comparison: single spaces, none
// inside a signature's parentheses next to its commas.
func typeWords(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "( ", "(")
	s = strings.ReplaceAll(s, " )", ")")
	return strings.ReplaceAll(s, " ,", ",")
}
