// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import "testing"

// TestChannelSendMoveKeepsValueSemantics (M31.11): a value sent on its last
// use moves into the channel and a received value is bound without a copy, yet
// every program prints what a copy-everywhere channel prints: a sender that
// reads or writes its variable after the send, a receiver that changes what it
// got, and a one-slot channel used as a shared cell.
func TestChannelSendMoveKeepsValueSemantics(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"written after the send", `
func run() {
    def ch as channel of list of int init channel.make(1);
    def v as list of int init [1, 2];
    $v[] = 3;
    channel.send($ch, $v);
    $v[0] = 99;
    def got as list of int init channel.recv($ch);
    io.printf("sent=%a kept=%a\n", $got, $v);
    return;
}
run();`, "sent=[1, 2, 3] kept=[99, 2, 3]\n"},

		{"moved on its last use, then changed by the receiver", `
func put(ch as channel of list of int) {
    def v as list of int init [1, 2];
    $v[] = 3;
    channel.send($ch, $v);
    return;
}
func run() {
    def ch as channel of list of int init channel.make(2);
    put($ch);
    put($ch);
    def a as list of int init channel.recv($ch);
    $a[0] = 7;
    def b as list of int init channel.recv($ch);
    io.printf("a=%a b=%a\n", $a, $b);
    return;
}
run();`, "a=[7, 2, 3] b=[1, 2, 3]\n"},

		{"a shared cell taken and put back", `
def struct State { rows as int, seen as list of string };
func step(cell as channel of State, s as string) {
    def st as State init channel.recv($cell);
    $st.rows = $st.rows + 1;
    $st.seen[] = $s;
    channel.send($cell, $st);
    return;
}
func run() {
    def cell as channel of State init channel.make(1);
    channel.send($cell, State{rows: 0, seen: []});
    def copy as channel of State init $cell;
    for (def s in ["a", "b", "c"]) {
        step($copy, $s);
    }
    def st as State init channel.recv($cell);
    io.printf("%d %a\n", $st.rows, $st.seen);
    return;
}
run();`, "3 [a, b, c]\n"},

		{"a top-level variable is still copied", `
def v as list of int init [1];
def ch as channel of list of int init channel.make(1);
channel.send($ch, $v);
$v[] = 2;
io.printf("%a %a\n", channel.recv($ch), $v);`, "[1] [1, 2]\n"},

		{"sent from a loop", `
func run() {
    def ch as channel of list of int init channel.make(3);
    def v as list of int init [0];
    for (def k in 0..3) {
        $v[0] = $k;
        channel.send($ch, $v);
    }
    io.printf("%a %a %a\n", channel.recv($ch), channel.recv($ch), channel.recv($ch));
    return;
}
run();`, "[0] [1] [2]\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runChan(t, "use io;\nuse channel;\n"+tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}
}
