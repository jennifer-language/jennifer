// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"fmt"
	"sort"
)

// Note is a site fix leaves alone, with why.
type Note struct {
	Line, Col int
	Rule      string
	Reason    string
}

// Outcome is the result of rewriting one text.
type Outcome struct {
	Text    string
	Applied []*Rule // one entry per rewritten site
	Notes   []Note  // the sites no rule could place
}

// Analyzer parses a text and returns its sites (with the rules that apply
// already selected) and its environment. A text that does not parse is an
// error: fix rewrites only what it can read.
type Analyzer func(text string) ([]Site, *Env, error)

// maxPasses bounds the rewrite loop: a pass rewrites the innermost sites, so
// it takes one pass per level of deprecated calls nested in each other.
const maxPasses = 16

// Gate decides whether a rule may rewrite the text (its floor, see
// Floor.Applies); a refusal with a reason is listed as a note.
type Gate func(*Rule) (ok bool, why string)

// Rewrite rewrites every site analyze finds that gate lets through, then
// analyzes the result again for the sites a pass held back because an edit of
// another site overlapped them (a deprecated call inside another's argument),
// until no site can be placed. The notes are those of the last pass.
func Rewrite(text string, analyze Analyzer, gate Gate) (Outcome, error) {
	out := Outcome{Text: text}
	for pass := 0; pass < maxPasses; pass++ {
		sites, env, err := analyze(out.Text)
		if err != nil {
			if pass > 0 {
				return out, fmt.Errorf("fix: the rewritten text does not parse (please report this): %w", err)
			}
			return out, err
		}
		src := NewSource(out.Text)
		type cand struct {
			site  Site
			edits []Edit
			size  int
		}
		var cands []cand
		var notes []Note
		for _, s := range sites {
			if ok, why := gate(s.Rule); !ok {
				if why != "" {
					line, col := s.Pos()
					notes = append(notes, Note{line, col, s.Rule.ID(), why})
				}
				continue
			}
			edits, err := Plan(src, s, env)
			if err != nil {
				line, col := s.Pos()
				reason := err.Error()
				if !IsUnplaceable(err) {
					reason = "cannot place it: " + reason
				}
				notes = append(notes, Note{line, col, s.Rule.ID(), reason})
				continue
			}
			a, b, err := src.span(s.Node())
			if err != nil {
				return out, err
			}
			cands = append(cands, cand{s, edits, b - a})
		}
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].size < cands[j].size })
		var accepted []Edit
		var applied []*Rule
		for _, c := range cands {
			if sameEdits(accepted, c.edits) {
				applied = append(applied, c.site.Rule)
				continue
			}
			if overlaps(accepted, c.edits) {
				continue
			}
			accepted = append(accepted, c.edits...)
			applied = append(applied, c.site.Rule)
		}
		if len(accepted) == 0 {
			out.Notes = notes
			return out, nil
		}
		next, err := Apply(out.Text, accepted)
		if err != nil {
			return out, err
		}
		out.Text = next
		out.Applied = append(out.Applied, applied...)
	}
	return out, fmt.Errorf("fix: the rewrite did not settle after %d passes (please report this)", maxPasses)
}

// sameEdits reports whether every edit of es is already in accepted: the
// second site of a literal whose sites plan one rewrite.
func sameEdits(accepted, es []Edit) bool {
	for _, e := range es {
		found := false
		for _, a := range accepted {
			if a == e {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(es) > 0
}

// overlaps reports whether an edit of es touches one of accepted: ranges
// that meet count, so two insertions at one point never race.
func overlaps(accepted, es []Edit) bool {
	for _, e := range es {
		for _, a := range accepted {
			if e.Start <= a.End && a.Start <= e.End {
				return true
			}
		}
	}
	return false
}
