# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * The SASL authentication mechanisms shared by the mail clients (`smtp` / `pop`
 * / `imap`). These format the client tokens; the protocol clients run the
 * mechanism-specific wire dialogue (SMTP `AUTH`, IMAP `AUTHENTICATE`, POP3
 * `AUTH`) around them. No networking; TinyGo-clean, so it runs on both binaries.
 *
 * - **Simple encoders** (`plain`, `loginUser` / `loginPass`, `bearer`) - one
 *   base64 token per step. `bearer` builds the SASL XOAUTH2 response from an
 *   OAuth2 bearer token (named for the token it carries; "XOAUTH2" is the
 *   mechanism string the client sends).
 * - **Challenge-response** (`cram`, and the `SCRAM` family) - keyed by the
 *   `hash` / `crypto` libraries. `cram` (CRAM-MD5, RFC 2195) answers a server
 *   challenge in one step. SCRAM is a multi-step exchange over a `Scram` handle:
 *   `scramStart` ->
 *   `scramClientFirst` (send), receive server-first -> `scramClientFinal` +
 *   `scramFinalToken` (send), receive server-final -> `scramVerify` (checks the
 *   server signature, so a MITM without the password is caught). Mechanism
 *   "sha1" is SCRAM-SHA-1, "sha256" is SCRAM-SHA-256. The server's iteration
 *   count must be 4096..1000000, and a mandatory extension (`m=`) fails the
 *   exchange. SASLprep (RFC 4013) is not applied: credentials are used as given.
 * @module sasl
 * @example
 * import "sasl.j" as sasl;
 * def token as string init sasl.plain("me@example.com", "secret");
 * def accessToken as string init "ya29.a0AfH6SM...";
 * def xo as string init sasl.bearer("me@gmail.com", $accessToken);
 */
use convert;
use encoding;
use strings;
use hash;
use crypto;
use binary;

# baseEncode is base64 of a string's UTF-8 bytes.
func baseEncode(s as string) {
    return encoding.toText("base64", encoding.encode("utf-8", $s));
}

# refuseSeparator throws when a value holds the character that separates the
# fields of its message.
func refuseSeparator(name as string, what as string, value as string, sep as string) as null {
    if (strings.contains($value, $sep)) {
        throw Error{
            kind: "sasl",
            message: "sasl." + $name + ": the " + $what + " holds the field separator character"
        };
    }
}

/**
 * Build the SASL PLAIN response: base64 of "\0user\0pass".
 * @param user {string} the login username
 * @param pass {string} the login password
 * @return {string} the base64-encoded PLAIN token
 * @throws {Error} kind "sasl" for a NUL in the username or password, which would end the field
 */
export func plain(user as string, pass as string) as string {
    refuseSeparator("plain", "username", $user, "\0");
    refuseSeparator("plain", "password", $pass, "\0");
    return baseEncode("\0" + $user + "\0" + $pass);
}

/**
 * Build the username step of SASL LOGIN (a server sends the "Username:" prompt).
 * @param user {string} the login username
 * @return {string} the base64-encoded username
 */
export func loginUser(user as string) as string {
    return baseEncode($user);
}

/**
 * Build the password step of SASL LOGIN (a server sends the "Password:" prompt).
 * @param pass {string} the login password
 * @return {string} the base64-encoded password
 */
export func loginPass(pass as string) as string {
    return baseEncode($pass);
}

/**
 * Build the SASL XOAUTH2 response for an OAuth2 bearer token:
 * base64("user=" user 0x01 "auth=Bearer " token 0x01 0x01). This is how Google
 * and Microsoft 365 authenticate mail (both have retired password auth).
 * @param user {string} the account username
 * @param token {string} the OAuth2 bearer access token
 * @return {string} the base64-encoded XOAUTH2 response
 * @throws {Error} kind "sasl" for a 0x01 in the username or token, which would end the field
 */
export func bearer(user as string, token as string) as string {
    def sep as string init "\u0001"; # the SASL control-A separator
    refuseSeparator("bearer", "username", $user, $sep);
    refuseSeparator("bearer", "token", $token, $sep);
    def raw as string init "user=" + $user + $sep + "auth=Bearer " + $token + $sep + $sep;
    return baseEncode($raw);
}

# --- mechanism negotiation --------------------------------------------------

# hasMech reports whether `name` is among `mechs`, compared case-insensitively.
func hasMech(mechs as list of string, name as string) {
    for (def m in $mechs) {
        if (strings.upper($m) == $name) {
            return true;
        }
    }
    return false;
}

/**
 * Choose the strongest password mechanism this module implements from the list
 * a server advertises, returned as the `auth` token a mail client uses:
 * "scram-sha-256" > "scram-sha-1", or "" when the server offers neither (the
 * caller then falls back to its protocol default - PLAIN / LOGIN / USER-PASS -
 * under TLS). CRAM-MD5 is never auto-selected: it is weak, so a caller names it.
 * XOAUTH2 is never auto-selected: it needs a bearer token, not a
 * password.
 * @param advertised {list of string} the mechanism names the server advertises (any case)
 * @return {string} the chosen auth token, or "" for the protocol default
 */
export func negotiate(advertised as list of string) as string {
    if (hasMech($advertised, "SCRAM-SHA-256")) {
        return "scram-sha-256";
    }
    if (hasMech($advertised, "SCRAM-SHA-1")) {
        return "scram-sha-1";
    }
    return "";
}

# --- CRAM-MD5 ---------------------------------------------------------------

/**
 * Build the CRAM-MD5 response (RFC 2195): base64 of "user <hex>", where <hex>
 * is the lowercase HMAC-MD5 of the server's (base64-encoded) challenge keyed by
 * the password. A one-step challenge-response mechanism. Named `cram`; the wire
 * mechanism is "CRAM-MD5".
 * @param user {string} the login username
 * @param pass {string} the login password
 * @param challenge {string} the server's base64-encoded challenge
 * @return {string} the base64-encoded CRAM-MD5 response
 * @throws {Error} kind "sasl" when the challenge is not base64
 */
export func cram(user as string, pass as string, challenge as string) as string {
    def raw as bytes init serverBytes($challenge);
    def mac as bytes init hash.hmac("md5", $raw, encoding.encode("utf-8", $pass));
    return baseEncode($user + " " + encoding.toText("hex", $mac));
}

# --- SCRAM (RFC 5802 / RFC 7677) --------------------------------------------

/**
 * The state of an in-progress SCRAM exchange, threaded through the four calls.
 * Value-semantic: each step returns an updated copy.
 * @field algo {string} the hash mechanism: "sha1" (SCRAM-SHA-1) or "sha256" (SCRAM-SHA-256)
 * @field clientNonce {string} the client-generated nonce
 * @field clientFirstBare {string} the client-first message without the gs2 header
 * @field clientFinal {string} the client-final message (set by scramClientFinal)
 * @field serverSig {string} the base64 ServerSignature to expect (set by scramClientFinal)
 */
export def struct Scram {
    algo as string,
    clientNonce as string,
    clientFirstBare as string,
    clientFinal as string,
    serverSig as string
};

# MAX_ITERATIONS caps the server-chosen PBKDF2 count (servers use 4096-10000;
# 1M SHA-256 rounds take well under a second).
def const MAX_ITERATIONS as int init 1000000;

# MIN_ITERATIONS is the floor RFC 7677 sets for SCRAM-SHA-256 ("at least
# 4096"), applied to every SCRAM hash: a lower count from the server is a
# downgrade that makes a captured exchange cheap to brute-force.
def const MIN_ITERATIONS as int init 4096;

# baseDecode decodes a server's base64 wire token back to its text. A token
# that is not base64, or not UTF-8 once decoded, is a malformed server message:
# kind "sasl", like every other fault in one (not kind "encoding").
func baseDecode(s as string) {
    def raw as bytes init serverBytes($s);
    try {
        return encoding.decode("utf-8", $raw);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
    }
    throw Error{kind: "sasl", message: "sasl: the server sent a token that is not UTF-8"};
}

# serverBytes decodes a server's base64 token; bad base64 is kind "sasl".
func serverBytes(s as string) {
    try {
        return encoding.fromText("base64", $s);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
    }
    throw Error{kind: "sasl", message: "sasl: the server sent a token that is not base64"};
}

# scramEscape encodes the two characters SCRAM reserves in a username: `=` and
# `,` become `=3D` and `=2C` (RFC 5802 saslname).
func scramEscape(s as string) {
    def out as string init strings.replace($s, "=", "=3D");
    return strings.replace($out, ",", "=2C");
}

# hmacStr is HMAC(key, message) over a string message, in the SCRAM hash.
func hmacStr(key as bytes, msg as string, algo as string) {
    return hash.hmac($algo, encoding.encode("utf-8", $msg), $key);
}

# scramAttr returns the value of attribute `key` in a comma-separated SCRAM
# message ("k=value,..."), or "" when absent.
func scramAttr(msg as string, key as string) {
    def prefix as string init $key + "=";
    for (def p in strings.split($msg, ",")) {
        if (strings.startsWith($p, $prefix)) {
            return $p[len($prefix)..];
        }
    }
    return "";
}

# hashLen is the digest length in bytes for a SCRAM hash mechanism.
func hashLen(algo as string) {
    if ($algo == "sha256") {
        return 32;
    }
    if ($algo == "sha512") {
        return 64;
    }
    return 20;
}

# scramStartNonce builds the SCRAM state with an explicit client nonce; the
# public scramStart supplies a crypto-grade one. Split out so a white-box test
# can pin the RFC's nonce and check the exact wire bytes. An unknown `algo` is
# an error here, not later in scramClientFinal, so a misplaced argument fails
# before anything is sent.
func scramStartNonce(algo as string, user as string, nonce as string) {
    if (not ($algo == "sha1" or $algo == "sha256" or $algo == "sha512")) {
        throw Error{
            kind: "sasl",
            message: "sasl: unknown SCRAM algorithm '" + $algo + "' (want sha1, sha256 or sha512)"
        };
    }
    def bare as string init "n=" + scramEscape($user) + ",r=" + $nonce;
    return Scram{
        algo: $algo,
        clientNonce: $nonce,
        clientFirstBare: $bare,
        clientFinal: "",
        serverSig: ""
    };
}

/**
 * Begin a SCRAM exchange: generate a crypto-grade client nonce and build the
 * initial state. `algo` selects the mechanism ("sha1", "sha256" or "sha512").
 * @param algo {string} "sha1" (SCRAM-SHA-1), "sha256" (SCRAM-SHA-256) or "sha512"
 * @param user {string} the login username
 * @return {Scram} the exchange state; pass it to scramClientFirst
 * @throws {Error} kind "sasl" on an unknown algorithm
 */
export func scramStart(algo as string, user as string) as Scram {
    return scramStartNonce($algo, $user, encoding.toText("base64", crypto.randBytes(18)));
}

/**
 * The base64 client-first message to send to the server (SASL initial response).
 * @param s {Scram} the exchange state from scramStart
 * @return {string} the base64-encoded client-first message
 */
export func scramClientFirst(s as Scram) as string {
    return baseEncode("n,," + $s.clientFirstBare);
}

/**
 * Process the server-first message and compute the client-final message. Derives
 * the salted password (PBKDF2 in the mechanism's hash), the client proof, and
 * the expected server signature; the returned state carries both.
 * @param s {Scram} the exchange state
 * @param serverFirst {string} the base64 server-first message
 * @param password {string} the login password
 * @return {Scram} the updated state; pass it to scramFinalToken and scramVerify
 * @throws {Error} kind "sasl" if the server-first is not base64 of UTF-8 text, carries a mandatory
 *   extension (`m=`, which RFC 5802 says the client must fail on), the server
 *   nonce does not extend the client nonce, the salt is empty, or the iteration
 *   count is not 4096..1000000 (RFC 7677's floor; the cap stops a hostile server
 *   stalling the client)
 */
export func scramClientFinal(s as Scram, serverFirst as string, password as string) as Scram {
    def sf as string init baseDecode($serverFirst);
    # RFC 5802 5.1: "m" is reserved for a mandatory extension the client does
    # not understand, so it must fail the exchange.
    for (def p in strings.split($sf, ",")) {
        if (strings.startsWith($p, "m=")) {
            throw Error{
                kind: "sasl",
                message: "sasl: server-first carries an unsupported mandatory extension (m=)"
            };
        }
    }
    def rnonce as string init scramAttr($sf, "r");
    if (len($rnonce) <= len($s.clientNonce) or not strings.startsWith($rnonce, $s.clientNonce)) {
        throw Error{kind: "sasl", message: "sasl: server nonce does not extend the client nonce"};
    }
    def salt as bytes init serverBytes(scramAttr($sf, "s"));
    if (len($salt) == 0) {
        throw Error{kind: "sasl", message: "sasl: server-first has no salt"};
    }
    def iters as int init 0;
    try {
        $iters = convert.toInt(scramAttr($sf, "i"));
    } catch (e) {
        $iters = 0;
    }
    # The server picks the count; bound it so a hostile one cannot stall the
    # client in PBKDF2, nor downgrade it below RFC 7677's floor.
    if ($iters < MIN_ITERATIONS or $iters > MAX_ITERATIONS) {
        throw Error{
            kind: "sasl",
            message: "sasl: iteration count must be {MIN_ITERATIONS}..{MAX_ITERATIONS}, got \"" +
                scramAttr($sf, "i") + "\""
        };
    }
    def salted as bytes init crypto.deriveKey(
        "pbkdf2-" + $s.algo,
        encoding.encode("utf-8", $password),
        $salt,
        hashLen($s.algo),
        crypto.KdfParams{iterations: $iters});
    def clientKey as bytes init hmacStr($salted, "Client Key", $s.algo);
    def storedKey as bytes init hash.compute($s.algo, $clientKey);
    def finalNoProof as string init "c=biws,r=" + $rnonce;
    def authMessage as string init $s.clientFirstBare + "," + $sf + "," + $finalNoProof;
    def clientSig as bytes init hmacStr($storedKey, $authMessage, $s.algo);
    def proof as bytes init binary.bitXor($clientKey, $clientSig);
    def serverKey as bytes init hmacStr($salted, "Server Key", $s.algo);
    def serverSig as bytes init hmacStr($serverKey, $authMessage, $s.algo);
    def out as Scram init $s;
    $out.clientFinal = $finalNoProof + ",p=" + encoding.toText("base64", $proof);
    $out.serverSig = encoding.toText("base64", $serverSig);
    return $out;
}

/**
 * The base64 client-final message to send (after scramClientFinal).
 * @param s {Scram} the state returned by scramClientFinal
 * @return {string} the base64-encoded client-final message
 */
export func scramFinalToken(s as Scram) as string {
    return baseEncode($s.clientFinal);
}

/**
 * Verify the server-final message: the server's signature must match the one
 * derived in scramClientFinal (constant-time), proving the server also knows the
 * password. Reject the session on false.
 * @param s {Scram} the state returned by scramClientFinal
 * @param serverFinal {string} the base64 server-final message
 * @return {bool} true if the server signature verifies
 * @throws {Error} kind "sasl" when the server-final is not base64 of UTF-8 text
 */
export func scramVerify(s as Scram, serverFinal as string) as bool {
    if ($s.serverSig == "") {
        return false;
    }
    def v as string init scramAttr(baseDecode($serverFinal), "v");
    return hash.equal(encoding.encode("utf-8", $v), encoding.encode("utf-8", $s.serverSig));
}
