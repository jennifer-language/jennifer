// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"strings"
)

// Snippet is code fix reviews but does not rewrite: a `jennifer` code block of
// a Markdown file, or the `@example` of a docblock.
type Snippet struct {
	Line int    // the file line of the snippet's first line
	Text string // the code, one line per file line
	What string // "Markdown block", "docblock example"
}

// MarkdownBlocks returns the fenced code blocks of a Markdown text whose info
// string is `jennifer` (``` or ~~~ fences, as CommonMark closes them).
func MarkdownBlocks(text string) []Snippet {
	var out []Snippet
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		indent := len(line) - len(strings.TrimLeft(line, " "))
		body := strings.TrimLeft(line, " ")
		if indent > 3 || len(body) < 3 || (body[0] != '`' && body[0] != '~') {
			continue
		}
		ch := body[0]
		n := len(body) - len(strings.TrimLeft(body, string(ch)))
		if n < 3 {
			continue
		}
		info := strings.Fields(body[n:])
		lang := ""
		if len(info) > 0 {
			lang = info[0]
		}
		// Find the closing fence: the same character, at least as long.
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			b := strings.TrimSpace(strings.TrimRight(lines[j], "\r"))
			if len(b) >= n && strings.Trim(b, string(ch)) == "" && b[0] == ch {
				end = j
				break
			}
		}
		if lang == "jennifer" {
			code := make([]string, 0, end-i-1)
			for j := i + 1; j < end; j++ {
				code = append(code, dropIndent(strings.TrimRight(lines[j], "\r"), indent))
			}
			out = append(out, Snippet{Line: i + 2, Text: strings.Join(code, "\n") + "\n", What: "Markdown block"})
		}
		i = end
	}
	return out
}

func dropIndent(s string, n int) string {
	for k := 0; k < n && strings.HasPrefix(s, " "); k++ {
		s = s[1:]
	}
	return s
}

// DocExamples returns the `@example` sections of a block comment whose
// first line is line: the lines after the tag up to the next tag or the
// comment's end, each with its leading ` * ` taken off. A docblock is a
// comment opening `/**`.
func DocExamples(comment string, line int) []Snippet {
	if !strings.HasPrefix(comment, "/**") {
		return nil
	}
	lines := strings.Split(comment, "\n")
	var out []Snippet
	for i := 0; i < len(lines); i++ {
		if docBody(lines[i]) != "@example" {
			continue
		}
		var code []string
		j := i + 1
		for ; j < len(lines); j++ {
			raw := lines[j]
			if strings.HasPrefix(strings.TrimSpace(raw), "*/") {
				break
			}
			b := docBody(raw)
			if strings.HasPrefix(b, "@") {
				break
			}
			code = append(code, docCode(raw))
		}
		for len(code) > 0 && strings.TrimSpace(code[len(code)-1]) == "" {
			code = code[:len(code)-1]
		}
		if len(code) > 0 {
			out = append(out, Snippet{Line: line + i + 1, Text: strings.Join(code, "\n") + "\n", What: "docblock example"})
		}
		i = j - 1
	}
	return out
}

// docBody is a docblock line without its margin and leading `*`.
func docBody(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "/**")
	s = strings.TrimSuffix(s, "*/")
	return strings.TrimSpace(strings.TrimPrefix(s, "*"))
}

// docCode keeps an example line's own indentation: it drops the margin, the
// `*` and the one space after it.
func docCode(s string) string {
	t := strings.TrimLeft(s, " \t")
	if strings.HasPrefix(t, "*") {
		t = strings.TrimPrefix(t[1:], " ")
	}
	return strings.TrimRight(t, "\r")
}
