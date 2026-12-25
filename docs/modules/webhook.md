# `webhook` - HMAC-signed webhooks

Import with `import "webhook.j" as webhook;`. Sign and verify webhook deliveries
the GitHub way - the **`X-Hub-Signature-256`** convention - plus the
timestamped Stripe and Slack schemes. A sender
computes `sha256=<hex>`, the hex HMAC-SHA256 of the exact request body keyed by a
shared secret, and puts it in a header; the receiver recomputes it over the body
it got and compares, confirming the delivery is authentic and untampered.

Every function is pure and the module imports no network module, so it runs on
**both** binaries. A sender POSTs the body with `signedHeaders` through
[`http`](http.md), which needs the default **`jennifer`** binary.

```jennifer
import "webhook.j" as webhook;

def sig as string init webhook.sign('{"event":"push"}', "topsecret");
# -> "sha256=..."  (put this in the X-Hub-Signature-256 header)

def ok as bool init webhook.verify('{"event":"push"}', $sig, "topsecret");
```

Runnable: [`examples/modules/webhook_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/webhook_demo.j).

## Functions

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `webhook.sign(payload, secret)` | `string` | `sha256=` + hex HMAC-SHA256 of `payload` keyed by `secret`. |
| `webhook.verify(payload, signature, secret)` | `bool` | True if `signature` matches (constant-time compare). |
| `webhook.signedHeaders(payload, secret)` | `map of string to string` | `{"X-Hub-Signature-256": sign(payload, secret)}`, the headers to send with `payload`. |

The signature covers the **raw body bytes** - sign and verify the exact string
you send / receive, before any parsing. A receiver that re-serializes the body
first can compute a different signature and reject a valid delivery.

`verify` uses a constant-time comparison, so a check does not leak via timing
how many leading characters of the signature were correct. It returns `false`
(never throws) for a wrong secret, a tampered payload, or a malformed signature.

## Timestamped, replay-protected schemes

The GitHub-style `sign` / `verify` above authenticate the body but carry no
timestamp, so a captured request can be replayed forever. The schemes below
fold a **unix timestamp** into the signed data and reject a delivery whose
timestamp drifts more than `toleranceSec` seconds from `now` - the timestamp
tolerance **is** the replay defence. All of them constant-time compare, run on
**both** binaries, and are pure: pass `now` and `timestamp` as explicit `int`
unix seconds (a script reads the clock from `time` and passes it in), which
keeps the functions testable and deterministic.

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `webhook.signStripe(body, secret, timestamp)` | `string` | Stripe `t=<ts>,v1=<hexsig>` header; signs `<ts>.<body>` HMAC-SHA256, hex. |
| `webhook.verifyStripe(body, header, secret, toleranceSec, now)` | `bool` | Parse `t` + the `v1=` sig(s), recompute, constant-time compare; true only if a sig matches **and** `\|now - t\| <= tolerance`. |
| `webhook.signSlack(body, secret, timestamp)` | `string` | Slack `v0=<hexsig>`; signs `"v0:" + <ts> + ":" + <body>` HMAC-SHA256, hex. |
| `webhook.verifySlack(body, signature, secret, timestamp, toleranceSec, now)` | `bool` | Recompute over the `X-Slack-Request-Timestamp` value; true only if it matches **and** the timestamp is fresh (e.g. 300s). |
| `webhook.signTimestamped(algo, encoding, body, secret, timestamp)` | `string` | Generic: sign `<ts>.<body>` with `algo` (any `hash.hmac` name: `"sha1"`, `"sha256"`, `"sha512"`, ...) and `encoding` (`"hex"`/`"base64"`). |
| `webhook.verifyTimestamped(algo, encoding, body, signature, secret, timestamp, toleranceSec, now)` | `bool` | Constant-time compare + freshness check for the generic scheme. |

The 0.30.0 names (`stripeSign`, `stripeVerify`, `slackSign`, `slackVerify`,
`timestampedSign`, `timestampedVerify`), which take the secret before the body,
are deprecated and removed in 0.32.0; `jennifer fix` rewrites them.

```jennifer
import "webhook.j" as webhook;
use time;

def body as string init '{"event":"payment"}';
def secret as string init "whsec_...";
def now as int init time.unix(time.now());

# Sign (sender side): stamp with the current time.
def header as string init webhook.signStripe($body, $secret, $now);
# -> "t=...,v1=..."  (put this in the Stripe-Signature header)

# Verify (receiver side): recompute, constant-time compare, reject stale.
def ok as bool init webhook.verifyStripe($body, $header, $secret, 300, $now);
```

**Stripe** (`t=,v1=`): the signed payload is `<timestamp> + "." + <body>`,
HMAC-SHA256, hex. A header may carry several `v1=` values (a signing-secret
rotation); `verifyStripe` accepts the delivery if **any** matches and the `t`
value is fresh. Other parts (such as `v0=`) are ignored. A missing `t=` or
`v1=` part, or a non-numeric timestamp, yields `false` rather than throwing.

**Slack** (`v0=`): the base string is `"v0:" + <timestamp> + ":" + <body>`,
HMAC-SHA256, hex; the timestamp travels separately in
`X-Slack-Request-Timestamp` (parse it to an `int` and pass it in). Slack's own
guidance is a 5-minute (`300`) tolerance.

**Generic** (`signTimestamped` / `verifyTimestamped`): the composable core;
signs `<timestamp> + "." + <body>` with any supported digest and encoding, so
a GitHub-style `sha1`/`sha256` scheme or a base64 scheme is one call. Hex is
case-folded on every scheme; base64 is compared exactly.

Every verify compares in constant time (via `hash.equal`) and checks the
freshness window independently, so a replayed but correctly signed request is
still rejected.

## Sending

`http.post` sends the payload (commonly as `application/json`) with the
`signedHeaders` map and returns the receiver's `http.Response` (status /
headers / body). The request needs the default binary:

```jennifer
import "webhook.j" as webhook;
import "http.j" as http;
use io;

def body as string init '{"event":"push"}';
def r as http.Response init http.post("https://example.com/hook", "application/json",
    $body, webhook.signedHeaders($body, "topsecret"));
io.printf("delivered: %d\n", $r.status);
```

A non-2xx status comes back as a value to branch on; a network failure throws a
positioned `http` / `net` error (wrap in `try` / `catch`).

## Notes and scope

- **SHA-256, `X-Hub-Signature-256`.** This is the modern GitHub convention. The
  legacy `X-Hub-Signature` (SHA-1) header is not emitted; sign with SHA-256.
- **The secret is the shared key** - store it like a password and distribute it
  over a secure channel. Randomness for a new secret is out of scope (use a
  cryptographic source; `math.rand*` is not crypto-grade).
- **An empty secret throws** kind `webhook` in every sign and verify call: a key
  of `""` (an unset environment variable, usually) would let anyone sign.
- **Timestamps are range-checked.** A timestamp outside 0..2^40 is stale, so an
  extreme value from a request header gives `false`, not an overflow error.

## See also

- [hash.md](../libraries/hash.md) - the `hmac` primitive the signature is built on.
- [http.md](http.md) - the client a delivery posts through.
- [totp.md](totp.md) - the other `hash.hmac`-based module (2FA codes).
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | signed outgoing webhooks and verified incoming ones |

## API reference

Every exported function, struct and constant of `webhook`, with its signature, generated
from the module's doc comments: [the `webhook` API reference](../api/webhook.md).
