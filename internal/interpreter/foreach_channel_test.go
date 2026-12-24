// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// TestForEachChannelReceivesUntilClosed: each pass receives one value in send
// order; values sent before the close are still received; continue takes the
// next value; the loop ends only once the channel is closed and drained.
func TestForEachChannelReceivesUntilClosed(t *testing.T) {
	out, err := runChan(t, `
use io;
use task;
use channel;
def c as channel of int init channel.make(0);
def p as task of int init spawn {
    for (def i in 1..6) {
        channel.send($c, $i);
    }
    channel.close($c);
    return 0;
};
for (def x in $c) {
    if ($x == 2) {
        continue;
    }
    io.printf("%d ", $x);
}
task.wait($p);
def b as channel of string init channel.make(3);
channel.send($b, "x");
channel.send($b, "y");
channel.close($b);
for (def s in $b) {
    io.printf("%s ", $s);
}
for (def s in $b) {
    io.printf("never");
}
io.printf("end\n");
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "1 3 4 5 x y end\n" {
		t.Errorf("got %q", out)
	}
}

// TestForEachChannelBreakKeepsChannel: break leaves the loop with the channel
// open, and the values after the one received are still there; a return from
// a function's loop does the same.
func TestForEachChannelBreakKeepsChannel(t *testing.T) {
	out, err := runChan(t, `
use io;
use channel;
def c as channel of int init channel.make(4);
for (def i in 1..5) {
    channel.send($c, $i);
}
for (def x in $c) {
    io.printf("%d ", $x);
    break;
}
func firstEven(ch as channel of int) as int {
    for (def x in $ch) {
        if ($x % 2 == 0) {
            return $x;
        }
    }
    return -1;
}
io.printf("%d ", firstEven($c));
channel.send($c, 9);
channel.close($c);
for (def x in $c) {
    io.printf("%d ", $x);
}
io.printf("\n");
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "1 2 3 4 9 \n" {
		t.Errorf("got %q", out)
	}
}

// TestForEachChannelBodyClosedPropagates: a "closed" thrown by the body is an
// error like any other, not the end of the stream.
func TestForEachChannelBodyClosedPropagates(t *testing.T) {
	out, err := runChan(t, `
use io;
use channel;
def c as channel of int init channel.make(2);
channel.send($c, 1);
channel.send($c, 2);
try {
    for (def x in $c) {
        throw Error{kind: "closed", message: "peer went away"};
    }
    io.printf("loop ended\n");
} catch (e) {
    io.printf("%s: %s, %d left\n", $e.kind, $e.message, channel.size($c));
}
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "closed: peer went away, 1 left\n" {
		t.Errorf("got %q", out)
	}
}

// TestForEachChannelCancelParked: task.cancel wakes a spawn parked in the
// loop's receive with a catchable "cancelled", as channel.recv does.
func TestForEachChannelCancelParked(t *testing.T) {
	out, err := runChan(t, `
use io;
use task;
use channel;
def c as channel of int init channel.make(0);
def ready as channel of bool init channel.make(0);
def t as task of string init spawn {
    channel.send($ready, true);
    try {
        for (def x in $c) {
            return "got a value";
        }
    } catch (e) {
        return $e.kind;
    }
    return "loop ended";
};
channel.recv($ready);
task.cancel($t);
io.printf("%s\n", task.wait($t));
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "cancelled\n" {
		t.Errorf("got %q", out)
	}
}

// TestForEachChannelTypedVariable: the loop variable takes the channel's
// element type, so a struct received keeps its identity in a typed binding.
func TestForEachChannelTypedVariable(t *testing.T) {
	out, err := runChan(t, `
use io;
use channel;
def struct Job { id as int, name as string };
def c as channel of Job init channel.make(2);
channel.send($c, Job{id: 1, name: "a"});
channel.send($c, Job{id: 2, name: "b"});
channel.close($c);
func show(j as Job) as string { return $j.name; }
for (def j in $c) {
    def k as Job init $j;
    io.printf("%d %s ", $k.id, show($j));
}
io.printf("\n");
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "1 a 2 b \n" {
		t.Errorf("got %q", out)
	}
}

// TestForEachChannelErrors: a non-iterable source (null, as an uninitialized
// channel binding is) names channel among the accepted kinds.
func TestForEachChannelErrors(t *testing.T) {
	_, err := runChan(t, `
for (def x in null) {
}
`)
	if err == nil || !strings.Contains(err.Error(), "for-each requires a list, map, bytes or channel, got null") {
		t.Errorf("null source: %v", err)
	}
}

// TestForEachChannelCancelTakesNoValue: a cancelled task stops before the next
// receive, so the values it did not handle stay in the channel; and a task
// cancelled while it handles the last value of a closed channel ends its loop
// as usual, as there is no further pass.
func TestForEachChannelCancelTakesNoValue(t *testing.T) {
	out, err := runChan(t, `
use io;
use task;
use channel;
func consume(c as channel of int, self as channel of task of string) as string {
    def seen as int init 0;
    try {
        for (def x in $c) {
            $seen = $seen + 1;
            if ($seen == 1) {
                task.cancel(channel.recv($self));
            }
        }
    } catch (e) {
        return "{$e.kind} seen {$seen} left {channel.size($c)}";
    }
    return "ended seen {$seen}";
}
func start(c as channel of int) as task of string {
    def self as channel of task of string init channel.make(1);
    def t as task of string init spawn { return consume($c, $self); };
    channel.send($self, $t);
    return $t;
}
def five as channel of int init channel.make(5);
for (def i in 0..5) {
    channel.send($five, $i);
}
io.printf("%s\n", task.wait(start($five)));
def one as channel of int init channel.make(1);
channel.send($one, 1);
channel.close($one);
io.printf("%s\n", task.wait(start($one)));
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if out != "cancelled seen 1 left 4\nended seen 1\n" {
		t.Errorf("got %q", out)
	}
}
