# `oauth` - a generic OAuth2 client

Import with `import "oauth.j" as oauth;`. The **get-a-token** half of OAuth2
(the *use-a-token* half is [`sasl`](sasl.md) XOAUTH2). It acquires and refreshes
access tokens against any OAuth2 token endpoint, for mail or any other
OAuth2-protected API, over [`http`](http.md) + [`json`](../libraries/json.md).
Because it builds on `http` (which uses `net`), this module needs the default
**`jennifer`** binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> **stock** tiny build, which ships without a network driver - not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
use httpd;
use io;
import "oauth.j" as oauth;
import "sasl.j" as sasl;

def cfg as oauth.Config init oauth.discover("https://accounts.google.com",
    "client-id", "client-secret", "https://mail.google.com/");
def srv as httpd.Server init httpd.listen("127.0.0.1:0");
def req as oauth.AuthRequest init oauth.authorize($cfg,
    "http://" + httpd.address($srv) + "/callback");
io.printf("open %s\n", $req.url);                           # the user signs in
def tok as oauth.Token init oauth.exchangeCode($cfg, $req, oauth.awaitCode($req, $srv));
httpd.shutdown($srv);
# use the token, e.g. for IMAP: sasl.bearer("me@gmail.com", $tok.accessToken)
```

A real program keeps the client secret out of its source: read it with
`fs.readSecretString`, which refuses a file that others could read or replace
(see [`fs`](../libraries/fs.md#reading-a-secret)). The same goes for a private
key for a client assertion and a service account's key file, below.

Google allows Gmail only through the browser sign-in: its device flow accepts
a short list of scopes (sign-in, profile, some Drive and YouTube). Microsoft
allows IMAP and SMTP through both.

Runnable: [`examples/modules/oauth_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/oauth_demo.j).

## Surface

| Call / type                                   | Notes                                                            |
| --------------------------------------------- | ---------------------------------------------------------------- |
| `oauth.Config`                                | `tokenUrl`, `deviceUrl`, `authorizeUrl`, `clientId`, `clientSecret`, `scope` (`deviceUrl` / `authorizeUrl` `""` when unused), `tlsOptions` (`net.TLSOptions`; the zero value verifies against the system's roots). |
| `oauth.Token`                                 | `accessToken`, `tokenType`, `refreshToken`, `scope`, `expiresAt` (Unix seconds; 0 = unknown), `idToken` (OpenID Connect; `""` if none), `extra` (the reply's other top-level string / number / boolean fields, as text). |
| `oauth.DeviceAuth`                            | `deviceCode`, `userCode`, `verificationUri`, `intervalSec`, `expiresAt`. |
| `oauth.AuthRequest`                           | `url`, `state`, `verifier`, `redirectUri`: one authorization-code sign-in in progress. |
| `oauth.DevicePoll`                            | `state` (`"ok"`, `"pending"`, `"slow_down"`, `"failed"`), `token`, `errorCode`, `description`, `status`: one device-flow poll. |
| `oauth.OAuthError`                            | `kind` (`"oauth"`), `message`, `errorCode` (the provider's `error`, `""` when none), `description`, `status` (0 when no reply was involved): what every oauth failure throws. |
| `oauth.Discovery`                             | `config`, `userinfoUrl`, `metadata` (the whole document, a `json.Value`). |
| `oauth.discover(issuer, clientId, clientSecret, scope, tls?)` | Read the provider's metadata (OpenID Connect Discovery, then RFC 8414) -> `Config`; with `net.TLSOptions` the fetch uses them and the `Config` carries them on. `discoverTls` is a deprecated alias, removed in 0.32.0. |
| `oauth.discoverMetadata(issuer, clientId, clientSecret, scope, tls?)` | `discover`, also returning the UserInfo endpoint and the document -> `Discovery`. `discoverMetadataTls` is a deprecated alias, removed in 0.32.0. |
| `oauth.clientCredentials(config)`             | The Client Credentials grant (a service as itself, with its secret) -> `Token`. |
| `oauth.clientAssertion(alg, clientId, audience, key, kid)` | A signed client assertion (RFC 7523 section 2.2, `private_key_jwt`) -> `string`. |
| `oauth.clientCredentialsJwt(config, assertion)` | The Client Credentials grant, authenticated by the assertion instead of the secret -> `Token`. |
| `oauth.authorize(config, redirectUri)`        | Start an authorization-code sign-in with PKCE -> `AuthRequest` (open its `url` in a browser). |
| `oauth.authorizeParams(config, redirectUri, extra)` | `authorize` with more URL parameters (`access_type`, `prompt`, `nonce`, `login_hint`, ...). |
| `oauth.awaitCode(req, server)`                | Catch the redirect on a loopback `httpd` server -> the code. |
| `oauth.codeFromRedirect(req, redirectedUrl)`  | The code from a redirected URL, its `state` checked. |
| `oauth.exchangeCode(config, req, code)`       | Trade the code (with the PKCE verifier) for a `Token`. |
| `oauth.exchangeCodeRaw(config, code, verifier, redirectUri)` | `exchangeCode` with a verifier and redirect made elsewhere (a relaying server). |
| `oauth.refresh(config, refreshToken)`         | Trade a refresh token for a new `Token` (keeps the refresh token when the server omits it). |
| `oauth.deviceStart(config)`                   | Begin the Device Authorization grant -> `DeviceAuth` (show the user the URL + code). |
| `oauth.deviceWait(config, deviceAuth)`        | Poll until the user approves -> `Token` (backs off on `slow_down`; polls again after a network failure). |
| `oauth.devicePoll(config, deviceAuth)`        | Poll once, without waiting -> `DevicePoll`. |
| `oauth.jwtAssertion(alg, issuer, subject, audience, lifetimeSec, extra, key, kid)` | Build a signed RFC 7523 assertion (`iss` / `sub` / `aud` / `iat` / `exp` plus the `extra` claims map) -> `string`. |
| `oauth.jwtBearer(config, assertion)`          | The JWT Bearer grant (RFC 7523): trade the assertion for a `Token`. |
| `oauth.isExpired(token)`                      | Whether the token is past its expiry (30s skew buffer); `expiresAt` 0 (unknown) is never expired. |
| `oauth.save(path, token)` / `oauth.load(path)` | Persist / reload a token as JSON (via `fs`). `save` writes an owner-only `0600` file and renames it into place; `load` refuses a file that group or others may access. |

`oauth` ships with Jennifer, so a literal of its structs (`oauth.Config{...}`)
may leave a field out, which then takes its zero value.

## Flows

Five grants ship:

- **Client Credentials** - `clientCredentials(config)`: a service authenticates
  as itself (no user), for machine-to-machine APIs. `clientCredentialsJwt`
  does the same with a signed client assertion instead of a secret.
- **Refresh Token** - `refresh(config, refreshToken)`: exchange a long-lived
  refresh token for a fresh access token. The reply often omits the refresh
  token; the module carries the old one forward so the returned `Token` always
  has one.
- **Device Authorization Grant** - `deviceStart` then `deviceWait`: the
  CLI-friendly flow. There is no local redirect server - you show the user a
  URL and a short code, they approve in a browser, and `deviceWait` polls the
  token endpoint (honouring the server's `interval` and `slow_down`) until it
  returns a token.
- **JWT Bearer** (RFC 7523) - `jwtAssertion` then `jwtBearer`: the client signs
  a short-lived JWT with its own private key and trades it for an access token.
  This is how **service accounts** authenticate (Google Cloud, Salesforce, Okta,
  and other RFC 7523 providers), with no client secret and no user.
- **Authorization Code with PKCE** - `authorize`, then `awaitCode` (or
  `codeFromRedirect`), then `exchangeCode`: the browser sign-in, for providers
  and scopes that offer no device flow.

Every grant posts the client secret, a refresh token or a code, so the token
and device endpoints must be https; plain http is accepted only on this
machine (`127.0.0.1`, `localhost`, `[::1]`), for a test server. A `Config`
built by hand is checked when it is used. A reply may be at most 1 MiB (over it is
`"limit"`), a read may stall at most 15 s, and a request takes at most 60 s in
all (a stall or overrun is `"timeout"`); the abandoned request's socket is closed, so a hostile or
broken endpoint can neither fill memory nor hold the program or a connection.
Every request made with a `Config` uses its `tlsOptions` (`net.TLSOptions`): the
zero value verifies the endpoint's certificate against the system's roots;
`caCert` (PEM) trusts a private CA instead, as for a self-hosted provider
whose certificate an in-house CA signed. `discover` given them fetches the
metadata with them and returns a `Config` that carries them:

```jennifer
use fs;
use net;
import "oauth.j" as oauth;

def tls as net.TLSOptions init net.TLSOptions{caCert: fs.readBytes("/etc/ssl/lan-ca.pem")};
def cfg as oauth.Config init oauth.discover("https://sso.lan/realms/main",
    "id", "secret", "openid", $tls);
def tok as oauth.Token init oauth.clientCredentials($cfg);
```

`skipVerify` turns the check off; it is for a throwaway test server only,
since anyone on the path can then read the client secret.
`deviceWait` never sleeps past the device code's expiry.

## Relaying a sign-in

A server that signs its own clients in through a provider (a package registry
whose command-line client logs in with GitHub, say) holds no sign-in from
start to end: each step arrives as a separate request. Three calls fit that:

- `oauth.devicePoll(config, deviceAuth)` makes **one** poll and returns a
  `DevicePoll` instead of waiting: `state` is `"ok"` (with `token`),
  `"pending"`, `"slow_down"`, or `"failed"` with the provider's `errorCode`
  (`access_denied`, `expired_token`, ...) and the HTTP `status`, so the server
  can tell a refusal from a provider fault (GitHub answers an already used
  device code with an HTML 500 page: `errorCode` `""`, `status` 500). Keeping
  to `intervalSec` and `expiresAt` is the caller's job. A `DeviceAuth` rebuilt
  from its fields works as well as one from `deviceStart`.
- `oauth.exchangeCodeRaw(config, code, verifier, redirectUri)` trades a code
  its client caught, with the client's PKCE verifier (43 to 128 characters,
  RFC 7636) and redirect URI.
- `oauth.discoverMetadata(issuer, clientId, clientSecret, scope)` is
  `discover` returning a `Discovery`: the `Config`, the OpenID Connect
  `userinfoUrl` (checked like the other endpoints; `""` when not named), and
  the whole `metadata` document. Keep it from startup to skip the fetch on
  each sign-in.

## Discovery

`oauth.discover(issuer, clientId, clientSecret, scope)` fetches the provider's
metadata document and returns a `Config` with its token, device and
authorization endpoints. It tries the OpenID Connect location
(`<issuer>/.well-known/openid-configuration`), then RFC 8414's
(`/.well-known/oauth-authorization-server` before the issuer's path). The
document must name exactly the issuer asked for, and the issuer and every
endpoint must be https; plain http is accepted only on this machine
(`127.0.0.1`, `localhost`, `[::1]`), for a test server. Most providers publish
one - Google (`https://accounts.google.com`), Microsoft Entra ID for one
tenant (`https://login.microsoftonline.com/<tenant-id>/v2.0`), Okta, Auth0,
Keycloak, Oracle Identity Domains, AWS Cognito - so a preset is rarely needed.
Entra ID's multi-tenant `common` metadata names a placeholder issuer
(`.../{tenantid}/v2.0`), which `discover` refuses; use the
`@deckyard/oauthext` preset for it.

## Client assertions

A confidential client can prove who it is with a JWT signed by its own key
instead of a shared secret (RFC 7523 section 2.2; OpenID Connect calls it
`private_key_jwt`). `oauth.clientAssertion(alg, clientId, audience, key, kid)`
builds it: `iss` and `sub` the client id, `aud` the token endpoint, a random
`jti`, valid for five minutes. `oauth.clientCredentialsJwt(config, assertion)`
sends it with `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer`;
the client secret is not sent. Make a new assertion for each request.

```jennifer
def a as string init oauth.clientAssertion("RS256", $cfg.clientId, $cfg.tokenUrl,
    fs.readSecretBytes("client-key.pem"), "key-1");
def tok as oauth.Token init oauth.clientCredentialsJwt($cfg, $a);
```

## Authorization Code with PKCE

The sign-in most providers offer to programs running on the user's machine:
the user signs in in their browser, and the provider redirects the browser back
to the program with a one-time code. `oauth.authorize(config, redirectUri)`
makes a random `state` and a PKCE code verifier (RFC 7636, S256) and returns an
`AuthRequest` whose `url` the user opens. RFC 8252 advises a loopback redirect
(`http://127.0.0.1:<port>/<path>`, registered with the provider); listen there
with [`httpd`](../libraries/httpd.md) and let `oauth.awaitCode(req, server)`
catch the redirect. It answers the browser with a short page, ignores requests
for another path or with another `state`, and returns the code, or raises the
provider's error (`authorization refused: access_denied: ...`). A program that
receives the redirect another way passes the URL to
`oauth.codeFromRedirect(req, url)`, which also takes the bare query
(`code=...&state=...`, with or without the leading `?`). `oauth.exchangeCode(config, req, code)`
then trades the code, with the verifier, for a `Token`.

```jennifer
def srv as httpd.Server init httpd.listen("127.0.0.1:8765");
def req as oauth.AuthRequest init oauth.authorize($cfg, "http://127.0.0.1:8765/callback");
io.printf("open %s\n", $req.url);
def tok as oauth.Token init oauth.exchangeCode($cfg, $req, oauth.awaitCode($req, $srv));
httpd.shutdown($srv);
```

`awaitCode` blocks until the redirect arrives; run it in a task and
`task.waitTimeout` to bound the wait, and `httpd.shutdown` the server on a
timeout so the waiting task ends too.

The checks: the authorization URL must be https (plain http only on this
machine); the redirect URI https, http on this machine (RFC 8252 section 7.3),
or a private-use scheme named like a reverse domain (`com.example.app:/cb`,
section 7.1), with no fragment. A redirect whose `state` differs, or that
repeats a parameter (RFC 6749 section 3.1), is refused; `codeFromRedirect` also
refuses a URL that goes elsewhere than the redirect URI. `awaitCode` answers
such requests and keeps waiting, however many arrive, so a stray or forged
request cannot end the sign-in. To give up, shut the server down from the task
that waits with `task.waitTimeout`. A loopback redirect URI's path may not
hold a `%`-escape: `awaitCode` compares it with the decoded path the browser
asks for, so `/caf%C3%A9` would never match (and `%2F` has no single decoded
form).

`oauth.authorizeParams(config, redirectUri, extra)` adds parameters to the
authorization URL: OpenID Connect's `nonce`, `login_hint` and `prompt`, or a
provider's own. Google issues a refresh token only when asked for offline
access:

```jennifer
def req as oauth.AuthRequest init oauth.authorizeParams($cfg, $redirect,
    {"access_type": "offline", "prompt": "consent"});
```

The extras may not replace the parameters `authorize` sets itself.

## Token fields

Besides the standard fields, a `Token` keeps the OpenID Connect `id_token` as
`idToken` (verify it with [`jwt.verifyJwks`](jwt.md) before trusting its
claims) and the reply's other top-level string, number and boolean fields in
`extra`, as text: Salesforce's `instance_url`, Microsoft's `ext_expires_in`.
`save` / `load` keep both.

## JWT Bearer (service accounts)

`oauth.jwtAssertion` builds the standard claim set - `iss` (the client or
service-account id), `sub` (the user acted for; `""` leaves it out), `aud`
(usually the token endpoint URL), `iat` = now and `exp` = now + `lifetime`
seconds - adds the provider's `extra` claims (a `json.Value` map: a `scope`, a
`jti`, ...; it may not set the five above), and signs it through
[`jwt.signWithKid`](jwt.md) with `alg` and an optional header `kid`.
`oauth.jwtBearer` posts it with
`grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer`, plus `config.scope`
when set and the client id / secret only when the config has them (the signed
assertion usually authenticates the client by itself).

The module stays provider-neutral: what goes into the claims is the provider's
convention. For example, a Google service account puts its scopes in the
assertion and names its key in `kid`, with the values from its JSON key file:

```jennifer
use encoding;
use fs;
use json;
import "oauth.j" as oauth;

def key as json.Value init json.decode(fs.readSecretString("service-account.json"));
def tokenUrl as string init json.asString($key, "/token_uri");
def extra as json.Value init json.set(json.map(), "/scope",
    "https://www.googleapis.com/auth/cloud-platform");
def a as string init oauth.jwtAssertion("RS256", json.asString($key, "/client_email"),
    "", $tokenUrl, 3600,
    $extra,
    encoding.encode("utf-8", json.asString($key, "/private_key")),
    json.asString($key, "/private_key_id"));
def cfg as oauth.Config init oauth.Config{tokenUrl: $tokenUrl, deviceUrl: "",
    authorizeUrl: "", clientId: "", clientSecret: "", scope: ""};
def tok as oauth.Token init oauth.jwtBearer($cfg, $a);
```

An assertion is good for its `lifetime` only; mint a new one for each token
request rather than reusing it (providers bound the lifetime, often between a
few minutes and an hour). RS\* / ES\* signing needs the default `jennifer`
binary, as the whole module already does.

## Expiry and refresh

A `Token` carries `expiresAt` (a Unix timestamp, computed from the response's
`expires_in`). `oauth.isExpired($token)` reports whether it is past due (with a
30-second skew buffer), so a caller can refresh proactively:

```jennifer
if (oauth.isExpired($tok)) {
    $tok = oauth.refresh($cfg, $tok.refreshToken);
}
```

`oauth.save` / `oauth.load` persist a token to disk (JSON via `fs`) so a
long-running or restarted program keeps its refresh token. An access / refresh
token is a bearer credential, so `save` writes it to a new owner-only `0600`
file beside `path` (created with that mode by `fs.makeTempFile`, so it is never
readable by others, not even for an instant), flushes it to the disk, renames it over `path` and flushes
the directory (the file-permission model `gh` / `aws` use for their token
stores). A crash or a power loss mid-write leaves the old file or the new one,
and a symbolic link at `path` is replaced, not followed. `load` reads with
`fs.readSecretString`: a file with any group or other permission is refused
(kind `"oauth"`; the message names the `chmod 600` to run).

## Feeding mail auth

OAuth2's other half is presenting the token. For mail, that is SASL XOAUTH2:
pass `token.accessToken` to [`sasl.bearer`](sasl.md), and the result drives an
SMTP / IMAP `AUTHENTICATE XOAUTH2`; the mail clients do this with
`Options.auth = "xoauth2"` and the access token as the password.

## Errors

Every error of kind `"oauth"` is an `oauth.OAuthError`. For a provider's OAuth
error its `errorCode`, `description` and `status` hold the values as sent (the
message carries the code and description, control characters as `?`), so a
caller branches on `invalid_grant` without parsing the message. On other
failures `errorCode` and `description` are `""` and `status` is the reply's, or 0.

| Failure | Kind |
| ------- | ---- |
| a token-endpoint error (`{"error":"...","error_description":"..."}`), a device-authorization endpoint's error, a device flow ending in an error (`access_denied`, `expired_token`), a refused authorization redirect (`status` 0) | `"oauth"`, fields filled |
| a reply that is not JSON (the message gives the HTTP status), another status than 200 without an `error`, an empty or missing `access_token` or `token_type` (RFC 6749 section 5.1), a field of the wrong type (`"expires_in":"3599"`, `"scope":null`), an `expires_in` outside 1 s to ten years | `"oauth"` |
| a device-authorization reply with a `user_code` over 64 characters or with a control character, a verification URI that is not https, an `interval` over ten minutes or an `expires_in` over a day | `"oauth"` |
| a grant whose endpoint is not https (or http on this machine), refused before anything is sent | `"oauth"` |
| a malformed reply (a bad status line or framing): `the request to <url> failed: ...` | `"oauth"` |
| a reply over 1 MiB, headers over `http`'s cap, or a reply past `json`'s decoding caps | `"limit"` |
| a read that stalls for 15 s, or a request not done within 60 s (`oauth: <url> did not answer within 60000 ms`) | `"timeout"` |
| a reply cut short | `"closed"` |
| a cancelled task | `"cancelled"` |
| a socket failure (a refused or reset connection, a DNS or TLS failure) | `net.NetError`, `"net"` |

```jennifer
try {
    $token = oauth.refresh($config, $token.refreshToken);
} catch (e) {
    if ($e.kind == "oauth" and $e.errorCode == "invalid_grant") {
        io.printf("the login expired; sign in again\n");
    } else {
        throw $e;
    }
}
```

A non-terminal device-poll status (`authorization_pending`, `slow_down`) is
handled internally by `deviceWait`, not surfaced. A poll answered by an HTML
5xx page is retried, and so is one that fails with kind `"net"`, `"timeout"`
or `"closed"`: the interval doubles each time (RFC 8628 section 3.5), up to
ten minutes. When the code expires after such a failure, the error names it.
Any other reply without JSON ends `deviceWait` (`the reply
is not JSON (HTTP 200)`) instead of polling on until the code expires. `load`
refuses a missing or unreadable file, one that others may access, and a saved token with an empty access
token or type or a negative expiry (kind `"oauth"`); a generic kind from
reading the file (`"limit"` for a file past `fs`'s read cap, `"timeout"`,
`"closed"`, `"cancelled"`) passes through unchanged.

## Out of scope

- **Verifying ID tokens** - `idToken` is kept as received; check it with
  [`jwt.verifyJwks`](jwt.md) against the provider's `jwks_uri`.
- **Anything provider-specific** - endpoint presets, Google's
  service-account key files, a provider's claim conventions. They are in the
  [`@deckyard/oauthext`](https://deckyard.github.io/deck-oauthext/)
  deck (`oauthext.google`, `oauthext.microsoft`,
  `oauthext.googleServiceAccount`), so a new provider is a deck change, not an
  interpreter one. Without the deck, `oauth.discover` with the provider's
  issuer URL covers most providers.

## See also

- [sasl.md](sasl.md) - XOAUTH2, the use-a-token half.
- [jwt.md](jwt.md) - signs the JWT Bearer assertion.
- [http.md](http.md) / [json.md](../libraries/json.md) - what `oauth` composes over.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Crypto, tokens and certificates with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/crypto/) | client credentials and authorization code with PKCE, token refresh |

## API reference

Every exported function, struct and constant of `oauth`, with its signature, generated
from the module's doc comments: [the `oauth` API reference](../api/oauth.md).
