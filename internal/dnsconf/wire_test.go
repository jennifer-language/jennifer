// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package dnsconf

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// rr appends one resource record: owner (wire form), type, class IN, TTL 0,
// rdata.
func rr(b, owner []byte, rtype uint16, rdata []byte) []byte {
	b = append(b, owner...)
	b = binary.BigEndian.AppendUint16(b, rtype)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(rdata)))
	return append(b, rdata...)
}

// replyMsg is a reply to id with the given question count (each the same
// question) and answer records.
func replyMsg(id uint16, qd int, qname string, qtype, qclass uint16, answers ...[]byte) []byte {
	b := make([]byte, headerLen)
	binary.BigEndian.PutUint16(b, id)
	binary.BigEndian.PutUint16(b[2:], 0x8180)
	binary.BigEndian.PutUint16(b[4:], uint16(qd))
	binary.BigEndian.PutUint16(b[6:], uint16(len(answers)))
	for i := 0; i < qd; i++ {
		b = appendName(b, qname)
		b = binary.BigEndian.AppendUint16(b, qtype)
		b = binary.BigEndian.AppendUint16(b, qclass)
	}
	for _, a := range answers {
		b = append(b, a...)
	}
	return b
}

// TestParseReplyChecksQuestionAndOwners: the reply must echo the question,
// and only records about the name asked (or its CNAME chain) count.
func TestParseReplyChecksQuestionAndOwners(t *testing.T) {
	ptr := []byte{0xC0, headerLen} // the question's name
	ip := func(s string) []byte { return netip.MustParseAddr(s).AsSlice() }
	a := func(owner []byte, s string) []byte { return rr(nil, owner, typeA, ip(s)) }

	for _, c := range []struct {
		name string
		msg  []byte
	}{
		{"no question", replyMsg(7, 0, "", 0, 0, a(appendName(nil, "x.test"), "192.0.2.1"))},
		{"two questions", replyMsg(7, 2, "x.test", typeA, classIN)},
		{"other name", replyMsg(7, 1, "y.test", typeA, classIN)},
		{"other type", replyMsg(7, 1, "x.test", typeAAAA, classIN)},
		{"other class", replyMsg(7, 1, "x.test", typeA, 3)},
		{"forward pointer", replyMsg(7, 1, "x.test", typeA, classIN, a([]byte{0xC0, 0xFF}, "192.0.2.1"))},
	} {
		if _, err := parseReply(c.msg, 7, "x.test", typeA); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}

	// A record for another owner is ignored; the CNAME chain is followed,
	// through compressed names.
	msg := replyMsg(7, 1, "x.test", typeA, classIN)
	msg = rr(msg, ptr, typeA, ip("192.0.2.1"))
	msg = rr(msg, appendName(nil, "evil.test"), typeA, ip("203.0.113.66"))
	cnameAt := len(msg) + 12 // the CNAME's rdata: its target's name
	msg = rr(msg, ptr, typeCNAME, appendName(nil, "alias.test"))
	msg = rr(msg, []byte{0xC0, byte(cnameAt)}, typeA, ip("192.0.2.2"))
	binary.BigEndian.PutUint16(msg[6:], 4)
	got, err := parseReply(msg, 7, "X.Test.", typeA)
	if err != nil {
		t.Fatal(err)
	}
	var addrs []string
	for _, ad := range got.addrs {
		addrs = append(addrs, ad.String())
	}
	if want := []string{"192.0.2.1", "192.0.2.2"}; !reflect.DeepEqual(addrs, want) {
		t.Errorf("addrs %v, want %v", addrs, want)
	}
}

// TestHostsNameWithSearchDomain: a hosts entry applies to the name as
// written only. A listed name with a search domain appended is the DNS's to
// answer (the stub forwards it), and HostsLookup gives the file's addresses
// for the name itself, before Go's resolver and its search list run.
func TestHostsNameWithSearchDomain(t *testing.T) {
	f := startFakeDNS(t)
	h := parseHosts([]byte("10.9.9.9 myhost\n2001:db8::9 myhost\n10.8.8.8 other\n"))
	for _, name := range []string{"myhost.corp.example", "MyHost.lan"} {
		_ = answerQuery(buildQuery(9, name, typeA), []string{f.addr}, h, false, time.Now().Add(testslow.Scale(2*time.Second)))
	}
	f.mu.Lock()
	if want := []string{"myhost.corp.example", "myhost.lan"}; !reflect.DeepEqual(lowerAll(f.queries), want) {
		t.Errorf("the server saw %v, want %v", f.queries, want)
	}
	f.mu.Unlock()

	file := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(file, []byte("2001:db8::9 myhost\n10.9.9.9 myhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &stub{conf: Config{Hosts: File{Path: file, Source: SourceEnv}}}
	old := hostsStub
	hostsStub = func() *stub { return s }
	t.Cleanup(func() { hostsStub = old })
	addrs, ok := HostsLookup("MyHost.")
	if !ok || len(addrs) != 2 || addrs[0].String() != "10.9.9.9" || addrs[1].String() != "2001:db8::9" {
		t.Errorf("HostsLookup(MyHost.) = %v, %v; want 10.9.9.9 then 2001:db8::9", addrs, ok)
	}
	if _, ok := HostsLookup("myhost.corp.example"); ok {
		t.Error("a search variant of a listed name is not the file's")
	}
	hostsStub = func() *stub { return nil }
	if _, ok := HostsLookup("myhost"); ok {
		t.Error("without a chosen hosts file, HostsLookup leaves the name to Go")
	}
}

func lowerAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strings.ToLower(strings.TrimSuffix(x, "."))
	}
	return out
}

// TestHostsAnswerBounded: names that are not valid DNS names are skipped,
// and an answer too large for one message is cut and marked truncated.
func TestHostsAnswerBounded(t *testing.T) {
	long := strings.Repeat("a", 64)
	h := parseHosts([]byte("10.0.0.1 a..b " + long + ".test ok.test\n"))
	if _, ok := h.byName["a..b"]; ok {
		t.Error("an empty label is skipped")
	}
	if _, ok := h.byName[long+".test"]; ok {
		t.Error("a 64-byte label is skipped")
	}
	if got := h.byAddr["1.0.0.10.in-addr.arpa"]; !reflect.DeepEqual(got, []string{"ok.test"}) {
		t.Errorf("PTR names %v", got)
	}

	var sb strings.Builder
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&sb, "2001:db8::%x big.test\n", i+1)
	}
	h = parseHosts([]byte(sb.String()))
	q := buildQuery(1, "big.test", typeAAAA)
	pq, err := parseQuestion(q)
	if err != nil {
		t.Fatal(err)
	}
	resp := fromHosts(q, pq, h)
	if len(resp) > maxMessage {
		t.Fatalf("reply of %d bytes", len(resp))
	}
	if resp[2]&0x02 == 0 {
		t.Error("a cut reply is marked truncated")
	}
	an := int(binary.BigEndian.Uint16(resp[6:]))
	if an == 0 || len(q)+an*28 != len(resp) {
		t.Errorf("%d answers in %d bytes", an, len(resp))
	}
}
