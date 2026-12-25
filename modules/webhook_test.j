# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# webhook_test.j - white-box tests for webhook.j's pure sign / verify. Run with:
#
#     jennifer test modules/webhook_test.j
#
# The overlay splices webhook.j in front, so these tests reach its private
# helpers (hexMac, equalConstantTime) and the exported sign / verify by bare
# identifier. A signed POST (`signedHeaders` through `http.post`) is verified
# against an in-process HTTP server in the Go suite (TestWebhookSend). webhook.j already
# `use`s hash / encoding / convert, so the overlay only adds testing / strings.
use testing;
use strings;

# The signature is GitHub's documented example (secret / payload / expected).
def const SECRET as string init "It's a Secret to Everybody";
def const PAYLOAD as string init "Hello, World!";
def const SIG as string init "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4" +
    "379c8b043e17";

func testSignVector() {
    testing.assertEqual(sign(PAYLOAD, SECRET), SIG);
}

func testHexMac() {
    # hexMac is the bare hex, no sha256= prefix.
    testing.assertEqual(
        hexMac(PAYLOAD, SECRET),
        "757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17");
}

func testVerifyValid() {
    testing.assertTrue(verify(PAYLOAD, SIG, SECRET));
}

func testVerifyCaseInsensitive() {
    # The hex digest and `sha256=` prefix are case-insensitive.
    testing.assertTrue(verify(PAYLOAD, strings.upper(SIG), SECRET));
}

func testVerifyWrongSecret() {
    testing.assertFalse(verify(PAYLOAD, SIG, "wrong"));
}

func testVerifyTamperedPayload() {
    testing.assertFalse(verify("Hello, World?", SIG, SECRET));
}

func testVerifyMalformedSignature() {
    testing.assertFalse(verify(PAYLOAD, "sha256=deadbeef", SECRET)); # wrong length
    testing.assertFalse(verify(PAYLOAD, "", SECRET)); # empty
    testing.assertFalse(verify(PAYLOAD, "notaprefix", SECRET)); # no sha256=
}

func testEqualConstantTime() {
    testing.assertTrue(equalConstantTime("abc", "abc"));
    testing.assertFalse(equalConstantTime("abc", "abd")); # same length, differs
    testing.assertFalse(equalConstantTime("abc", "ab")); # different length
    testing.assertTrue(equalConstantTime("", ""));
}

func testSignRoundTrip() {
    def s as string init sign('{"event":"push"}', "k3y");
    testing.assertTrue(strings.startsWith($s, "sha256="));
    testing.assertTrue(verify('{"event":"push"}', $s, "k3y"));
    testing.assertFalse(verify('{"event":"pull"}', $s, "k3y"));
}

# --- timestamped, replay-protected schemes ----------------------------------

def const TS as int init 1492774800; # a fixed unix timestamp for signing
def const NOW as int init 1492774830; # 30s later: within a 300s tolerance
def const OLD as int init 1492780800; # now 100 minutes later: beyond tolerance
def const BODY as string init '{"event":"payment"}';
def const TOL as int init 300;

func testStripeRoundTrip() {
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertTrue(strings.startsWith($h, "t=1492774800,v1="));
    testing.assertTrue(verifyStripe(BODY, $h, SECRET, TOL, NOW));
}

func testStripeTamperedBody() {
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertFalse(verifyStripe('{"event":"refund"}', $h, SECRET, TOL, NOW));
}

func testStripeWrongSecret() {
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertFalse(verifyStripe(BODY, $h, "wrong", TOL, NOW));
}

func testStripeReplayRejected() {
    # A correct signature whose timestamp is beyond tolerance is still rejected.
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertFalse(verifyStripe(BODY, $h, SECRET, TOL, OLD));
}

func testStripeMultipleV1() {
    # Extra v1= entries: valid if any matches; malformed / missing parts fail.
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertTrue(verifyStripe(BODY, $h + ",v1=deadbeef", SECRET, TOL, NOW));
    testing.assertFalse(verifyStripe(BODY, "v1=deadbeef", SECRET, TOL, NOW)); # no t=
    testing.assertFalse(verifyStripe(BODY, "t=1492774800", SECRET, TOL, NOW)); # no v1=
}

func testSlackRoundTrip() {
    def sig as string init signSlack(BODY, SECRET, TS);
    testing.assertTrue(strings.startsWith($sig, "v0="));
    testing.assertTrue(verifySlack(BODY, $sig, SECRET, TS, TOL, NOW));
}

func testSlackTamperedBody() {
    def sig as string init signSlack(BODY, SECRET, TS);
    testing.assertFalse(verifySlack('{"event":"refund"}', $sig, SECRET, TS, TOL, NOW));
}

func testSlackReplayRejected() {
    def sig as string init signSlack(BODY, SECRET, TS);
    testing.assertFalse(verifySlack(BODY, $sig, SECRET, TS, TOL, OLD));
}

func testGenericSha1Hex() {
    def sig as string init signTimestamped("sha1", "hex", BODY, SECRET, TS);
    testing.assertTrue(verifyTimestamped("sha1", "hex", BODY, $sig, SECRET, TS, TOL, NOW));
    testing.assertFalse(verifyTimestamped("sha1", "hex", "x", $sig, SECRET, TS, TOL, NOW));
    testing.assertFalse(verifyTimestamped("sha1", "hex", BODY, $sig, SECRET, TS, TOL, OLD));
}

func testGenericSha256Base64() {
    def sig as string init signTimestamped("sha256", "base64", BODY, SECRET, TS);
    testing.assertTrue(verifyTimestamped("sha256", "base64", BODY, $sig, SECRET, TS, TOL, NOW));
    testing.assertFalse(verifyTimestamped("sha256", "base64", "x", $sig, SECRET, TS, TOL, NOW));
    testing.assertFalse(verifyTimestamped("sha256", "base64", BODY, $sig, SECRET, TS, TOL, OLD));
}

func testFreshHelper() {
    testing.assertTrue(fresh(NOW, TS, TOL)); # 30s apart, within 300s
    testing.assertFalse(fresh(OLD, TS, TOL)); # far apart
    testing.assertTrue(fresh(TS, NOW, TOL)); # symmetric (future skew)
}

func emptySecretVerify() {
    return verify("body", sign("body", "x"), "");
}
func emptySecretSign() {
    return signStripe("body", "", 1);
}
func emptySecretVerifyBadSig() {
    return verify("body", "bogus", "");
}
func emptySecretStripeNoSig() {
    return verifyStripe("body", "t=1", "", 300, 1);
}
# An empty secret is a configuration error, not a key anyone can sign with.
# It throws even when the signature is malformed or missing, so a receiver
# with an unset secret fails loudly instead of rejecting every delivery.
func testEmptySecretRefused() {
    testing.assertThrows("emptySecretVerify", "webhook");
    testing.assertThrows("emptySecretSign", "webhook");
    testing.assertThrows("emptySecretVerifyBadSig", "webhook");
    testing.assertThrows("emptySecretStripeNoSig", "webhook");
}

# An extreme timestamp from the header is stale, not an integer overflow.
func testExtremeTimestampIsStale() {
    def ts as int init -9223372036854775807 - 1;
    def sig as string init signTimestamped("sha256", "hex", "b", "k", $ts);
    testing.assertFalse(verifyTimestamped("sha256", "hex", "b", $sig, "k", $ts, 300, 1700000000));
    testing.assertFalse(verifyStripe("b", "t=-9223372036854775808,v1=00", "k", 300, 1700000000));
}

# signedHeaders carries sign()'s value under the GitHub header name, alone.
func testSignedHeaders() {
    def h as map of string to string init signedHeaders(PAYLOAD, SECRET);
    testing.assertEqual(len($h), 1);
    testing.assertEqual($h["X-Hub-Signature-256"], SIG);
}

func emptySecretHeaders() {
    signedHeaders(PAYLOAD, "");
}

func testSignedHeadersRefusesEmptySecret() {
    testing.assertThrows("emptySecretHeaders", "webhook");
}

# Hex signatures are case-insensitive on every scheme; base64 is exact.
func testUppercaseHexAccepted() {
    def h as string init signStripe(BODY, SECRET, TS);
    def sig as string init $h[strings.indexOf($h, "v1=") + 3..];
    testing.assertTrue(verifyStripe(BODY, "t={TS},v1=" + strings.upper($sig), SECRET, TOL, NOW));
    def hex as string init signTimestamped("sha256", "hex", BODY, SECRET, TS);
    testing.assertTrue(
        verifyTimestamped("sha256", "hex", BODY, strings.upper($hex), SECRET, TS, TOL, NOW));
    def b64 as string init signTimestamped("sha256", "base64", BODY, SECRET, TS);
    testing.assertTrue(verifyTimestamped("sha256", "base64", BODY, $b64, SECRET, TS, TOL, NOW));
    testing.assertFalse(
        verifyTimestamped("sha256", "base64", BODY, strings.lower($b64), SECRET, TS, TOL, NOW));
}

# The names 0.31.0 deprecates give the same answers.
func testDeprecatedNames() {
    def h as string init signStripe(BODY, SECRET, TS);
    testing.assertEqual(stripeSign(SECRET, BODY, TS), $h);
    testing.assertTrue(stripeVerify(SECRET, BODY, $h, TOL, NOW));
    testing.assertFalse(stripeVerify(SECRET, BODY, $h, TOL, OLD));
    def s as string init signSlack(BODY, SECRET, TS);
    testing.assertEqual(slackSign(SECRET, BODY, TS), $s);
    testing.assertTrue(slackVerify(SECRET, BODY, TS, $s, TOL, NOW));
    testing.assertFalse(slackVerify(SECRET, BODY, TS, $s, TOL, OLD));
    def t as string init signTimestamped("sha1", "hex", BODY, SECRET, TS);
    testing.assertEqual(timestampedSign("sha1", "hex", SECRET, BODY, TS), $t);
    testing.assertTrue(timestampedVerify("sha1", "hex", SECRET, BODY, TS, $t, TOL, NOW));
    testing.assertFalse(timestampedVerify("sha1", "hex", SECRET, BODY, TS, $t, TOL, OLD));
}
