// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/version"
)

// Floor is the interpreter release a file declares it needs: its own
// `# pragma-jennifer-version` and, inside a deck, the manifest's
// `engines.jennifer`. Empty fields are undeclared.
type Floor struct {
	Pragma     string // the pragma's floor
	PragmaMax  string // the pragma's exclusive upper bound
	PragmaLine int    // 1-based; 0 without a pragma
	Deck       string // the manifest's floor
	Manifest   string // the manifest's path
}

// Effective is the higher of the two floors, "" when neither is declared.
func (f Floor) Effective() string {
	switch {
	case f.Pragma == "":
		return f.Deck
	case f.Deck == "":
		return f.Pragma
	}
	if c, _ := version.Compare(f.Pragma, f.Deck); c >= 0 {
		return f.Pragma
	}
	return f.Deck
}

// Applies reports whether r may rewrite code with this floor: the floor is
// below the release that removes the old form (code that needs that release
// cannot use it), and no upper bound pins the file below the release that
// added the replacement.
func (f Floor) Applies(r *Rule) bool {
	if e := f.Effective(); e != "" {
		if c, _ := version.Compare(e, r.Removed); c >= 0 {
			return false
		}
	}
	return !f.Pinned(r)
}

// Gate is the floor as a Rewrite gate: a rule the floor already passes is
// skipped quietly, one the pragma's upper bound pins out is listed.
func (f Floor) Gate(r *Rule) (bool, string) {
	if f.Pinned(r) {
		return false, "the version pragma's upper bound <" + f.PragmaMax + " keeps the file below " + r.Since + ", which the replacement needs; not fixed"
	}
	return f.Applies(r), ""
}

// Need is the floor a rewrite with these rules needs: the highest Since; ""
// when none needs a newer release (a rename such as ShadowingParam).
func Need(rules []*Rule) string {
	need := ""
	for _, r := range rules {
		if r.Since == "" {
			continue
		}
		if c, _ := version.Compare(r.Since, need); need == "" || c > 0 {
			need = r.Since
		}
	}
	return need
}

// Below reports whether floor is undeclared or below v.
func Below(floor, v string) bool {
	if floor == "" {
		return true
	}
	c, _ := version.Compare(floor, v)
	return c < 0
}

// Pinned reports whether the pragma's upper bound keeps the file below the
// release r's replacement needs.
func (f Floor) Pinned(r *Rule) bool {
	if f.PragmaMax == "" {
		return false
	}
	c, _ := version.Compare(f.PragmaMax, r.Since)
	return c <= 0
}

// ReadPragma reads the version pragma of a source file. A malformed pragma
// is an error.
func ReadPragma(text string) (Floor, error) {
	ds, merr := reqcheck.Parse(text)
	if merr != nil {
		return Floor{}, fmt.Errorf("line %d: %s", merr.Line, merr.Detail)
	}
	var f Floor
	for _, d := range ds {
		if d.Key != "version" {
			continue
		}
		if f.PragmaLine != 0 {
			return Floor{}, fmt.Errorf("line %d: duplicate `version` pragma", d.Line)
		}
		min, max, err := reqcheck.ParseVersionRange(d.Val)
		if err != nil {
			return Floor{}, fmt.Errorf("line %d: %v", d.Line, err)
		}
		f.Pragma, f.PragmaMax, f.PragmaLine = min, max, d.Line
	}
	return f, nil
}

// RaisePragma rewrites the version pragma on line (1-based) to the floor to,
// keeping an upper bound.
func RaisePragma(text string, line int, to, max string) (string, error) {
	lines := strings.SplitAfter(text, "\n")
	if line < 1 || line > len(lines) {
		return "", fmt.Errorf("pragma line %d is outside the file", line)
	}
	old := lines[line-1]
	trimmed := strings.TrimRight(old, "\r\n")
	indent := old[:len(old)-len(strings.TrimLeft(old, " \t"))]
	val := ">=" + to
	if max != "" {
		val += " <" + max
	}
	lines[line-1] = indent + "# pragma-jennifer-version: " + val + old[len(trimmed):]
	return strings.Join(lines, ""), nil
}

// InsertPragma gives a file without a version pragma one, `>=` to, where the
// project's files carry it: before the first other `# pragma-jennifer-` line
// of the leading comment lines, else after a leading shebang and `# SPDX-`
// lines, or first. A blank line follows it unless the next line is blank or
// another pragma.
func InsertPragma(text, to string) string {
	bom := ""
	if strings.HasPrefix(text, "\uFEFF") {
		bom, text = "\uFEFF", text[len("\uFEFF"):]
	}
	lines := strings.SplitAfter(text, "\n")
	eol := "\n"
	if strings.HasSuffix(lines[0], "\r\n") {
		eol = "\r\n"
	}
	at := 0
	if strings.HasPrefix(lines[0], "#!") {
		at = 1
	}
	for at < len(lines) && strings.HasPrefix(lines[at], "# SPDX-") {
		at++
	}
	for i := at; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "# pragma-jennifer-") {
			at = i
			break
		}
		if l != "" && !strings.HasPrefix(l, "#") {
			break
		}
	}
	if at > 0 && !strings.HasSuffix(lines[at-1], "\n") {
		lines[at-1] += eol
	}
	ins := "# pragma-jennifer-version: >=" + to + eol
	if at < len(lines) {
		next := strings.TrimSpace(lines[at])
		if next != "" && !strings.HasPrefix(next, "# pragma-jennifer-") {
			ins += eol
		}
	}
	out := append(append(append([]string{}, lines[:at]...), ins), lines[at:]...)
	return bom + strings.Join(out, "")
}

// manifests are the deck manifest names, in the order jvc reads them.
var manifests = []string{"deck.toml", "deck.yaml", "deck.json"}

// DeckFloor finds the deck manifest in dir or the nearest directory above it
// and returns its `engines.jennifer` floor and path. No manifest gives "", "";
// a manifest whose `engines.jennifer` is malformed is an error.
func DeckFloor(dir string) (floor, manifest string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for {
		for _, name := range manifests {
			p := filepath.Join(dir, name)
			if _, serr := os.Stat(p); serr != nil {
				continue
			}
			val, err := readEngines(p)
			if err != nil {
				return "", p, err
			}
			if val == "" {
				return "", p, nil
			}
			min, _, err := reqcheck.ParseVersionRange(val)
			if err != nil {
				return "", p, fmt.Errorf("%s: engines.jennifer: %v", p, err)
			}
			return min, p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", nil
		}
		dir = parent
	}
}

// readEngines returns the `engines.jennifer` value of a manifest, "" when it
// has none.
func readEngines(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	switch filepath.Ext(path) {
	case ".json":
		var m struct {
			Engines map[string]string `json:"engines"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return "", fmt.Errorf("%s: %v", path, err)
		}
		return m.Engines["jennifer"], nil
	case ".yaml":
		var m struct {
			Engines map[string]string `yaml:"engines"`
		}
		if err := yaml.Unmarshal(data, &m); err != nil {
			return "", fmt.Errorf("%s: %v", path, err)
		}
		return m.Engines["jennifer"], nil
	}
	return tomlEngines(path, string(data))
}

// tomlEngines reads `jennifer = "..."` from the `[engines]` table of a TOML
// manifest: the one key fix needs, so a line scanner rather than a parser.
func tomlEngines(path, text string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(text))
	section := ""
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.TrimSpace(strings.Trim(line, "[]"))
			continue
		}
		if section == "engines" {
			key, val, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(key) != "jennifer" {
				continue
			}
			val = strings.TrimSpace(val)
			if i := strings.Index(val, "#"); i >= 0 && strings.Count(val[:i], `"`)%2 == 0 {
				val = strings.TrimSpace(val[:i])
			}
			if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
				return "", fmt.Errorf("%s:%d: engines.jennifer must be a string", path, n)
			}
			return val[1 : len(val)-1], nil
		}
	}
	return "", sc.Err()
}
