# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * An LDAP v3 client and a lightweight, read-only directory server (RFC 4511),
 * over TCP with the wire messages built and parsed as ASN.1 BER (the `asn1`
 * library) on the `net` transport. The client binds (simple or SASL SCRAM),
 * searches with RFC 4515 string filters, follows paged results, and unbinds;
 * LDAPS and StartTLS reuse `net`'s TLS. The server answers simple bind and
 * search for an in-memory directory you build in a few lines - enough to back
 * any LDAP client (an authentication portal such as Authelia, or an app that
 * authenticates its users against LDAP): it validates `userPassword` on bind and
 * evaluates search filters against the entries so a client can find users and
 * read their groups.
 *
 * The server is read-only over the LDAP protocol (it answers bind and search
 * and answers add / modify / delete with unwillingToPerform), yet the in-memory directory is
 * fully mutable from your own code: after building it you can addEntry /
 * modifyEntry / deleteEntry / setAttribute at runtime, so a web interface or a
 * database sync can update the directory a running server is serving. The
 * Directory is shared mutable state (a kv-backed store shared across the serve
 * loop's connection tasks), so a change is visible to the live server
 * immediately. No schema enforcement, no ACLs.
 *
 * Client failures throw an `ldap.LdapError` (kind `"ldap"`); one the server
 * answered with an LDAPResult (a refused StartTLS, a failed SASL bind or
 * search) carries its result `code`, `matchedDn` and `diagnostic` message.
 * `bind` does not throw on bad credentials: it returns the `Result`.
 *
 * @module ldap
 * @note Escape untrusted text: `escapeFilterValue` in a filter,
 *   `escapeDnValue` in a DN; an empty bind password is refused.
 * @example
 * import "ldap.j" as ldap;
 * import "transport.j" as transport;
 * use io;
 * def c as ldap.Conn init ldap.connect("localhost:389", transport.Security.Starttls);
 * ldap.bind($c, "cn=admin,dc=example,dc=org", "secret");
 * def hits as list of ldap.Entry init ldap.search($c,
 *     "ou=people,dc=example,dc=org", ldap.SCOPE_SUB,
 *     ldap.parseFilter("(uid=alice)"), ["cn", "mail"]);
 * for (def e in $hits) { io.printf("%s -> %s\n", $e.dn, ldap.firstValue($e, "mail")); }
 * ldap.unbind($c);
 */
use asn1;
use net;
use io;
use convert;
use strings;
use regex;
use math;
use encoding;
use hash;
use crypto;
use binary;
use lists;
use channel;
use kv;
use json;
use time;

import "./idna.j" as idna;
import "./sasl.j" as sasl;
import "./transport.j" as transport;
include "mail_shared.inc.j";
include "server_text.inc.j";

# --- constants ---

/** Search scope: the base entry only. */
export def const SCOPE_BASE as int init 0;
/** Search scope: the base's immediate children. */
export def const SCOPE_ONE as int init 1;
/** Search scope: the base and its whole subtree. */
export def const SCOPE_SUB as int init 2;

/** LDAP result code: success. */
export def const SUCCESS as int init 0;
/** LDAP result code: invalid credentials (a failed bind). */
export def const INVALID_CREDENTIALS as int init 49;

def const DEFAULT_PORT as int init 389;
def const DEFAULT_TLS_PORT as int init 636;
def const DEFAULT_TIMEOUT as int init 5000;

# Internal result codes used by the server and SASL bind.
def const R_PROTOCOL_ERROR as int init 2;
def const R_TIME_LIMIT_EXCEEDED as int init 3;
def const R_SIZE_LIMIT_EXCEEDED as int init 4;
def const R_AUTH_METHOD_NOT_SUPPORTED as int init 7;
def const R_ADMIN_LIMIT_EXCEEDED as int init 11;
def const R_UNAVAILABLE_CRITICAL_EXTENSION as int init 12;
def const R_SASL_BIND_IN_PROGRESS as int init 14;
def const R_UNWILLING_TO_PERFORM as int init 53;

# protocolOp application tags (RFC 4511 section 4.2 onward).
def const APP_BIND_REQ as int init 0;
def const APP_BIND_RESP as int init 1;
def const APP_UNBIND as int init 2;
def const APP_SEARCH_REQ as int init 3;
def const APP_SEARCH_ENTRY as int init 4;
def const APP_SEARCH_DONE as int init 5;
def const APP_SEARCH_REF as int init 19;
def const APP_EXT_REQ as int init 23;
def const APP_EXT_RESP as int init 24;
def const APP_ABANDON as int init 16;

def const DEREF_NEVER as int init 0;
def const LDAP_VERSION as int init 3;

/** modify() change type: add the given values to the attribute. */
export def const MOD_ADD as int init 0;
/** modify() change type: delete the given values (or the whole attribute if none). */
export def const MOD_DELETE as int init 1;
/** modify() change type: replace the attribute with the given values. */
export def const MOD_REPLACE as int init 2;

# RFC 3062 password-modify extended-operation OID.
def const PASSWD_MODIFY_OID as string init "1.3.6.1.4.1.4203.1.11.1";

# Iteration count for the pbkdf2 password schemes (a deliberately slow KDF).
def const PBKDF2_ITERATIONS as int init 100000;

# StartTLS + paged-results control OIDs.
def const STARTTLS_OID as string init "1.3.6.1.4.1.1466.20037";
def const PAGED_OID as string init "1.2.840.113556.1.4.319";

# A server connection uses an idle read deadline: it waits this long for the
# next request, then drops the connection - so a stalled or slow-loris peer
# cannot park a goroutine (and its read buffer) forever.
def const SERVER_IDLE_MS as int init 60000;

# The most connections a server answers at a time; one more is closed at once.
def const MAX_CONNECTIONS as int init 512;

# How long the accept loop waits after a failed accept (out of descriptors, say)
# before it tries again.
def const ACCEPT_RETRY_MS as int init 50;

# The largest LDAP message the client reads (a search entry can hold photos and
# certificates). Caps the up-front net.readN allocation a hostile length header
# can force.
def const MAX_MSG_BYTES as int init 16777216;

# The largest request the server reads. Anyone may send one before a bind, on
# MAX_CONNECTIONS connections at once, and a bind or search takes a few KB.
def const MAX_REQUEST_BYTES as int init 262144;

# What one search may ask the server for: the filter items (a part of a
# substring item counts too) and the requested attributes, each of which costs
# work for every entry, and the time it may go on without finding one.
def const MAX_FILTER_ITEMS as int init 1000;
def const MAX_REQUESTED_ATTRIBUTES as int init 1000;
def const SEARCH_BUDGET_MS as int init 30000;

# Upper bound on a stored PBKDF2 iteration count the server will honour on bind,
# so a hostile stored userPassword cannot stall the bind handler for minutes.
def const MAX_PBKDF2_ITERATIONS as int init 10000000;

# The single kv key under which a Directory stores its whole entry set.
def const DIR_KEY as string init "entries";

# --- structs ---

/**
 * An open LDAP connection.
 * @field handle {net.Conn} the underlying TCP (or TLS) connection
 * @field timeoutMs {int} the per-read and per-write timeout in ms (0 = the 5000 default;
 *   `math.MAX_INT` = none; negative throws "ldap")
 * @field security {transport.Security} the protection: None until `startTls` upgrades it
 * @field allowInsecureAuth {bool} send a password over security None anyway (default false)
 * @field loopback {bool} the server is this machine, where a password over security None needs no
 *   opt-in; `connect` sets it for a loopback host
 */
export def struct Conn {
    handle as net.Conn,
    timeoutMs as int,
    security as transport.Security,
    allowInsecureAuth as bool,
    loopback as bool init false
};

/**
 * One attribute of a directory entry.
 * @field name {string} the attribute type (e.g. "mail", "objectClass")
 * @field values {list of string} its values (LDAP attributes are multi-valued)
 */
export def struct Attribute {
    name as string,
    values as list of string
};

/**
 * A directory entry.
 * @field dn {string} the distinguished name
 * @field attributes {list of ldap.Attribute} the entry's attributes
 */
export def struct Entry {
    dn as string,
    attributes as list of Attribute
};

/**
 * The outcome of a bind (or any LDAPResult).
 * @field code {int} the result code (ldap.SUCCESS, or ldap.INVALID_CREDENTIALS on a bad bind)
 * @field matchedDn {string} the matched DN the server reports, if any
 * @field message {string} the server's diagnostic message
 * @field generatedPassword {string} the password the server made for a `passwordModify` without a
 *   new one, "" for any other result; it is sent once and stored nowhere else
 */
export def struct Result {
    code as int,
    matchedDn as string,
    message as string,
    generatedPassword as string init ""
};

/**
 * One change in a modify request.
 * @field operation {int} ldap.MOD_ADD / MOD_DELETE / MOD_REPLACE
 * @field name {string} the attribute to change
 * @field values {list of string} the values (empty deletes the whole attribute for MOD_DELETE)
 */
export def struct Change {
    operation as int,
    name as string,
    values as list of string
};

/**
 * A mutable in-memory directory the server answers for. It is backed by a
 * shared kv store, so edits made with addEntry / modifyEntry / deleteEntry /
 * setAttribute are visible to a running server across its connection tasks.
 * Edits are serialised by a lock every copy of the Directory shares, so
 * concurrent tasks do not lose each other's writes.
 * @field store {kv.Store} the shared backing store holding every entry
 * @field lock {channel of bool} the edit lock (holds one token while free)
 * @field cache {channel of Snapshot} the decoded entries, shared by every copy (internal)
 */
export def struct Directory {
    store as kv.Store,
    lock as channel of bool,
    cache as channel of Snapshot
};

# Internal: a decoded entry set. `raw` is the stored text it was made from, so
# it is current as long as the store holds the same text; `rdns` is rdnsOf each
# entry's DN.
def struct Snapshot {
    raw as string,
    entries as list of Entry,
    rdns as list of list of string
};

# Internal: a filter parse result threads the consumed position back to the caller.
def struct FilterAt {
    filter as asn1.Value,
    pos as int
};

# Internal: the entries plus the paged-results cookie from one search exchange,
# and the bytes received so far by the whole search (every page).
def struct PagedState {
    entries as list of Entry,
    cookie as bytes,
    received as int
};

# --- small helpers ---

/**
 * A failed LDAP operation. Every error of kind `"ldap"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"ldap"`
 * @field message {string} `ldap: ` and what failed, with the result code and diagnostic when the
 *   server sent them
 * @field code {int} the server's LDAP result code (such as 32, noSuchObject, or 50,
 *   insufficientAccessRights); 0 when the failure is not a server result
 * @field matchedDn {string} the matched DN of the server's result, "" when none
 * @field diagnostic {string} the server's diagnostic message, "" when none
 * @example
 * import "ldap.j" as ldap;
 * import "transport.j" as transport;
 * use io;
 * def c as ldap.Conn init ldap.connect("localhost:389", transport.Security.Tls);
 * def base as string init "ou=people,dc=example,dc=org";
 * try {
 *     def found as list of ldap.Entry init ldap.search($c, $base, ldap.SCOPE_SUB,
 *         ldap.parseFilter("(uid=ada)"), []);
 * } catch (e) {
 *     if ($e.kind == "ldap" and $e.code == 32) {
 *         io.printf("no such base %s\n", $base);
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct LdapError {
    kind as string,
    message as string,
    code as int,
    matchedDn as string,
    diagnostic as string
};

func fail(msg as string) {
    throw LdapError{kind: "ldap", message: "ldap: " + $msg, code: 0, matchedDn: "", diagnostic: ""};
}

# refuseOption throws the error for an address the module cannot use.
func refuseOption(message as string) as null {
    fail($message);
}

# failResult throws the LdapError of a server result.
func failResult(msg as string, r as Result) {
    throw LdapError{
        kind: "ldap",
        message: "ldap: " + $msg + ": " + plain(resultText($r), SERVER_TEXT_MAX),
        code: $r.code,
        matchedDn: $r.matchedDn,
        diagnostic: $r.message
    };
}

# oct wraps a UTF-8 string as an ASN.1 OCTET STRING (asn1.octetString takes bytes).
func oct(s as string) {
    return asn1.octetString(encoding.encode("utf-8", $s));
}

# primStr reads a primitive node's content as a UTF-8 string. Used for
# context-tagged primitives (present filter, substring parts, SASL creds) that
# asn1.asString rejects because their universal string tag was replaced.
func primStr(node as asn1.Value) {
    return encoding.decode("utf-8", asn1.asBytes($node));
}

func emptyBytes() {
    def b as bytes;
    return $b;
}

func nextId() {
    return math.randInt(1, 2000000000);
}

# Address is a "host:port" text in its parts; `port` is the default when absent.
def struct Address {
    host as string,
    port as string
};

# splitAddress reads "host", "host:port", a bare IPv6 literal, or one in
# brackets with or without a port.
func splitAddress(address as string, defPort as int) {
    def colon as int init strings.lastIndexOf($address, ":");
    def bracket as int init strings.lastIndexOf($address, "]");
    if ($colon < 0 or $colon < $bracket or
        ($bracket < 0 and strings.indexOf($address, ":") != $colon)) {
        return Address{host: $address, port: "{$defPort}"};
    }
    return Address{host: $address[..$colon], port: $address[$colon + 1..]};
}

func ensurePort(address as string, defPort as int) {
    def a as Address init splitAddress($address, $defPort);
    return wireHost($a.host) + ":" + $a.port;
}

# listenAddress is ensurePort for a listener, where no host means every one.
func listenAddress(address as string) {
    def a as Address init splitAddress($address, DEFAULT_PORT);
    if ($a.host == "") {
        return ":" + $a.port;
    }
    return wireHost($a.host) + ":" + $a.port;
}

# splitDnAt splits a DN text at every `sep` that no backslash escapes (RFC
# 4514); the escapes stay in the pieces.
func splitDnAt(s as string, sep as string) {
    if (not strings.contains($s, "\\")) {
        return strings.split($s, $sep);
    }
    def out as list of string init [];
    def cur as list of string init [];
    def esc as bool init false;
    for (def c in strings.chars($s)) {
        if ($c == $sep and not $esc) {
            $out[] = strings.join($cur, "");
            $cur = [];
        } else {
            $cur[] = $c;
        }
        $esc = $c == "\\" and not $esc;
    }
    $out[] = strings.join($cur, "");
    return $out;
}

# unescapeDn undoes the escapes of an RDN value: `\` before a character, and
# `\XX`, a byte of its UTF-8 form. Bytes that are not valid UTF-8 leave the
# value as it is written.
func unescapeDn(value as string) {
    if (not strings.contains($value, "\\")) {
        return $value;
    }
    def out as list of bytes init [];
    for (def m in regex.findAll('\\[0-9A-Fa-f]{2}|\\.|[^\\]+|\\', $value)) {
        if (regex.matches('^\\[0-9A-Fa-f]{2}$', $m.text)) {
            $out[] = encoding.fromText("hex", $m.text[1..]);
        } elseif (len($m.text) == 2 and strings.startsWith($m.text, "\\")) {
            $out[] = encoding.encode("utf-8", $m.text[1..]);
        } else {
            $out[] = encoding.encode("utf-8", $m.text);
        }
    }
    try {
        return encoding.decode("utf-8", binary.join($out));
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
    }
    return $value;
}

# trimRdn trims an RDN; a trailing space that is escaped stays.
func trimRdn(rdn as string) {
    def t as string init strings.trim($rdn);
    def slashes as int init len($t) - len(strings.trimRightSet($t, "\\"));
    if ($slashes % 2 == 1) {
        return $t + " ";
    }
    return $t;
}

# rdnsOf is a DN as its RDNs in the form they compare in: lowercase, trimmed,
# escapes undone. "" is the empty list.
func rdnsOf(dn as string) {
    def out as list of string init [];
    if (strings.trim($dn) == "") {
        return $out;
    }
    for (def rdn in splitDnAt($dn, ",")) {
        def t as string init trimRdn($rdn);
        if (strings.contains($t, "+") or strings.contains($t, "\\")) {
            # A `+` that joins two attributes stays apart from an escaped one.
            def pieces as list of string init [];
            for (def ava in splitDnAt($t, "+")) {
                $pieces[] = unescapeDn($ava);
            }
            $t = strings.join($pieces, "\n+");
        }
        $out[] = strings.lower($t);
    }
    return $out;
}

# sameDn compares two DNs.
func sameDn(a as string, b as string) {
    return rdnsOf($a) == rdnsOf($b);
}

# compareStr returns -1 / 0 / 1 ordering two strings lexicographically (the
# string operators compare by UTF-8 byte).
func compareStr(a as string, b as string) {
    if ($a < $b) {
        return -1;
    }
    if ($a > $b) {
        return 1;
    }
    return 0;
}

# --- entry accessors ---

/**
 * values returns an entry's values for an attribute (case-insensitive name), or an empty list.
 * @param entry {Entry} the entry to read
 * @param name {string} the attribute name, matched case-insensitively
 * @return {list of string} the attribute's values, or an empty list if absent
 */
export func values(entry as Entry, name as string) as list of string {
    def lname as string init strings.lower($name);
    for (def a in $entry.attributes) {
        if (strings.lower($a.name) == $lname) {
            return $a.values;
        }
    }
    def empty as list of string;
    return $empty;
}

/**
 * firstValue returns an entry's first value for an attribute, or "" if absent.
 * @param entry {Entry} the entry to read
 * @param name {string} the attribute name, matched case-insensitively
 * @return {string} the first value, or "" if the attribute has none
 */
export func firstValue(entry as Entry, name as string) as string {
    def vs as list of string init values($entry, $name);
    if (len($vs) == 0) {
        return "";
    }
    return $vs[0];
}

# --- filter constructors (RFC 4511 Filter, all context-tagged) ---

/**
 * equals builds an equality filter: (attr=value).
 * @param attr {string} the attribute name
 * @param value {string} the value to match exactly
 * @return {asn1.Value} the encoded filter, for search
 */
export func equals(attr as string, value as string) as asn1.Value {
    return asn1.retag("context", 3, asn1.sequence([oct($attr), oct($value)]));
}

/**
 * greaterOrEqual builds an (attr>=value) filter.
 * @param attr {string} the attribute name
 * @param value {string} the lower bound to compare against
 * @return {asn1.Value} the encoded filter, for search
 */
export func greaterOrEqual(attr as string, value as string) as asn1.Value {
    return asn1.retag("context", 5, asn1.sequence([oct($attr), oct($value)]));
}

/**
 * lessOrEqual builds an (attr<=value) filter.
 * @param attr {string} the attribute name
 * @param value {string} the upper bound to compare against
 * @return {asn1.Value} the encoded filter, for search
 */
export func lessOrEqual(attr as string, value as string) as asn1.Value {
    return asn1.retag("context", 6, asn1.sequence([oct($attr), oct($value)]));
}

/**
 * approx builds an approximate-match (attr~=value) filter; the server treats it as equality.
 * @param attr {string} the attribute name
 * @param value {string} the value to match approximately
 * @return {asn1.Value} the encoded filter, for search
 */
export func approx(attr as string, value as string) as asn1.Value {
    return asn1.retag("context", 8, asn1.sequence([oct($attr), oct($value)]));
}

/**
 * present builds a presence filter: (attr=*).
 * @param attr {string} the attribute that must be present
 * @return {asn1.Value} the encoded filter, for search
 */
export func present(attr as string) as asn1.Value {
    return asn1.retag("context", 7, oct($attr));
}

/**
 * substrings builds a substring filter, e.g. (cn=a*b*c): initial "a", any ["b"],
 * final "c". Pass "" for an absent initial or final and an empty list for no
 * interior parts.
 * @param attr {string} the attribute name
 * @param initial {string} the required leading substring, or "" for none
 * @param anyParts {list of string} interior substrings in order, or empty for none
 * @param final {string} the required trailing substring, or "" for none
 * @return {asn1.Value} the encoded filter, for search
 * @throws {LdapError} when initial, anyParts and final are all empty
 */
export func substrings(
    attr as string,
    initial as string,
    anyParts as list of string,
    final as string) as asn1.Value {
    def anyBytes as list of bytes;
    for (def a in $anyParts) {
        $anyBytes[] = encoding.encode("utf-8", $a);
    }
    return substringsBytes(
        $attr,
        encoding.encode("utf-8", $initial),
        $anyBytes,
        encoding.encode("utf-8", $final));
}

# substringsBytes builds a substring filter from bytes parts; an empty initial
# or final is absent.
func substringsBytes(attr as string, initial as bytes, anyParts as list of bytes, final as bytes) {
    # RFC 4511 4.5.1.7.2: a SubstringFilter holds at least one part (`(cn=**)`
    # sent an empty SEQUENCE).
    if (len($initial) == 0 and len($anyParts) == 0 and len($final) == 0) {
        fail("a substring filter needs an initial, any or final part");
    }
    def subs as list of asn1.Value;
    if (len($initial) > 0) {
        $subs[] = asn1.retag("context", 0, asn1.octetString($initial));
    }
    for (def a in $anyParts) {
        $subs[] = asn1.retag("context", 1, asn1.octetString($a));
    }
    if (len($final) > 0) {
        $subs[] = asn1.retag("context", 2, asn1.octetString($final));
    }
    return asn1.retag("context", 4, asn1.sequence([oct($attr), asn1.sequence($subs)]));
}

/**
 * allOf builds a conjunction: (&(f1)(f2)...).
 * @param filters {list of asn1.Value} the sub-filters that must all match
 * @return {asn1.Value} the combined filter, for search
 */
export func allOf(filters as list of asn1.Value) as asn1.Value {
    return asn1.retag("context", 0, asn1.sequence($filters));
}

/**
 * anyOf builds a disjunction: (|(f1)(f2)...).
 * @param filters {list of asn1.Value} the sub-filters, any of which may match
 * @return {asn1.Value} the combined filter, for search
 */
export func anyOf(filters as list of asn1.Value) as asn1.Value {
    return asn1.retag("context", 1, asn1.sequence($filters));
}

/**
 * negate builds a negation: (!(f)).
 * @param f {asn1.Value} the sub-filter to invert
 * @return {asn1.Value} the negated filter, for search
 */
export func negate(f as asn1.Value) as asn1.Value {
    return asn1.tagged("context", 2, $f);
}

# --- RFC 4515 string filter parser ---

# ATTR_DESC is an RFC 4512 attribute description: a descriptor (letter, then
# letters, digits and hyphens) or a numeric OID, then any `;option`s.
def const ATTR_DESC as string init '^([A-Za-z][A-Za-z0-9-]*|[0-9]+(\.[0-9]+)*)(;[A-Za-z0-9-]+)*$';

# MAX_FILTER_DEPTH bounds the nesting of `&` / `|` / `!` groups, so a hostile
# "(&(&(&..." string fails cleanly instead of recursing without limit.
def const MAX_FILTER_DEPTH as int init 64;

/**
 * Escape a value for use inside an RFC 4515 filter string: `\`, `*`, `(`, `)`
 * and NUL become `\5c`, `\2a`, `\28`, `\29`, `\00`. Use it for any untrusted
 * value spliced into a filter (`"(uid=" + ldap.escapeFilterValue($name) + ")"`),
 * or build the filter with `equals` / `substrings` / ..., which need no escaping.
 * @param value {string} the raw value
 * @return {string} the escaped value
 */
export func escapeFilterValue(value as string) as string {
    def out as string init strings.replace($value, "\\", "\\5c");
    $out = strings.replace($out, "*", "\\2a");
    $out = strings.replace($out, "(", "\\28");
    $out = strings.replace($out, ")", "\\29");
    return strings.replace($out, "\u0000", "\\00");
}

/**
 * Escape a value for use inside a DN (RFC 4514 2.4): `"`, `+`, `,`, `;`, `<`,
 * `>` and `\` get a backslash, as do a leading `#` or space and a trailing
 * space, and a control character becomes `\XX`. Use it for any untrusted value
 * spliced into a DN, so a `,` in a login name cannot name another entry.
 * @param value {string} the raw value
 * @return {string} the escaped value
 * @example
 * def dn as string init "uid=" + ldap.escapeDnValue($user) + ",ou=people,dc=example,dc=org";
 * def r as ldap.Result init ldap.bind($c, $dn, $pass);
 */
export func escapeDnValue(value as string) as string {
    def out as string init "";
    for (def c in strings.chars($value)) {
        if (regex.matches('^[\x00-\x1F\x7F]$', $c)) {
            $out = $out + "\\" + encoding.toText("hex", encoding.encode("utf-8", $c));
        } elseif (strings.contains('"+,;<>\', $c)) {
            $out = $out + "\\" + $c;
        } else {
            $out = $out + $c;
        }
    }
    if (strings.endsWith($out, " ")) {
        $out = $out[..len($out) - 1] + "\\ ";
    }
    if (strings.startsWith($out, " ") or strings.startsWith($out, "#")) {
        $out = "\\" + $out;
    }
    return $out;
}

# unescapeFilterValue decodes RFC 4515 `\XX` hex escapes in a filter value to
# the value's bytes. An assertion value is an OCTET STRING, so an escaped
# binary value (`(objectGUID=\a1\b2)`) is kept as bytes, not decoded as UTF-8.
func unescapeFilterValue(value as string) {
    def raw as bytes init encoding.encode("utf-8", $value);
    if (not strings.contains($value, "\\")) {
        return $raw;
    }
    def out as bytes;
    def i as int init 0;
    def n as int init len($raw);
    while ($i < $n) {
        if ($raw[$i] == 92) {
            # An escape is a backslash and two hex digits.
            if ($i + 2 >= $n) {
                fail("filter value ends inside an escape: " + $value);
            }
            def hex as bytes;
            try {
                $hex = encoding.fromText("hex", encoding.decode("utf-8", $raw[$i + 1..$i + 3]));
            } catch (e) {
                fail("bad escape in filter value: " + $value);
            }
            $out[] = $hex[0];
            $i = $i + 3;
        } else {
            $out[] = $raw[$i];
            $i = $i + 1;
        }
    }
    return $out;
}

# assertion builds an attribute-value-assertion filter (equality 3, >= 5,
# <= 6, ~= 8) with a bytes value.
func assertion(tag as int, attr as string, value as bytes) {
    return asn1.retag("context", $tag, asn1.sequence([oct($attr), asn1.octetString($value)]));
}

/**
 * parseFilter compiles an RFC 4515 filter string (e.g. "(&(a=1)(b=2))") into a filter value.
 * `\XX` hex escapes in values are decoded to the value's bytes (`\2a` is a
 * literal `*`, not a wildcard; `\a1\b2` is a binary value); groups nest at most
 * 64 deep. Extensible matches (`:=`) are not supported. The whole string must be one filter:
 * text after it, or an unescaped `(` inside a value, is an error.
 * @param s {string} the RFC 4515 filter text
 * @return {asn1.Value} the compiled filter, for search
 * @throws {LdapError} on a malformed filter string or one nested too deep
 */
export func parseFilter(s as string) as asn1.Value {
    def r as FilterAt init parseFilterAt($s, 0, 0);
    if ($r.pos != len($s)) {
        fail("unexpected text after the filter at position {$r.pos}: " + $s);
    }
    return $r.filter;
}

func charAt(s as string, i as int) {
    if ($i >= len($s)) {
        return "";
    }
    return $s[$i..$i + 1];
}

func parseFilterAt(s as string, pos as int, depth as int) {
    if ($depth > MAX_FILTER_DEPTH) {
        fail("filter nested deeper than {MAX_FILTER_DEPTH}");
    }
    if (charAt($s, $pos) != "(") {
        fail("filter must start with '(' at position {$pos}");
    }
    def i as int init $pos + 1;
    def c as string init charAt($s, $i);
    if ($c == "&" or $c == "|") {
        def subs as list of asn1.Value;
        $i = $i + 1;
        while (charAt($s, $i) == "(") {
            def r as FilterAt init parseFilterAt($s, $i, $depth + 1);
            $subs[] = $r.filter;
            $i = $r.pos;
        }
        if (charAt($s, $i) != ")") {
            fail("unterminated filter group");
        }
        $i = $i + 1;
        if ($c == "&") {
            return FilterAt{filter: allOf($subs), pos: $i};
        }
        return FilterAt{filter: anyOf($subs), pos: $i};
    }
    if ($c == "!") {
        def r as FilterAt init parseFilterAt($s, $i + 1, $depth + 1);
        if (charAt($s, $r.pos) != ")") {
            fail("unterminated NOT filter");
        }
        return FilterAt{filter: negate($r.filter), pos: $r.pos + 1};
    }
    def close as int init strings.indexOf($s, ")", $i);
    if ($close < 0) {
        fail("unterminated filter item");
    }
    def item as string init $s[$i..$close];
    if (strings.contains($item, "(")) {
        fail("unescaped '(' in filter item: " + $item);
    }
    return FilterAt{filter: parseItem($item), pos: $close + 1};
}

func parseItem(item as string) {
    def eq as int init strings.indexOf($item, "=");
    if ($eq < 0) {
        fail("filter item missing '=': " + $item);
    }
    def prev as string init "";
    if ($eq > 0) {
        $prev = $item[$eq - 1..$eq];
    }
    def attr as string;
    def op as string;
    def value as string;
    if ($prev == ">" or $prev == "<" or $prev == "~") {
        $attr = $item[..$eq - 1];
        $op = $prev;
        $value = $item[$eq + 1..];
    } else {
        $attr = $item[..$eq];
        $op = "=";
        $value = $item[$eq + 1..];
    }
    if ($attr == "") {
        fail("filter item missing an attribute: " + $item);
    }
    # An extensible match (`attr:dn:rule:=value`, RFC 4515) is not supported;
    # without this check `cn:dn:` was sent as an equality on that attribute name.
    if (strings.contains($attr, ":")) {
        fail("extensible match filters (:=) are not supported: " + $item);
    }
    if (not regex.matches(ATTR_DESC, $attr)) {
        fail("filter item has a malformed attribute description: " + $item);
    }
    # Wildcards are found in the raw value, escapes decoded afterwards: `\2a` is
    # a literal star.
    if ($op == ">") {
        return assertion(5, $attr, unescapeFilterValue($value));
    }
    if ($op == "<") {
        return assertion(6, $attr, unescapeFilterValue($value));
    }
    if ($op == "~") {
        return assertion(8, $attr, unescapeFilterValue($value));
    }
    if ($value == "*") {
        return present($attr);
    }
    if (strings.contains($value, "*")) {
        return parseSubstrings($attr, $value);
    }
    return assertion(3, $attr, unescapeFilterValue($value));
}

func parseSubstrings(attr as string, value as string) {
    def parts as list of string init strings.split($value, "*");
    def n as int init len($parts);
    def anyParts as list of bytes;
    def k as int init 1;
    while ($k < $n - 1) {
        if ($parts[$k] != "") {
            $anyParts[] = unescapeFilterValue($parts[$k]);
        }
        $k = $k + 1;
    }
    return substringsBytes(
        $attr,
        unescapeFilterValue($parts[0]),
        $anyParts,
        unescapeFilterValue($parts[$n - 1]));
}

# --- message framing (shared by client and server) ---

func encodeMessage(id as int, op as asn1.Value, controls as list of asn1.Value) {
    def elems as list of asn1.Value init [asn1.integer($id), $op];
    if (len($controls) > 0) {
        $elems[] = asn1.retag("context", 0, asn1.sequence($controls));
    }
    return asn1.encode(asn1.sequence($elems));
}

# readRequest reads and decodes one request on the server's side, of up to
# MAX_REQUEST_BYTES and within SERVER_IDLE_MS (the conn's timeoutMs).
func readRequest(conn as Conn) as asn1.Value {
    return asn1.decode(readFrame($conn, MAX_REQUEST_BYTES));
}

# readFrame reads the bytes of one complete BER LDAPMessage (tag + length +
# content) of up to `most` bytes, the read bounded by the conn's timeoutMs.
func readFrame(conn as Conn, most as int) as bytes {
    net.setReadDeadline($conn.handle, netTimeout($conn.timeoutMs));
    def header as bytes init net.readN($conn.handle, 2);
    def lenByte as int init $header[1];
    def contentLen as int init 0;
    def full as bytes init $header;
    if ($lenByte >= 128) {
        def num as int init $lenByte - 128;
        if ($num == 0 or $num > 4) {
            fail("invalid BER length");
        }
        def extra as bytes init net.readN($conn.handle, $num);
        def bi as int init 0;
        while ($bi < $num) {
            $contentLen = $contentLen * 256 + $extra[$bi];
            $bi = $bi + 1;
        }
        $full = binary.concat($full, $extra);
    } else {
        $contentLen = $lenByte;
    }
    if ($contentLen > $most) {
        throw Error{
            kind: "limit",
            message: "ldap: message too large: {$contentLen} bytes (limit {$most})"
        };
    }
    if ($contentLen > 0) {
        $full = binary.concat($full, net.readN($conn.handle, $contentLen));
    }
    return $full;
}

# netTimeout turns a Conn's timeoutMs into net's deadline: 0 is the default,
# math.MAX_INT none (net's 0), a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        fail("Conn.timeoutMs must be >= 0 (0 = the {DEFAULT_TIMEOUT} default, " +
            "math.MAX_INT = none), got {$ms}");
    }
    if ($ms == 0) {
        return DEFAULT_TIMEOUT;
    }
    if ($ms == math.MAX_INT) {
        return 0;
    }
    return $ms;
}

# writeAll sends one encoded message. A write that fails leaves the stream out
# of step, so the connection is closed.
func writeAll(conn as Conn, data as bytes) {
    def limitMs as int init netTimeout($conn.timeoutMs);
    try {
        net.setWriteDeadline($conn.handle, $limitMs);
        net.writeBytes($conn.handle, $data);
    } catch (e) {
        dropConn($conn.handle);
        throw $e;
    }
    return;
}

func sendOp(conn as Conn, id as int, op as asn1.Value, controls as list of asn1.Value) {
    writeAll($conn, encodeMessage($id, $op, $controls));
}

# checkId throws unless a reply answers request `id`. Message ID 0 is a Notice
# of Disconnection (RFC 4511 4.4.1): its result says why the server ends the
# session.
func checkId(resp as asn1.Value, id as int) {
    def got as int init asn1.asInt($resp, "/0");
    if ($got == 0) {
        failResult("the server ended the connection", parseResult(asn1.get($resp, "/1")));
    }
    if ($got != $id) {
        fail("response messageID mismatch");
    }
}

# Reply is one message a server answered with, and its size on the wire.
def struct Reply {
    message as asn1.Value,
    size as int
};

# readReply reads the next reply to request `id`. After a failure (a timeout, a
# cap, a malformed or foreign message, a cancelled task) the reply is still to
# come or cannot be told from another, so the connection is closed: the next
# operation throws "closed" instead of taking it as its own.
func readReply(conn as Conn, id as int, what as string) as Reply {
    try {
        def frame as bytes init readFrame($conn, MAX_MSG_BYTES);
        def resp as asn1.Value init asn1.decode($frame);
        checkId($resp, $id);
        return Reply{message: $resp, size: len($frame)};
    } catch (e) {
        dropConn($conn.handle);
        if (lists.contains(PASSED_ON, $e.kind)) {
            throw $e;
        }
        fail($what + ": malformed reply: " + $e.message);
    }
}

func parseResult(protoOp as asn1.Value) {
    return Result{
        code: asn1.asInt($protoOp, "/0"),
        matchedDn: asn1.asString($protoOp, "/1"),
        message: asn1.asString($protoOp, "/2")
    };
}

func resultText(r as Result) {
    return "code {$r.code} ({$r.message})";
}

# --- client: connect / TLS / close ---

/**
 * connect opens an LDAP connection. security selects the transport:
 * transport.Security.None is plaintext (port defaults to 389),
 * transport.Security.Tls is LDAPS / implicit TLS (port defaults to 636), and
 * transport.Security.Starttls connects in plaintext then upgrades in-band via
 * the StartTLS extended operation. The TLS options for LDAPS and StartTLS are
 * the `net.TLSOptions` of `net.connectTLS` / `net.startTLS`: set `caCert` to a
 * PEM certificate to trust a private CA or a self-signed server (it is trusted
 * in place of the system roots, and the server is still authenticated), or
 * `skipVerify` to accept any certificate (insecure: no server
 * authentication). Left out (or zero), the server is verified against the
 * system roots. The options are ignored for transport.Security.None.
 * A password is refused over transport.Security.None unless the returned Conn's
 * `allowInsecureAuth` is set or the host is a loopback one (see bind).
 * @param address {string} the server "host:port" (port defaults to 389, or 636 for Tls); an IPv6
 *   address goes in brackets with a port, and with or without them alone
 * @param security {transport.Security} the transport: None, Tls, or Starttls
 * @param tls? {net.TLSOptions} the TLS verification options (`caCert`, `skipVerify`)
 * @return {Conn} the open connection
 * @throws {LdapError} on a malformed address or a refused StartTLS; a connection or TLS handshake
 * failure (an untrusted certificate, an invalid `caCert`) throws net's error
 */
export func connect(
    address as string,
    security as transport.Security,
    tls? as net.TLSOptions) as Conn {
    if ($security == transport.Security.Tls) {
        return Conn{
            handle: net.connect(
                ensurePort($address, DEFAULT_TLS_PORT),
                net.ConnectOptions{tls: true, tlsOptions: $tls}),
            timeoutMs: DEFAULT_TIMEOUT,
            security: transport.Security.Tls,
            allowInsecureAuth: false
        };
    }
    def c as Conn init Conn{
        handle: net.connect(ensurePort($address, DEFAULT_PORT)),
        timeoutMs: DEFAULT_TIMEOUT,
        security: transport.Security.None,
        allowInsecureAuth: false,
        loopback: transport.isLoopback(splitAddress($address, DEFAULT_PORT).host)
    };
    if ($security == transport.Security.Starttls) {
        # A refused or failed upgrade must not leak the plaintext socket.
        try {
            return startTls($c, $tls);
        } catch (e) {
            net.close($c.handle);
            throw $e;
        }
    }
    return $c;
}

/**
 * startTls upgrades a plaintext connection to TLS via the StartTLS extended
 * operation, then hands the same handle back (now encrypted). The TLS options
 * (`caCert` to trust a private CA, `skipVerify` to accept any certificate) are
 * those of `connect`.
 * @param conn {Conn} an open plaintext connection from connect
 * @param tls? {net.TLSOptions} the TLS verification options (`caCert`, `skipVerify`); left out,
 *     verified against the system roots
 * @return {Conn} the same connection, now encrypted (use it: its `security` is Starttls)
 * @throws {LdapError} if the server refuses StartTLS
 */
export func startTls(conn as Conn, tls? as net.TLSOptions) as Conn {
    def id as int init nextId();
    def op as asn1.Value init asn1.retag(
        "application",
        APP_EXT_REQ,
        asn1.sequence([asn1.retag("context", 0, oct(STARTTLS_OID))]));
    sendOp($conn, $id, $op, []);
    def r as Result init readResult($conn, $id, "StartTLS");
    if ($r.code != SUCCESS) {
        failResult("StartTLS refused", $r);
    }
    try {
        net.startTLS($conn.handle, net.ConnectOptions{tlsOptions: $tls});
    } catch (e) {
        dropConn($conn.handle); # a failed handshake ends the session
        throw $e;
    }
    $conn.security = transport.Security.Starttls;
    return $conn;
}

/**
 * close closes the connection without sending an unbind. Closing it again does
 * nothing.
 * @param conn {Conn} the connection to close
 */
export func close(conn as Conn) as null {
    net.close($conn.handle);
}

/**
 * unbind sends an unbind request and closes the connection. On a connection
 * that is closed (by an earlier unbind, or by a failed operation) it does
 * nothing.
 * @param conn {Conn} the connection to unbind and close
 */
export func unbind(conn as Conn) as null {
    if (not isOpen($conn.handle)) {
        return;
    }
    defer net.close($conn.handle);
    sendOp($conn, nextId(), asn1.retag("application", APP_UNBIND, asn1.null()), []);
}

# --- client: bind ---

/**
 * bind performs a simple bind and returns the Result (check .code against
 * ldap.SUCCESS / ldap.INVALID_CREDENTIALS). An empty dn and password is an
 * anonymous bind. A non-empty dn with an empty password is refused before
 * anything is sent: RFC 4513 5.1.2 makes it an unauthenticated bind, which
 * many servers answer with SUCCESS without checking anything.
 * @param conn {Conn} an open connection
 * @param dn {string} the bind DN ("" for anonymous)
 * @param password {string} the password ("" for anonymous)
 * @return {Result} the bind result (check .code)
 * A password is never sent over an unencrypted connection (security None):
 * such a bind is refused before anything is sent unless the server is a
 * loopback one or the Conn's `allowInsecureAuth` is set; connect with Tls or
 * Starttls instead.
 * @throws {LdapError} kind "ldap" on a protocol error or a malformed reply, a
 *   non-empty dn with an empty password, or a password over an unencrypted
 *   connection (code 0); a net error, "timeout", "closed" or "limit" as it is.
 *   After a failure to read a reply, in this and every other operation, the
 *   connection is closed
 */
export func bind(conn as Conn, dn as string, password as string) as Result {
    # RFC 4513 5.1.2: a DN with no password is an unauthenticated bind; a
    # server may report SUCCESS, so a caller with an empty password from a form
    # would look logged in. Refuse it, as go-ldap does.
    if ($dn != "" and $password == "") {
        fail("bind: a non-empty DN with an empty password (an RFC 4513 " +
            "unauthenticated bind) is refused");
    }
    if ($password != "") {
        refuseInsecure($conn, "bind");
    }
    def id as int init nextId();
    sendOp($conn, $id, encodeBindRequest($dn, $password), []);
    return readResult($conn, $id, "bind");
}

# refuseInsecure refuses to send a password, or a SCRAM proof a listener can
# test guessed passwords against, over an unencrypted connection to another
# machine unless the caller opted in with allowInsecureAuth.
func refuseInsecure(conn as Conn, what as string) {
    if (not transport.encrypted($conn.security) and not $conn.loopback and
        not $conn.allowInsecureAuth) {
        fail($what + ": refusing to authenticate with a password over an unencrypted connection " +
            "(security None); use Tls or Starttls, or set allowInsecureAuth to force");
    }
}

# readResult reads the LDAPResult answering request id.
func readResult(conn as Conn, id as int, what as string) {
    def resp as asn1.Value init readReply($conn, $id, $what).message;
    try {
        return parseResult(asn1.get($resp, "/1"));
    } catch (e) {
        malformed($conn, $what, $e.kind, $e.message);
    }
}

# malformed ends an operation whose reply does not have the form it needs: the
# server cannot be relied on, so the connection is closed.
func malformed(conn as Conn, what as string, kind as string, message as string) {
    dropConn($conn.handle);
    if (isSharedKind($kind)) {
        throw Error{kind: $kind, message: $message};
    }
    fail($what + ": malformed reply: " + $message);
}

# The kinds a client operation passes on as they are: its own, a socket failure,
# and the generic kinds every library shares.
def const PASSED_ON as list of string init [
    "ldap",
    "net",
    "timeout",
    "closed",
    "limit",
    "cancelled"
];

# A failure reading or decoding a server reply is rethrown as it is when it is
# an LdapError, a net error or a generic kind; anything else (an asn1 decode
# error on a malformed reply) becomes an LdapError.

func encodeBindRequest(dn as string, password as string) {
    return asn1.retag(
        "application",
        APP_BIND_REQ,
        asn1.sequence([
            asn1.integer(LDAP_VERSION),
            oct($dn),
            asn1.retag("context", 0, oct($password))
        ]));
}

/**
 * bindSasl performs a SASL SCRAM bind (algo "sha1" -> SCRAM-SHA-1, "sha256" ->
 * SCRAM-SHA-256), verifying the server signature. Returns the Result on success
 * or throws on a protocol / verification failure.
 * @param conn {Conn} an open connection
 * @param algo {string} the SCRAM hash: "sha1" or "sha256"
 * @param user {string} the SCRAM authentication username
 * @param password {string} the user's password
 * @return {Result} the bind result on success
 * @throws {LdapError} on another `algo` or over transport.Security.None without
 *   `allowInsecureAuth` (both before anything is sent; a loopback server needs no opt-in), or a
 *   protocol or server-signature-verification failure
 */
export func bindSasl(conn as Conn, algo as string, user as string, password as string) as Result {
    # Each algo names exactly one mechanism and its hash.
    def mech as string init "";
    if ($algo == "sha1") {
        $mech = "SCRAM-SHA-1";
    } elseif ($algo == "sha256") {
        $mech = "SCRAM-SHA-256";
    } else {
        fail("bindSasl: unknown SCRAM algorithm (want \"sha1\" or \"sha256\")");
    }
    refuseInsecure($conn, "bindSasl");
    def s as sasl.Scram init sasl.scramStart($algo, $user);
    try {
        return saslExchange($conn, $mech, $s, $password);
    } catch (e) {
        if ($e.kind == "ldap" and $e.code != 0) {
            throw $e; # the server's own answer: the connection is in step
        }
        dropConn($conn.handle);
        if (lists.contains(PASSED_ON, $e.kind)) {
            throw $e;
        }
        fail("SASL bind: malformed reply: " + $e.message);
    }
    return Result{code: 0, matchedDn: "", message: ""};
}

# saslExchange runs the two SCRAM round trips of bindSasl.
func saslExchange(conn as Conn, mech as string, s as sasl.Scram, password as string) {
    def id1 as int init nextId();
    sendOp(
        $conn,
        $id1,
        encodeSaslBind($mech, encoding.encode("utf-8", sasl.scramClientFirst($s))),
        []);
    def resp1 as asn1.Value init readReply($conn, $id1, "SASL bind").message;
    def op1 as asn1.Value init asn1.get($resp1, "/1");
    def r1 as Result init parseResult($op1);
    if ($r1.code != R_SASL_BIND_IN_PROGRESS) {
        failResult("SASL bind step 1 failed", $r1);
    }
    def serverFirst as string init encoding.decode("utf-8", serverSaslCreds($op1));
    $s = sasl.scramClientFinal($s, $serverFirst, $password);
    def id2 as int init nextId();
    sendOp(
        $conn,
        $id2,
        encodeSaslBind($mech, encoding.encode("utf-8", sasl.scramFinalToken($s))),
        []);
    def resp2 as asn1.Value init readReply($conn, $id2, "SASL bind").message;
    def op2 as asn1.Value init asn1.get($resp2, "/1");
    def r2 as Result init parseResult($op2);
    if ($r2.code != SUCCESS) {
        failResult("SASL bind failed", $r2);
    }
    if (not sasl.scramVerify($s, encoding.decode("utf-8", serverSaslCreds($op2)))) {
        fail("SASL server signature verification failed");
    }
    return $r2;
}

func encodeSaslBind(mech as string, creds as bytes) {
    return asn1.retag(
        "application",
        APP_BIND_REQ,
        asn1.sequence([
            asn1.integer(LDAP_VERSION),
            oct(""),
            asn1.retag("context", 3, asn1.sequence([oct($mech), asn1.octetString($creds)]))
        ]));
}

func serverSaslCreds(op as asn1.Value) {
    def n as int init asn1.length($op);
    def i as int init 3;
    while ($i < $n) {
        def c as asn1.Value init asn1.get($op, "/{$i}");
        if (asn1.tagClass($c) == "context" and asn1.tagNumber($c) == 7) {
            return asn1.asBytes($c);
        }
        $i = $i + 1;
    }
    return emptyBytes();
}

# --- client: search ---

/**
 * search runs a search and returns the matching entries. scope is one of
 * ldap.SCOPE_BASE / SCOPE_ONE / SCOPE_SUB; filter comes from parseFilter or the
 * filter constructors; attributes is the list to return (empty = all user attributes).
 * @param conn {Conn} an open, bound connection
 * @param baseDn {string} the search base DN
 * @param scope {int} ldap.SCOPE_BASE, SCOPE_ONE, or SCOPE_SUB
 * @param filter {asn1.Value} the filter, from parseFilter or a filter constructor
 * @param attributes {list of string} the attributes to return (empty = all user attributes)
 * @return {list of Entry} the matching entries
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is;
 *   kind "limit" when the whole search's replies exceed transport.MAX_RECEIVED_BYTES
 */
export func search(
    conn as Conn,
    baseDn as string,
    scope as int,
    filter as asn1.Value,
    attributes as list of string) as list of Entry {
    def id as int init nextId();
    sendOp($conn, $id, encodeSearchRequest($baseDn, $scope, $filter, $attributes), []);
    def state as PagedState init readEntries($conn, $id, 0, transport.MAX_RECEIVED_BYTES);
    return $state.entries;
}

/**
 * searchPaged runs a search in pages of pageSize via the simple-paged-results control.
 * @param conn {Conn} an open, bound connection
 * @param baseDn {string} the search base DN
 * @param scope {int} ldap.SCOPE_BASE, SCOPE_ONE, or SCOPE_SUB
 * @param filter {asn1.Value} the filter, from parseFilter or a filter constructor
 * @param attributes {list of string} the attributes to return (empty = all user attributes)
 * @param pageSize {int} the maximum entries per page
 * @return {list of Entry} all matching entries across every page
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is;
 *   kind "limit" when the whole search's replies exceed transport.MAX_RECEIVED_BYTES
 */
export func searchPaged(
    conn as Conn,
    baseDn as string,
    scope as int,
    filter as asn1.Value,
    attributes as list of string,
    pageSize as int) as list of Entry {
    def all as list of Entry;
    def cookie as bytes init emptyBytes();
    def received as int init 0;
    def more as bool init true;
    while ($more) {
        def id as int init nextId();
        sendOp(
            $conn,
            $id,
            encodeSearchRequest($baseDn, $scope, $filter, $attributes),
            [pagedControl($pageSize, $cookie)]);
        def state as PagedState init readEntries(
            $conn,
            $id,
            $received,
            transport.MAX_RECEIVED_BYTES);
        for (def e in $state.entries) {
            $all[] = $e;
        }
        $received = $state.received;
        $cookie = $state.cookie;
        if (len($cookie) == 0) {
            $more = false;
        }
    }
    return $all;
}

func encodeSearchRequest(
    baseDn as string,
    scope as int,
    filter as asn1.Value,
    attributes as list of string) {
    def attrElems as list of asn1.Value;
    for (def a in $attributes) {
        $attrElems[] = oct($a);
    }
    return asn1.retag(
        "application",
        APP_SEARCH_REQ,
        asn1.sequence([
            oct($baseDn),
            asn1.enumerated($scope),
            asn1.enumerated(DEREF_NEVER),
            asn1.integer(0),
            asn1.integer(0),
            asn1.boolean(false),
            $filter,
            asn1.sequence($attrElems)
        ]));
}

# readEntries reads one search's replies up to its SearchResultDone. `received`
# is what earlier pages of the search took and `limit` the cap on the whole
# search's bytes: every message is within MAX_MSG_BYTES, but a server streaming
# entries without end must not grow the list without bound.
func readEntries(conn as Conn, id as int, received as int, limit as int) {
    def entries as list of Entry;
    def total as int init $received;
    while (true) {
        def reply as Reply init readReply($conn, $id, "search");
        $total = $total + $reply.size;
        if ($total > $limit) {
            dropConn($conn.handle);
            throw Error{
                kind: "limit",
                message: "ldap: search results exceed the {$limit}-byte receive limit"
            };
        }
        def r as Result;
        def cookie as bytes init emptyBytes();
        def tag as int init -1;
        try {
            def protoOp as asn1.Value init asn1.get($reply.message, "/1");
            $tag = asn1.tagNumber($protoOp);
            if ($tag == APP_SEARCH_ENTRY) {
                $entries[] = parseEntry($protoOp);
            } elseif ($tag == APP_SEARCH_DONE) {
                $r = parseResult($protoOp);
                $cookie = extractCookie($reply.message);
            }
        } catch (e) {
            malformed($conn, "search", $e.kind, $e.message);
        }
        if ($tag == APP_SEARCH_DONE) {
            if ($r.code != SUCCESS) {
                failResult("search failed", $r);
            }
            return PagedState{entries: $entries, cookie: $cookie, received: $total};
        }
        # A SearchResultReference (a continuation referral) is ignored.
        if ($tag != APP_SEARCH_ENTRY and $tag != APP_SEARCH_REF) {
            dropConn($conn.handle);
            fail("search: unexpected response tag {$tag}");
        }
    }
}

func parseEntry(protoOp as asn1.Value) {
    def dn as string init asn1.asString($protoOp, "/0");
    def attrsNode as asn1.Value init asn1.get($protoOp, "/1");
    def attrs as list of Attribute;
    def n as int init asn1.length($attrsNode);
    def i as int init 0;
    while ($i < $n) {
        def a as asn1.Value init asn1.get($attrsNode, "/{$i}");
        def valsNode as asn1.Value init asn1.get($a, "/1");
        def vals as list of string;
        def m as int init asn1.length($valsNode);
        def j as int init 0;
        while ($j < $m) {
            $vals[] = valueString($valsNode, "/{$j}");
            $j = $j + 1;
        }
        $attrs[] = Attribute{name: asn1.asString($a, "/0"), values: $vals};
        $i = $i + 1;
    }
    return Entry{dn: $dn, attributes: $attrs};
}

# valueString decodes an attribute value. LDAP values are octets: a UTF-8 value
# comes back as its text, but a binary value (Active Directory objectGUID /
# objectSid, userCertificate, jpegPhoto) is not valid UTF-8, so it is returned
# base64-encoded (the LDIF convention) instead of throwing. Decode such a value
# with encoding.fromText("base64", value).
func valueString(node as asn1.Value, ptr as string) {
    def raw as bytes init asn1.asBytes($node, $ptr);
    try {
        return encoding.decode("utf-8", $raw);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        return encoding.toText("base64", $raw);
    }
}

func pagedControl(size as int, cookie as bytes) {
    def value as asn1.Value init asn1.sequence([asn1.integer($size), asn1.octetString($cookie)]);
    def cv as bytes init asn1.encode($value);
    return asn1.sequence([oct(PAGED_OID), asn1.boolean(false), asn1.octetString($cv)]);
}

func extractCookie(resp as asn1.Value) {
    if (asn1.length($resp) < 3) {
        return emptyBytes();
    }
    def controls as asn1.Value init asn1.get($resp, "/2");
    if (asn1.tagClass($controls) != "context" or asn1.tagNumber($controls) != 0) {
        return emptyBytes();
    }
    def cn as int init asn1.length($controls);
    def i as int init 0;
    while ($i < $cn) {
        def ctrl as asn1.Value init asn1.get($controls, "/{$i}");
        if (asn1.asString($ctrl, "/0") == PAGED_OID) {
            def cv as bytes init asn1.asBytes(
                $ctrl,
                "/" + convert.toString(asn1.length($ctrl) - 1));
            return asn1.asBytes(asn1.decode($cv), "/1");
        }
        $i = $i + 1;
    }
    return emptyBytes();
}

# --- client: write operations ---

func doWrite(conn as Conn, op as asn1.Value) {
    def id as int init nextId();
    sendOp($conn, $id, $op, []);
    return readResult($conn, $id, "write");
}

/**
 * add creates an entry from a DN and an attribute map, returning the Result (check .code).
 * @param conn {Conn} an open, bound connection
 * @param dn {string} the DN of the entry to create
 * @param attrs {map of string to list of string} the entry's attributes (name -> values)
 * @return {Result} the operation result (check .code)
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is
 */
export func add(conn as Conn, dn as string, attrs as map of string to list of string) as Result {
    return doWrite($conn, encodeAddRequest($dn, $attrs));
}

func encodeAddRequest(dn as string, attrs as map of string to list of string) {
    def attrElems as list of asn1.Value;
    for (def k in $attrs) {
        def valElems as list of asn1.Value;
        for (def v in $attrs[$k]) {
            $valElems[] = oct($v);
        }
        $attrElems[] = asn1.sequence([oct($k), asn1.set($valElems)]);
    }
    return asn1.retag("application", 8, asn1.sequence([oct($dn), asn1.sequence($attrElems)]));
}

/**
 * change builds one modify change (operation is ldap.MOD_ADD / MOD_DELETE / MOD_REPLACE).
 * @param operation {int} ldap.MOD_ADD, MOD_DELETE, or MOD_REPLACE
 * @param name {string} the attribute to change
 * @param values {list of string} the values for the change (empty deletes the attribute)
 * @return {Change} the change, for modify
 */
export func change(operation as int, name as string, values as list of string) as Change {
    return Change{operation: $operation, name: $name, values: $values};
}

/**
 * modify applies a list of changes to an entry, returning the Result.
 * @param conn {Conn} an open, bound connection
 * @param dn {string} the DN of the entry to modify
 * @param changes {list of Change} the changes to apply, from change
 * @return {Result} the operation result (check .code)
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is
 */
export func modify(conn as Conn, dn as string, changes as list of Change) as Result {
    return doWrite($conn, encodeModifyRequest($dn, $changes));
}

func encodeModifyRequest(dn as string, changes as list of Change) {
    def changeElems as list of asn1.Value;
    for (def ch in $changes) {
        def valElems as list of asn1.Value;
        for (def v in $ch.values) {
            $valElems[] = oct($v);
        }
        def modification as asn1.Value init asn1.sequence([oct($ch.name), asn1.set($valElems)]);
        $changeElems[] = asn1.sequence([asn1.enumerated($ch.operation), $modification]);
    }
    return asn1.retag("application", 6, asn1.sequence([oct($dn), asn1.sequence($changeElems)]));
}

/**
 * delete removes an entry by DN, returning the Result.
 * @param conn {Conn} an open, bound connection
 * @param dn {string} the DN of the entry to remove
 * @return {Result} the operation result (check .code)
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is
 */
export func delete(conn as Conn, dn as string) as Result {
    return doWrite($conn, encodeDeleteRequest($dn));
}

func encodeDeleteRequest(dn as string) {
    return asn1.retag("application", 10, oct($dn));
}

/**
 * modifyDn renames or moves an entry: newRdn is the new relative DN,
 * deleteOldRdn drops the old RDN attribute, and newSuperior ("" to keep the
 * parent) moves the entry under a new parent DN.
 * @param conn {Conn} an open, bound connection
 * @param dn {string} the DN of the entry to rename or move
 * @param newRdn {string} the new relative DN (e.g. "cn=bob")
 * @param deleteOldRdn {bool} whether to drop the old RDN attribute value
 * @param newSuperior {string} the new parent DN, or "" to keep the current parent
 * @return {Result} the operation result (check .code)
 * @throws {LdapError} on a protocol error or a malformed reply; a net error,
 *   "timeout" or "closed" as it is
 */
export func modifyDn(
    conn as Conn,
    dn as string,
    newRdn as string,
    deleteOldRdn as bool,
    newSuperior as string) as Result {
    return doWrite($conn, encodeModifyDnRequest($dn, $newRdn, $deleteOldRdn, $newSuperior));
}

func encodeModifyDnRequest(
    dn as string,
    newRdn as string,
    deleteOldRdn as bool,
    newSuperior as string) {
    def elems as list of asn1.Value init [oct($dn), oct($newRdn), asn1.boolean($deleteOldRdn)];
    if ($newSuperior != "") {
        $elems[] = asn1.retag("context", 0, oct($newSuperior));
    }
    return asn1.retag("application", 12, asn1.sequence($elems));
}

/**
 * passwordModify changes a password via the RFC 3062 extended operation. Pass
 * userDn "" for the currently-bound user, oldPassword "" to skip the old-password
 * check (an administrative reset), and newPassword "" to have the server generate
 * one, which comes back in the Result's `generatedPassword`. Returns the Result.
 * @param conn {Conn} an open, bound connection
 * @param userDn {string} the target user DN, or "" for the currently-bound user
 * @param oldPassword {string} the current password, or "" to skip the check (admin reset)
 * @param newPassword {string} the new password, or "" to let the server generate one
 * @return {Result} the operation result (check .code)
 * @throws {LdapError} on a protocol error or a malformed reply, or an unencrypted
 *   connection to another machine without allowInsecureAuth
 */
export func passwordModify(
    conn as Conn,
    userDn as string,
    oldPassword as string,
    newPassword as string) as Result {
    # Without a new password the server's reply carries the one it made.
    refuseInsecure($conn, "passwordModify");
    def id as int init nextId();
    sendOp($conn, $id, encodePasswordModifyRequest($userDn, $oldPassword, $newPassword), []);
    def resp as asn1.Value init readReply($conn, $id, "passwordModify").message;
    try {
        def op as asn1.Value init asn1.get($resp, "/1");
        def out as Result init parseResult($op);
        $out.generatedPassword = generatedPassword($op);
        return $out;
    } catch (e) {
        malformed($conn, "passwordModify", $e.kind, $e.message);
    }
}

# generatedPassword reads genPasswd ([0]) from the responseValue ([11]) of a
# password modify response, "" when the server sent none.
func generatedPassword(op as asn1.Value) {
    for (def i in 3..math.max(asn1.length($op), 3)) {
        def field as asn1.Value init asn1.get($op, "/{$i}");
        if (asn1.tagClass($field) != "context" or asn1.tagNumber($field) != 11) {
            continue;
        }
        def value as asn1.Value init asn1.decode(asn1.asBytes($field));
        if (asn1.length($value) > 0) {
            return valueString($value, "/0");
        }
    }
    return "";
}

func encodePasswordModifyRequest(userDn as string, oldPassword as string, newPassword as string) {
    def parts as list of asn1.Value;
    if ($userDn != "") {
        $parts[] = asn1.retag("context", 0, oct($userDn));
    }
    if ($oldPassword != "") {
        $parts[] = asn1.retag("context", 1, oct($oldPassword));
    }
    if ($newPassword != "") {
        $parts[] = asn1.retag("context", 2, oct($newPassword));
    }
    def reqValue as bytes init asn1.encode(asn1.sequence($parts));
    return asn1.retag(
        "application",
        APP_EXT_REQ,
        asn1.sequence([
            asn1.retag("context", 0, oct(PASSWD_MODIFY_OID)),
            asn1.retag("context", 1, asn1.octetString($reqValue))
        ]));
}

# --- server: directory construction ---

/**
 * entry builds a directory entry from a DN and an attribute map (name -> values).
 * @param dn {string} the entry's distinguished name
 * @param attrs {map of string to list of string} the entry's attributes (name -> values)
 * @return {Entry} the constructed entry
 */
export func entry(dn as string, attrs as map of string to list of string) as Entry {
    def out as list of Attribute;
    for (def k in $attrs) {
        $out[] = Attribute{name: $k, values: $attrs[$k]};
    }
    return Entry{dn: $dn, attributes: $out};
}

/**
 * group builds a groupOfNames entry (objectClass + cn from the DN's RDN + member) from members.
 * @param dn {string} the group's distinguished name (its RDN value becomes cn)
 * @param members {list of string} the member DNs
 * @return {Entry} the constructed groupOfNames entry
 */
export func group(dn as string, members as list of string) as Entry {
    def attrs as map of string to list of string;
    def oc as list of string init ["groupOfNames"];
    $attrs["objectClass"] = $oc;
    def cn as string init rdnValue($dn);
    if ($cn != "") {
        $attrs["cn"] = [$cn];
    }
    $attrs["member"] = $members;
    return entry($dn, $attrs);
}

# rdnValue extracts the first RDN's value from a DN ("cn=staff,ou=groups" ->
# "staff"), its escapes undone.
func rdnValue(dn as string) {
    def rdn as string init splitDnAt(trimRdn(splitDnAt($dn, ",")[0]), "+")[0];
    def eq as int init strings.indexOf($rdn, "=");
    if ($eq < 0) {
        return "";
    }
    return unescapeDn($rdn[$eq + 1..]);
}

/**
 * directory builds a mutable in-memory directory the server answers for - the
 * lightweight, ephemeral default. Use openDirectory for one that persists.
 * @param entries {list of Entry} the initial entries to seed the directory with
 * @return {Directory} the in-memory directory
 */
export func directory(entries as list of Entry) as Directory {
    def s as kv.Store init kv.open();
    def dir as Directory init Directory{store: $s, lock: newLock(), cache: newCache()};
    save($dir, $entries, allRdns($entries));
    return $dir;
}

/**
 * openDirectory opens a file-backed directory that persists across restarts (a
 * kv.openFile store at path). A new file starts empty; an existing one restores
 * its entries. Seed a fresh store on first run by checking listEntries and
 * addEntry-ing when it is empty. Edits (addEntry / modifyEntry / ...) persist.
 * Open a path once and share the Directory: the edit lock belongs to the
 * returned value, so two openDirectory calls on one path do not serialise
 * each other's edits.
 * @param path {string} the backing file path for the kv store
 * @return {Directory} the file-backed directory
 */
export func openDirectory(path as string) as Directory {
    def s as kv.Store init kv.openFile($path);
    if (not kv.has($s, DIR_KEY)) {
        def empty as list of Entry;
        kv.set($s, DIR_KEY, json.encode($empty), 0);
    }
    return Directory{store: $s, lock: newLock(), cache: newCache()};
}

# newLock is a free edit lock: a one-slot channel holding its token.
func newLock() {
    def l as channel of bool init channel.make(1);
    channel.send($l, true);
    return $l;
}

# newCache is a Directory's one-slot cache, holding the empty Snapshot. A reader
# takes the value and puts it (or a newer one) back.
func newCache() {
    def c as channel of Snapshot init channel.make(1);
    def none as Snapshot;
    channel.send($c, $none);
    return $c;
}

# snapshot returns the current entry set, decoding the stored text only when it
# has changed; other readers wait for that decode instead of repeating it.
func snapshot(dir as Directory) as Snapshot {
    def snap as Snapshot init channel.recv($dir.cache);
    errdefer channel.send($dir.cache, $snap);
    def raw as string init kv.get($dir.store, DIR_KEY);
    if ($snap.raw != $raw) {
        def entries as list of Entry init decodeEntries($raw);
        $snap = Snapshot{raw: $raw, entries: $entries, rdns: allRdns($entries)};
    }
    channel.send($dir.cache, $snap);
    return $snap;
}

func allRdns(entries as list of Entry) as list of list of string {
    def out as list of list of string;
    for (def e in $entries) {
        $out[] = rdnsOf($e.dn);
    }
    return $out;
}

# save stores an entry set. Every load-modify-save runs under the Directory's
# lock (channel.recv takes the token, the deferred send returns it), so one edit
# cannot overwrite another.
func save(dir as Directory, entries as list of Entry, rdns as list of list of string) as null {
    def raw as string init json.encode($entries);
    kv.set($dir.store, DIR_KEY, $raw, 0);
    def old as Snapshot init channel.recv($dir.cache);
    errdefer channel.send($dir.cache, $old);
    channel.send($dir.cache, Snapshot{raw: $raw, entries: $entries, rdns: $rdns});
    return;
}

# indexOf is the position of the entry with a DN, -1 when there is none.
func indexOf(snap as Snapshot, dn as string) as int {
    def target as list of string init rdnsOf($dn);
    for (def i in 0..len($snap.rdns)) {
        if ($snap.rdns[$i] == $target) {
            return $i;
        }
    }
    return -1;
}

func decodeEntries(s as string) {
    def root as json.Value init json.decode($s);
    def n as int init json.length($root);
    def out as list of Entry;
    def i as int init 0;
    while ($i < $n) {
        def ptr as string init "/{$i}";
        def an as int init json.length(json.get($root, $ptr + "/attributes"));
        def attrs as list of Attribute;
        def j as int init 0;
        while ($j < $an) {
            def ap as string init $ptr + "/attributes/{$j}";
            def vn as int init json.length(json.get($root, $ap + "/values"));
            def vals as list of string;
            def k as int init 0;
            while ($k < $vn) {
                $vals[] = json.asString($root, $ap + "/values/{$k}");
                $k = $k + 1;
            }
            $attrs[] = Attribute{name: json.asString($root, $ap + "/name"), values: $vals};
            $j = $j + 1;
        }
        $out[] = Entry{dn: json.asString($root, $ptr + "/dn"), attributes: $attrs};
        $i = $i + 1;
    }
    return $out;
}

/**
 * listEntries returns a snapshot of every entry currently in the directory.
 * @param dir {Directory} the directory to read
 * @return {list of Entry} a snapshot of all current entries
 */
export func listEntries(dir as Directory) as list of Entry {
    return snapshot($dir).entries;
}

/**
 * getEntry returns the entry with the given DN, or an empty Entry (dn == "") if absent.
 * @param dir {Directory} the directory to read
 * @param dn {string} the DN to look up (matched case-insensitively)
 * @return {Entry} the matching entry, or an empty Entry (dn == "") if absent
 */
export func getEntry(dir as Directory, dn as string) as Entry {
    return findEntry($dir, $dn);
}

/**
 * hasEntry reports whether an entry with the given DN exists.
 * @param dir {Directory} the directory to read
 * @param dn {string} the DN to test (matched case-insensitively)
 * @return {bool} true if an entry with that DN exists
 */
export func hasEntry(dir as Directory, dn as string) as bool {
    return findEntry($dir, $dn).dn != "";
}

/**
 * addEntry inserts an entry, replacing any existing entry with the same DN.
 * @param dir {Directory} the directory to modify
 * @param e {Entry} the entry to insert (or replace a same-DN entry with)
 */
export func addEntry(dir as Directory, e as Entry) as null {
    channel.recv($dir.lock);
    defer channel.send($dir.lock, true);
    putEntry($dir, $e);
}

# putEntry inserts or replaces an entry; the caller holds the lock.
func putEntry(dir as Directory, e as Entry) {
    def snap as Snapshot init snapshot($dir);
    def entries as list of Entry init $snap.entries;
    def rdns as list of list of string init $snap.rdns;
    def at as int init indexOf($snap, $e.dn);
    if ($at < 0) {
        $entries[] = $e;
        $rdns[] = rdnsOf($e.dn);
    } else {
        $entries[$at] = $e;
    }
    save($dir, $entries, $rdns);
}

/**
 * modifyEntry replaces the entry with the same DN (an alias for addEntry).
 * @param dir {Directory} the directory to modify
 * @param e {Entry} the replacement entry, keyed by its DN
 */
export func modifyEntry(dir as Directory, e as Entry) as null {
    addEntry($dir, $e);
}

/**
 * deleteEntry removes the entry with the given DN if present.
 * @param dir {Directory} the directory to modify
 * @param dn {string} the DN of the entry to remove (matched case-insensitively)
 */
export func deleteEntry(dir as Directory, dn as string) as null {
    channel.recv($dir.lock);
    defer channel.send($dir.lock, true);
    def snap as Snapshot init snapshot($dir);
    def at as int init indexOf($snap, $dn);
    if ($at < 0) {
        return;
    }
    save(
        $dir,
        lists.concat($snap.entries[..$at], $snap.entries[$at + 1..]),
        lists.concat($snap.rdns[..$at], $snap.rdns[$at + 1..]));
}

/**
 * setAttribute creates or replaces one attribute's values on an existing entry.
 * @param dir {Directory} the directory to modify
 * @param dn {string} the DN of the entry to update
 * @param name {string} the attribute to create or replace
 * @param vals {list of string} the new values for the attribute
 * @throws {LdapError} if no entry with dn exists
 */
export func setAttribute(
    dir as Directory,
    dn as string,
    name as string,
    vals as list of string) as null {
    channel.recv($dir.lock);
    defer channel.send($dir.lock, true);
    def e as Entry init findEntry($dir, $dn);
    if ($e.dn == "") {
        fail("setAttribute: no entry " + $dn);
    }
    def attrs as list of Attribute;
    def found as bool init false;
    def lname as string init strings.lower($name);
    for (def a in $e.attributes) {
        if (strings.lower($a.name) == $lname) {
            $attrs[] = Attribute{name: $name, values: $vals};
            $found = true;
        } else {
            $attrs[] = $a;
        }
    }
    if (not $found) {
        $attrs[] = Attribute{name: $name, values: $vals};
    }
    putEntry($dir, Entry{dn: $e.dn, attributes: $attrs});
}

/**
 * password hashes a plaintext password into an LDAP userPassword value. scheme
 * is "plain", "sha", "sha256", "ssha", "ssha256" (salted variants use a random
 * 8-byte salt), "pbkdf2" (PBKDF2-SHA256), or "pbkdf2-sha512". Store the result
 * as an entry's userPassword. A "plain" password that starts like a scheme name
 * (`{x}...`) gets the prefix `{CLEARTEXT}`.
 * @param scheme {string} one of plain / sha / sha256 / ssha / ssha256 / pbkdf2 / pbkdf2-sha512
 * @param plain {string} the plaintext password to hash
 * @return {string} the encoded userPassword value (with its scheme prefix)
 * @throws {LdapError} on an unknown scheme
 */
export func password(scheme as string, plain as string) as string {
    def s as string init strings.lower($scheme);
    if ($s == "plain") {
        if (schemeOf($plain) != "") {
            return '{CLEARTEXT}' + $plain;
        }
        return $plain;
    }
    if ($s == "sha") {
        return '{SHA}' +
            encoding.toText("base64", hash.compute("sha1", encoding.encode("utf-8", $plain)));
    }
    if ($s == "sha256") {
        return '{SHA256}' +
            encoding.toText("base64", hash.compute("sha256", encoding.encode("utf-8", $plain)));
    }
    if ($s == "ssha") {
        def salt as bytes init crypto.randBytes(8);
        return '{SSHA}' +
            encoding.toText(
            "base64",
            binary.concat(
                hash.compute("sha1", binary.concat(encoding.encode("utf-8", $plain), $salt)),
                $salt));
    }
    if ($s == "ssha256") {
        def salt as bytes init crypto.randBytes(8);
        return '{SSHA256}' +
            encoding.toText(
            "base64",
            binary.concat(
                hash.compute("sha256", binary.concat(encoding.encode("utf-8", $plain), $salt)),
                $salt));
    }
    if ($s == "pbkdf2") {
        return pbkdf2Password($plain, "sha256", 32, "SHA256");
    }
    if ($s == "pbkdf2-sha512") {
        return pbkdf2Password($plain, "sha512", 64, "SHA512");
    }
    fail("unknown password scheme '" + $scheme +
        "' (use plain/sha/sha256/ssha/ssha256/pbkdf2/pbkdf2-sha512)");
}

# pbkdf2Password derives a slow-KDF userPassword value in the OpenLDAP-style
# {PBKDF2-<ALGO>}$iterations$salt$hash format (salt and hash base64-encoded).
func pbkdf2Password(plain as string, algo as string, keyLen as int, label as string) {
    def salt as bytes init crypto.randBytes(16);
    def dk as bytes init crypto.deriveKey(
        "pbkdf2-" + $algo,
        encoding.encode("utf-8", $plain),
        $salt,
        $keyLen,
        crypto.KdfParams{iterations: PBKDF2_ITERATIONS});
    return '{PBKDF2-' + $label + '}$' + convert.toString(PBKDF2_ITERATIONS) +
        "$" + encoding.toText("base64", $salt) +
        "$" + encoding.toText("base64", $dk);
}

func verifyPassword(stored as string, supplied as string) {
    # Never throw on a malformed stored value (bad base64, a non-numeric pbkdf2
    # iterations field, ...): a bad hash is a failed verification, not a server
    # error that should unwind the request handler.
    try {
        return verifyPasswordInner($stored, $supplied);
    } catch (e) {
        if (isSharedKind($e.kind)) {
            throw $e;
        }
        return false;
    }
}

# schemeOf is the scheme name a stored password starts with, in upper case (RFC
# 2307 names match in any case), "" for none.
func schemeOf(stored as string) {
    def m as regex.Match init regex.find('^\{([^{}]+)\}', $stored);
    if ($m.start < 0) {
        return "";
    }
    return strings.upper($m.groups[0]);
}

# verifyPasswordInner compares by the stored value's scheme. A scheme the module
# does not know fails: the stored text is a hash then, not the password.
func verifyPasswordInner(stored as string, supplied as string) {
    if ($stored == "") {
        return false;
    }
    def scheme as string init schemeOf($stored);
    if ($scheme == "") {
        return sameText($stored, $supplied);
    }
    match ($scheme) {
        when "CLEARTEXT" { return sameText($stored[11..], $supplied); }
        when "SSHA256" { return checkSalted($stored, 9, "sha256", 32, $supplied); }
        when "SSHA" { return checkSalted($stored, 6, "sha1", 20, $supplied); }
        when "SHA256" { return checkSimple($stored, 8, "sha256", $supplied); }
        when "SHA" { return checkSimple($stored, 5, "sha1", $supplied); }
        else { return strings.startsWith($scheme, "PBKDF2-") and checkPbkdf2($stored, $supplied); }
    }
}

# sameText compares two texts in constant time.
func sameText(a as string, b as string) {
    return hash.equal(encoding.encode("utf-8", $a), encoding.encode("utf-8", $b));
}

# checkPbkdf2 verifies a {PBKDF2-<ALGO>}$iterations$salt$hash value by re-deriving
# the key with the stored algorithm / iterations / salt and comparing constant-time.
func checkPbkdf2(stored as string, supplied as string) {
    def close as int init strings.indexOf($stored, '}');
    if ($close < 0) {
        return false;
    }
    def algo as string init pbkdf2Algo($stored[8..$close]);
    if ($algo == "") {
        return false;
    }
    def parts as list of string init strings.split($stored[$close + 1..], "$");
    if (len($parts) != 4) {
        return false;
    }
    def iters as int init convert.toInt($parts[1]);
    if ($iters < 1 or $iters > MAX_PBKDF2_ITERATIONS) {
        return false;
    }
    def salt as bytes init encoding.fromText("base64", $parts[2]);
    def want as bytes init encoding.fromText("base64", $parts[3]);
    if (len($want) < 16 or len($want) > 128) {
        return false;
    }
    def dk as bytes init crypto.deriveKey(
        "pbkdf2-" + $algo,
        encoding.encode("utf-8", $supplied),
        $salt,
        len($want),
        crypto.KdfParams{iterations: $iters});
    return hash.equal($dk, $want);
}

# pbkdf2Algo maps a {PBKDF2-<label>} label to a crypto.pbkdf2 algorithm name.
func pbkdf2Algo(label as string) {
    def u as string init strings.upper($label);
    if ($u == "SHA256") {
        return "sha256";
    }
    if ($u == "SHA512") {
        return "sha512";
    }
    if ($u == "SHA1") {
        return "sha1";
    }
    return "";
}

func checkSalted(
    stored as string,
    prefixLen as int,
    algo as string,
    digestLen as int,
    supplied as string) {
    def raw as bytes init encoding.fromText("base64", $stored[$prefixLen..]);
    if (len($raw) < $digestLen) {
        return false;
    }
    def digest as bytes init $raw[..$digestLen];
    def salt as bytes init $raw[$digestLen..];
    def calc as bytes init hash.compute(
        $algo,
        binary.concat(encoding.encode("utf-8", $supplied), $salt));
    return hash.equal($calc, $digest);
}

func checkSimple(stored as string, prefixLen as int, algo as string, supplied as string) {
    def digest as bytes init encoding.fromText("base64", $stored[$prefixLen..]);
    def calc as bytes init hash.compute($algo, encoding.encode("utf-8", $supplied));
    return hash.equal($calc, $digest);
}

# --- server: serve loop ---

/**
 * listen opens a listening socket for the server ("host:port"; port defaults to 389).
 * @param address {string} the listen address "host:port" (port defaults to 389)
 * @return {net.Listener} the open listener, for serveOn
 * @throws {LdapError} if the socket cannot be opened
 */
export func listen(address as string) as net.Listener {
    return net.listen(listenAddress($address));
}

/**
 * serve binds address and serves dir until the process ends or the task is
 * cancelled (blocks); its listener is closed then.
 * @param dir {Directory} the directory to answer queries from
 * @param address {string} the listen address "host:port" (port defaults to 389)
 * @throws {LdapError} if the socket cannot be opened
 */
export func serve(dir as Directory, address as string) as null {
    def listener as net.Listener init listen($address);
    defer net.close($listener);
    serveOn($dir, $listener);
}

/**
 * serveOn serves dir on an already-open listener, one spawn per connection,
 * until the listener is closed (which ends the accept loop). Close the listener
 * from another task for a graceful stop. An accept that fails (no descriptor
 * left, say) is tried again. At most 512 connections are answered at a time;
 * one more is closed at once.
 * @param dir {Directory} the directory to answer queries from
 * @param listener {net.Listener} an open listener from listen
 */
export func serveOn(dir as Directory, listener as net.Listener) as null {
    serveUpTo($dir, $listener, MAX_CONNECTIONS);
}

# serveUpTo is serveOn with the connection cap as a parameter.
func serveUpTo(dir as Directory, listener as net.Listener, cap as int) {
    # One value per open connection; only this loop adds one, so a send after
    # the size check never waits.
    def slots as channel of bool init channel.make($cap);
    def failing as bool init false;
    while (true) {
        def conn as net.Conn;
        try {
            $conn = net.accept($listener);
            $failing = false;
        } catch (e) {
            if ($e.kind == "closed") {
                return;
            }
            if ($e.kind == "cancelled") {
                throw $e;
            }
            if (not $failing) {
                io.eprintf("ldap: accept failed, trying again: %s\n", $e.message);
            }
            $failing = true;
            time.sleep(time.fromMilliseconds(ACCEPT_RETRY_MS));
            continue;
        }
        if (channel.size($slots) >= $cap) {
            dropConn($conn);
            continue;
        }
        channel.send($slots, true);
        spawn {
            defer channel.recv($slots);
            handleConn(
                $dir,
                Conn{
                    handle: $conn,
                    timeoutMs: SERVER_IDLE_MS,
                    security: transport.Security.None,
                    allowInsecureAuth: false
                });
        };
    }
}

func handleConn(dir as Directory, conn as Conn) {
    # defer guarantees the socket closes on every exit path - including a throw
    # unwinding out of a handler - so a faulting request cannot leak the conn.
    defer net.close($conn.handle);
    def open as bool init true;
    while ($open) {
        def req as asn1.Value;
        def gotMsg as bool init false;
        try {
            $req = readRequest($conn);
            $gotMsg = true;
        } catch (e) {
            $open = false;
        }
        if ($gotMsg) {
            # A faulting handler (malformed request, decode-bomb trip, ...) is
            # caught here: log it and close this connection, rather than
            # unwinding out of the spawn silently and leaking the socket.
            try {
                $open = dispatch($dir, $conn, $req);
            } catch (e) {
                io.eprintf("ldap: dropping connection after request error: %s\n", $e.message);
                $open = false;
            }
        }
    }
}

# dispatch handles one decoded request and returns whether to keep the
# connection open (false ends the session: unbind, an unknown op, or an error).
func dispatch(dir as Directory, conn as Conn, req as asn1.Value) {
    def id as int init asn1.asInt($req, "/0");
    def op as asn1.Value init asn1.get($req, "/1");
    def tag as int init asn1.tagNumber($op);
    if (hasCriticalControl($req) and $tag != APP_UNBIND and $tag != APP_ABANDON) {
        # RFC 4511 4.1.11: the server knows no control, and one the client marks
        # critical must not be ignored.
        def answer as int init $tag + 1;
        if ($tag == APP_SEARCH_REQ) {
            $answer = APP_SEARCH_DONE;
        }
        writeAll(
            $conn,
            encodeResultResponse(
                $id,
                $answer,
                R_UNAVAILABLE_CRITICAL_EXTENSION,
                "no control is supported"));
        return true;
    }
    if ($tag == APP_BIND_REQ) {
        writeAll($conn, respondBind($dir, $op, $id));
        return true;
    }
    if ($tag == APP_SEARCH_REQ) {
        respondSearch($dir, $op, $id, $conn);
        return true;
    }
    if ($tag == APP_EXT_REQ) {
        writeAll($conn, encodeExtResponse($id, R_PROTOCOL_ERROR));
        return true;
    }
    # The directory is read-only over the wire: modify (6), add (8), delete (10),
    # modifyDN (12) and compare (14) get their response (the next application
    # tag) with unwillingToPerform, and the session goes on.
    if ($tag == 6 or $tag == 8 or $tag == 10 or $tag == 12 or $tag == 14) {
        writeAll(
            $conn,
            encodeResultResponse(
                $id,
                $tag + 1,
                R_UNWILLING_TO_PERFORM,
                "the directory is read-only"));
        return true;
    }
    # An abandon request (16) has no response; nothing runs long enough to abandon.
    if ($tag == APP_ABANDON) {
        return true;
    }
    return false;
}

# hasCriticalControl reports whether a request carries a control marked
# critical: SEQUENCE \{ oid, criticality DEFAULT FALSE, value OPTIONAL \}.
func hasCriticalControl(req as asn1.Value) {
    for (def i in 2..math.max(asn1.length($req), 2)) {
        def controls as asn1.Value init asn1.get($req, "/{$i}");
        if (asn1.tagClass($controls) != "context" or asn1.tagNumber($controls) != 0) {
            continue;
        }
        for (def k in 0..asn1.length($controls)) {
            def control as asn1.Value init asn1.get($controls, "/{$k}");
            if (asn1.length($control) < 2) {
                continue;
            }
            def second as asn1.Value init asn1.get($control, "/1");
            # Universal tag 1 is BOOLEAN; a value without a criticality is an
            # OCTET STRING there.
            if (asn1.tagNumber($second) == 1 and asn1.asBool($second)) {
                return true;
            }
        }
    }
    return false;
}

func respondBind(dir as Directory, op as asn1.Value, id as int) {
    def dn as string init asn1.asString($op, "/1");
    def auth as asn1.Value init asn1.get($op, "/2");
    if (asn1.tagNumber($auth) != 0) {
        return encodeBindResponse(
            $id,
            R_AUTH_METHOD_NOT_SUPPORTED,
            "",
            "only simple bind is supported");
    }
    def supplied as string init primStr($auth);
    if ($dn == "" and $supplied == "") {
        return encodeBindResponse($id, SUCCESS, "", "");
    }
    # A DN without a password is checked against another entry's, and fails: an
    # answer that skips the hash comes sooner and tells which DNs exist.
    def stored as string init "";
    def decoy as string init "";
    def found as bool init false;
    def target as list of string init rdnsOf($dn);
    def snap as Snapshot init snapshot($dir);
    for (def i in 0..len($snap.entries)) {
        if ($decoy == "") {
            $decoy = firstValue($snap.entries[$i], "userPassword");
        }
        if (not $found and $snap.rdns[$i] == $target) {
            $stored = firstValue($snap.entries[$i], "userPassword");
            $found = true;
        }
    }
    if ($stored == "") {
        verifyPassword($decoy, $supplied);
    } elseif (verifyPassword($stored, $supplied)) {
        return encodeBindResponse($id, SUCCESS, $dn, "");
    }
    return encodeBindResponse($id, INVALID_CREDENTIALS, "", "invalid credentials");
}

func respondSearch(dir as Directory, op as asn1.Value, id as int, conn as Conn) {
    def base as list of string init rdnsOf(asn1.asString($op, "/0"));
    def scope as int init asn1.asInt($op, "/1");
    def filter as asn1.Value init asn1.get($op, "/6");
    def reqAttrs as list of string init decodeAttrList($op);
    if (filterItems($filter, MAX_FILTER_ITEMS) > MAX_FILTER_ITEMS or
        len($reqAttrs) > MAX_REQUESTED_ATTRIBUTES) {
        writeAll(
            $conn,
            encodeResultResponse(
                $id,
                APP_SEARCH_DONE,
                R_ADMIN_LIMIT_EXCEEDED,
                "too many filter items or requested attributes"));
        return;
    }
    def sizeLimit as int init asn1.asInt($op, "/3"); # 0 = none
    def timeLimit as int init asn1.asInt($op, "/4") * 1000; # 0 = none
    def started as time.Time init time.now();
    def progress as time.Time init $started;
    def sent as int init 0;
    def snap as Snapshot init snapshot($dir);
    for (def i in 0..len($snap.entries)) {
        def hit as bool init inScope($snap.rdns[$i], $base, $scope) and
            evalFilter($filter, $snap.entries[$i]);
        def now as time.Time init time.now();
        if (msBetween($progress, $now) > SEARCH_BUDGET_MS or
            ($timeLimit > 0 and msBetween($started, $now) >= $timeLimit)) {
            writeAll($conn, encodeSearchDone($id, R_TIME_LIMIT_EXCEEDED));
            return;
        }
        if (not $hit) {
            continue;
        }
        if ($sizeLimit > 0 and $sent == $sizeLimit) {
            writeAll($conn, encodeSearchDone($id, R_SIZE_LIMIT_EXCEEDED));
            return;
        }
        writeAll($conn, encodeSearchEntry($id, $snap.entries[$i], $reqAttrs));
        $sent = $sent + 1;
        $progress = time.now();
    }
    writeAll($conn, encodeSearchDone($id, SUCCESS));
}

func msBetween(from as time.Time, end as time.Time) as int {
    return time.milliseconds(time.sub($end, $from));
}

# filterItems counts the items of a filter, a part of a substring item as one
# too. It stops soon after `most`.
func filterItems(f as asn1.Value, most as int) as int {
    def num as int init asn1.tagNumber($f);
    if (asn1.tagClass($f) != "context") {
        return 1;
    }
    if ($num == 4) {
        return 1 + asn1.length(asn1.get($f, "/1"));
    }
    if ($num > 2) {
        return 1;
    }
    def n as int init 1;
    for (def i in 0..asn1.length($f)) {
        if ($n > $most) {
            break;
        }
        $n = $n + filterItems(asn1.get($f, "/{$i}"), $most - $n);
    }
    return $n;
}

func decodeAttrList(op as asn1.Value) {
    def node as asn1.Value init asn1.get($op, "/7");
    def n as int init asn1.length($node);
    def out as list of string;
    def i as int init 0;
    while ($i < $n) {
        $out[] = asn1.asString($node, "/{$i}");
        $i = $i + 1;
    }
    return $out;
}

func findEntry(dir as Directory, dn as string) as Entry {
    def snap as Snapshot init snapshot($dir);
    def at as int init indexOf($snap, $dn);
    if ($at < 0) {
        def empty as Entry;
        return $empty;
    }
    return $snap.entries[$at];
}

# inScope tells whether a DN is in a search's scope, both as rdnsOf gives them.
func inScope(d as list of string, b as list of string, scope as int) as bool {
    def above as int init len($d) - len($b);
    if ($above < 0 or $d[$above..] != $b) {
        return false;
    }
    if ($scope == SCOPE_BASE) {
        return $above == 0;
    }
    if ($scope == SCOPE_ONE) {
        return $above == 1 and len($b) > 0;
    }
    return $scope == SCOPE_SUB;
}

# --- server: filter evaluation ---

# Filter results are three-valued (RFC 4511 4.5.1.7): TRUE, FALSE or UNDEFINED.
# An entry is returned only for TRUE.
def const F_FALSE as int init 0;
def const F_TRUE as int init 1;
def const F_UNDEFINED as int init 2;

# evalFilter reports whether an entry matches a search filter (evaluates TRUE).
func evalFilter(f as asn1.Value, e as Entry) {
    return evalTri($f, $e) == F_TRUE;
}

# secretAttr tells whether an attribute description names userPassword (by
# name or OID, with or without options). A filter item on it is UNDEFINED, as
# if the attribute could not be compared: matching against the stored value
# would let any client recover it (or its hash) one substring probe at a time.
func secretAttr(name as string) {
    def base as string init strings.lower($name);
    def semi as int init strings.indexOf($base, ";");
    if ($semi >= 0) {
        $base = $base[..$semi];
    }
    return $base == "userpassword" or $base == "2.5.4.35";
}

func truth(b as bool) {
    if ($b) {
        return F_TRUE;
    }
    return F_FALSE;
}

func evalTri(f as asn1.Value, e as Entry) {
    if (asn1.tagClass($f) != "context") {
        return F_UNDEFINED;
    }
    def num as int init asn1.tagNumber($f);
    if ($num == 0 or $num == 1) {
        # and: FALSE wins, else UNDEFINED, else TRUE; or: TRUE wins, else
        # UNDEFINED, else FALSE.
        def decisive as int init F_FALSE;
        def fallback as int init F_TRUE;
        if ($num == 1) {
            $decisive = F_TRUE;
            $fallback = F_FALSE;
        }
        def out as int init $fallback;
        def n as int init asn1.length($f);
        def i as int init 0;
        while ($i < $n) {
            def r as int init evalTri(asn1.get($f, "/{$i}"), $e);
            if ($r == $decisive) {
                return $decisive;
            }
            if ($r == F_UNDEFINED) {
                $out = F_UNDEFINED;
            }
            $i = $i + 1;
        }
        return $out;
    }
    if ($num == 2) {
        def r as int init evalTri(asn1.get($f, "/0"), $e);
        if ($r == F_UNDEFINED) {
            return F_UNDEFINED;
        }
        return truth($r == F_FALSE);
    }
    if ($num == 7) {
        if (secretAttr(primStr($f))) {
            return F_UNDEFINED;
        }
        return truth(len(values($e, primStr($f))) > 0);
    }
    if ($num < 3 or $num > 8) {
        # extensibleMatch (9) and anything unknown cannot be evaluated.
        return F_UNDEFINED;
    }
    if (secretAttr(asn1.asString($f, "/0"))) {
        return F_UNDEFINED;
    }
    if ($num == 3 or $num == 8) {
        return truth(matchEquality($f, $e));
    }
    if ($num == 4) {
        return truth(matchSubstrings($f, $e));
    }
    return truth(matchOrder($f, $e, $num == 5));
}

func matchEquality(f as asn1.Value, e as Entry) {
    def name as string init asn1.asString($f, "/0");
    def val as string init strings.lower(asn1.asString($f, "/1"));
    for (def v in values($e, $name)) {
        if (strings.lower($v) == $val) {
            return true;
        }
    }
    return false;
}

func matchOrder(f as asn1.Value, e as Entry, greater as bool) {
    def name as string init asn1.asString($f, "/0");
    def val as string init strings.lower(asn1.asString($f, "/1"));
    for (def v in values($e, $name)) {
        def cmp as int init compareStr(strings.lower($v), $val);
        if ($greater and $cmp >= 0) {
            return true;
        }
        if (not $greater and $cmp <= 0) {
            return true;
        }
    }
    return false;
}

func matchSubstrings(f as asn1.Value, e as Entry) {
    def name as string init asn1.asString($f, "/0");
    def comps as asn1.Value init asn1.get($f, "/1");
    def cn as int init asn1.length($comps);
    def initial as string init "";
    def final as string init "";
    def anyParts as list of string;
    def i as int init 0;
    while ($i < $cn) {
        def c as asn1.Value init asn1.get($comps, "/{$i}");
        def t as int init asn1.tagNumber($c);
        if ($t == 0) {
            $initial = primStr($c);
        } elseif ($t == 1) {
            $anyParts[] = primStr($c);
        } elseif ($t == 2) {
            $final = primStr($c);
        }
        $i = $i + 1;
    }
    def linitial as string init strings.lower($initial);
    def lfinal as string init strings.lower($final);
    for (def v in values($e, $name)) {
        if (substrMatch(strings.lower($v), $linitial, $anyParts, $lfinal)) {
            return true;
        }
    }
    return false;
}

func substrMatch(v as string, initial as string, anyParts as list of string, final as string) {
    def rest as string init $v;
    if ($initial != "") {
        if (not strings.startsWith($rest, $initial)) {
            return false;
        }
        $rest = $rest[len($initial)..];
    }
    if ($final != "") {
        if (not strings.endsWith($rest, $final)) {
            return false;
        }
        $rest = $rest[..len($rest) - len($final)];
    }
    for (def a in $anyParts) {
        def al as string init strings.lower($a);
        def idx as int init strings.indexOf($rest, $al);
        if ($idx < 0) {
            return false;
        }
        $rest = $rest[$idx + len($al)..];
    }
    return true;
}

# --- server: response encoders ---

func encodeBindResponse(id as int, code as int, matchedDn as string, msg as string) {
    return encodeMessage(
        $id,
        asn1.retag(
            "application",
            APP_BIND_RESP,
            asn1.sequence([asn1.enumerated($code), oct($matchedDn), oct($msg)])),
        []);
}

func encodeSearchEntry(id as int, e as Entry, reqAttrs as list of string) {
    def attrElems as list of asn1.Value;
    for (def a in $e.attributes) {
        if (attrRequested($a.name, $reqAttrs)) {
            def valElems as list of asn1.Value;
            for (def v in $a.values) {
                $valElems[] = oct($v);
            }
            $attrElems[] = asn1.sequence([oct($a.name), asn1.set($valElems)]);
        }
    }
    return encodeMessage(
        $id,
        asn1.retag(
            "application",
            APP_SEARCH_ENTRY,
            asn1.sequence([oct($e.dn), asn1.sequence($attrElems)])),
        []);
}

func attrRequested(name as string, reqAttrs as list of string) {
    def lname as string init strings.lower($name);
    def isPw as bool init secretAttr($name);
    if (len($reqAttrs) == 0) {
        return not $isPw;
    }
    for (def r in $reqAttrs) {
        def rl as string init strings.lower($r);
        if ($rl == "*" and not $isPw) {
            return true;
        }
        if ($rl == $lname and not $isPw) {
            return true;
        }
    }
    return false;
}

func encodeSearchDone(id as int, code as int) {
    return encodeMessage(
        $id,
        asn1.retag(
            "application",
            APP_SEARCH_DONE,
            asn1.sequence([asn1.enumerated($code), oct(""), oct("")])),
        []);
}

# encodeResultResponse encodes a bare LDAPResult under application tag `tag`.
func encodeResultResponse(id as int, tag as int, code as int, msg as string) {
    return encodeMessage(
        $id,
        asn1.retag(
            "application",
            $tag,
            asn1.sequence([asn1.enumerated($code), oct(""), oct($msg)])),
        []);
}

func encodeExtResponse(id as int, code as int) {
    return encodeMessage(
        $id,
        asn1.retag(
            "application",
            APP_EXT_RESP,
            asn1.sequence([asn1.enumerated($code), oct(""), oct("")])),
        []);
}
