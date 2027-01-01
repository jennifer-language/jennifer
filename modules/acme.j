# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.32.0

/**
 * An ACME (RFC 8555) client: obtain and renew TLS certificates from Let's
 * Encrypt and compatible CAs. It drives the full flow - account registration, a
 * new order, HTTP-01 or DNS-01 challenge, CSR finalize, and certificate download
 * - over `http` + `json`, with every request a JWS signed by the account key
 * (`RS256` for an RSA key; `ES256` / `ES384` / `ES512` for an EC key, by curve;
 * `ML-DSA-*` for an ML-DSA key). Keys and the CSR come from the `crypto`
 * library, so this needs the default `jennifer` binary.
 *
 * The building blocks are separate calls, not one `obtain()`, because proving
 * domain control is the caller's job: between `order` and `finalize` you must
 * publish the challenge response - serve `keyAuthorization` at
 * `/.well-known/acme-challenge/<token>` (HTTP-01), or set the `dnsRecord` TXT at
 * `_acme-challenge.<domain>` (DNS-01) - then `accept` the challenge. See the
 * demo for the orchestration.
 *
 * Test against a CA's **staging** endpoint first (Let's Encrypt staging issues
 * untrusted certs with far higher rate limits).
 *
 * A CA's refusal or a malformed answer throws an `acme.AcmeError` (kind
 * `"acme"`); a socket failure, a timeout or a reply over `http`'s cap goes on as
 * `http` threw it (kind `"net"`, `"timeout"`, `"limit"`, ...). A CA's error
 * answer carries its RFC 7807 problem document: the `problemType`
 * (`urn:ietf:params:acme:error:rateLimited`, `...:unauthorized`, ...), the
 * `detail`, the HTTP `status`, the whole `problem` (with `subproblems`), and
 * `retryAfterSec`, the seconds a rate-limited client must wait. An answer that is
 * not the JSON object RFC 8555 defines (not JSON, a required member missing or
 * of the wrong type, an unknown status) is an `AcmeError` too.
 *
 * Every request goes over `https://` (RFC 8555 6.1): a directory or endpoint
 * URL with `http://` to a non-loopback host throws an `AcmeError` before
 * anything is sent, unless `connect` was given
 * `Options{allowInsecureHttp: true}` (a test CA on a trusted network only). `http://` to
 * `localhost`, `127.0.0.0/8` or `[::1]` is always allowed.
 * @module acme
 * @example
 * use crypto;
 * import "acme.j" as acme;
 *
 * def key as bytes init crypto.keypair("p384").private;
 * def client as acme.Client init acme.connect(
 *     "https://acme-staging-v02.api.letsencrypt.org/directory", $key);
 * $client = acme.register($client, "you@example.com");
 * def order as acme.Order init acme.order($client, ["example.com"]);
 */
import "./http.j" as http;
import "./uri.j" as uri;
include "server_text.inc.j";
use json;
use crypto;
use hash;
use encoding;
use convert;
use regex;
use strings;
use lists;
use maps;
use time;
use channel;

# ---- data ----

/**
 * An ACME client: the CA's directory endpoints plus the account key and (once
 * registered) the account URL used as the JWS `kid`. Value-semantic; `register`
 * returns a copy with `kid` filled in.
 * @field directory {string} the directory URL the client was built from
 * @field newNonce {string} the CA's new-nonce endpoint
 * @field newAccount {string} the CA's new-account endpoint
 * @field newOrder {string} the CA's new-order endpoint
 * @field accountKey {bytes} the account private key, PEM-encoded
 * @field alg {string} the JWS algorithm for the key: `RS256` for RSA; `ES256` / `ES384` / `ES512`
 * for EC, by curve; `ML-DSA-44` / `65` / `87` for ML-DSA
 * @field kid {string} the account URL (empty until `register`)
 * @field allowInsecureHttp {bool} allow `http://` to a non-loopback host (set from `Options`)
 * @field profiles {map of string to string} the certificate profiles the CA offers, name to the URL
 *   of its description; empty when it offers none
 * @field nonces {channel of string} the anti-replay nonce for the next request, shared by every
 *   copy of the client (internal; set by `connect`)
 */
export def struct Client {
    directory as string,
    newNonce as string,
    newAccount as string,
    newOrder as string,
    accountKey as bytes,
    alg as string,
    kid as string,
    allowInsecureHttp as bool,
    profiles as map of string to string init {},
    nonces as channel of string
};

/**
 * Options for `connect`.
 * @field allowInsecureHttp {bool} allow `http://` to a non-loopback test CA (default false)
 */
export def struct Options {
    allowInsecureHttp as bool
};

/**
 * An ACME order for one or more identifiers (domains).
 * @field url {string} the order URL (poll this for status)
 * @field status {string} `pending` / `ready` / `processing` / `valid` / `invalid`
 * @field authorizations {list of string} the per-identifier authorization URLs
 * @field finalize {string} the finalize URL (POST the CSR here)
 * @field certificate {string} the certificate URL (empty until issued)
 * @field profile {string} the certificate profile ("" from a CA without profiles)
 */
export def struct Order {
    url as string,
    status as string,
    authorizations as list of string,
    finalize as string,
    certificate as string,
    profile as string init ""
};

/**
 * Options for `order`.
 * @field profile {string} the certificate profile to ask for, one of `Client.profiles`; "" leaves
 *   the choice to the CA
 */
export def struct OrderOptions {
    profile as string
};

/**
 * A domain-control authorization: the challenges the CA offers for it.
 * @field domain {string} the identifier being authorized
 * @field status {string} `pending` / `valid` / `invalid`
 * @field challenges {list of Challenge} the offered challenges
 */
export def struct Authorization {
    domain as string,
    status as string,
    challenges as list of Challenge
};

/**
 * One challenge within an authorization.
 * @field kind {string} the challenge type (`http-01` / `dns-01` / `tls-alpn-01`)
 * @field url {string} the challenge URL (POST to it to accept / tell the CA it is ready)
 * @field token {string} the challenge token (base64url); "" for a type other than those three that
 *   has none (`dns-persist-01`)
 * @field status {string} `pending` / `valid` / `invalid`
 */
export def struct Challenge {
    kind as string,
    url as string,
    token as string,
    status as string
};

# ---- base64url (unpadded) + JSON string escaping ----

func encodeSeg(b as bytes) {
    return strings.replace(encoding.toText("base64-url", $b), "=", "");
}
# hexQuad renders n as four lowercase hex digits (for a \uXXXX JSON escape).
func hexQuad(n as int) {
    def digits as string init "0123456789abcdef";
    def out as string init "";
    for (def shift as int init 12; $shift >= 0; $shift = $shift - 4) {
        def nibble as int init ($n >> $shift) & 15;
        $out = $out + $digits[$nibble..$nibble + 1];
    }
    return $out;
}

# jsonEsc escapes a string for embedding in a hand-built JSON literal, per
# RFC 8259: the two structural characters plus every control character
# (< 0x20), which are otherwise invalid in a JSON string and could break the
# JWS protected-header JSON (e.g. a hostile CA nonce carrying a quote or newline).
func jsonEsc(s as string) {
    def out as list of string init [];
    for (def c in strings.chars($s)) {
        def cp as int init convert.toCodepoint($c);
        if ($c == "\\") {
            $out[] = "\\\\";
        } elseif ($c == "\"") {
            $out[] = "\\\"";
        } elseif ($cp == 10) {
            $out[] = "\\n";
        } elseif ($cp == 13) {
            $out[] = "\\r";
        } elseif ($cp == 9) {
            $out[] = "\\t";
        } elseif ($cp == 8) {
            $out[] = "\\b";
        } elseif ($cp == 12) {
            $out[] = "\\f";
        } elseif ($cp < 32) {
            $out[] = "\\u" + hexQuad($cp);
        } else {
            $out[] = $c;
        }
    }
    return strings.join($out, "");
}

# ---- JWS request signing ----

# newNonces is a client's nonce cell: a one-slot channel that always holds one
# string, "" for no nonce.
func newNonces() {
    def cell as channel of string init channel.make(1);
    channel.send($cell, "");
    return $cell;
}

# swapNonce puts a nonce into the client's cell and returns the one it held, so
# no two requests use the same. A client built without a cell has none.
func swapNonce(client as Client, next as string) as string {
    if ($client.nonces == null) {
        return "";
    }
    def held as string init channel.recv($client.nonces);
    errdefer channel.send($client.nonces, "");
    channel.send($client.nonces, $next);
    return $held;
}

# keepNonce keeps the nonce an answer brought for the next request (RFC 8555
# 6.5.1). One that is not a nonce is ignored.
func keepNonce(client as Client, resp as http.Response) as null {
    def nonce as string init http.header($resp, "Replay-Nonce");
    if (isNonceSafe($nonce)) {
        swapNonce($client, $nonce);
    }
    return;
}

# fetchNonce gets a fresh anti-replay nonce (a HEAD to the newNonce endpoint).
func fetchNonce(client as Client) {
    def resp as http.Response init exchange(
        $client.allowInsecureHttp,
        "HEAD",
        $client.newNonce,
        "",
        "");
    if ($resp.status != 200 and $resp.status != 204) {
        throw problemError("acme: the newNonce request failed ({$resp.status})", $resp);
    }
    def nonce as string init http.header($resp, "Replay-Nonce");
    if (len($nonce) == 0) {
        throw acmeError("acme: no Replay-Nonce from " + $client.newNonce, 0);
    }
    # RFC 8555 nonces are base64url tokens. Reject anything else outright, so a
    # hostile or buggy CA cannot feed a crafted value toward the JWS header (the
    # header also JSON-escapes it - defence in depth).
    if (not isNonceSafe($nonce)) {
        throw acmeError("acme: malformed Replay-Nonce (not base64url)", 0);
    }
    return $nonce;
}

# isNonceSafe reports whether every character of s is in the base64url alphabet
# (A-Z a-z 0-9 - _), i.e. the shape of an ACME nonce / JOSE token.
func isNonceSafe(s as string) {
    if (len($s) == 0) {
        return false;
    }
    return regex.matches('\A[A-Za-z0-9_-]+\z', $s);
}

# ML_DSA starts the JOSE alg of an ML-DSA key (RFC 9964).
def const ML_DSA as string init "ML-DSA-";

# signAlgo maps an RS* / ES* JOSE alg to its crypto.sign algorithm name. The suffix is the
# hash width, so ES384 -> "ecdsa-sha384", RS512 -> "rsa-pkcs1-sha512", and so on.
func signAlgo(alg as string) {
    def family as string init "ecdsa-";
    if (strings.startsWith($alg, "RS")) {
        $family = "rsa-pkcs1-";
    }
    if (strings.endsWith($alg, "384")) {
        return $family + "sha384";
    }
    if (strings.endsWith($alg, "512")) {
        return $family + "sha512";
    }
    return $family + "sha256";
}

func signInput(client as Client, input as bytes) {
    if (strings.startsWith($client.alg, ML_DSA)) {
        def algo as string init "mldsa" + strings.trimPrefix($client.alg, ML_DSA);
        return crypto.sign($algo, $input, crypto.privateKeyFromPem($algo, $client.accountKey));
    }
    return crypto.sign(signAlgo($client.alg), $input, $client.accountKey);
}

# jws POSTs a signed request to url. `payload` is the JSON body ("" for the
# POST-as-GET form). `useJwk` embeds the account public JWK (account creation);
# otherwise the account `kid` is used. `accept` is the Accept header, "" for
# none. Returns the http.Response.
func jws(
    client as Client,
    url as string,
    payload as string,
    useJwk as bool,
    accept as string) as http.Response {
    if (not $useJwk and $client.kid == "") {
        throw acmeError("acme: the client has no account; call acme.register first", 0);
    }
    requireHttps($url, $client.allowInsecureHttp);
    def nonce as string init swapNonce($client, "");
    if ($nonce == "") {
        $nonce = fetchNonce($client);
    }
    def protected as string init '{"alg":"' + $client.alg + "\",\"nonce\":\"" + jsonEsc($nonce) +
        "\",\"url\":\"" + jsonEsc($url) + "\"";
    if ($useJwk) {
        $protected = $protected + ",\"jwk\":" + crypto.jwkPublic($client.accountKey);
    } else {
        $protected = $protected + ",\"kid\":\"" + jsonEsc($client.kid) + "\"";
    }
    $protected = $protected + '}';
    def head as string init encodeSeg(encoding.encode("utf-8", $protected));
    def body as string init encodeSeg(encoding.encode("utf-8", $payload));
    def signingInput as string init $head + "." + $body;
    def sig as bytes init signInput($client, encoding.encode("utf-8", $signingInput));
    def jwsBody as string init '{"protected":"' + $head + "\",\"payload\":\"" + $body +
        "\",\"signature\":\"" + encodeSeg($sig) + '"}';
    def resp as http.Response init exchange(
        $client.allowInsecureHttp,
        "POST",
        $url,
        $jwsBody,
        $accept);
    keepNonce($client, $resp);
    return $resp;
}

# exchange sends one request to the CA, over https only (see requireHttps). A
# malformed HTTP answer is an AcmeError; the generic kinds (a socket failure, a
# deadline, a cap, ...) go on as http threw them.
func exchange(
    allowInsecureHttp as bool,
    method as string,
    url as string,
    body as string,
    accept as string) {
    requireHttps($url, $allowInsecureHttp);
    def headers as map of string to string init {};
    if ($method == "POST") {
        $headers["Content-Type"] = "application/jose+json";
    }
    if ($accept != "") {
        $headers["Accept"] = $accept;
    }
    try {
        return http.request($method, $url, $headers, $body);
    } catch (e) {
        if ($e.kind != "http") {
            throw $e;
        }
        throw acmeError("acme: malformed answer from the CA: " + $e.message, $e.status);
    }
}

# PROBLEM_MAX caps how much of a CA's error body an exception quotes.
def const PROBLEM_MAX as int init 1024;

/**
 * A failed ACME operation. Every error of kind `"acme"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"acme"`
 * @field message {string} what failed, with the status and the start of the CA's answer
 * @field status {int} the HTTP status of the CA's answer; 0 when there was none
 * @field problemType {string} the problem document's `type`
 * (`urn:ietf:params:acme:error:rateLimited`, `...:badCSR`, `...:unauthorized`, ...), "" when the
 * answer had none
 * @field detail {string} the problem document's `detail`, "" when none
 * @field retryAfterSec {int} the `Retry-After` header (a rate limit, or a pending order); 0 when
 * absent or given as a date
 * @field problem {json.Value} the whole problem document (with `subproblems` and `identifier`);
 * JSON `null` when the answer was not one
 * @example
 * use io;
 * use strings;
 *
 * try {
 *     $order = acme.order($client, ["example.com"]);
 * } catch (e) {
 *     if ($e.kind == "acme" and strings.endsWith($e.problemType, ":rateLimited")) {
 *         io.printf("rate limited; retry in %d s\n", $e.retryAfterSec);
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct AcmeError {
    kind as string,
    message as string,
    status as int,
    problemType as string,
    detail as string,
    retryAfterSec as int init 0,
    problem as json.Value
};

# MESSAGE_MAX caps an exception's message.
def const MESSAGE_MAX as int init 2048;

# acmeError is the AcmeError of a failure without a problem document. The
# message may quote the CA, so it is made plain.
func acmeError(message as string, status as int) {
    return AcmeError{
        kind: "acme",
        message: plain($message, MESSAGE_MAX),
        status: $status,
        problemType: "",
        detail: "",
        retryAfterSec: 0,
        problem: json.decode("null")
    };
}

# problemError is the AcmeError of a CA's error answer: its problem document
# (when the body is one) and its Retry-After seconds.
func problemError(message as string, resp as http.Response) {
    def err as AcmeError init acmeError($message, $resp.status);
    try {
        def doc as json.Value init json.decode($resp.body);
        if (json.typeOf($doc, "") == "map") {
            $err = withProblem($err, $doc);
        }
    } catch (e) {
        $err.problem = json.decode("null");
    }
    $err.retryAfterSec = retryAfter($resp);
    return $err;
}

# retryAfter is the Retry-After header's seconds, 0 when absent or a date.
func retryAfter(resp as http.Response) as int {
    def ra as string init strings.trim(http.header($resp, "Retry-After"));
    if (regex.matches('^[0-9]{1,9}$', $ra)) {
        return convert.toInt($ra);
    }
    return 0;
}

# withProblem fills an error's problem fields from a problem document (a JSON
# object).
func withProblem(err as AcmeError, doc as json.Value) {
    $err.problem = $doc;
    if (json.typeOf($doc, "/type") == "string") {
        $err.problemType = json.asString($doc, "/type");
    }
    if (json.typeOf($doc, "/detail") == "string") {
        $err.detail = json.asString($doc, "/detail");
    }
    return $err;
}

# settledError is the AcmeError of an order or authorization that settled
# badly, with the problem document at `ptr` of its JSON when there is one.
func settledError(message as string, v as json.Value, ptr as string) {
    if (json.typeOf($v, $ptr) != "map") {
        return acmeError($message, 0);
    }
    def err as AcmeError init withProblem(acmeError($message, 0), json.get($v, $ptr));
    if ($err.detail != "") {
        $err.message = plain($message + ": " + $err.detail, MESSAGE_MAX);
    }
    return $err;
}

# requireHttps refuses a URL that would carry an ACME request in the clear:
# RFC 8555 6.1 requires HTTPS, so `http://` is allowed only to a loopback host
# or with the client's explicit opt-in. A malformed URL is refused either way.
# The message leaves the URL out.
func requireHttps(url as string, allowInsecureHttp as bool) {
    def clear as bool init false;
    try {
        $clear = http.isCleartextRemote($url);
    } catch (e) {
        throw acmeError("acme: malformed URL: " + $e.message, 0);
    }
    if ($clear and not $allowInsecureHttp) {
        throw acmeError(
            "acme: refusing plain http:// to a non-loopback host (RFC 8555 requires https; " +
                "Options.allowInsecureHttp allows it for a test CA)",
            0);
    }
}

# decodeAnswer parses a CA's JSON answer: one that is not a JSON object is an
# AcmeError naming `what`; json's decoding caps stay kind "limit".
func decodeAnswer(body as string, what as string, status as int) {
    def v as json.Value;
    try {
        $v = json.decode($body);
    } catch (e) {
        if ($e.kind == "limit") {
            throw $e;
        }
        throw acmeError("acme: the " + $what + " is not JSON", $status);
    }
    if (json.typeOf($v, "") != "map") {
        throw acmeError("acme: the " + $what + " is not a JSON object", $status);
    }
    return $v;
}

# member reads a required non-empty string member of a CA's answer.
func member(v as json.Value, ptr as string, what as string, status as int) {
    if (json.typeOf($v, $ptr) != "string" or json.asString($v, $ptr) == "") {
        throw acmeError("acme: the " + $what + " has no string " + $ptr, $status);
    }
    return json.asString($v, $ptr);
}

# oneOf checks a status member against the values RFC 8555 7.1.6 defines.
func oneOf(value as string, allowed as list of string, what as string, status as int) {
    if (not lists.contains($allowed, $value)) {
        throw acmeError(
            "acme: the " + $what + " has an unknown status " + jsonQuote($value),
            $status);
    }
    return $value;
}

# jsonQuote shows a CA-supplied value in a message, quoted and escaped, cut
# to 64 characters.
func jsonQuote(s as string) {
    def shown as string init $s;
    if (len($shown) > 64) {
        $shown = $shown[..64] + "...";
    }
    return '"' + jsonEsc($shown) + '"';
}

# BAD_NONCE is the problem type of an expired or unknown nonce.
def const BAD_NONCE as string init "urn:ietf:params:acme:error:badNonce";

# jwsRetry is jws, once more after a `badNonce` problem with the nonce that
# answer brought (RFC 8555 6.5): CAs expire nonces at will, so a client is
# expected to retry it.
func jwsRetry(
    client as Client,
    url as string,
    payload as string,
    useJwk as bool,
    accept as string) as http.Response {
    def resp as http.Response init jws($client, $url, $payload, $useJwk, $accept);
    if ($resp.status == 400 and strings.contains($resp.body, BAD_NONCE)) {
        return jws($client, $url, $payload, $useJwk, $accept);
    }
    return $resp;
}

# refused is the AcmeError of an answer with another status than the request's.
func refused(url as string, resp as http.Response) as AcmeError {
    return problemError(
        "acme: request to " + $url + " failed ({$resp.status}): " +
            plain($resp.body, PROBLEM_MAX),
        $resp);
}

# jwsOk is jwsRetry plus a check of the status against the ones RFC 8555 gives the
# request (`created`: 201 or 200, else 200). Any other is an error: a redirect
# is not followed, and an ACME error answer carries an RFC 7807 problem
# document, which the error does too.
func jwsOk(
    client as Client,
    url as string,
    payload as string,
    useJwk as bool,
    created as bool) as http.Response {
    def resp as http.Response init jwsRetry($client, $url, $payload, $useJwk, "");
    if ($resp.status != 200 and not ($created and $resp.status == 201)) {
        throw refused($url, $resp);
    }
    return $resp;
}

# ---- account + directory ----

# algForKey picks the JWS algorithm for an account key from its public JWK:
# RSA -> RS256; EC by curve -> ES256 (P-256) / ES384 (P-384) / ES512 (P-521);
# ML-DSA -> its JWK's alg (RFC 9964).
# The curve *must* drive the ES alg - JOSE binds ES256 to P-256, ES384 to P-384,
# ES512 to P-521, so a P-384 key signed as "ES256" is a malformed JWS the CA
# rejects. An unrecognised key type is an error rather than a silent wrong guess.
func algForKey(accountKey as bytes) {
    def jwk as string init crypto.jwkPublic($accountKey);
    if (strings.contains($jwk, "\"kty\":\"RSA\"")) {
        return "RS256";
    }
    if (strings.contains($jwk, "\"crv\":\"P-256\"")) {
        return "ES256";
    }
    if (strings.contains($jwk, "\"crv\":\"P-384\"")) {
        return "ES384";
    }
    if (strings.contains($jwk, "\"crv\":\"P-521\"")) {
        return "ES512";
    }
    if (strings.contains($jwk, "\"kty\":\"AKP\"")) {
        return json.asString(json.decode($jwk), "/alg");
    }
    throw acmeError(
        "acme: unsupported account key type (want RSA, EC P-256/P-384/P-521 or ML-DSA)",
        0);
}

/**
 * Build a client from a CA directory URL and an account private key (PEM
 * `bytes`, RSA, EC or ML-DSA - the `private` half of `crypto.keypair("p384")` or
 * `crypto.keypair("rsa3072")`; ML-DSA only where the CA takes it for accounts).
 * Fetches the directory to learn the CA's endpoints and certificate profiles.
 * Does not yet register. `Options.allowInsecureHttp` lets the client talk
 * plain `http://` to a non-loopback test CA (RFC 8555 requires https; never
 * set it for a real CA - anyone on the path could then redirect the
 * requests).
 * @param directoryUrl {string} the CA's ACME directory URL
 * @param accountKey {bytes} the account private key, PEM-encoded
 * @param options? {Options} the connection options; left out, https only
 * @return {Client} the configured client (kid empty until `register`)
 * @throws {AcmeError} on a refused or malformed directory, or `http://` to a non-loopback host
 * (a socket failure is http's error, kind "net")
 * @example
 *   use crypto;
 *   import "acme.j" as acme;
 *
 *   def key as bytes init crypto.keypair("p384").private;
 *   def client as acme.Client init acme.connect(
 *       "http://ca.lab.internal:4001/directory", $key,
 *       acme.Options{allowInsecureHttp: true});
 */
export func connect(directoryUrl as string, accountKey as bytes, options? as Options) as Client {
    requireHttps($directoryUrl, $options.allowInsecureHttp);
    def alg as string init algForKey($accountKey);
    def resp as http.Response init exchange(
        $options.allowInsecureHttp,
        "GET",
        $directoryUrl,
        "",
        "");
    if ($resp.status != 200) {
        throw problemError("acme.connect: directory fetch failed ({$resp.status})", $resp);
    }
    def dir as json.Value init decodeAnswer($resp.body, "directory", $resp.status);
    def out as Client init Client{
        directory: $directoryUrl,
        newNonce: member($dir, "/newNonce", "directory", $resp.status),
        newAccount: member($dir, "/newAccount", "directory", $resp.status),
        newOrder: member($dir, "/newOrder", "directory", $resp.status),
        accountKey: $accountKey,
        alg: $alg,
        kid: "",
        allowInsecureHttp: $options.allowInsecureHttp,
        profiles: readProfiles($dir, $resp.status),
        nonces: newNonces()
    };
    for (def u in [$out.newNonce, $out.newAccount, $out.newOrder]) {
        requireHttps($u, $out.allowInsecureHttp);
    }
    return $out;
}

# readProfiles reads the directory's meta.profiles (draft-ietf-acme-profiles): a
# map of profile name to the URL of its description, {} when there is none.
func readProfiles(dir as json.Value, status as int) as map of string to string {
    def out as map of string to string init {};
    if (not json.has($dir, "/meta/profiles")) {
        return $out;
    }
    if (json.typeOf($dir, "/meta/profiles") != "map") {
        throw acmeError("acme: the directory's /meta/profiles is not an object", $status);
    }
    def profiles as json.Value init json.get($dir, "/meta/profiles");
    for (def name in json.keys($profiles)) {
        def at as string init "/" +
            strings.replace(strings.replace($name, "~", "~0"), "/", "~1");
        if ($name == "" or json.typeOf($profiles, $at) != "string") {
            throw acmeError(
                "acme: the directory's profile " + jsonQuote($name) + " is not a name with a URL",
                $status);
        }
        $out[$name] = json.asString($profiles, $at);
    }
    return $out;
}

/**
 * Register (or look up) the account with the CA and return a client carrying the
 * account URL (`kid`). Agrees to the CA's terms of service. Idempotent: the CA
 * returns the existing account for a known key.
 * @param client {Client} a client from `connect`
 * @param email {string} a contact email (empty for none)
 * @return {Client} a client with `kid` set
 * @throws {AcmeError} on a registration error
 */
export func register(client as Client, email as string) as Client {
    def payload as string init '{"termsOfServiceAgreed":true';
    if (len($email) > 0) {
        $payload = $payload + ",\"contact\":[\"mailto:" + jsonEsc($email) + "\"]";
    }
    $payload = $payload + '}';
    def resp as http.Response init jwsOk($client, $client.newAccount, $payload, true, true);
    def kid as string init http.header($resp, "Location");
    if (len($kid) == 0) {
        throw acmeError("acme.register: no account Location header", 0);
    }
    def out as Client init $client;
    $out.kid = $kid;
    return $out;
}

# ---- orders + authorizations ----

# parseOrder builds an Order from a response body + its order URL.
# Every member RFC 8555 7.1.3 requires must be there with its type; an
# unknown status is refused, so a poll loop never waits on a value it cannot
# recognise.
func parseOrder(url as string, resp as http.Response) {
    def v as json.Value init decodeAnswer($resp.body, "order", $resp.status);
    def status as string init oneOf(
        member($v, "/status", "order", $resp.status),
        ["pending", "ready", "processing", "valid", "invalid"],
        "order",
        $resp.status);
    if (json.typeOf($v, "/authorizations") != "list") {
        throw acmeError("acme: the order has no /authorizations list", $resp.status);
    }
    def authz as list of string init [];
    def n as int init json.length($v, "/authorizations");
    for (def i in 0..$n) {
        $authz[] = member($v, "/authorizations/{$i}", "order", $resp.status);
    }
    def cert as string init "";
    if (json.has($v, "/certificate")) {
        $cert = member($v, "/certificate", "order", $resp.status);
    }
    def profile as string init "";
    if (json.has($v, "/profile")) {
        $profile = member($v, "/profile", "order", $resp.status);
    }
    return Order{
        url: $url,
        status: $status,
        authorizations: $authz,
        finalize: member($v, "/finalize", "order", $resp.status),
        certificate: $cert,
        profile: $profile
    };
}

/**
 * Create an order for one or more domains. The returned order is `pending` with
 * one authorization URL per domain.
 *
 * `OrderOptions.profile` asks for one of the CA's certificate profiles
 * (`Client.profiles`), which settle what it issues: the lifetime, the key
 * usages, the signature algorithm. One the CA does not offer is refused before
 * anything is sent; one it refuses for this order is an `AcmeError` with the
 * `problemType` `urn:ietf:params:acme:error:invalidProfile`.
 * @param client {Client} a registered client
 * @param domains {list of string} the domains to certify (the first is the CN)
 * @param opts? {OrderOptions} the profile; left out, the CA's choice
 * @return {Order} the new order
 * @throws {AcmeError} on an order error, a profile the CA does not offer, an answer with another
 *   profile than the one asked for, or a response without the order URL
 * @example
 *   def order as acme.Order init acme.order(
 *       $client, ["example.com"], acme.OrderOptions{profile: "shortlived"});
 */
export func order(client as Client, domains as list of string, opts? as OrderOptions) as Order {
    if ($opts.profile != "" and not maps.has($client.profiles, $opts.profile)) {
        throw acmeError(
            "acme.order: the CA offers no profile " + jsonQuote($opts.profile) + " (it offers: " +
                strings.join(maps.keys($client.profiles), ", ") + ")",
            0);
    }
    def ids as list of string init [];
    for (def d in $domains) {
        $ids[] = '{"type":"dns","value":"' + jsonEsc($d) + '"}';
    }
    def payload as string init '{"identifiers":[' + strings.join($ids, ",") + ']';
    if ($opts.profile != "") {
        $payload = $payload + ",\"profile\":\"" + jsonEsc($opts.profile) + "\"";
    }
    $payload = $payload + '}';
    def resp as http.Response init jwsOk($client, $client.newOrder, $payload, false, true);
    def url as string init http.header($resp, "Location");
    if (len($url) == 0) {
        throw acmeError("acme.order: no order Location header", 0);
    }
    def out as Order init parseOrder($url, $resp);
    if ($opts.profile != "" and $out.profile != $opts.profile) {
        throw acmeError(
            "acme.order: asked for the profile " + jsonQuote($opts.profile) +
                ", the CA's order has " + jsonQuote($out.profile),
            0);
    }
    return $out;
}

/**
 * Fetch an order's current state by URL (a POST-as-GET). Use it to poll after
 * `finalize`.
 * @param client {Client} a registered client
 * @param orderUrl {string} the order URL
 * @return {Order} the order's current state
 */
export func fetchOrder(client as Client, orderUrl as string) as Order {
    def resp as http.Response init jwsOk($client, $orderUrl, "", false, false);
    return parseOrder($orderUrl, $resp);
}

/**
 * Fetch an authorization: its domain, status, and the challenges the CA offers.
 * @param client {Client} a registered client
 * @param authzUrl {string} an authorization URL (from `order`)
 * @return {Authorization} the authorization
 */
export func authorization(client as Client, authzUrl as string) as Authorization {
    def resp as http.Response init jwsOk($client, $authzUrl, "", false, false);
    return parseAuthorization($resp.body, $resp.status);
}

# TOKEN_CHALLENGES are the challenge types whose response is built from a token
# (RFC 8555 8.3 / 8.4, RFC 8737 3).
def const TOKEN_CHALLENGES as list of string init ["http-01", "dns-01", "tls-alpn-01"];

# parseAuthorization reads an authorization object. A challenge token must be
# base64url (RFC 8555 8.3): the caller serves it as a file name under
# `/.well-known/acme-challenge/`, so a `/` or `..` from the CA is refused. The
# TOKEN_CHALLENGES need one; a challenge of another type may have none ("").
# The members RFC 8555 7.1.4 / 8 require must be there with their types, and
# the statuses must be ones it defines.
func parseAuthorization(body as string, status as int) {
    def v as json.Value init decodeAnswer($body, "authorization", $status);
    if (json.typeOf($v, "/challenges") != "list") {
        throw acmeError("acme: the authorization has no /challenges list", $status);
    }
    def challenges as list of Challenge init [];
    def n as int init json.length($v, "/challenges");
    for (def i in 0..$n) {
        def base as string init "/challenges/{$i}";
        if (json.typeOf($v, $base) != "map") {
            throw acmeError("acme: the authorization's challenge {$i} is not an object", $status);
        }
        def kind as string init member($v, $base + "/type", "authorization", $status);
        def token as string init "";
        if (json.typeOf($v, $base + "/token") == "string") {
            $token = json.asString($v, $base + "/token");
        }
        if ((json.has($v, $base + "/token") or lists.contains(TOKEN_CHALLENGES, $kind)) and
            not isNonceSafe($token)) {
            throw acmeError("acme.authorization: challenge token is not base64url", $status);
        }
        $challenges[] = Challenge{
            kind: $kind,
            url: member($v, $base + "/url", "authorization", $status),
            token: $token,
            status: oneOf(
                member($v, $base + "/status", "authorization", $status),
                ["pending", "processing", "valid", "invalid"],
                "challenge",
                $status)
        };
    }
    return Authorization{
        domain: member($v, "/identifier/value", "authorization", $status),
        status: oneOf(
            member($v, "/status", "authorization", $status),
            ["pending", "valid", "invalid", "deactivated", "expired", "revoked"],
            "authorization",
            $status),
        challenges: $challenges
    };
}

# failedAuthorization is the AcmeError of an authorization that settled other
# than `valid`. RFC 8555 8 puts the reason in the failed challenge's `error`
# problem document, which becomes the error's problem.
func failedAuthorization(body as string, a as Authorization) {
    def message as string init "acme.waitAuthorization: the authorization for " +
        jsonQuote($a.domain) + " is " + $a.status;
    def v as json.Value init json.decode($body);
    def n as int init json.length($v, "/challenges");
    for (def i in 0..$n) {
        def ptr as string init "/challenges/{$i}/error";
        if (json.typeOf($v, $ptr) == "map") {
            return settledError($message, $v, $ptr);
        }
    }
    return acmeError($message, 0);
}

/**
 * The challenge of a given type within an authorization (`"http-01"` /
 * `"dns-01"`).
 * @param kind {string} the challenge type to select
 * @param authz {Authorization} an authorization from `authorization`
 * @return {Challenge} the matching challenge
 * @throws {AcmeError} when no challenge of that type is offered
 */
export func challenge(kind as string, authz as Authorization) as Challenge {
    for (def c in $authz.challenges) {
        if ($c.kind == $kind) {
            return $c;
        }
    }
    throw acmeError("acme.challenge: no " + $kind + " challenge for " + $authz.domain, 0);
}

# ---- challenge responses (pure) ----

/**
 * The key authorization for a challenge token: `token.thumbprint`, where the
 * thumbprint is the RFC 7638 SHA-256 of the account key's JWK (base64url,
 * unpadded). This is the exact body an **HTTP-01** challenge serves at
 * `/.well-known/acme-challenge/<token>`.
 * @param client {Client} the client (its account key defines the thumbprint)
 * @param token {string} the challenge token
 * @return {string} the key authorization
 */
export func keyAuthorization(client as Client, token as string) as string {
    def jwk as string init crypto.jwkPublic($client.accountKey);
    def thumb as string init encodeSeg(hash.compute("sha256", encoding.encode("utf-8", $jwk)));
    return $token + "." + $thumb;
}

/**
 * The TXT record value for a **DNS-01** challenge: the base64url (unpadded)
 * SHA-256 of the key authorization. Publish it at `_acme-challenge.<domain>`.
 * @param client {Client} the client
 * @param token {string} the challenge token
 * @return {string} the `_acme-challenge` TXT value
 */
export func dnsRecord(client as Client, token as string) as string {
    def ka as string init keyAuthorization($client, $token);
    return encodeSeg(hash.compute("sha256", encoding.encode("utf-8", $ka)));
}

# ---- accept + poll + finalize + download ----

/**
 * Tell the CA a challenge response is in place (a POST of `{}` to the challenge
 * URL). Do this only after publishing the HTTP-01 / DNS-01 response.
 * @param client {Client} a registered client
 * @param challengeUrl {string} the challenge URL (from `challenge`)
 * @return {null} nothing
 * @throws {AcmeError} on an accept error
 */
export func accept(client as Client, challengeUrl as string) as null {
    jwsOk($client, $challengeUrl, '{}', false, false);
    return;
}

/**
 * How `waitAuthorization` and `finalizeOrder` poll the CA.
 * @field intervalMs {int} the pause between two polls (>= 0)
 * @field maxTries {int} the most polls (>= 1)
 */
export def struct PollOptions {
    intervalMs as int init 2000,
    maxTries as int init 30
};

# checkPoll refuses poll options no wait could honour, before a request is sent.
func checkPoll(opts as PollOptions) {
    if ($opts.intervalMs < 0 or $opts.maxTries < 1) {
        throw acmeError(
            "acme: PollOptions needs intervalMs >= 0 and maxTries >= 1, got " +
                "{$opts.intervalMs} and {$opts.maxTries}",
            0);
    }
}

/**
 * Poll an authorization until it leaves `pending`, waiting `opts.intervalMs`
 * between attempts up to `opts.maxTries`. It returns once the authorization is
 * `valid`; one that settles otherwise (`invalid`, `deactivated`, `expired`,
 * `revoked`) throws, with the failed challenge's `error` problem document
 * (why the CA could not validate) as the error's `problem`, `problemType` and
 * `detail`.
 * @param client {Client} a registered client
 * @param authzUrl {string} the authorization URL
 * @param opts? {PollOptions} the pause and the number of polls; left out, every 2 s for a minute
 * @return {Authorization} the `valid` authorization
 * @throws {AcmeError} if it settles other than `valid`, or is still pending after `opts.maxTries`,
 *   or an option is out of range
 */
export func waitAuthorization(
    client as Client,
    authzUrl as string,
    opts? as PollOptions) as Authorization {
    checkPoll($opts);
    for (def i as int init 0; $i < $opts.maxTries; $i = $i + 1) {
        def resp as http.Response init jwsOk($client, $authzUrl, "", false, false);
        def a as Authorization init parseAuthorization($resp.body, $resp.status);
        if ($a.status == "valid") {
            return $a;
        }
        if ($a.status != "pending") {
            throw failedAuthorization($resp.body, $a);
        }
        time.sleep(time.fromMilliseconds($opts.intervalMs));
    }
    throw acmeError("acme.waitAuthorization: still pending after {$opts.maxTries} tries", 0);
}

/**
 * Finalize an order by submitting a CSR, then poll the order until it is `valid`
 * (the certificate is ready) or `invalid`. `csrDer` is a DER PKCS#10 request
 * (`crypto.csr(certKey, domains)`) for the same domains as the order.
 * @param client {Client} a registered client
 * @param order {Order} the (ready) order
 * @param csrDer {bytes} the DER CSR
 * @param opts? {PollOptions} the pause and the number of polls; left out, every 2 s for a minute
 * @return {Order} the finalized order (`certificate` set when valid)
 * @throws {AcmeError} on a finalize error, if issuance does not complete, or when the order turns
 *   `invalid`, with the order's `error` document as `problem`, `problemType` and `detail`
 */
export func finalizeOrder(
    client as Client,
    order as Order,
    csrDer as bytes,
    opts? as PollOptions) as Order {
    checkPoll($opts);
    def payload as string init '{"csr":"' + encodeSeg($csrDer) + '"}';
    jwsOk($client, $order.finalize, $payload, false, false);
    for (def i as int init 0; $i < $opts.maxTries; $i = $i + 1) {
        def resp as http.Response init jwsOk($client, $order.url, "", false, false);
        def o as Order init parseOrder($order.url, $resp);
        if ($o.status == "valid") {
            return $o;
        }
        if ($o.status == "invalid") {
            # RFC 8555 7.1.3: the order's `error` says why
            throw settledError(
                "acme.finalizeOrder: order became invalid",
                json.decode($resp.body),
                "/error");
        }
        time.sleep(time.fromMilliseconds($opts.intervalMs));
    }
    throw acmeError("acme.finalizeOrder: certificate not issued after {$opts.maxTries} tries", 0);
}

/**
 * What a certificate URL served.
 * @field ready {bool} false while the certificate is not available yet (only an optional alternate)
 * @field chain {string} the PEM certificate chain, leaf first; "" when not `ready`
 * @field properties {string} the `CERTIFICATE PROPERTIES` PEM block of the chain, for a server that
 *   negotiates trust anchors (`properties + chain` is the file); "" when the CA sent none
 * @field alternates {list of string} the URLs of other chains for the same certificate
 * @field optionalAlternates {list of string} the URLs of optional chains, which may not be ready:
 *   a Merkle Tree CA's landmark-relative certificate
 * @field retryAfterSec {int} when not `ready`, the seconds to wait before asking again; 0 when the
 *   CA gave none, or a date
 */
export def struct Certificate {
    ready as bool,
    chain as string,
    properties as string,
    alternates as list of string,
    optionalAlternates as list of string,
    retryAfterSec as int
};

# CHAIN_TYPES is the Accept header of a certificate download: the chain with a
# CertificatePropertyList (draft-ietf-tls-trust-anchor-ids 7.4), else RFC 8555's.
def const CHAIN_TYPES as string init "application/pem-certificate-chain-with-properties, " +
    "application/pem-certificate-chain;q=0.9";

# CHAIN_PATTERN is a whole chain file: at most one property list, then
# certificates, and nothing else.
def const CHAIN_PATTERN as string init '\A\s*(-----BEGIN CERTIFICATE PROPERTIES-----' +
    '[A-Za-z0-9+/=\s]+-----END CERTIFICATE PROPERTIES-----\s*)?' +
    '((?:-----BEGIN CERTIFICATE-----[A-Za-z0-9+/=\s]+-----END CERTIFICATE-----\s*)+)\z';

/**
 * Fetch a certificate by URL: an order's `certificate`, or one of the
 * `alternates` / `optionalAlternates` an earlier call returned.
 *
 * A Merkle Tree CA serves the certificate to deploy from the order, and a
 * smaller landmark-relative one from an optional alternate some time later.
 * Until then that URL answers with `ready` false: ask again after
 * `retryAfterSec`, and do not hold back the first certificate for it, or give
 * it up when the alternate fails.
 * @param client {Client} a registered client
 * @param url {string} the certificate URL
 * @return {Certificate} the chain, or `ready` false
 * @throws {AcmeError} when the CA refuses, or the answer is not a PEM certificate chain
 * @example
 *   def cert as acme.Certificate init acme.fetchCertificate($client, $issued.certificate);
 *   for (def url in $cert.optionalAlternates) {
 *       def alt as acme.Certificate init acme.fetchCertificate($client, $url);
 *       if (not $alt.ready) {
 *           io.printf("ask again in %d s\n", $alt.retryAfterSec);
 *       }
 *   }
 */
export func fetchCertificate(client as Client, url as string) as Certificate {
    def resp as http.Response init jwsRetry($client, $url, "", false, CHAIN_TYPES);
    if ($resp.status == 202) {
        return Certificate{
            ready: false,
            chain: "",
            properties: "",
            alternates: [],
            optionalAlternates: [],
            retryAfterSec: retryAfter($resp)
        };
    }
    if ($resp.status != 200) {
        throw refused($url, $resp);
    }
    def m as regex.Match init regex.find(CHAIN_PATTERN, $resp.body);
    if ($m.start < 0) {
        throw acmeError(
            "acme.fetchCertificate: the answer is not a PEM certificate chain",
            $resp.status);
    }
    return Certificate{
        ready: true,
        chain: $m.groups[1],
        properties: $m.groups[0],
        alternates: linked($resp, $url, "alternate"),
        optionalAlternates: linked($resp, $url, "acme-optional-alternate"),
        retryAfterSec: 0
    };
}

# LINK_PATTERN is one link of a Link header (RFC 8288 3): the target and its
# parameters. A quoted value may hold any character, a `<` or `,` too.
def const LINK_PATTERN as string init '<([^>]*)>((?:\s*;\s*[^\s=;,"]+(?:\s*=\s*' +
    '(?:"(?:[^"\\]|\\.)*"|[^\s;,"]*))?)*)';

# LINK_PARAM is one parameter: its name, and its value quoted or bare.
def const LINK_PARAM as string init ';\s*([^\s=;,"]+)(?:\s*=\s*' +
    '(?:"((?:[^"\\]|\\.)*)"|([^\s;,"]*)))?';

# linked lists the targets of an answer's links with the relation `rel`, as
# absolute URLs. Only a link's first `rel` counts, which may name several
# relations; they compare case-insensitively.
func linked(resp as http.Response, base as string, rel as string) as list of string {
    def out as list of string init [];
    for (def link in regex.findAll(LINK_PATTERN, http.header($resp, "Link"))) {
        for (def p in regex.findAll(LINK_PARAM, $link.groups[1])) {
            if (strings.lower($p.groups[0]) != "rel") {
                continue;
            }
            def rels as list of string init strings.split(
                strings.lower($p.groups[1] + $p.groups[2]),
                " ");
            if (lists.contains($rels, $rel)) {
                $out[] = absolute($link.groups[0], $base);
            }
            break;
        }
    }
    return $out;
}

# absolute resolves a link's target against the URL that sent it.
func absolute(target as string, base as string) as string {
    try {
        return uri.resolve($base, strings.trim($target));
    } catch (e) {
        if ($e.kind != "uri") {
            throw $e;
        }
        throw acmeError("acme: malformed URL in a Link header", 0);
    }
}

/**
 * Download the issued certificate chain (PEM) for a valid order.
 * `fetchCertificate` also returns the CA's alternate chains.
 * @param client {Client} a registered client
 * @param order {Order} a `valid` order (with a `certificate` URL)
 * @return {string} the PEM certificate chain (leaf first)
 * @throws {AcmeError} when the order has no certificate yet, or the answer is not a PEM
 *   certificate
 */
export func downloadCertificate(client as Client, order as Order) as string {
    if (len($order.certificate) == 0) {
        throw acmeError("acme.downloadCertificate: order has no certificate URL yet", 0);
    }
    def resp as http.Response init jwsOk($client, $order.certificate, "", false, false);
    if (not strings.startsWith($resp.body, "-----BEGIN CERTIFICATE-----")) {
        throw acmeError(
            "acme.downloadCertificate: the answer is not a PEM certificate chain",
            $resp.status);
    }
    return $resp.body;
}
