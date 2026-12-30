# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# transport_test.j - white-box tests for transport.j. Run with:
#
#     jennifer test modules/transport_test.j
#
# The overlay splices transport.j in front, so the `Security` enum and its
# variants are reachable by bare name.
use testing;

func testIsLoopback() {
    for (def host in ["localhost", "LocalHost", "127.0.0.1", "127.255.0.9", "::1", "[::1]"]) {
        testing.assertTrue(isLoopback($host));
    }
    for (def host in [
        "",
        "192.0.2.7",
        "127.0.0.1.example.com",
        "127.0.0.256",
        "localhost.example",
        "10.0.0.1",
        "0.0.0.0",
        "[::ffff:127.0.0.1]",
        "128.0.0.1"
    ]) {
        testing.assertFalse(isLoopback($host));
    }
}

func testEncrypted() {
    testing.assertFalse(encrypted(Security.None));
    testing.assertTrue(encrypted(Security.Tls));
    testing.assertTrue(encrypted(Security.Starttls));
}

func testEquality() {
    def s as Security init Security.Tls;
    testing.assertTrue($s == Security.Tls);
    testing.assertFalse($s == Security.None);
    testing.assertFalse($s == Security.Starttls);
}

# The zero value of an enum is its first declared variant (None = plaintext).
func testZeroIsNone() {
    def s as Security;
    testing.assertTrue($s == Security.None);
}

# A match over a Security parameter covers every variant.
func modeName(s as Security) {
    match ($s) {
        when None { return "none"; }
        when Tls { return "tls"; }
        when Starttls { return "starttls"; }
    }
    return "?";
}

func testMatchDispatch() {
    testing.assertEqual(modeName(Security.None), "none");
    testing.assertEqual(modeName(Security.Tls), "tls");
    testing.assertEqual(modeName(Security.Starttls), "starttls");
}

# --- received-data cap ---

func testCheckReceiveSizeWithin() {
    testing.assertEqual(MAX_RECEIVED_BYTES, 67108864);
    # at or under the cap: no throw
    checkReceiveSize(0, "x");
    checkReceiveSize(1000, "x");
    checkReceiveSize(MAX_RECEIVED_BYTES, "x");
}

func testCheckReceiveSizeOver() {
    def threw as bool init false;
    def kind as string init "";
    try {
        checkReceiveSize(MAX_RECEIVED_BYTES + 1, "amqp message body");
    } catch (e) {
        $threw = true;
        $kind = $e.kind;
    }
    testing.assertTrue($threw);
    testing.assertEqual($kind, "limit");
}

func testCheckReceiveSizeNegative() {
    def threw as bool init false;
    try {
        checkReceiveSize(-1, "y");
    } catch (e) {
        $threw = true;
    }
    testing.assertTrue($threw);
}

func testDeadlines() {
    testing.assertEqual(deadlineIn(0).atMs, 0);
    testing.assertEqual(deadlineIn(math.MAX_INT).atMs, 0);
    testing.assertThrowsArgs("deadlineIn", [-1], "transport");
    def none as Deadline;
    testing.assertEqual(timeLeft($none, 0, "x"), 0);
    testing.assertEqual(timeLeft($none, 50, "x"), 50);
    def far as Deadline init deadlineIn(100000);
    testing.assertEqual(timeLeft($far, 50, "x"), 50);
    testing.assertTrue(timeLeft($far, 0, "x") > 50000);
    testing.assertTrue(timeLeft($far, 200000, "x") <= 100000);
    testing.assertThrowsArgs("timeLeft", [Deadline{atMs: 1}, 50, "x"], "timeout");
}
