// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import "strings"

// moduleOrderRules are the bundled functions and fields 0.31.0 deprecates for
// one that follows the naming and argument-order stances (the value the call
// is about before what refines it, the options struct last, the unit in a
// duration's name), removed in 0.32.0.
var moduleOrderRules = []*Rule{
	// The arguments in another order.
	moduleOrder("webhook", "stripeSign", "signStripe", "secret, body, timestamp", "body, secret, timestamp"),
	moduleOrder("webhook", "stripeVerify", "verifyStripe", "secret, body, header, toleranceSec, now", "body, header, secret, toleranceSec, now"),
	moduleOrder("webhook", "slackSign", "signSlack", "secret, body, timestamp", "body, secret, timestamp"),
	moduleOrder("webhook", "slackVerify", "verifySlack", "secret, body, timestamp, signature, toleranceSec, now", "body, signature, secret, timestamp, toleranceSec, now"),
	moduleOrder("webhook", "timestampedSign", "signTimestamped", "algo, encoding, secret, body, timestamp", "algo, encoding, body, secret, timestamp"),
	moduleOrder("webhook", "timestampedVerify", "verifyTimestamped", "algo, encoding, secret, body, timestamp, signature, toleranceSec, now", "algo, encoding, body, signature, secret, timestamp, toleranceSec, now"),
	moduleOrder("http", "sendDigest", "sendDigestAuth", "method, url, headers, body, options, user, password", "method, url, headers, body, user, password, options"),
	moduleOrder("label", "text", "textAt", "label, x, y, opts, content", "label, content, x, y, opts"),
	moduleOrder("label", "barcode", "barcodeAt", "label, type, x, y, opts, data", "label, type, data, x, y, opts"),
	moduleOrder("mime", "multipart", "multipartOf", "subtype, boundary, parts", "subtype, parts, boundary"),
	moduleOrder("orm", "dropIndex", "dropIndexOn", "name, table, dialect", "table, name, dialect"),
	moduleOrder("plot", "save", "writeFile", "svg, path", "path, svg"),
	moduleOrder("screen", "newScreen", "buffer", "rows, cols", "cols, rows"),
	moduleOrder("totp", "uri", "keyUri", "issuer, account, secret, opts", "secret, issuer, account, opts"),
	// Trailing settings into the options struct.
	moduleTail("acme", "pollAuthorization", 4, "waitAuthorization", "PollOptions", "intervalMs", "maxTries"),
	moduleTail("acme", "finalize", 5, "finalizeOrder", "PollOptions", "intervalMs", "maxTries"),
	moduleTail("jwt", "verifyLeeway", 4, "verify", "Policy", "leewaySec"),
	moduleTail("mqtt", "publishRetain", 4, "publish", "PublishOptions", "retain"),
	moduleTail("mqtt", "publishBytesRetain", 4, "publishBytes", "PublishOptions", "retain"),
	{Module: "mqtt", Name: "publishQos1", Arity: 4, Since: v031, Removed: v032, Kind: KindOptions,
		To: "{p}.publishBytes(..., {p}.PublishOptions{qos: 1, retain: ...})",
		plan: func(c *planCtx) ([]Edit, error) {
			if err := c.wantArgs(4); err != nil {
				return nil, err
			}
			return c.wrapLast("publishBytes", c.p+".PublishOptions{qos: 1, retain: ", "}")
		}},
	// A second name of the same function.
	moduleWith("bloom", "merge", 2, "union"),
	// The unit in a duration's name.
	moduleField("acme", "AcmeError", "retryAfter", "retryAfterSec"),
	moduleField("mqtt", "Options", "keepalive", "keepaliveSec"),
	moduleField("jwt", "Policy", "leeway", "leewaySec"),
	moduleField("ratelimit", "Limiter", "window", "windowSec"),
	moduleField("ratelimit", "Result", "retryAfter", "retryAfterSec"),
	moduleField("ratelimit", "Result", "resetSeconds", "resetSec"),
	moduleField("web", "CookieOptions", "maxAge", "maxAgeSec"),
	moduleField("web", "CorsOptions", "maxAge", "maxAgeSec"),
}

// moduleOrder is the rule for a function whose replacement takes the same
// arguments in another order, both given as lists of parameter names.
// planReorder checks the count: the last argument may be optional.
func moduleOrder(module, name, to, from, into string) *Rule {
	old := strings.Split(from, ", ")
	at := make(map[string]int, len(old))
	for i, p := range old {
		at[p] = i
	}
	var order []int
	for _, p := range strings.Split(into, ", ") {
		order = append(order, at[p])
	}
	return &Rule{Module: module, Name: name, Since: v031, Removed: v032, Kind: KindSnippet,
		To: "{p}." + to + "(" + into + ")", plan: planReorder(to, order)}
}

// moduleTail is the rule for a function whose last arguments become the fields
// of an options literal, the last argument of the function to.
func moduleTail(module, name string, arity int, to, opts string, fields ...string) *Rule {
	return &Rule{Module: module, Name: name, Arity: arity, Since: v031, Removed: v032, Kind: KindOptions,
		To:   "{p}." + to + "(..., {p}." + opts + "{" + strings.Join(fields, ": ..., ") + ": ...})",
		plan: planTail(arity, to, opts, fields)}
}

// moduleField is the rule for a renamed field of a bundled module's struct.
func moduleField(module, typ, field, to string) *Rule {
	return &Rule{Module: module, Name: typ, Field: field, Since: v031, Removed: v032, Kind: KindField,
		To: to, plan: planFieldRename(to)}
}

// wantArgs refuses a call of another argument count, which no rewrite fits.
func (c *planCtx) wantArgs(n int) error {
	if got := len(c.site.Call.Args); got != n {
		return unplaceable("`%s.%s` takes %d arguments, this call passes %d", c.p, c.site.Rule.Name, n, got)
	}
	return nil
}

// planReorder renames the call and puts argument order[i] in place i. A call
// that leaves out the last (optional) argument keeps it out. Two arguments
// that change sides must be safe to swap (swapSafe).
func planReorder(to string, order []int) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		args := c.site.Call.Args
		n := len(order)
		if len(args) == n-1 && order[n-1] == n-1 {
			n--
		} else if err := c.wantArgs(n); err != nil {
			return nil, err
		}
		e, err := c.calleeEdit(to)
		if err != nil {
			return nil, err
		}
		type span struct{ a, b int }
		at := make([]span, n)
		for i, x := range args {
			a, b, err := c.src.span(x)
			if err != nil {
				return nil, err
			}
			at[i] = span{a, b}
			if i > 0 {
				if err := c.noComment(at[i-1].b, a); err != nil {
					return nil, err
				}
			}
		}
		edits := []Edit{e}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				if order[i] > order[j] && !swapSafe(args[order[i]], args[order[j]]) {
					return nil, unplaceable("reordering the arguments would change the order their calls run in; rewrite it by hand")
				}
			}
			if from := order[i]; from != i {
				edits = append(edits, Edit{at[i].a, at[i].b, c.src.Text[at[from].a:at[from].b]})
			}
		}
		return edits, nil
	}
}

// planTail renames the call and wraps its last len(fields) arguments in an
// opts literal, each named by its field.
func planTail(arity int, to, opts string, fields []string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		if err := c.wantArgs(arity); err != nil {
			return nil, err
		}
		e, err := c.calleeEdit(to)
		if err != nil {
			return nil, err
		}
		edits := []Edit{e}
		tail := c.site.Call.Args[arity-len(fields):]
		for i, x := range tail {
			a, b, err := c.src.span(x)
			if err != nil {
				return nil, err
			}
			before := fields[i] + ": "
			if i == 0 {
				before = c.p + "." + opts + "{" + before
			}
			edits = append(edits, Edit{a, a, before})
			if i == len(tail)-1 {
				edits = append(edits, Edit{b, b, "}"})
			}
		}
		return edits, nil
	}
}
