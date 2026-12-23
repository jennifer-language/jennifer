// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"net/http/httptest"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned (M30.6): httpd.formParts parses once and keeps its
// parts as views of the request body, so each call must hand out copies that
// share nothing with the body, the cached parse or one another.
func TestOwnedResults(t *testing.T) {
	body := []byte("--XX\r\n" +
		"Content-Disposition: form-data; name=\"f\"; filename=\"a.txt\"\r\n" +
		"Content-Type: text/plain\r\n\r\nhello\r\n" +
		"--XX\r\nContent-Disposition: form-data; name=\"e\"\r\n\r\nvalue\r\n" +
		"--XX--\r\n")
	orig := string(body)
	r := httptest.NewRequest("POST", "/", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=XX")
	rs := &reqState{r: r, body: body, done: make(chan struct{}), status: 200}
	id := registerReq(rs)
	defer unregisterReq(id)
	req := makeRequest(id)
	// The body as a value, so the check sees a part sharing its backing.
	bodyVal := runtime.BytesVal(rs.body)
	ownedtest.Check(t, "httpd.formParts", ownedtest.Func(t, formPartsFn, req), req, bodyVal)
	// A third call after the mutation still sees the original parts.
	v, err := formPartsFn(noCtx, []Value{req})
	if err != nil || len(v.List()) != 2 {
		t.Fatalf("formParts after mutation: %v, %v", v, err)
	}
	if string(rs.body) != orig {
		t.Errorf("request body changed: %q", rs.body)
	}
}
