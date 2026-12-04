# `sse` - server-sent events

Import with `import "sse.j" as sse;`. Reads a `text/event-stream` response
(WHATWG HTML, "Server-sent events") one event at a time as it arrives, over
[`http.openStream`](http.md#streaming-responses). Any method and body can open
a stream, so a `POST` with a JSON body works as the LLM APIs (`openai`,
`anthropic`, `gemini`) need; Firebase Realtime Database listeners and MCP's
streamable HTTP transport stream the same format. `parse` reads a body already
read whole and `format` writes an event for a server to send. Uses `net`
through `http`, so it needs the default **`jennifer`** binary.

```jennifer
use io;
import "http.j" as http;
import "sse.j" as sse;

def s as sse.Stream init sse.open("POST", "https://api.example.com/v1/stream",
    {"Content-Type": "application/json", "Authorization": "Bearer xyz"},
    '{"stream": true}', http.defaultOptions());
while (true) {
    def r as sse.Read init sse.next($s);
    $s = $r.stream;
    if ($r.done) {
        break;
    }
    io.printf("%s: %s\n", $r.event.event, $r.event.data);
}
```

Runnable: [`examples/modules/sse_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/sse_demo.j).

## Surface

| Call / type | Notes |
|---|---|
| `sse.Event` | `event` (type, `"message"` when the event set none), `data` (lines joined with `\n`), `id` (the last event ID, `""` for none), `retry` (reconnection time in ms, 0 for none). |
| `sse.open(method, url, headers, body, options)` | Send the request with `Accept: text/event-stream` (in place of any `Accept` in `headers`); returns an `sse.Stream`. `options` is an [`http.Options`](http.md#options). |
| `sse.next(stream)` | The next event: `sse.Read{event, done, stream}`. Reassign the stream: `$s = $r.stream;`. |
| `sse.close(stream)` | End a stream early (safe twice). |
| `sse.lastEventId(stream)` | The last event ID, for a reconnect's `Last-Event-ID` header. |
| `sse.parse(text)` | `list of Event` from a whole body. |
| `sse.format(event)` | One event as `text/event-stream` lines, ending with the blank line that dispatches it. |
| `sse.Stream` | `status` and `headers` of the response, the `http.Stream` under it (`source`) and the parser state. |
| `sse.SseError` | The error of kind `"sse"`: `kind`, `message`, `status`, `headers`, `body`. |

## Parsing rules

`next` and `parse` follow the spec's "Parsing an event stream":

| Input | Result |
|---|---|
| line ends | `CR`, `LF` and `CRLF`, mixed; a `CRLF` split between two reads is one line end |
| a UTF-8 BOM at the start of the stream | dropped (once; a later one is data) |
| `: text` | a comment (a keep-alive), skipped |
| `name: value` | one space after the colon dropped; a line without a colon is a field with an empty value |
| `data` | appended; several `data` lines join with `\n` |
| `event` | the event type; `"message"` when not set |
| `id` | the last event ID, kept for later events; an empty `id` resets it; a value holding NUL is ignored |
| `retry` | taken when all ASCII digits (1 to 15), else ignored |
| other fields | ignored |
| a blank line | dispatches the event; one without a `data` line is none |
| the end of the stream | an event not finished by a blank line is dropped |
| bytes that are not UTF-8 | `SseError` (not replaced with U+FFFD) |

`Event.id` and `Event.retry` are the stream's values when the event was
dispatched, so a `retry` sent in a block without data reaches the next event.

## Opening and errors

| Situation | Result |
|---|---|
| status other than 200 | `SseError` with `status`, `headers` and `body` (the error body, read under `options.maxBytes`; `""` with " (body is not valid UTF-8)" in the message when it is not text) |
| 200 with a `Content-Type` other than `text/event-stream` (parameters allowed) | `SseError` with `status` and `headers`, `body` `""` |
| a line or an event's data over 16 MiB | `Error{kind: "limit"}` |
| the whole stream over `options.maxBytes` (64 MiB by default) | `Error{kind: "limit"}` from `http` |
| no byte within the idle timeout (`options.timeoutMs`, 30 s by default) | `Error{kind: "timeout"}` |
| the server closes mid chunk | `Error{kind: "closed"}` |
| `sse.close` from another task while `next` waits | `Error{kind: "closed"}` in the waiting task |
| `format`: CR or LF in `event` or `id`, NUL in `id`, a negative `retry` | `SseError`, `status` 0 |

Errors of `http` (kind `"net"`, `"http"`, the generic kinds) pass through
unchanged. After an error the connection is closed. `options.maxRedirects` and
`maxRetries` must be 0, as for `http.openStream`.

A long-lived stream sets `maxBytes: math.MAX_INT` and an idle timeout above
the server's keep-alive interval:

```jennifer
use math;
import "http.j" as http;
import "sse.j" as sse;
def o as http.Options;
$o.maxBytes = math.MAX_INT;
$o.timeoutMs = 120000;
def s as sse.Stream init sse.open("GET", "https://example.firebaseio.com/feed.json", {}, "", $o);
```

## Reconnecting

Reconnection stays with the caller: EventSource-style automatic reconnect only
fits `GET` streams and would hide failures. Open a new stream with the
`Last-Event-ID` header and wait `retry` ms first when the server set one:

```jennifer
use time;
import "http.j" as http;
import "sse.j" as sse;
def url as string init "https://example.com/events";
def s as sse.Stream init sse.open("GET", $url, {}, "", http.defaultOptions());
# ... read until done or a "closed" / "timeout" error, then:
def headers as map of string to string init {};
if (sse.lastEventId($s) != "") {
    $headers["Last-Event-ID"] = sse.lastEventId($s);
}
if ($s.retry > 0) {
    time.sleep(time.fromMilliseconds($s.retry));
}
$s = sse.open("GET", $url, $headers, "", http.defaultOptions());
```

## Serving

`sse.format` writes the event lines a server sends. `httpd` answers each
request with one complete body, so a server that holds a stream open writes the
response itself over `net` (or sends a finished batch of events as one body).

## Performance

A stream reads at most 4 KiB at a time (`http.Stream.pieceBytes`), which keeps
the bytes a `Stream` carries between `next` calls small. `next` costs about
60 microseconds an event on a backlog of small events (200,000 in 11.5 s),
`parse` about 20.

## See also

- [http.md](http.md) - `openStream` / `readStream`, the transport under this.
- [mcp.md](mcp.md) - the MCP client, whose streamable HTTP transport uses this format.
- [modules/index.md](index.md) - the module catalog and import rules.

## API reference

Every exported function, struct and constant of `sse`, with its signature, generated
from the module's doc comments: [the `sse` API reference](../api/sse.md).
