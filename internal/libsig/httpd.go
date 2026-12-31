// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	// A note needs backticks, so it is its own block in a double-quoted string.
	add("httpd", "-- note: A pull loop: `accept` a Request, `respond` to it; `spawn` several loops for a pool.\n"+
		"-- note: After `shutdown`, and on a finished request, calls throw \"closed\".")
	add("httpd", `
-- full
listen(string, httpd.Options?) httpd.Server -- Starts an HTTP server on the TCP address or "unix:" socket path, with the options' limits, HTTPS certificate and key, TLS settings and ETags.
setMaxBufferBudget(int) null -- Sets the process-wide memory budget in bytes that httpd.listen with options enforces (default 4 GiB).
setMaxBufferBudgetFromRAM(int|float) int -- Sets the memory budget to the fraction of the detected RAM or cgroup limit and returns the bytes set.
address(httpd.Server) string -- Returns the address the server is bound to, with the chosen port for ":0".
maxInFlight(httpd.Server) int -- Returns the server's limit on requests in flight.
maxStreams(httpd.Server) int -- Returns the server's limit on open streams and upgraded connections.
shutdown(httpd.Server) null -- Drains the server gracefully: stops accepting, gives accepted requests 5 s to finish, then closes the rest.
accept(httpd.Server) httpd.Request -- Blocks for the next request; throws "closed" once the server is shut down.
method(httpd.Request) string -- Returns the request method, such as "GET".
path(httpd.Request) string -- Returns the decoded URL path of the request.
query(httpd.Request, string) string -- Returns the decoded query parameter of that name, or "" if absent.
rawQuery(httpd.Request) string -- Returns the query string as sent, still percent-encoded and without the "?", or "" if none.
header(httpd.Request, string) string -- Returns the request header (case-insensitive name), repeated lines joined, or "" if absent.
host(httpd.Request) string -- Returns the host the client asked for, from the request line or the Host header.
body(httpd.Request) bytes -- Returns the buffered request body.
owned formFields(httpd.Request) map of string to string -- Parses the body as application/x-www-form-urlencoded, once per request: later calls return the same fields or throw the same error.
owned formParts(httpd.Request) list of encoding.FormPart -- Parses the body as multipart/form-data with the request's Content-Type, once per request: later calls return the same parts or throw the same error.
remoteAddr(httpd.Request) string -- Returns the client address as host:port.
isOpen(httpd.Request) bool -- Reports whether the request still awaits its answer.
timedOut(httpd.Request) bool -- Reports whether the server answered the request itself with 503 because the respond timeout passed.
requestValue(httpd.Request, string) string -- Returns the request-scoped note stored under the key, or "" if unset.
setRequestValue(httpd.Request, string, string) null -- Stores a request-scoped note under the key; it is never sent to the client.
setHeader(httpd.Request, string, string) null -- Sets a response header before respond; an invalid name or value is an error.
removeHeader(httpd.Request, string) null -- Drops the response headers of that name (case-insensitive) set so far; none set is no error.
etag(httpd.Request, string) bool -- Sets the ETag and returns true after answering 304 (or 412) when If-None-Match matches it, else false.
respond(httpd.Request, int, string|bytes) null -- Sends the response with the final status (200 to 999) and the string or bytes body.
respondStream(httpd.Request, int, map of string to string) httpd.Stream -- Sends the response head with the headers and returns the stream its body is written to.
write(httpd.Stream, string|bytes) null -- Writes a part of the body; throws "closed" once the client is gone and "timeout" when it stops reading.
flush(httpd.Stream) null -- Sends what write has buffered.
close(httpd.Stream) null -- Flushes and ends the response; a second close does nothing.
setWriteDeadline(httpd.Stream, int) null -- Ends the whole stream this many milliseconds from now; 0 is no deadline.
setIdleTimeout(httpd.Stream, int) null -- Bounds how long a write may stall, in milliseconds (default: writeTimeoutMs); 0 is no limit.
streamEnded(httpd.Stream) string -- Returns the error kind that ended the stream, "closed" or "timeout", or "" while it is open and once the program closed it.
upgrade(httpd.Request, int, map of string to string) net.Conn -- Sends a 101 head (2xx for CONNECT) and hands the HTTP/1.1 connection to the program.
serveFile(httpd.Request, string) null -- Answers the request with the file at the path, handling content type and range requests.
serveDir(httpd.Request, string) null -- Answers the request with the file under the root matching the request path, never escaping the root.
`)
}
