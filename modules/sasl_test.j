# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# sasl_test.j - white-box tests for sasl.j. Run with:
#
#     jennifer test modules/sasl_test.j
#
# The overlay splices sasl.j in front of this file, so the tests reach its
# private helpers (baseEncode) by bare identifier alongside the exported
# encoders. Reference base64 values were computed independently.
use encoding;
use testing;

func testBaseEncode() {
    testing.assertEqual(baseEncode("hello"), "aGVsbG8=");
    testing.assertEqual(baseEncode(""), "");
}

func testPlain() {
    # base64("\0user\0pass")
    testing.assertEqual(plain("user", "pass"), "AHVzZXIAcGFzcw==");
}

# A field that holds the message's separator would move the field borders.
func nulUser() {
    plain("bob\0x", "pw");
}
func nulPass() {
    plain("bob", "p\0w");
}
func ctrlUser() {
    bearer("me\u0001auth=Bearer other", "t");
}
func ctrlToken() {
    bearer("me", "t\u0001");
}
func testSeparatorsAreRefused() {
    for (def name in ["nulUser", "nulPass", "ctrlUser", "ctrlToken"]) {
        testing.assertThrows($name, "sasl");
    }
}

func testLoginSteps() {
    testing.assertEqual(loginUser("user"), "dXNlcg==");
    testing.assertEqual(loginPass("pass"), "cGFzcw==");
}

func testBearer() {
    # SASL XOAUTH2: base64("user=...\x01auth=Bearer ...\x01\x01")
    testing.assertEqual(
        bearer("me@gmail.com", "ya29.TOKEN"),
        "dXNlcj1tZUBnbWFpbC5jb20BYXV0aD1CZWFyZXIgeWEyOS5UT0tFTgEB");
}

# negotiate picks the strongest supported password mechanism, case-insensitively,
# and never auto-selects XOAUTH2 (a token, not a password).
func testNegotiate() {
    testing.assertEqual(
        negotiate(["PLAIN", "LOGIN", "CRAM-MD5", "SCRAM-SHA-1", "SCRAM-SHA-256"]),
        "scram-sha-256");
    testing.assertEqual(negotiate(["cram-md5", "scram-sha-1"]), "scram-sha-1");
    testing.assertEqual(negotiate(["PLAIN", "CRAM-MD5"]), "cram");
    testing.assertEqual(negotiate(["PLAIN", "LOGIN"]), "");
    testing.assertEqual(negotiate([]), "");
    # XOAUTH2 is advertised but must not be auto-picked (needs a token).
    testing.assertEqual(negotiate(["PLAIN", "XOAUTH2"]), "");
}

# CRAM-MD5, RFC 2195 worked example: user "tim", password "tanstaaftanstaaf",
# the challenge below -> "tim b913a602c7eda7a495b4e6e7334d3890".
func testCramVector() {
    def challenge as string init baseEncode("<1896.697170952@postoffice.reston.mci.net>");
    def resp as string init baseDecode(cram("tim", "tanstaaftanstaaf", $challenge));
    testing.assertEqual($resp, "tim b913a602c7eda7a495b4e6e7334d3890");
}

# SCRAM-SHA-1, the RFC 5802 section 5 worked example: user "user", password
# "pencil", the client nonce pinned so the exact wire bytes are checked.
func testScramShaOne() {
    def st as Scram init scramStartNonce("sha1", "user", "fyko+d2lbbFgONRv9qkxdawL");
    testing.assertEqual(baseDecode(scramClientFirst($st)), "n,,n=user,r=fyko+d2lbbFgONRv9qkxdawL");
    def serverFirst as string init baseEncode("r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j," +
        "s=QSXCR+Q6sek8bf92,i=4096");
    $st = scramClientFinal($st, $serverFirst, "pencil");
    testing.assertEqual(
        $st.clientFinal,
        "c=biws,r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,p=v0X8v3Bz2T0CJGbJQyF0X+HI4Ts=");
    # The server proves it too: v= must verify, a wrong one must not.
    testing.assertTrue(scramVerify($st, baseEncode("v=rmF9pqV8S7suAoZWja4dJRkFsKQ=")));
    testing.assertFalse(scramVerify($st, baseEncode("v=AAAAAAAAAAAAAAAAAAAAAAAAAAA=")));
}

# SCRAM-SHA-256, the RFC 7677 section 3 worked example (same user/password).
func testScramShaTwoFiftySix() {
    def st as Scram init scramStartNonce("sha256", "user", "rOprNGfwEbeRWgbNEkqO");
    def serverFirst as string init baseEncode("r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$" +
        "k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096");
    $st = scramClientFinal($st, $serverFirst, "pencil");
    testing.assertEqual(
        $st.clientFinal,
        "c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0," +
            "p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=");
    testing.assertTrue(scramVerify(
        $st,
        baseEncode("v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4=")));
}

# A server nonce that does not extend the client nonce is a MITM signal.
func testScramRejectsBadServerNonce() {
    def st as Scram init scramStartNonce("sha256", "user", "clientNonceXYZ");
    def threw as bool init false;
    try {
        scramClientFinal(
            $st,
            baseEncode("r=totallyDifferent,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"),
            "pencil");
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "sasl");
    }
    testing.assertTrue($threw);
}

func sf(msg as string) {
    return encoding.toText("base64", encoding.encode("utf-8", $msg));
}
func hugeIters() {
    return scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("r=abcdef,s=c2FsdA==,i=2000000000"),
        "p");
}
func badIters() {
    return scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("r=abcdef,s=c2FsdA==,i=x"),
        "p");
}
func noSalt() {
    return scramClientFinal(scramStartNonce("sha256", "u", "abc"), sf("r=abcdef,i=4096"), "p");
}
func sameNonce() {
    return scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("r=abc,s=c2FsdA==,i=4096"),
        "p");
}
func lowIters() {
    return scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("r=abcdef,s=c2FsdA==,i=4095"),
        "p");
}
func mandatoryExt() {
    return scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("m=ext,r=abcdef,s=c2FsdA==,i=4096"),
        "p");
}
# RFC 7677's 4096 floor holds (4095 is a downgrade), and a server-first with a
# mandatory extension (m=) fails the exchange as RFC 5802 requires.
func testServerFirstFloorAndMandatoryExtension() {
    testing.assertThrows("lowIters", "sasl");
    testing.assertThrows("mandatoryExt", "sasl");
    testing.assertEqual(
        len(scramClientFinal(
            scramStartNonce("sha256", "u", "abc"),
            sf("r=abcdef,s=c2FsdA==,i=4096"),
            "p").serverSig) > 0,
        true);
}

# A hostile server-first cannot stall the client or skip the nonce / salt.
func testServerFirstGuards() {
    testing.assertThrows("hugeIters", "sasl");
    testing.assertThrows("badIters", "sasl");
    testing.assertThrows("noSalt", "sasl");
    testing.assertThrows("sameNonce", "sasl");
    # verify before a final step never passes
    testing.assertFalse(scramVerify(scramStartNonce("sha256", "u", "abc"), sf("v=")));
}

# scramStart rejects an unknown algorithm before anything is sent, so a call
# with user and algorithm swapped fails at once.
func scramSwapped() {
    scramStart("alice", "sha256");
}

func testScramStartRejectsUnknownAlgo() {
    testing.assertThrows("scramSwapped", "sasl");
    testing.assertEqual(scramStart("sha512", "u").algo, "sha512");
}

# A server token that is not base64, or not UTF-8 once decoded, is kind
# "sasl" like every other malformed server message (not "encoding", which the
# mail clients would pass on as is).
func firstNotBase64() {
    scramClientFinal(scramStartNonce("sha256", "u", "abc"), "!!!", "p");
}
func firstNotUtf8() {
    scramClientFinal(scramStartNonce("sha256", "u", "abc"), "//4=", "p");
}
func saltNotBase64() {
    scramClientFinal(scramStartNonce("sha256", "u", "abc"), sf("r=abcdef,s=!!,i=4096"), "p");
}
func cramNotBase64() {
    cram("u", "p", "not base64!");
}
func finalNotBase64() {
    def st as Scram init scramClientFinal(
        scramStartNonce("sha256", "u", "abc"),
        sf("r=abcdef,s=c2FsdA==,i=4096"),
        "p");
    scramVerify($st, "***");
}
func testServerTokenNotBase64IsSasl() {
    testing.assertThrows("firstNotBase64", "sasl");
    testing.assertThrows("firstNotUtf8", "sasl");
    testing.assertThrows("saltNotBase64", "sasl");
    testing.assertThrows("cramNotBase64", "sasl");
    testing.assertThrows("finalNotBase64", "sasl");
}
