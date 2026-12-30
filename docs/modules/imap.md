# `imap` - receive mail (IMAP client)

Import with `import "imap.j" as imap;`. An **IMAP4rev1** receive client (RFC
3501): tagged commands and untagged `*` responses over the `net` system
library, with plaintext / implicit-TLS / STARTTLS transport and auth by `LOGIN`,
XOAUTH2, CRAM-MD5, or SCRAM-SHA-1 / SCRAM-SHA-256. It covers reading and basic
folder management: select a folder, search it with criteria, fetch whole
messages or named headers, set/clear flags, copy or atomically move messages
(RFC 6851), create a folder, and delete (mark `\Deleted` + expunge). Retrieved
messages come back as strings for the [`mime`](mime.md) module to parse, or as
bytes from `fetchBytes`. Because it uses `net`, this module needs the default
`jennifer` binary.

> **On `jennifer-tiny`:** the stock tiny build ships without a network driver;
> this is a build choice, not a TinyGo limitation. A `jennifer-tiny` rebuilt
> with a network stack runs this module too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
use io;
import "imap.j" as imap;
import "mime.j" as mime;
import "transport.j" as transport;

def opts as imap.Options init imap.Options{host: "mail.example.com", port: 993,
    security: transport.Security.Tls, user: "me", pass: "secret"};
for (def raw in imap.fetchAllBytes($opts, "INBOX")) {
    def msg as mime.Part init mime.parseBytes($raw);
    io.printf("subject: %s\n", mime.headerValue($msg, "Subject"));
}
```

Runnable: [`examples/modules/imap_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/imap_demo.j).

## Surface

A session is stateful: `connect`, `selectFolder`, `search` / `fetch` /
`fetchHeaders`, optional `addFlags` / `expunge`, `logout`. `fetchAll` wraps the
common "read every message in a folder" case. Messages are addressed by their
stable UID (see [UIDs](#uids-stable-identifiers)): `search` returns UIDs, and
every message verb takes one.

| Call / type                          | Notes                                                            |
| ------------------------------------ | ---------------------------------------------------------------- |
| `imap.Options`                       | `host`, `port` (1 to 65535, no default; outside it `connect` throws kind `"imap"` before connecting), `security`, `user`, `pass`, `auth`, `allowInsecureAuth`, and the [limits](#timeouts-and-limits) `timeoutMs`, `maxBytes`, `maxTotalBytes`. `host` may be an IPv6 address, bare or in brackets. |
| `imap.Session`                       | A live session over one connection (from `connect`). Copies share the connection and its read buffer. |
| `imap.ImapError`                     | `kind` (`"imap"`), `message`, `status`, `responseCode`, `text`: what every `"imap"` error is (see [Tagged responses and literals](#tagged-responses-and-literals)). |
| `imap.connect(opts)`                 | Open a session: greeting, optional STARTTLS, `LOGIN` / SASL. Refuses `LOGIN` / XOAUTH2 over `.None` unless the host is a loopback one or `allowInsecureAuth` is set. |
| `imap.folders(session, pattern)`     | `LIST` the folders matching `pattern` (`"*"` = all) -> `list of imap.Folder` (`name`, `delimiter`, `flags`). |
| `imap.status(session, folder)`       | `STATUS` counts for a folder without selecting it -> `imap.Status` (`messages`, `recent`, `unseen`, `uidnext`, `uidvalidity`). |
| `imap.selectFolder(session, name)`  | `SELECT` a folder (e.g. `"INBOX"`); returns its message count.  |
| `imap.Criteria`                      | A search filter (all fields optional; zero = match all). See [Searching](#searching). |
| `imap.criteria()`                    | An empty `Criteria` (matches all). Set fields, then pass to `search`. |
| `imap.search(session, criteria)`     | The **UIDs** matching `criteria` (`list of int`, via `UID SEARCH`). `imap.criteria()` = every message. |
| `imap.fetch(session, uid)`           | `UID FETCH uid BODY.PEEK[]` - the message as a raw string, for `mime.parse`. A body that is not valid UTF-8 throws (`ImapError`); use `fetchBytes`. |
| `imap.fetchBytes(session, uid)`      | The same, byte-exact as `bytes`, whatever the message's charset. |
| `imap.fetchMessage(session, uid)`    | Fetch the message, whatever its charset, and parse it into a `mime.Part` tree (import `mime` too, then use `mime.attachments` / `mime.textBodies`). |
| `imap.fetchHeaders(session, uid, flds)`| `UID FETCH uid BODY.PEEK[HEADER.FIELDS (flds)]` - only the named headers (e.g. `"SUBJECT DATE"`), cheaper than the whole body. |
| `imap.fetchPartial(session, uid, offset, length)` | `UID FETCH uid BODY.PEEK[]<offset.length>` - a byte range of the body, to pull a large message in bounded chunks. A range that is not valid UTF-8 throws. |
| `imap.fetchPartialBytes(session, uid, offset, length)` | The same range as `bytes`, so chunks join byte-exact whatever they cut through. |
| `imap.flags(session, uid)`           | `UID FETCH uid (FLAGS)` - the flags set on the message as a space-separated string (confirm a `STORE` persisted). Read from the FETCH carrying that UID. |
| `imap.addFlags(session, uid, flags)` | `UID STORE uid +FLAGS.SILENT (flags)` - add keywords / flags, e.g. `"$cl_1"` (Thunderbird tag colour) or `"\Deleted"`. A server that disallows a keyword answers OK but drops it - verify with `flags`. |
| `imap.removeFlags(session, uid, flags)`| `UID STORE uid -FLAGS.SILENT (flags)` - clear keywords / flags (inverse of `addFlags`); removing an unset flag is a no-op. In every flag list, a flag that is not an IMAP atom (a system flag one behind a `\`) throws `"imap"`. |
| `imap.createFolder(session, name)`  | `CREATE name` - make a folder; errors if it already exists, so `try`/`catch` for a create-if-missing. |
| `imap.copy(session, uid, folder)`   | `UID COPY uid folder` - copy the message into another (existing) folder. A "move" is `copy` + `addFlags(..., "\Deleted")` + `expunge`, or the atomic `move`. |
| `imap.move(session, uid, folder)`    | `UID MOVE uid folder` (RFC 6851) - copy + delete + expunge in one atomic step (no manual `\Deleted` + `EXPUNGE`). |
| `imap.append(session, folder, msg)` | `APPEND` - upload a full RFC 5322 message into `folder` (e.g. save to Sent). |
| `imap.appendFlagged(session, folder, msg, flags)` | `APPEND` with initial flags, e.g. `"\Seen"` for Sent or `"\Draft"` for a draft. |
| `imap.expunge(session)`              | `EXPUNGE` - permanently remove all `\Deleted` messages in the selected folder. |
| `imap.logout(session)`               | `LOGOUT` and close. On a closed session it does nothing.         |
| `imap.fetchAll(opts, folder)`       | Connect, select, retrieve every message, log out; `list of string`. A message that is not valid UTF-8 throws. A failed `LOGOUT` keeps the result. |
| `imap.fetchAllBytes(opts, folder)`  | The same as `list of bytes`, for messages in any charset.        |
| `imap.Notification`                  | One server push during IDLE: `kind` (`"exists"` / `"expunge"` / `"recent"` / `""`), `number`. |
| `imap.supportsIdle(session)`         | `CAPABILITY` gate - true when the server advertises IDLE (RFC 2177). |
| `imap.idle(session)`                 | Enter IDLE (`IDLE` -> `+ idling`); the server now pushes mailbox changes. |
| `imap.receiveNotification(session)` | Block for the next push -> `imap.Notification` (empty sentinel when the server ends IDLE; kind `"closed"` when it hangs up). |
| `imap.pollNotification(session, timeoutMs)` | Like `receiveNotification`, but wait at most `timeoutMs` ms (`net.setReadDeadline`), then the empty sentinel. `0` checks once, `math.MAX_INT` waits without a limit, a negative value throws `"imap"`. |
| `imap.done(session)`                 | Leave IDLE (`DONE` + tagged completion), back to command mode.   |

`Options.security` is a [`transport.Security`](transport.md): `.None` (143),
`.Tls` (implicit TLS on connect, 993), or `.Starttls` (needs
`import "transport.j" as transport;`). `fetch` uses `BODY.PEEK[]`, so
retrieving does **not** set the `\Seen` flag. Every `fetch*` call and `flags`
read the FETCH response that carries the requested UID; when the server reports
none (the UID does not exist in the selected folder) they throw an `ImapError`
instead of returning `""`. An internationalized (IDN) host is IDNA-encoded to
its `xn--` form (via [`idna`](idna.md)).

## Authentication

`connect` authenticates according to `Options.auth`; the non-LOGIN mechanisms go
through the [`sasl`](sasl.md) module:

| `auth`          | Mechanism |
| --------------- | --------- |
| `"login"` (default) | Plain `LOGIN` (username + `pass`). |
| `"xoauth2"`     | `AUTHENTICATE XOAUTH2` - pass the OAuth2 **access token** as `pass` (Gmail / Microsoft 365). |
| `"cram"`        | `AUTHENTICATE CRAM-MD5` - challenge-response; weak, so used only when named. |
| `"scram-sha-1"` / `"scram-sha-256"` | `AUTHENTICATE SCRAM-*` - salted challenge-response (non-initial-response form); the server signature is verified, and a tagged `OK` without the server-final continuation is refused (`ImapError`, kind `"imap"`). |
| `"auto"`        | Probe `CAPABILITY` and pick the strongest SCRAM mechanism offered, else `LOGIN`. |

Any other `auth`, `""` included, is refused by `connect` before it dials
(`ImapError`, kind `"imap"`).

Over `transport.Security.None` authentication is refused with an `ImapError`,
whatever the mechanism, before any credential is sent, unless
`allowInsecureAuth: true` is set: `LOGIN` and XOAUTH2 send the secret itself, and
a listener can try passwords offline against what CRAM-MD5 and SCRAM send. A
loopback host (`localhost`, `127.0.0.0/8`, `::1`) needs no opt-in. Use
`transport.Security.Tls` / `.Starttls` for any other. A quoted
string carries only ASCII, so `LOGIN` with a non-ASCII user name or password is
refused with an `ImapError`; use a SCRAM mechanism. Untagged
lines a server sends during an `AUTHENTICATE` exchange (a `CAPABILITY` update)
are skipped, and a server that hangs up mid-exchange is kind `"closed"`. After
STARTTLS, any byte the server sent behind its `OK` (before the handshake) is
refused as an injection attempt.

## Browsing folders

`folders(session, pattern)` runs `LIST` and returns the matching folders as
`imap.Folder` values (`name`, `delimiter`, `flags`); `status(session, folder)`
returns a folder's counts (`messages` / `unseen` / `recent` / `uidnext` /
`uidvalidity`) without selecting it, e.g. for a folder tree with unread
badges. (IMAP calls these "mailboxes"; the module uses the everyday term
*folder*.)

```jennifer
def s as imap.Session init imap.connect($opts);
for (def f in imap.folders($s, "*")) {          # every folder, at any depth
    def st as imap.Status init imap.status($s, $f.name);
    io.printf("%s (%d unread)\n", $f.name, $st.unseen);
}
```

Use `"%"` instead of `"*"` for the top level only, or a prefix like `Archive/*`
to scope to a subtree. `flags` carries IMAP attributes such as `\HasChildren`
(build a tree from the `delimiter`) and `\Noselect` (a container you cannot
`selectFolder`). Folder names travel in IMAP's modified UTF-7 (RFC 3501
5.1.3): `folders` decodes them (`Entw&APw-rfe` is `Entwürfe`), and every call
that takes a folder name encodes it, so a name from `folders` goes back as it
is. A name from the server that is not modified UTF-7 (a raw 8-bit character,
a malformed `&` segment) throws an `ImapError`. A name may arrive as an atom, a quoted string, or a `{N}` literal; all three
give the plain name. A `LIST` line that is none of these, a `STATUS` reply
without its `STATUS` line, a `SELECT` without its `EXISTS` count and a `SEARCH`
without its `SEARCH` line (or with a non-numeric id) throw an `ImapError`
rather than reading as empty or zero; so does a count or id of more than 18
digits. A literal `{N}` of more than 18 digits is kind `"limit"`, as one past
the 64 MiB response cap.

## Searching

`search(session, criteria)` returns the **UIDs** of the messages in the
selected folder that match a `Criteria` (via `UID SEARCH`). Build one from
`imap.criteria()` (matches everything) and set the fields you need; a zero-value
`Criteria` is `SEARCH ALL`.

The server-side fields map to one IMAP `SEARCH` (a single round trip, no
message bodies downloaded), all ANDed together. A non-ASCII `subject` /
`from` / `to` / `text` value is sent as a UTF-8 literal under `CHARSET UTF-8`
(a quoted string carries only ASCII). The client-side fields are then
applied only to the messages that search returns, by fetching only their
headers or structure (never full bodies):

| Field | Runs | Matches |
|---|---|---|
| `subject` / `from` / `to` / `text` | server | case-insensitive **substring** (`text` covers headers + body) |
| `since` / `before` | server | an inclusive-since / exclusive-before range of `time.Time` values (a zero-value time, the default, ignores the bound) |
| `seen` / `unseen` / `flagged` / `answered` | server | flag state |
| `largerThan` / `smallerThan` | server | size in bytes (0 ignores the bound; a negative throws `"imap"`) |
| `subjectRegex` / `fromRegex` | client | an [RE2](../libraries/regex.md) pattern against the decoded `Subject` / `From` header |
| `hasAttachments` | client | messages whose `BODYSTRUCTURE` shows an `attachment` content-disposition (a heuristic that downloads no body; an unusual message may fool it) |

`SEARCH` compares calendar days in the server's own time zone, so `since` /
`before` ask the server for a range up to two days wider, and the candidates are
then compared by their exact `INTERNALDATE`, the arrival clock `SEARCH` uses.
This costs one more `FETCH` per 400 candidates.

A message whose `Subject` / `From` header block is malformed matches no
`subjectRegex` / `fromRegex`; the search goes on.

```jennifer
use io;
use time;
import "imap.j" as imap;
import "mime.j" as mime;

def s as imap.Session init imap.connect($opts);
imap.selectFolder($s, "INBOX");

# Unseen invoices from billing since the start of the year, with an attachment.
def c as imap.Criteria init imap.criteria();
$c.from = "billing@";                                        # server-side substring
$c.since = time.fromIso("2026-01-01T00:00:00Z");             # server-side date (a time.Time)
$c.unseen = true;                                            # server-side flag
$c.subjectRegex = "INV-2026-[0-9]+";                         # client-side regex on Subject
$c.hasAttachments = true;                                    # client-side structure check

for (def uid in imap.search($s, $c)) {
    def msg as mime.Part init imap.fetchMessage($s, $uid);   # fetch only the matches
    io.printf("%s\n", mime.headerValue($msg, "Subject"));
}
```

The server-side fields (`from`, `since`, `unseen`) become one `SEARCH`; only
the handful of messages it returns are then fetched to apply the `subjectRegex`
and `hasAttachments` filters, so an inbox of thousands costs one search plus a
few header/structure fetches.

Search strings are safe to build from data: substrings are sent as quoted,
control-checked IMAP strings, dates come from `time.Time` values, and sizes are
integers, so no criteria field can inject an IMAP command. An inverted range
(`since` set after `before`) is a catchable `ImapError` (kind `"imap"`) rather
than a silent empty result; `since == before` is a valid (empty) range.

## UIDs: stable identifiers

Every message verb addresses by UID, never by a sequence number. A sequence
number is only valid within the current selection: an `EXPUNGE` renumbers every
message after the removed one, so a number captured earlier can point at the
wrong message. A UID keeps naming the same message across expunges and across
sessions (paired with the folder's `UIDVALIDITY` from `status`):

```jennifer
def uids as list of int init imap.search($s, imap.criteria());  # stable UIDs
def body as string init imap.fetch($s, $uids[0]);               # fetch by UID
```

For "process only what is new since last run", record the UIDs (and
`UIDVALIDITY`) you have handled, then next session `search` and skip the ones
already seen. Sequence numbers appear only where the server emits them as data
(the count from `selectFolder`, the numbers in IDLE `EXISTS` / `EXPUNGE`
pushes), never as an addressing input.

## Managing messages

The module also modifies the folder. Given a UID (from `search`):

**Flag a message** (mark read, tag, star). Flags are a space-separated string;
system flags start with `\`, keywords don't. A server that disallows a keyword
answers `OK` but drops it, so read it back with `flags` if it matters:

```jennifer
def uid as int init imap.search($s, imap.criteria())[0];
imap.addFlags($s, $uid, "\\Seen");            # mark read
imap.addFlags($s, $uid, "$cl_1");             # add a keyword/tag (Thunderbird colour label)
imap.removeFlags($s, $uid, "\\Flagged");      # unstar it
io.printf("now: %s\n", imap.flags($s, $uid)); # e.g. "\Seen $cl_1"
```

**Move** a message. The RFC 6851 `MOVE` does copy + delete + expunge atomically:

```jennifer
imap.createFolder($s, "Archive");        # once; errors if it already exists (try/catch)
imap.move($s, $uid, "Archive");          # atomic: no manual \Deleted + expunge
```

`MOVE` is widely but not universally supported; a server lacking it answers
`BAD`, so fall back to the classic copy + `\Deleted` + `expunge` under a
`try`/`catch`:

```jennifer
imap.copy($s, $uid, "Archive");           # copy into the target folder
imap.addFlags($s, $uid, "\\Deleted");     # then mark the original deleted
imap.expunge($s);                         # permanently remove every \Deleted message
```

**Large bodies** can be pulled in ranges with `fetchPartialBytes(session, uid,
offset, length)`, which issues `UID FETCH ... BODY.PEEK[]<offset.length>` so a
big message is retrieved in bounded chunks instead of one huge literal. Join
the chunks as bytes: a range boundary can cut through a multi-byte character,
which is why the string form `fetchPartial` throws on a range that is not valid
UTF-8.

**Save a message** into a folder with `append` (e.g. keep a copy in Sent after
sending, or store a draft). The message is a full RFC 5322 string - headers, a
blank line, then the body - built however you like (the `mime` module helps).
`appendFlagged` sets initial flags:

```jennifer
imap.append($s, "Sent", $rawMessage);              # arrives unflagged
imap.appendFlagged($s, "Drafts", $draft, "\\Draft");  # marked \Draft
```

## Tagged responses and literals

- **Tags.** Each command carries a tag and completes with a tagged
  `OK` / `NO` / `BAD` line; a `NO` / `BAD` throws a catchable `imap.ImapError`
  (kind `"imap"`) with the `status`, the RFC 5530 `responseCode`
  (`AUTHENTICATIONFAILED`, `TRYCREATE`, `NONEXISTENT`, `OVERQUOTA`, ...) and the
  server's `text`; other failures leave them "". The client uses one fixed
  tag, which is safe because it is synchronous (one command in flight at a
  time).
- **Literals.** A `FETCH` body arrives as a `{N}` literal - a byte count
  followed by exactly `N` bytes - which the client reads by count rather than
  by line, so a message body containing blank lines or its own `)` is returned
  intact. The literal's bytes are never decoded on the way: `fetchBytes`
  returns them as they are, and `fetch` decodes them as UTF-8 at the end,
  throwing an `ImapError` for an 8-bit body in a legacy charset.
- **Read buffer.** A socket read can return more than one line or response (a
  push behind `+ idling`, a tagged completion behind the last untagged line).
  The bytes past what a call consumed stay in the session for the next call,
  shared by every copy of the `Session` value, so nothing the server sent is
  dropped.

Certificate verification for `.Tls` / `.Starttls` is the `net` default.

## Testing

The pure protocol logic - tag detection, literal-length and literal
extraction, `EXISTS` / `SEARCH` / `LIST` / `STATUS` parsing, `LOGIN` argument
quoting, and tagged `OK` / `NO` handling - is unit-tested in the overlay, and so
are dialogues against a scripted in-process server (pushes and completions that
share one read, IDLE, SASL with untagged lines, APPEND, a closed peer). The
networked session (tagged responses **and** literal reading) is covered end to
end by an in-process fake IMAP server in the Go test suite (`TestImapReceive`),
so it runs in CI without an external server.

## IDLE (server push)

`IDLE` (RFC 2177) lets the server push mailbox changes (new mail, an expunge, a
recent-count change) instead of you re-polling `STATUS` on a timer. The idiom is
a cooperative read loop: idle -> receive / poll -> done. There are no callbacks;
read pushes with a blocking `receiveNotification` (or a timeout-bounded
`pollNotification`) and stop with `done`. Wrap the loop in a `spawn` to run
push handling beside the rest of the program.

Each push arrives as an `imap.Notification`: `kind` is `"exists"` (the mailbox
now holds this many messages - new mail), `"expunge"` (the message at this
sequence number was removed), or `"recent"` (recent-count change); `number` is
the count / sequence number it carried. A `kind` of `""` is the idle-gap
sentinel (`pollNotification` timed out, or the server ended IDLE with its
tagged completion), so it never blocks a poll loop. A server that closes the
connection is not a sentinel: the call throws kind `"closed"`, so a loop ends
instead of spinning. A push the server sent together with `+ idling`, or
several pushes in one packet, each come back from their own call.

```jennifer
use io;
import "imap.j" as imap;

def s as imap.Session init imap.connect($opts);
imap.selectFolder($s, "INBOX");
if (not imap.supportsIdle($s)) {
    io.printf("server has no IDLE - fall back to a STATUS poll\n");
    exit 1;
}

imap.idle($s);                                  # enter IDLE; server now pushes
def n as imap.Notification init imap.receiveNotification($s);   # blocks for the next push
if ($n.kind == "exists") {
    io.printf("new mail: the mailbox now has %d messages\n", $n.number);
}
imap.done($s);                                  # leave IDLE, back to command mode
# Ordinary commands work again. A push carries a sequence number, not a UID, so
# resolve the new mail's stable UID with a search before fetching it.
def uids as list of int init imap.search($s, imap.criteria());
def latest as string init imap.fetch($s, $uids[len($uids) - 1]);
```

`pollNotification($s, timeoutMs)` is the non-blocking variant: it returns the
next push if one arrives within `timeoutMs`, otherwise the empty sentinel, so a
loop can do other work between checks:

```jennifer
imap.idle($s);
while (running()) {
    def n as imap.Notification init imap.pollNotification($s, 1000);   # wait up to 1 s
    if ($n.kind == "exists") {
        handleNewMail($s, $n.number);
    }
    doOtherWork();
}
imap.done($s);
```

A server drops an idle session after about 29 minutes (RFC 2177 advises
re-issuing well before that), so a long-lived client must periodically `done`
and `idle` again. Always pair an `idle` with a `done` before running any
other command: while idling, the connection is dedicated to the push stream.

## Out of scope

- **Commands.** No `RENAME` / `DELETE` of *folders* (only `CREATE` / `LIST` /
  `STATUS`). `IDLE` is supported (see [IDLE](#idle-server-push)) for the `EXISTS`
  / `EXPUNGE` / `RECENT` pushes (whose numbers are sequence numbers - the one
  place they surface). Message operations address by UID.
- **Auth.** The supported mechanisms are in [Authentication](#authentication);
  *not* covered are GSSAPI / Kerberos, NTLM, client-certificate auth, and OAuth2
  token **acquisition** / refresh - obtain the access token yourself (e.g. via
  the [`oauth`](oauth.md) module) and pass it as `pass` with `auth: "xoauth2"`.
- **Extensions.** Only the IMAP4rev1 core - no `SORT` / `THREAD`, `CONDSTORE` /
  `QRESYNC`, `COMPRESS`, `METADATA`, quota, or ACL support.

(Message literals are read by byte count, so `fetchBytes` returns a raw 8-bit /
multi-byte body byte-exact - see [Tagged responses and literals](#tagged-responses-and-literals).)

## Timeouts and limits

Limits in `Options`:

| Field | `0` means | Bounds |
| ----- | --------- | ------ |
| `timeoutMs` | 30 s | the connect, and the idle time of each read and write |
| `maxBytes` | 64 MiB | one response; past it kind `"limit"` |
| `maxTotalBytes` | 256 MiB | all messages of one `fetchAll` / `fetchAllBytes`; past it kind `"limit"` |

`math.MAX_INT` is no limit, and a negative value throws the module's kind before
connecting.

Each read re-arms the timeout, and so does each 64 KiB of a write. The connect and
a STARTTLS handshake have `timeoutMs` as one deadline. A response of more than
50000 literals or 1,000,000 lines is kind `"limit"` too.

A call that fails while it reads or writes (`"timeout"`, `"limit"`, `"cancelled"`,
a malformed reply) closes the connection, because the rest of the reply is still
to come: the next call throws `"closed"` instead of taking it as its own answer.
While idling, a `pollNotification` that finds nothing is no failure, and a
cancelled `receiveNotification` leaves the session as it was.

## See also

- [mime.md](mime.md) - parse a fetched message (`imap.fetchMessage` /
  `mime.parse`) and pull out attachments (`mime.attachments` / `mime.data`) and
  text bodies (`mime.textBodies`).
- [pop.md](pop.md) - the simpler POP3 receive client; [smtp.md](smtp.md) - send.
- [net.md](../libraries/net.md) - the transport `imap` builds on.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Email with Jennifer: SMTP, IMAP and POP3](https://academy.jennifer-lang.dev/talks/mplx/email/) | search, fetch, flags, move and IDLE on a mailbox |

## API reference

Every exported function, struct and constant of `imap`, with its signature, generated
from the module's doc comments: [the `imap` API reference](../api/imap.md).
