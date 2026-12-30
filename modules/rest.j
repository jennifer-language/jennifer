# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * An ergonomic REST layer over the `http` client and `json`. Hold a
 * value-semantic Client (base URL + default headers + an `http.Options` request
 * policy) and call JSON-aware verbs; the module handles base-URL joining, query
 * strings, `Content-Type`, and Bearer / Basic auth headers. It is pure
 * composition - no sockets, no parsing of its own - so all the transport lives in
 * `http` (which uses `net`), and this module needs the default `jennifer` binary.
 * A 4xx / 5xx is a normal Response (inspect `.status`), not a crash. Build a
 * client with `rest.client`; layer on TLS (`rest.withCA` / `rest.withSkipVerify`), a
 * per-request timeout (`rest.withTimeout`), redirect-following
 * (`rest.withRedirects`), and retries (`rest.withRetries`) - each inherited from
 * `http.send`. For paginated collections, `rest.paginate` (Link header) and
 * `rest.paginateCursor` (cursor field) walk every page.
 *
 * The verbs that decode a body (`getJson`, `paginate`, `paginateCursor`) throw
 * a `rest.HttpError` on a non-2xx status: kind `"rest"`, the status, the
 * response headers and the body as fields, so a caller branches on
 * `$e.status` instead of parsing the message. Every error of kind `"rest"`
 * is an `HttpError`.
 * @module rest
 * @note Plain verbs return a 4xx / 5xx as a `Response`; `getJson` and
 *   `paginate*` throw `HttpError`. Paths are not escaped: `uri.encode` each
 *   segment.
 * @example
 * use json;
 * import "rest.j" as rest;
 * def api as rest.Client init rest.withHeader(rest.client("https://api.example.com"),
 *     "Authorization", rest.bearer("my-token"));
 * def user as json.Value init rest.getJson($api, "/users/1", {});
 */
use strings;
use convert;
use encoding;
use maps;
use lists;
use json;
use regex;
import "./http.j" as http;
import "./uri.j" as uri;
include "credential_headers.inc.j";

/**
 * A REST client: a base URL every path joins onto, default headers sent with
 * every request (auth lives here), and the `http.Options` request policy
 * (per-request timeout, body cap, redirect-following, retry / backoff, and TLS)
 * applied to every call. Value-semantic; thread it per call.
 * @field baseUrl {string} the base URL every path joins onto
 * @field headers {map of string to string} default headers sent with every request
 * @field options {http.Options} the request policy (timeout, cap, redirects, retries, tls); zero
 *   value = defaults, full TLS verification, no redirects / retries
 * @field allowInsecureHttp {bool} let an `Authorization`, `Proxy-Authorization` or `Cookie` header
 *   go over plain `http://` to a host other than loopback (default false: the call throws)
 */
export def struct Client {
    baseUrl as string,
    headers as map of string to string,
    options as http.Options,
    allowInsecureHttp as bool
};

/**
 * A REST response: the status code, response headers, and the body text.
 * @field status {int} the HTTP status code
 * @field headers {map of string to string} the response headers (lowercased keys)
 * @field body {string} the response body text
 */
export def struct Response {
    status as int,
    headers as map of string to string,
    body as string
};

/**
 * A non-2xx response where the module needed a JSON body (`getJson`,
 * `paginate`, `paginateCursor`), or a request refused before it is sent. Every
 * error of kind `"rest"` is one, so its fields are safe to read once the kind
 * matches.
 * @field kind {string} always `"rest"`
 * @field message {string} `<function>: HTTP <status>: <body>`, or `rest.paginate: <reason>` for a
 *   Link header it cannot follow, `rest: <reason>` for a refused request or a non-2xx whose body
 *   is not UTF-8 (any verb throws it)
 * @field status {int} the HTTP status code, 0 when no request was sent
 * @field headers {map of string to string} the response headers (lowercased keys)
 * @field body {string} the response body text, `""` when it is not UTF-8
 * @example
 * try {
 *     def user as json.Value init rest.getJson($api, "/users/1", {});
 * } catch (e) {
 *     if ($e.kind == "rest" and $e.status == 404) {
 *         io.printf("no such user\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct HttpError {
    kind as string,
    message as string,
    status as int,
    headers as map of string to string,
    body as string
};

# --- pure helpers (private + exported) -----------------------------

# refuse throws the HttpError for a request that is not sent.
func refuse(why as string) {
    throw HttpError{kind: "rest", message: "rest: " + $why, status: 0, headers: {}, body: ""};
}

# joinUrl joins a base URL and a path with exactly one slash between them. An
# already-absolute path (a full http(s):// URL, e.g. a Link-header "next") is
# returned as-is, so pagination can feed back a server-supplied absolute URL.
# A base URL with a query or a fragment has no place for the path.
func joinUrl(baseUrl as string, path as string) {
    def low as string init strings.lower($path);
    if (strings.startsWith($low, "http://") or strings.startsWith($low, "https://")) {
        return $path;
    }
    if (strings.contains($baseUrl, "?") or strings.contains($baseUrl, "#")) {
        refuse("the base URL must not have a query or a fragment");
    }
    def base as string init $baseUrl;
    if (strings.endsWith($base, "/")) {
        $base = $base[..len($base) - 1];
    }
    if (strings.startsWith($path, "/")) {
        return $base + $path;
    }
    return $base + "/" + $path;
}

# queryString builds a "?k=v&..." query from a param map (form-encoded by
# uri.buildQuery, a space as "+"), or "" when the map is empty.
func queryString(params as map of string to string) {
    if (len($params) == 0) {
        return "";
    }
    return "?" + uri.buildQuery($params);
}

# requestUrl is the URL a call requests: the base joined with `path`, then the
# query map, which goes on with "&" after a query the path already has. A
# fragment is dropped (it is never sent).
func requestUrl(baseUrl as string, path as string, params as map of string to string) {
    def url as string init strings.split(joinUrl($baseUrl, $path), "#")[0];
    def query as string init queryString($params);
    if ($query == "" or not strings.contains($url, "?")) {
        return $url + $query;
    }
    if (strings.endsWith($url, "?") or strings.endsWith($url, "&")) {
        return $url + $query[1..];
    }
    return $url + "&" + $query[1..];
}

# checkTransport refuses a credential over plain http:// to a remote host,
# where anyone on the path could read it.
func checkTransport(c as Client, url as string) {
    if ($c.allowInsecureHttp or not http.isCleartextRemote($url)) {
        return;
    }
    if (hasCredentials($c.headers)) {
        refuse("credentials need an https:// URL (http:// only with allowInsecureHttp)");
    }
}

# replaceHeader returns headers with `name` set to `value`, any entry of that
# name in another case dropped: the two would go out as two header lines.
func replaceHeader(headers as map of string to string, name as string, value as string) {
    def lname as string init strings.lower($name);
    def out as map of string to string init {};
    for (def k in $headers) {
        if (strings.lower($k) != $lname) {
            $out[$k] = $headers[$k];
        }
    }
    $out[$name] = $value;
    return $out;
}

/**
 * Build an `Authorization` value for a Bearer token.
 * @param token {string} the bearer token
 * @return {string} the "Bearer <token>" header value
 */
export func bearer(token as string) as string {
    return "Bearer " + $token;
}

/**
 * Build an `Authorization` value for HTTP Basic auth (base64 of "user:password").
 * @param user {string} the username
 * @param pass {string} the password
 * @return {string} the "Basic <base64>" header value
 * @throws {HttpError} kind "rest" for a user name holding `:`, which would read as the start of the
 *   password (RFC 7617)
 */
export func basic(user as string, pass as string) as string {
    if (strings.contains($user, ":")) {
        refuse("basic: the user name must not contain \":\"");
    }
    def creds as bytes init encoding.encode("utf-8", $user + ":" + $pass);
    return "Basic " + encoding.toText("base64", $creds);
}

/**
 * Return a copy of the client with one default header set, replacing one of
 * that name in any case.
 * @param c {Client} the client to copy
 * @param name {string} the header name
 * @param value {string} the header value
 * @return {Client} a new client with the header set
 */
export func withHeader(c as Client, name as string, value as string) as Client {
    def nc as Client init $c;
    $nc.headers = replaceHeader($c.headers, $name, $value);
    return $nc;
}

/**
 * Build a Client for a base URL, with no default headers and full TLS
 * verification. Layer auth / headers on with `withHeader` and TLS relaxation
 * with `withCA` / `withSkipVerify`. A call with an `Authorization` or `Cookie`
 * header needs an `https://` URL or a loopback host, unless
 * `$c.allowInsecureHttp` is set.
 * @param baseUrl {string} the base URL every path joins onto, without a query or fragment (a call
 *   on such a base throws kind "rest")
 * @return {Client} a new client
 */
export func client(baseUrl as string) as Client {
    def o as http.Options; # zero value: default timeout / cap, verify TLS, no redirects / retries
    return Client{baseUrl: $baseUrl, headers: {}, options: $o, allowInsecureHttp: false};
}

/**
 * Return a copy of the client that trusts a private-CA / self-signed PEM
 * certificate (instead of the system roots) for every `https://` request.
 * The safer alternative to `withSkipVerify`: the server is still authenticated.
 * @param c {Client} the client to copy
 * @param pem {bytes} a PEM certificate to trust
 * @return {Client} a new client pinned to the CA
 */
export func withCA(c as Client, pem as bytes) as Client {
    def nc as Client init $c;
    $nc.options.tlsOptions.caCert = $pem;
    return $nc;
}

/**
 * Return a copy of the client that skips TLS certificate verification for every
 * `https://` request. This disables server authentication and exposes the
 * connection to a man-in-the-middle - use only for a trusted LAN endpoint you
 * cannot give a proper CA; prefer `withCA`.
 * @param c {Client} the client to copy
 * @return {Client} a new client that accepts any certificate
 */
export func withSkipVerify(c as Client) as Client {
    def nc as Client init $c;
    $nc.options.tlsOptions.skipVerify = true; # lint-disable: L124
    return $nc;
}

/**
 * Return a copy of the client with a per-request idle timeout (milliseconds; 0 =
 * the 30s default). Bounds each read, so a hung server fails rather than blocking.
 * @param c {Client} the client to copy
 * @param timeoutMs {int} the per-read idle timeout in milliseconds
 * @return {Client} a new client with the timeout set
 */
export func withTimeout(c as Client, timeoutMs as int) as Client {
    def nc as Client init $c;
    $nc.options.timeoutMs = $timeoutMs;
    return $nc;
}

/**
 * Return a copy of the client that follows up to `maxRedirects` 3xx redirects
 * (0 = none; the 3xx is returned as-is). Inherits `http.send`'s redirect rules.
 * @param c {Client} the client to copy
 * @param maxRedirects {int} the redirect hop limit
 * @return {Client} a new client that follows redirects
 */
export func withRedirects(c as Client, maxRedirects as int) as Client {
    def nc as Client init $c;
    $nc.options.maxRedirects = $maxRedirects;
    return $nc;
}

/**
 * Return a copy of the client that retries a 429 / 5xx up to `maxRetries` times
 * with exponential backoff (honouring a numeric `Retry-After`). Use
 * `rest.withBackoff` for a non-default base backoff.
 * @param c {Client} the client to copy
 * @param maxRetries {int} the retry limit
 * @return {Client} a new client that retries
 */
export func withRetries(c as Client, maxRetries as int) as Client {
    def nc as Client init $c;
    $nc.options.maxRetries = $maxRetries;
    return $nc;
}

/**
 * Return a copy of the client with a base retry backoff in milliseconds (doubled
 * each attempt; 0 = the 250ms default). Pairs with `rest.withRetries`.
 * @param c {Client} the client to copy
 * @param backoffMs {int} the base backoff in milliseconds
 * @return {Client} a new client with the backoff set
 */
export func withBackoff(c as Client, backoffMs as int) as Client {
    def nc as Client init $c;
    $nc.options.backoffMs = $backoffMs;
    return $nc;
}

# --- request core (private) ----------------------------------------

# send runs one request through `http`, joining the URL and merging the client's
# default headers, and wraps the reply as a rest Response.
func send(
    c as Client,
    method as string,
    path as string,
    query as map of string to string,
    contentType as string,
    body as string) {
    def url as string init requestUrl($c.baseUrl, $path, $query);
    checkTransport($c, $url);
    def headers as map of string to string init $c.headers;
    if (len($contentType) > 0) {
        $headers = replaceHeader($headers, "Content-Type", $contentType);
    }
    # Route through http.send so the client's whole policy applies: per-request
    # timeout / body cap, redirect-following, retry / backoff, and TLS. A zero
    # Options is a plain one-shot request, exactly as before.
    def r as http.Response;
    try {
        $r = http.send($method, $url, $headers, $body, $c.options);
    } catch (e) {
        # A non-2xx whose body is not UTF-8 (a proxy's error page) still has a
        # status; a 2xx goes on as http's error, which carries the bytes.
        if ($e.kind == "http" and $e.status != 0 and ($e.status < 200 or $e.status >= 300)) {
            throw HttpError{
                kind: "rest",
                message: "rest: HTTP {$e.status}: the body is not UTF-8",
                status: $e.status,
                headers: $e.headers,
                body: ""
            };
        }
        throw $e;
    }
    return Response{status: $r.status, headers: $r.headers, body: $r.body};
}

# --- verbs (exported) ----------------------------------------------

/**
 * Issue a GET with an optional query map ({} for none).
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param query {map of string to string} query parameters ({} for none), added to a query the path
 *   already has
 * @return {Response} the response
 * @throws {HttpError} kind "rest" when the request is refused before it is sent: a credential for a
 *   remote `http://` host, or a base URL with a query or fragment (every call of this module)
 */
export func get(c as Client, path as string, query as map of string to string) as Response {
    return send($c, "GET", $path, $query, "", "");
}

/**
 * Issue a DELETE with an optional query map.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param query {map of string to string} query parameters ({} for none)
 * @return {Response} the response
 */
export func delete(c as Client, path as string, query as map of string to string) as Response {
    return send($c, "DELETE", $path, $query, "", "");
}

/**
 * Issue a POST with a content type and body.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param contentType {string} the `Content-Type` header value
 * @param body {string} the request body
 * @return {Response} the response
 */
export func post(c as Client, path as string, contentType as string, body as string) as Response {
    return send($c, "POST", $path, {}, $contentType, $body);
}

/**
 * Issue a PUT with a content type and body.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param contentType {string} the `Content-Type` header value
 * @param body {string} the request body
 * @return {Response} the response
 */
export func put(c as Client, path as string, contentType as string, body as string) as Response {
    return send($c, "PUT", $path, {}, $contentType, $body);
}

/**
 * Issue a PATCH with a content type and body.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param contentType {string} the `Content-Type` header value
 * @param body {string} the request body
 * @return {Response} the response
 */
export func patch(c as Client, path as string, contentType as string, body as string) as Response {
    return send($c, "PATCH", $path, {}, $contentType, $body);
}

# --- JSON verbs (exported) -----------------------------------------

/**
 * Issue a GET and decode the response body as JSON.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param query {map of string to string} query parameters ({} for none)
 * @return {json.Value} the decoded response body
 * @throws {HttpError} kind "rest" on a non-2xx status
 */
export func getJson(c as Client, path as string, query as map of string to string) as json.Value {
    def r as Response init get($c, $path, $query);
    return decodeOk("rest.getJson", $r);
}

/**
 * Issue a POST with a JSON body; returns the Response (inspect status).
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param body {json.Value} the JSON request body
 * @return {Response} the response
 */
export func postJson(c as Client, path as string, body as json.Value) as Response {
    return send($c, "POST", $path, {}, "application/json", json.encode($body));
}

/**
 * Issue a PUT with a JSON body.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param body {json.Value} the JSON request body
 * @return {Response} the response
 */
export func putJson(c as Client, path as string, body as json.Value) as Response {
    return send($c, "PUT", $path, {}, "application/json", json.encode($body));
}

/**
 * Issue a PATCH with a JSON body.
 * @param c {Client} the client
 * @param path {string} the request path, joined onto the base URL
 * @param body {json.Value} the JSON request body
 * @return {Response} the response
 */
export func patchJson(c as Client, path as string, body as json.Value) as Response {
    return send($c, "PATCH", $path, {}, "application/json", json.encode($body));
}

# --- pagination (exported) -----------------------------------------

# Link-header grammar pieces (RFC 8288 3, RFC 9110 5.6): optional whitespace,
# a token, and a quoted string with backslash escapes.
def const LINK_OWS as string init '[ \t]*';
def const LINK_TOKEN as string init "[!#$%&'*+.^_`|~0-9A-Za-z-]+";
def const LINK_QUOTED as string init '"((?:[^"\\]|\\.)*)"';

# linkFail throws the error for a Link header that does not parse.
func linkFail() {
    throw Error{kind: "value", message: "rest.paginate: malformed Link header"};
}

# parseNextLink returns the target of the first link whose `rel` names `next`
# in an RFC 8288 Link header (`<url>; rel="next", <url2>; rel="prev"`), or ""
# if there is none. The header is parsed as a whole: a comma inside `<...>` or
# a quoted parameter does not split it, `rel` is a space-separated list
# (`rel="prev next"`), relation types compare case-insensitively, and only a
# link's first `rel` counts (RFC 8288 3.3). A header that does not parse
# throws kind "value" (paginate reports it as an HttpError).
func parseNextLink(linkHeader as string) {
    def rest as string init $linkHeader;
    def next as string init "";
    while (true) {
        # Empty list elements (", ,") are allowed and skipped (RFC 9110 5.6.1).
        def sep as regex.Match init regex.find('^' + LINK_OWS + '(,' + LINK_OWS + ')*', $rest);
        $rest = $rest[$sep.end..];
        if ($rest == "") {
            return $next;
        }
        def target as regex.Match init regex.find('^<([^<>]*)>', $rest);
        if ($target.start < 0) {
            linkFail();
        }
        $rest = $rest[$target.end..];
        def rel as string init "";
        def sawRel as bool init false;
        while (true) {
            def param as regex.Match init regex.find(
                '^' + LINK_OWS + ';' + LINK_OWS + '(' + LINK_TOKEN + ')(?:' + LINK_OWS + '=' +
                    LINK_OWS + '(?:' + LINK_QUOTED + '|(' + LINK_TOKEN + ')))?',
                $rest);
            if ($param.start < 0) {
                break;
            }
            $rest = $rest[$param.end..];
            if (strings.lower($param.groups[0]) == "rel" and not $sawRel) {
                $sawRel = true;
                $rel = $param.groups[1] + $param.groups[2];
            }
        }
        # A link ends at a comma or the end of the header; anything else is junk.
        if (not regex.matches('^' + LINK_OWS + '(,|$)', $rest)) {
            linkFail();
        }
        if ($next == "") {
            for (def r in regex.split('[ \t]+', strings.trim($rel))) {
                if (strings.lower($r) == "next") {
                    $next = $target.groups[0];
                }
            }
        }
    }
    return $next;
}

# originOf is a URL's origin (scheme, host, port) for comparison: lowercased,
# with the scheme's default port written out.
func originOf(url as string) {
    def u as uri.Uri init uri.parse($url);
    def scheme as string init strings.lower($u.scheme);
    def port as string init $u.port;
    if ($port == "") {
        $port = "80";
        if ($scheme == "https") {
            $port = "443";
        }
    }
    return $scheme + "://" + strings.lower($u.host) + ":" + $port;
}

# MAX_EXCERPT is how much of an error page an error message shows; the error's
# `body` holds all of it.
def const MAX_EXCERPT as int init 500;

func excerpt(body as string) as string {
    if (len($body) <= MAX_EXCERPT) {
        return $body;
    }
    return $body[..MAX_EXCERPT] + "...";
}

# decodeOk decodes a body as JSON, throwing an HttpError on a non-2xx status
# first: a 4xx / 5xx often carries an HTML error page, which would otherwise
# throw a generic JSON-parse error and lose the status and body.
func decodeOk(fn as string, r as Response) {
    if ($r.status < 200 or $r.status >= 300) {
        throw HttpError{
            kind: "rest",
            message: $fn + ": HTTP {$r.status}: " + excerpt($r.body),
            status: $r.status,
            headers: $r.headers,
            body: $r.body
        };
    }
    return json.decode($r.body);
}

/**
 * Walk a **Link-header** paginated collection (GitHub / GitLab style), following
 * each response's `Link: <url>; rel="next"` until it is absent or `maxPages` is
 * reached, and return the list of decoded page bodies. The first request uses
 * `path` + `query`; each `next` target is resolved against the page's URL and
 * followed as it is (it carries its own query). `rel` may list several
 * relation types (`rel="prev next"`). `maxPages` bounds the walk so a
 * mis-behaving server cannot loop forever. A next link to another origin
 * (scheme, host or port) throws rather than ending the walk early, unless the
 * client's `options.allowInsecureCrossOriginRedirect` is set: following it
 * would send the client's auth headers to a host the server named.
 * @param c {Client} the client
 * @param path {string} the first page's path, joined onto the base URL
 * @param query {map of string to string} query parameters for the first page ({} for none)
 * @param maxPages {int} the maximum number of pages to fetch
 * @return {list of json.Value} the decoded body of each page, in order
 * @throws {HttpError} kind "rest" on a non-2xx page, a malformed Link header, or a next link to
 *   another origin (or not http(s))
 */
export func paginate(
    c as Client,
    path as string,
    query as map of string to string,
    maxPages as int) as list of json.Value {
    def pages as list of json.Value init [];
    def nextPath as string init $path;
    def nextQuery as map of string to string init $query;
    def count as int init 0;
    while (len($nextPath) > 0 and $count < $maxPages) {
        def pageUrl as string init requestUrl($c.baseUrl, $nextPath, $nextQuery);
        def r as Response init get($c, $nextPath, $nextQuery);
        $pages[] = decodeOk("rest.paginate", $r);
        $count = $count + 1;
        $nextPath = "";
        if (maps.has($r.headers, "link")) {
            $nextPath = nextPage($c, $pageUrl, $r);
        }
        $nextQuery = {}; # the next URL carries its own query
    }
    return $pages;
}

# pageFail throws the HttpError for a page whose Link header cannot be
# followed: the page's status, headers and body ride along.
func pageFail(r as Response, why as string) {
    throw HttpError{
        kind: "rest",
        message: "rest.paginate: " + $why,
        status: $r.status,
        headers: $r.headers,
        body: $r.body
    };
}

# nextPage returns the absolute URL of the page after `r` (fetched from
# `pageUrl`), or "" at the end of the walk. The Link target is resolved against
# the page's URL (RFC 8288 3.1). A next link to another origin would replay the
# client's auth headers to a server-named host: it is an error, not a quiet
# end of the walk, unless the client opted into cross-origin forwarding.
func nextPage(c as Client, pageUrl as string, r as Response) {
    def target as string init "";
    try {
        $target = parseNextLink($r.headers["link"]);
    } catch (e) {
        if ($e.kind != "value") {
            throw $e;
        }
        pageFail($r, "malformed Link header");
    }
    if ($target == "") {
        return "";
    }
    def next as string init "";
    try {
        $next = uri.resolve($pageUrl, $target);
        def scheme as string init strings.lower(uri.parse($next).scheme);
        if ($scheme != "http" and $scheme != "https") {
            pageFail($r, "next link is not an http(s) URL");
        }
        def crossOrigin as bool init originOf($next) != originOf($pageUrl);
        if ($crossOrigin and not $c.options.allowInsecureCrossOriginRedirect) {
            pageFail($r, "next link points to another origin");
        }
    } catch (e) {
        if ($e.kind != "uri") {
            throw $e;
        }
        pageFail($r, "malformed next link");
    }
    return $next;
}

/**
 * Walk a **cursor** paginated collection: fetch a page, read the next cursor
 * from the response body at `cursorPointer` (a JSON Pointer, e.g.
 * "/meta/next_cursor"), and re-request with that cursor set as the
 * `cursorParam` query parameter, until the cursor is absent / null / empty or
 * `maxPages` is reached. Returns the list of decoded page bodies. The cursor may
 * be a JSON string or integer.
 * @param c {Client} the client
 * @param path {string} the collection path, joined onto the base URL
 * @param query {map of string to string} the initial query parameters ({} for none)
 * @param cursorPointer {string} a JSON Pointer to the next cursor in each page body
 * @param cursorParam {string} the query-parameter name to send the cursor as
 * @param maxPages {int} the maximum number of pages to fetch
 * @return {list of json.Value} the decoded body of each page, in order
 * @throws {HttpError} kind "rest" on a non-2xx page
 */
export func paginateCursor(
    c as Client,
    path as string,
    query as map of string to string,
    cursorPointer as string,
    cursorParam as string,
    maxPages as int) as list of json.Value {
    def pages as list of json.Value init [];
    def q as map of string to string init $query;
    def count as int init 0;
    while ($count < $maxPages) {
        def r as Response init get($c, $path, $q);
        def doc as json.Value init decodeOk("rest.paginateCursor", $r);
        $pages[] = $doc;
        $count = $count + 1;
        if (not json.has($doc, $cursorPointer)) {
            return $pages;
        }
        def ctype as string init json.typeOf($doc, $cursorPointer);
        def cursor as string init "";
        if ($ctype == "string") {
            $cursor = json.asString($doc, $cursorPointer);
        } elseif ($ctype == "int") {
            $cursor = convert.toString(json.asInt($doc, $cursorPointer));
        } else {
            return $pages; # null or non-scalar cursor: end of the walk
        }
        if (len($cursor) == 0) {
            return $pages;
        }
        $q[$cursorParam] = $cursor;
    }
    return $pages;
}

