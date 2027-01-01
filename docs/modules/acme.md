# `acme` - ACME / Let's Encrypt TLS certificates

Import with `import "acme.j" as acme;`. An [ACME](https://www.rfc-editor.org/rfc/rfc8555)
(RFC 8555) client: obtain and renew TLS certificates from Let's Encrypt and
compatible CAs. It drives the whole flow - account registration, a new order,
an **HTTP-01** or **DNS-01** challenge, CSR finalize, and certificate download -
over [`http`](http.md) + [`json`](../libraries/json.md), with every request a JWS
signed by the account key (`RS256` for an RSA key; `ES256` / `ES384` / `ES512`
for an EC key, by curve; `ML-DSA-*` for an ML-DSA key). Keys, the CSR, and the JWK thumbprint come from [`crypto`](../libraries/crypto.md), so
`acme` needs the default `jennifer` binary.

> **Use a staging endpoint first.** Let's Encrypt's staging CA
> (`https://acme-staging-v02.api.letsencrypt.org/directory`) issues *untrusted*
> certificates with far higher rate limits - develop against it, then switch to
> production.

Runnable: [`examples/modules/acme_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/acme_demo.j).

## The flow

Proving you control a domain is your job, so the steps are separate calls
rather than one `obtain()`: register an account, create an order, and for
each domain fetch its authorization, pick a challenge, **publish the response**,
`accept`, and poll until valid; then finalize with a CSR and download the cert.

```jennifer
use crypto;
import "acme.j" as acme;

def const DIRECTORY_URL as string init "https://acme-staging-v02.api.letsencrypt.org/directory";

def key as bytes init crypto.keypair("p384").private;                  # account key
def client as acme.Client init acme.connect(DIRECTORY_URL, $key);
$client = acme.register($client, "you@example.com");

def order as acme.Order init acme.order($client, ["example.com"]);
def authz as acme.Authorization init acme.authorization($client, $order.authorizations[0]);
def ch as acme.Challenge init acme.challenge("http-01", $authz);

# --- publish the challenge response (see below), then: ---
acme.accept($client, $ch.url);
acme.waitAuthorization($client, $order.authorizations[0]);  # throws unless valid

def certKey as bytes init crypto.keypair("p384").private;              # certificate key
def csr as bytes init crypto.csr($certKey, ["example.com"]);
def issued as acme.Order init acme.finalizeOrder($client, $order, $csr);
def pem as string init acme.downloadCertificate($client, $issued);     # the cert chain
```

## Publishing the challenge response

For a challenge `ch`, compute the response and publish it, then `accept`:

- **HTTP-01**: serve `acme.keyAuthorization($client, $ch.token)` as the body at
  `http://<domain>/.well-known/acme-challenge/<ch.token>` (pair with
  [`web`](web.md) / [`httpd`](../libraries/httpd.md)).
- **DNS-01**: publish `acme.dnsRecord($client, $ch.token)` as a TXT record at
  `_acme-challenge.<domain>` (via your DNS provider). DNS-01 is the only way to
  get a **wildcard** (`*.example.com`) certificate.

Both are pure (no network) - compute them, provision the response your own way,
then tell the CA it is ready with `accept`.

## Surface

| Call | Returns | Notes |
| ---- | ------- | ----- |
| `acme.connect(directoryUrl, accountKey, options?)` | `Client` | Fetch the CA directory; build a client around the account key (PEM `bytes`). `Options{allowInsecureHttp}` allows plain `http://` to a test CA. |
| `acme.register(client, email)` | `Client` | Register the account (agrees to the ToS); returns a client with its `kid`. |
| `acme.order(client, domains, opts?)` | `Order` | Create an order for a `list of string` of domains; `OrderOptions{profile}` asks for a [certificate profile](#certificate-profiles). |
| `acme.authorization(client, authzUrl)` | `Authorization` | Fetch an authorization and its challenges. |
| `acme.challenge(kind, authz)` | `Challenge` | The `"http-01"` / `"dns-01"` challenge within an authorization. |
| `acme.keyAuthorization(client, token)` | `string` | The HTTP-01 response body (`token.thumbprint`). Pure. |
| `acme.dnsRecord(client, token)` | `string` | The DNS-01 TXT value. Pure. |
| `acme.accept(client, challengeUrl)` | `null` | Tell the CA the response is published. |
| `acme.waitAuthorization(client, authzUrl, opts?)` | `Authorization` | Poll until the authorization settles; returns it when `valid`, throws when it settles otherwise or is still `pending` after `maxTries`. |
| `acme.finalizeOrder(client, order, csrDer, opts?)` | `Order` | Submit the CSR (DER) and poll until the certificate is issued; throws when the order turns `invalid` or is not issued after `maxTries`. |
| `acme.downloadCertificate(client, order)` | `string` | The issued PEM certificate chain. |
| `acme.fetchCertificate(client, url)` | `Certificate` | A chain by URL, with the URLs of its [alternates](#merkle-tree-certificates). |
| `acme.fetchOrder(client, orderUrl)` | `Order` | Re-fetch an order's state. |

`opts` is a `PollOptions`: the pause between two polls and the most polls, every
2 s for a minute without it.

The structs (`Client`, `Order`, `Authorization`, `Challenge`) are value-semantic.
`Client` holds the account key and the CA endpoints. Every signed request uses the anti-replay
nonce of the CA's previous answer, which all copies of a `Client` share, or asks
the CA for one when there is none; a `badNonce` rejection is retried once.

```text
acme.Client        { directory, newNonce, newAccount, newOrder as string, accountKey as bytes,
                     alg, kid as string, allowInsecureHttp as bool,
                     profiles as map of string to string, nonces as channel of string }
acme.Options       { allowInsecureHttp as bool }
acme.PollOptions   { intervalMs as int init 2000, maxTries as int init 30 }
acme.Order         { url, status as string, authorizations as list of string,
                     finalize, certificate, profile as string }
acme.OrderOptions  { profile as string }
acme.Certificate   { ready as bool, chain, properties as string, alternates,
                     optionalAlternates as list of string, retryAfterSec as int }
acme.Authorization { domain, status as string, challenges as list of acme.Challenge }
acme.Challenge     { kind, url, token, status as string }
acme.AcmeError     { kind, message as string, status as int, problemType, detail as string,
                     retryAfterSec as int, problem as json.Value }
```

An `Order`'s `status` moves `pending` -> `ready` -> `processing` -> `valid`, its
`authorizations` are the per-domain authorization URLs, `finalize` takes the CSR,
`certificate` is the download URL once issued, and `profile` names the
certificate profile, `""` from a CA without profiles. An `Authorization` carries the
`domain`, its `status`, and the offered `challenges`; each `Challenge` carries its
`kind` (`http-01`, `dns-01`, `tls-alpn-01` or another type the CA offers), the
`url` to `accept`, the `token` (base64url, checked by `authorization`, so it is
safe as a file name; `""` for another type sent without one), and its `status`.

`waitAuthorization` returns only a `valid` authorization. One that settles
otherwise (`invalid`, `deactivated`, `expired`, `revoked`) throws an
`AcmeError` whose `problem`, `problemType` and `detail` are the failed
challenge's `error` document - why the CA could not validate the domain
(`urn:ietf:params:acme:error:connection`, `...:dns`, `...:incorrectResponse`).
`finalizeOrder` reports an order that turns `invalid` the same way, from the order's
`error`.

## Certificate profiles

A CA may offer several kinds of certificate
([draft-ietf-acme-profiles](https://datatracker.ietf.org/doc/draft-ietf-acme-profiles/)):
they differ in lifetime, key usages or signature algorithm. `Client.profiles`
maps each name to the URL of its description, and an order asks for one:

```jennifer
for (def name in $client.profiles) {
    io.printf("%s  %s\n", $name, $client.profiles[$name]);
}
def order as acme.Order init acme.order(
    $client, ["example.com"], acme.OrderOptions{profile: "shortlived"});
```

Without a profile the CA picks one, which `Order.profile` names. A name the CA
does not offer throws before a request is sent, as does an order that comes
back with another profile. One the CA refuses for this order has the
`problemType` `urn:ietf:params:acme:error:invalidProfile`.

## Merkle Tree Certificates

A [Merkle Tree Certificate](https://datatracker.ietf.org/doc/draft-ietf-plants-merkle-tree-certs/)
is the compact form in which CAs plan to issue post-quantum certificates. One
order gives two:

| Certificate | From | When |
| --- | --- | --- |
| standalone, accepted by every client that knows the format | the order's `certificate` URL | at once: deploy it |
| landmark-relative, smaller, for clients that know the CA's recent landmarks | an `optionalAlternates` URL | later, often hours |

```jennifer
def cert as acme.Certificate init acme.fetchCertificate($client, $issued.certificate);
# deploy $cert.chain now; later, for each optional alternate:
for (def url in $cert.optionalAlternates) {
    def alt as acme.Certificate init acme.fetchCertificate($client, $url);
    if ($alt.ready) {
        fs.writeString("landmark.pem", $alt.properties + $alt.chain);
    } else {
        io.printf("ask again in %d s\n", $alt.retryAfterSec);
    }
}
```

An optional alternate that fails is no reason to give up the first
certificate: catch its `AcmeError`. `properties` is the
`CERTIFICATE PROPERTIES` block a server needs to choose between chains.
`httpd` serves one chain and does not negotiate, so it takes the standalone one.
`alternates` lists RFC 8555's other chains for the same certificate.

Both documents are still drafts.

## HTTPS only

RFC 8555 (section 6.1) carries every ACME request over HTTPS. A directory URL,
or an endpoint the directory or an order names, with `http://` to a
non-loopback host throws an `AcmeError` before anything is sent. `http://` to
`localhost`, `127.0.0.0/8` or `[::1]` is allowed (a CA in a test harness). A
test CA elsewhere on a trusted network needs the explicit opt-in:

```jennifer
use crypto;
import "acme.j" as acme;

def key as bytes init crypto.keypair("p384").private;
def client as acme.Client init acme.connect(
    "http://ca.lab.internal:4001/directory", $key,
    acme.Options{allowInsecureHttp: true});
```

Never set it for a real CA: anyone on the path could then rewrite the
directory and the orders.

## Keys and algorithms

- **Account key**: the `private` PEM of `crypto.keypair("p384")` (→ `ES384`)
  or `crypto.keypair("rsa3072")` (→ `RS256`). `connect` derives the JWS
  algorithm from the key and signs through `crypto.sign` (`"ecdsa-sha384"`,
  `"rsa-pkcs1-sha256"`, ...), binding each EC curve to its JOSE algorithm - P-256 → `ES256`,
  P-384 → `ES384`, P-521 → `ES512` (a curve must not be signed under another
  curve's algorithm). P-384 is what Let's Encrypt
  [recommends](https://letsencrypt.org/2026/12/03/crypto-algorithms) and NIST
  deprecates P-256; check your CA before using P-521. An ML-DSA key
  (`crypto.privateKeyPem("mldsa65", $kp.private)` → `ML-DSA-65`, RFC 9964) works
  where the CA accepts one for accounts; one that does not answers
  `...:badSignatureAlgorithm`. Reuse the *same*
  account key across renewals: keep it in a file only its owner can read
  (`chmod 600`) and load it with `fs.readSecretBytes`, which refuses a looser
  one (see [`fs`](../libraries/fs.md#reading-a-secret)).
- **Certificate key**: a **separate** key, only used for the CSR
  (`crypto.csr(certKey, domains)`): P-384, or RSA with 3072 bits. For a CA that certifies
  ML-DSA keys, `crypto.csr` takes a `crypto.privateKeyPem("mldsa65", ...)` PEM too, and
  `httpd` serves the certificate with it. Generate a fresh one, or reuse per domain;
  a stored one is read with `fs.readSecretBytes` too.

A CA's refusal, a malformed answer (not HTTP, not JSON, a required member
missing or of the wrong type, a status RFC 8555 does not define, an HTTP status it
does not give the request, such as a redirect, a certificate that is not PEM), a malformed
URL or a call with a client that is not registered is an `acme.AcmeError`
(kind `"acme"`); a socket failure, a timeout or a reply over `http`'s cap goes on as `http` threw
it (kind `"net"`, `"timeout"`, `"limit"`, ...). An error from the CA
carries its RFC 7807 problem document: `problemType`
(`urn:ietf:params:acme:error:rateLimited`, `...:badCSR`, `...:unauthorized`),
`detail`, the HTTP `status`, the whole `problem` (with `subproblems`), and
`retryAfterSec`, the `Retry-After` seconds of a rate limit (0 when absent or given
as a date).

```jennifer
use io;
use strings;

try {
    $order = acme.order($client, ["example.com"]);
} catch (e) {
    if ($e.kind == "acme" and strings.endsWith($e.problemType, ":rateLimited")) {
        io.printf("rate limited; retry in %d s\n", $e.retryAfterSec);
    } else {
        throw $e;
    }
}
```

## Renewal

Renewing is running the flow again before expiry (Let's Encrypt certs last
90 days; renew at ~60). Keep the account key; a new order re-validates the
domains and issues a fresh certificate.

## Platform

`acme` needs `net` (via `http`) and the `crypto` RSA / ECDSA / ML-DSA / CSR / JWK surface,
so it runs on the **default `jennifer`** binary only; on `jennifer-tiny` the
crypto and network calls throw.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Crypto, tokens and certificates with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/crypto/) | account, order, http-01 challenge and certificate issuance |

## API reference

Every exported function, struct and constant of `acme`, with its signature, generated
from the module's doc comments: [the `acme` API reference](../api/acme.md).
