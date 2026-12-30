# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
# pragma-jennifer-capability: net

/**
 * An SNMP v1 / v2c client and agent (RFC 1157 / RFC 3416), over UDP with
 * community-string authentication. The client queries an agent with GET /
 * GETNEXT / SET / walk; the agent (server) answers those for a MIB you supply -
 * a hardware simulator, or a way to expose an app's metrics over SNMP. The wire
 * messages are ASN.1 BER, built and parsed with the `asn1` library; the
 * transport is `net` UDP. No SNMPv3 / USM (that is the security model a later
 * tier would add).
 *
 * A failure throws an `snmp.SnmpError` (kind `"snmp"`); an agent that
 * answers with an error carries its `errorStatus` (2 noSuchName, 6 noAccess,
 * ...), its name and the `errorIndex` of the varbind at fault. An agent that
 * does not answer within the timeout on any attempt is the generic kind
 * `"timeout"` (an `Error`). A socket failure (an unresolvable address, a bind
 * failure) is a `net.NetError` (kind `"net"`).
 *
 * @module snmp
 * @note v1 / v2c only, no v3 or traps.
 * @example
 * import "snmp.j" as snmp;
 * use io;
 * def c as snmp.Client init snmp.client("127.0.0.1", "public");
 * def vbs as list of snmp.Varbind init snmp.get($c, ["1.3.6.1.2.1.1.1.0"]);
 * io.printf("%s = %s\n", $vbs[0].oid, $vbs[0].value);
 */
use asn1;
use net;
use channel;
use convert;
use encoding;
use strings;
use lists;
use math;
use crypto;
use hash;
use regex;
use binary;

# --- constants ---

/** SNMP version 1. */
export def const VERSION1 as int init 0;
/** SNMP version 2c. */
export def const VERSION2C as int init 1;

def const DEFAULT_PORT as int init 161;
def const DEFAULT_TIMEOUT as int init 2000;
def const DEFAULT_ATTEMPTS as int init 2;

# PDU tags (context class, IMPLICIT).
def const PDU_GET as int init 0;
def const PDU_GETNEXT as int init 1;
def const PDU_RESPONSE as int init 2;
def const PDU_SET as int init 3;

# The default cap on the rows one walk returns (Options.maxWalkRows).
def const MAX_WALK as int init 400000;

# The default cap on the bytes of OIDs and values one walk returns
# (Options.maxWalkBytes).
def const MAX_WALK_BYTES as int init 67108864;

# How often the agent wakes from a blocked receive to check its shutdown channel.
def const SHUTDOWN_POLL_MS as int init 250;

# --- structs ---

/**
 * A configured SNMP agent endpoint.
 * @field address {string} the agent as "host:port"
 * @field community {string} the community string (the v1 / v2c credential)
 * @field version {int} the protocol version (snmp.VERSION1 or snmp.VERSION2C)
 * @field timeoutMs {int} the per-attempt receive timeout, in milliseconds (0 = the 2000 default;
 *   `math.MAX_INT` = none; negative throws "snmp")
 * @field retries {int} the number of extra attempts after the first (negative throws "snmp")
 * @field maxWalkRows {int} the most rows a walk returns before it throws "limit" (0 or less:
 *   the 400000 default)
 * @field maxWalkBytes {int} the most bytes of OIDs and rendered values a walk returns before it
 *   throws "limit" (0 = the 64 MiB default; `math.MAX_INT` = unlimited; negative throws "snmp")
 */
export def struct Client {
    address as string,
    community as string,
    version as int,
    timeoutMs as int,
    retries as int,
    maxWalkRows as int,
    maxWalkBytes as int init 0
};

/**
 * Settings for `client`. `Options{}` is what it uses without them.
 * @field port {int} the agent's UDP port, 1 to 65535 (default 161)
 * @field version1 {bool} speak SNMP v1 (false: v2c, the default)
 * @field timeoutMs {int} the per-attempt receive timeout in milliseconds (0 = the 2000 default;
 *   `math.MAX_INT` = none)
 * @field attempts {int} how often a request is sent before it times out, the first included (0 =
 *   the default 2: one retry; 1 = no retry)
 * @field maxWalkRows {int} the most rows `walk` returns (0 = the 400000 default; `math.MAX_INT` =
 *   unlimited); one more throws "limit"
 * @field maxWalkBytes {int} the most bytes of OIDs and rendered values `walk` returns (0 = the
 *   64 MiB default; `math.MAX_INT` = unlimited); more throws "limit"
 * @example
 * import "snmp.j" as snmp;
 * def c as snmp.Client init snmp.client("192.0.2.10", "public",
 *     snmp.Options{port: 1161, version1: true, timeoutMs: 500, attempts: 3, maxWalkRows: 1000});
 */
export def struct Options {
    port as int init DEFAULT_PORT,
    version1 as bool,
    timeoutMs as int,
    attempts as int,
    maxWalkRows as int,
    maxWalkBytes as int init 0
};

/**
 * One variable binding: an OID and its value. On a returned binding, `type` is
 * the SNMP value type ("integer", "octetString", "oid", "null", "counter32",
 * "gauge32", "timeTicks", "ipAddress", "counter64", "opaque", or the exception
 * "noSuchObject" / "noSuchInstance" / "endOfMibView"); `value` is a string
 * rendering, and `number` holds the integer for a numeric type (0 otherwise).
 * @field oid {string} the object identifier, dotted
 * @field type {string} the value's SNMP type name
 * @field value {string} the value rendered as a string
 * @field number {int} the integer value for a numeric type (0 otherwise)
 */
export def struct Varbind {
    oid as string,
    type as string,
    value as string,
    number as int
};

/**
 * An SNMP agent (server): a community, a protocol version, and a MIB - the set
 * of bindings it answers for. Build one with snmp.agent and serve it with
 * snmp.serve.
 * @field community {string} the community string it accepts (others are dropped)
 * @field version {int} snmp.VERSION1 or snmp.VERSION2C
 * @field bindings {list of Varbind} the MIB, one binding per OID it serves
 */
export def struct Agent {
    community as string,
    version as int,
    bindings as list of Varbind
};

# The parsed decode of a message (request or response), module-private.
def struct Message {
    version as int,
    community as string,
    pduTag as int,
    requestId as int,
    errorStatus as int,
    errorIndex as int,
    varbinds as list of Varbind,
    values as list of asn1.Value # each binding's value as it was on the wire
};

# One binding as an agent stores and sends it: the value is its encoded element,
# because a Varbind's text form does not keep octets that are not printable.
def struct Item {
    oid as string,
    value as asn1.Value
};

# The agent's MIB, indexed once when serving starts: the bindings sorted by
# OID, each with its sort key (`oidKey`) at the same position, so GET and
# GETNEXT are a binary search instead of a scan that re-parses every OID.
def struct Mib {
    items as list of Item,
    keys as list of string
};

# One binding a SET replaces: its position in Mib.items and the new value.
def struct Update {
    index as int,
    value as asn1.Value
};

# The result of handling one request: the reply bytes (empty = drop, send
# nothing) and the bindings a successful SET replaces. The caller applies them
# in place, so a request never copies the MIB.
def struct ServeResult {
    reply as bytes,
    updates as list of Update
};

# --- errors (private) ---

/**
 * A failed SNMP operation. Every error of kind `"snmp"` is one, so its fields
 * are safe to read once the kind matches.
 * @field kind {string} always `"snmp"`
 * @field message {string} what went wrong, with the error-status name when the agent sent one
 * @field errorStatus {int} the agent's error-status (RFC 3416: 1 tooBig, 2 noSuchName, 3 badValue,
 *   4 readOnly, 5 genErr, 6 noAccess, ... 18 inconsistentName); 0 when the agent sent none
 * @field statusName {string} the error-status's name (`noSuchName`, ...), "" when none or unknown
 * @field errorIndex {int} the 1-based index of the varbind at fault; 0 when none
 * @example
 * import "snmp.j" as snmp;
 * use io;
 * def c as snmp.Client init snmp.client("127.0.0.1", "public");
 * try {
 *     def vs as list of snmp.Varbind init snmp.get($c, ["1.3.6.1.2.1.1.5.0"]);
 * } catch (e) {
 *     if ($e.kind == "snmp" and $e.statusName == "noAccess") {
 *         io.printf("the community may not read that\n");
 *     } else {
 *         throw $e;
 *     }
 * }
 */
export def struct SnmpError {
    kind as string,
    message as string,
    errorStatus as int,
    statusName as string,
    errorIndex as int
};

# STATUS_NAMES names the RFC 3416 error-status values 0 to 18.
def const STATUS_NAMES as list of string init [
    "noError",
    "tooBig",
    "noSuchName",
    "badValue",
    "readOnly",
    "genErr",
    "noAccess",
    "wrongType",
    "wrongLength",
    "wrongEncoding",
    "wrongValue",
    "noCreation",
    "inconsistentValue",
    "resourceUnavailable",
    "commitFailed",
    "undoFailed",
    "authorizationError",
    "notWritable",
    "inconsistentName"
];

func fail(msg as string) {
    throw SnmpError{kind: "snmp", message: $msg, errorStatus: 0, statusName: "", errorIndex: 0};
}

# agentError is the SnmpError of a response whose error-status is not 0.
func agentError(status as int, index as int) {
    def name as string init "";
    if ($status > 0 and $status < len(STATUS_NAMES)) {
        $name = STATUS_NAMES[$status];
    }
    def shown as string init "{$status}";
    if ($name != "") {
        $shown = "{$status} ({$name})";
    }
    return SnmpError{
        kind: "snmp",
        message: "agent returned error-status {$shown} at index {$index}",
        errorStatus: $status,
        statusName: $name,
        errorIndex: $index
    };
}

# --- clients + varbind builders (exported) ---

# optionFail throws the error for an Options field out of range.
func optionFail(field as string, value as int, meaning as string) {
    fail("snmp.client: Options.{$field} must be {$meaning}, got {$value}");
}

# agentAddress joins host and port into the address net.sendTo takes, with an
# IPv6 literal ("::1", or "[::1]" already bracketed) bracketed so its colons
# are not read as the port. A host carrying a port ("h:161", "[::1]:161") is
# refused: the port goes in Options.port.
func agentAddress(host as string, port as int) as string {
    if ($port < 1 or $port > 65535) {
        optionFail("port", $port, "1-65535");
    }
    def colons as int init len(strings.split($host, ":")) - 1;
    def bracketed as bool init strings.startsWith($host, "[") and strings.endsWith($host, "]");
    def inner as string init $host;
    if ($bracketed) {
        $inner = $host[1..len($host) - 1];
    }
    if ($inner == "" or strings.contains($inner, "[") or strings.contains($inner, "]") or
        ($bracketed and $colons < 2) or $colons == 1) {
        fail("snmp.client: host \"" + $host + "\" is not a host name or IP address" +
            " (a port goes in Options.port)");
    }
    if ($colons >= 2) {
        return "[" + $inner + "]:{$port}";
    }
    return $host + ":{$port}";
}

/**
 * Construct a client for an agent: by default UDP port 161, SNMP v2c, a 2s
 * timeout and one retry; `Options` sets the port, version, timing and walk
 * cap.
 * @param host {string} the agent host name or IP address, without a port (an
 *   IPv6 literal bare or in brackets; e.g. "192.0.2.10", "::1")
 * @param community {string} the community string
 * @param o? {Options} the port, version, timing and walk cap; left out, the defaults
 * @return {Client} the configured client
 * @throws {SnmpError} kind "snmp" for a negative field, a `port` outside 1 to
 *   65535 or a host that carries a port
 */
export func client(host as string, community as string, o? as Options) as Client {
    def address as string init agentAddress($host, $o.port);
    if ($o.timeoutMs < 0) {
        optionFail("timeoutMs", $o.timeoutMs, ">= 0 (0 = the 2000 default, math.MAX_INT = none)");
    }
    if ($o.attempts < 0) {
        optionFail("attempts", $o.attempts, ">= 0 (0 = the default 2)");
    }
    if ($o.maxWalkRows < 0) {
        optionFail(
            "maxWalkRows",
            $o.maxWalkRows,
            ">= 0 (0 = the 400000 default, math.MAX_INT = unlimited)");
    }
    walkBytes($o.maxWalkBytes);
    def c as Client;
    $c.address = $address;
    $c.community = $community;
    $c.version = VERSION2C;
    if ($o.version1) {
        $c.version = VERSION1;
    }
    $c.timeoutMs = $o.timeoutMs;
    if ($o.timeoutMs == 0) {
        $c.timeoutMs = DEFAULT_TIMEOUT;
    }
    def attempts as int init $o.attempts;
    if ($attempts == 0) {
        $attempts = DEFAULT_ATTEMPTS;
    }
    $c.retries = $attempts - 1;
    $c.maxWalkRows = $o.maxWalkRows;
    if ($o.maxWalkRows == 0) {
        $c.maxWalkRows = MAX_WALK;
    }
    $c.maxWalkBytes = $o.maxWalkBytes;
    return $c;
}

# walkBytes reads a maxWalkBytes: 0 is the default, a negative value throws.
func walkBytes(n as int) as int {
    if ($n < 0) {
        optionFail("maxWalkBytes", $n, ">= 0 (0 = the 64 MiB default, math.MAX_INT = unlimited)");
    }
    if ($n == 0) {
        return MAX_WALK_BYTES;
    }
    return $n;
}

/**
 * Build an integer-valued binding for snmp.set.
 * @param oid {string} the object identifier, dotted
 * @param n {int} the integer value
 * @return {Varbind} the binding
 */
export func intVar(oid as string, n as int) as Varbind {
    return Varbind{oid: $oid, type: "integer", value: convert.toString($n), number: $n};
}

/**
 * Build an octet-string-valued binding for snmp.set.
 * @param oid {string} the object identifier, dotted
 * @param s {string} the string value
 * @return {Varbind} the binding
 */
export func stringVar(oid as string, s as string) as Varbind {
    return Varbind{oid: $oid, type: "octetString", value: $s, number: 0};
}

/**
 * Build an OID-valued binding for snmp.set.
 * @param oid {string} the object identifier, dotted
 * @param target {string} the OID value, dotted
 * @return {Varbind} the binding
 */
export func oidVar(oid as string, target as string) as Varbind {
    return Varbind{oid: $oid, type: "oid", value: $target, number: 0};
}

/**
 * Build a binding of any SNMP type (for a SET, or a MIB entry served by an
 * agent). `type` is a value type name (see Varbind); `number` is used for the
 * numeric types, `value` for the string / oid / ipAddress types.
 * @param oid {string} the object identifier, dotted
 * @param type {string} the SNMP value type name
 * @param value {string} the string / oid / ipAddress rendering
 * @param number {int} the integer for a numeric type
 * @return {Varbind} the binding
 * @throws {SnmpError} kind "snmp" for an unsigned type's number out of range
 *   (counter32 / gauge32 / timeTicks 0..2^32-1, counter64 >= 0)
 */
export func varbind(oid as string, type as string, value as string, number as int) as Varbind {
    checkUnsigned($oid, $type, $number);
    return Varbind{oid: $oid, type: $type, value: $value, number: $number};
}

# --- requests (exported) ---

/**
 * GET the values of one or more OIDs.
 * @param c {Client} the agent client
 * @param oids {list of string} the OIDs to fetch
 * @return {list of Varbind} the returned bindings
 * @throws {SnmpError} kind "snmp" if the agent reports an error; an `Error` of kind "timeout" if it
 *   does not answer
 */
export func get(c as Client, oids as list of string) as list of Varbind {
    return request($c, PDU_GET, oidsToVarbinds($oids));
}

/**
 * GETNEXT: fetch the binding lexically following each OID (the walk primitive).
 * @param c {Client} the agent client
 * @param oids {list of string} the starting OIDs
 * @return {list of Varbind} the returned bindings
 * @throws {SnmpError} kind "snmp" if the agent reports an error; an `Error` of kind "timeout" if it
 *   does not answer
 */
export func getNext(c as Client, oids as list of string) as list of Varbind {
    return request($c, PDU_GETNEXT, oidsToVarbinds($oids));
}

/**
 * SET one or more bindings (build them with intVar / stringVar / oidVar).
 * @param c {Client} the agent client
 * @param varbinds {list of Varbind} the bindings to write
 * @return {list of Varbind} the agent's echoed bindings
 * @throws {SnmpError} kind "snmp" if the agent reports an error; an `Error` of kind "timeout" if it
 *   does not answer
 */
export func set(c as Client, varbinds as list of Varbind) as list of Varbind {
    return request($c, PDU_SET, $varbinds);
}

/**
 * Walk a subtree: repeated GETNEXT from rootOid until the returned OID leaves
 * the subtree or the agent signals the end of its MIB (endOfMibView, or on
 * SNMPv1 a noSuchName error, RFC 1157's end-of-MIB answer).
 * @param c {Client} the agent client
 * @param rootOid {string} the subtree root OID, dotted
 * @return {list of Varbind} every binding under the subtree, in order
 * @throws {SnmpError} kind "snmp" if the agent reports an error or does not advance; an `Error` of
 *   kind "timeout" if it does not answer, of kind "limit" past `maxWalkRows` or `maxWalkBytes`
 */
export func walk(c as Client, rootOid as string) as list of Varbind {
    def results as list of Varbind;
    def current as string init $rootOid;
    # A Client literal written before maxWalkRows existed leaves it 0, which
    # client also reads as the default.
    def maxRows as int init $c.maxWalkRows;
    if ($maxRows <= 0) {
        $maxRows = MAX_WALK;
    }
    def maxBytes as int init walkBytes($c.maxWalkBytes);
    def size as int init 0;
    while (true) {
        def vbs as list of Varbind;
        def atEnd as bool init false;
        try {
            $vbs = getNext($c, [$current]);
        } catch (e) {
            # SNMPv1 has no endOfMibView: an agent answers a GETNEXT past its
            # last object with noSuchName (2) on the varbind (RFC 1157 4.1.3).
            if (not ($e.kind == "snmp" and $c.version == VERSION1 and isEndOfMib($e))) {
                throw $e;
            }
            $atEnd = true;
        }
        if ($atEnd) {
            break;
        }
        # getNext has checked the reply: one binding, strictly past $current
        # (an agent that does not advance would loop forever, and stopping
        # quietly would hand back a truncated walk as complete) unless it is
        # endOfMibView.
        def vb as Varbind init $vbs[0];
        if ($vb.type == "endOfMibView") {
            break;
        }
        if (not inSubtree($vb.oid, $rootOid)) {
            break;
        }
        if (len($results) >= $maxRows) {
            throw Error{
                kind: "limit",
                message: "snmp.walk: more than {$maxRows} rows under {$rootOid} " +
                    "(raise Options.maxWalkRows)"
            };
        }
        $size = $size + len(encoding.encode("utf-8", $vb.oid + $vb.value));
        if ($size > $maxBytes) {
            throw Error{
                kind: "limit",
                message: "snmp.walk: more than {$maxBytes} bytes under {$rootOid} " +
                    "(raise Options.maxWalkBytes)"
            };
        }
        $results[] = $vb;
        $current = $vb.oid;
    }
    return $results;
}

# isEndOfMib tells whether an SnmpError is a v1 agent's end of MIB: noSuchName
# on the walk's single varbind.
func isEndOfMib(e as SnmpError) {
    return $e.errorStatus == 2 and $e.errorIndex == 1;
}

# --- agent / server (exported) ---

/**
 * Build an agent (server) that answers GET / GETNEXT / SET for a MIB. Build the
 * bindings with `varbind` / `intVar` / `stringVar` / `oidVar`; each is one OID
 * the agent serves.
 * @param community {string} the community string the agent accepts
 * @param version {int} snmp.VERSION1 or snmp.VERSION2C
 * @param bindings {list of Varbind} the MIB
 * @return {Agent} the configured agent
 * @throws {SnmpError} kind "snmp" for an unknown version, a binding whose type or value cannot
 *   be sent (an unknown type name, a number out of its type's range, a malformed address), a
 *   malformed OID, or two bindings with the same OID
 */
export func agent(community as string, version as int, bindings as list of Varbind) as Agent {
    if ($version != VERSION1 and $version != VERSION2C) {
        fail("snmp.agent: version must be snmp.VERSION1 or snmp.VERSION2C, got {$version}");
    }
    indexMib($bindings);
    return Agent{community: $community, version: $version, bindings: $bindings};
}

/**
 * Bind `address` ("host:port", e.g. ":161") and serve requests forever. Blocks;
 * run it as the program's main loop, or in a `spawn`. A request with the wrong
 * community, or a malformed datagram, is dropped silently (as a real agent does).
 * To serve with a shutdown control, bind the socket yourself and use serveOn.
 * @param a {Agent} the agent to serve
 * @param address {string} the UDP bind address
 * @throws {net.NetError} kind "net" if the address cannot be bound
 * @throws {SnmpError} kind "snmp" for a binding `agent` refuses, or two
 *   bindings with the same OID
 */
export func serve(a as Agent, address as string) as null {
    def socket as net.UDPSocket init net.listenUDP($address);
    defer net.close($socket);
    def never as channel of bool init channel.make(1);
    serveOn($a, $socket, $never);
}

/**
 * Serve requests on an already-bound UDP socket until a shutdown is signalled.
 * Useful for embedding an agent beside a client in one program (bind first, then
 * `spawn` this, so there is no bind race). To stop it, `channel.send($stop,
 * true)` (a capacity >= 1 channel); the loop returns within SHUTDOWN_POLL_MS.
 * `task.wait` the spawned handle afterwards for a graceful join. The caller owns
 * the socket's lifetime; a request with the wrong community or a malformed
 * datagram is dropped silently.
 * @param a {Agent} the agent to serve
 * @param socket {net.UDPSocket} a bound UDP socket
 * @param stop {channel of bool} a value on this channel stops the loop
 * @throws {SnmpError} kind "snmp" for a binding `agent` refuses, or two
 *   bindings with the same OID
 */
export func serveOn(a as Agent, socket as net.UDPSocket, stop as channel of bool) as null {
    def mib as Mib init indexMib($a.bindings);
    while (true) {
        if (channel.size($stop) > 0) {
            return;
        }
        # Bound the wait so the loop periodically re-checks the shutdown channel;
        # a real datagram still returns immediately, so request latency is
        # unaffected.
        net.setReadDeadline($socket, SHUTDOWN_POLL_MS);
        def dg as net.Datagram;
        try {
            $dg = net.recvFrom($socket, 65535);
        } catch (e) {
            # A deadline timeout is expected (idle) - loop and re-check the
            # shutdown channel. Any other read error means the socket is gone;
            # stop serving.
            if ($e.kind != "timeout") {
                return;
            }
            continue;
        }
        def r as ServeResult;
        try {
            $r = handleRequest($mib, $a, $dg.data);
        } catch (e) { # lint-disable: L103
            # A malformed request is intentionally dropped, like a real agent -
            # keep serving the next datagram.
            continue;
        }
        # A SET's new values go into the MIB in place (outside the try, so the
        # MIB is not copied); a SET keeps every OID, so the index stays sorted.
        for (def u in $r.updates) {
            $mib.items[$u.index].value = $u.value;
        }
        if (len($r.reply) > 0) {
            try {
                net.sendTo($socket, $dg.peer, $r.reply);
            } catch (e) { # lint-disable: L103
                # A transient send error drops this reply; keep serving.
            }
        }
    }
}

# --- agent request handling (private) ---

func emptyReply() {
    def b as bytes;
    return $b;
}

# handleRequest decodes one request and produces the reply bytes plus the MIB
# after any SET. A wrong community or an unsupported PDU yields an empty reply.
func handleRequest(mib as Mib, a as Agent, data as bytes) {
    def req as Message init decodeMessage($data);
    if (not hash.equal(
        encoding.encode("utf-8", $req.community),
        encoding.encode("utf-8", $a.community))) {
        return dropRequest();
    }
    # Serve only versions up to the one configured: a v2c agent answers v1 and
    # v2c, a v1 agent answers only v1. A higher-version request is dropped (the
    # agent does not speak it), the response echoes the request's version.
    if ($req.version > $a.version) {
        return dropRequest();
    }
    match ($req.pduTag) {
        when PDU_GET { return respondGet($mib, $req); }
        when PDU_GETNEXT { return respondGetNext($mib, $req); }
        when PDU_SET { return respondSet($mib, $req); }
        else { return dropRequest(); }
    }
}

# dropRequest is the result for a request the agent does not answer.
func dropRequest() as ServeResult {
    return ServeResult{reply: emptyReply(), updates: []};
}

func respondGet(mib as Mib, req as Message) {
    def out as list of Item;
    def i as int init 0;
    while ($i < len($req.varbinds)) {
        def oid as string init $req.varbinds[$i].oid;
        def found as int init findEntry($mib, $oid);
        if ($found < 0) {
            if ($req.version == VERSION1) {
                return buildResult($req, NO_SUCH_NAME, $i + 1, echoed($req));
            }
            $out[] = Item{oid: $oid, value: asn1.retag("context", 0, asn1.null())}; # noSuchObject
        } else {
            $out[] = $mib.items[$found];
        }
        $i = $i + 1;
    }
    return buildResult($req, 0, 0, $out);
}

func respondGetNext(mib as Mib, req as Message) {
    def out as list of Item;
    def i as int init 0;
    while ($i < len($req.varbinds)) {
        def oid as string init $req.varbinds[$i].oid;
        def nxt as int init nextEntry($mib, $oid);
        if ($nxt < 0) {
            if ($req.version == VERSION1) {
                return buildResult($req, NO_SUCH_NAME, $i + 1, echoed($req));
            }
            $out[] = Item{oid: $oid, value: asn1.retag("context", 2, asn1.null())}; # endOfMibView
        } else {
            $out[] = $mib.items[$nxt];
        }
        $i = $i + 1;
    }
    return buildResult($req, 0, 0, $out);
}

# The error-status values a SET answers with (RFC 3416 4.2.5); v1 has the first
# two only.
def const NO_SUCH_NAME as int init 2;
def const BAD_VALUE as int init 3;
def const WRONG_TYPE as int init 7;
def const NO_CREATION as int init 11;

# SETTABLE is the value types a SET may carry.
def const SETTABLE as list of string init [
    "integer",
    "octetString",
    "oid",
    "null",
    "ipAddress",
    "counter32",
    "gauge32",
    "timeTicks",
    "counter64",
    "opaque"
];

func respondSet(mib as Mib, req as Message) {
    def updates as list of Update;
    def i as int init 0;
    while ($i < len($req.varbinds)) {
        def rvb as Varbind init $req.varbinds[$i];
        def found as int init findEntry($mib, $rvb.oid);
        # An error leaves the MIB unchanged.
        if ($found < 0) {
            def status as int init NO_CREATION;
            if ($req.version == VERSION1) {
                $status = NO_SUCH_NAME;
            }
            return buildResult($req, $status, $i + 1, echoed($req));
        }
        if (not lists.contains(SETTABLE, $rvb.type)) {
            def status as int init WRONG_TYPE;
            if ($req.version == VERSION1) {
                $status = BAD_VALUE;
            }
            return buildResult($req, $status, $i + 1, echoed($req));
        }
        $updates[] = Update{index: $found, value: $req.values[$i]};
        $i = $i + 1;
    }
    def r as ServeResult init buildResult($req, 0, 0, echoed($req));
    $r.updates = $updates;
    return $r;
}

# echoed is a request's own bindings, for a reply that repeats them.
func echoed(req as Message) as list of Item {
    def out as list of Item;
    for (def i in 0..len($req.varbinds)) {
        $out[] = Item{oid: $req.varbinds[$i].oid, value: $req.values[$i]};
    }
    return $out;
}

# buildResult encodes a Response PDU echoing the request-id; it changes no
# binding (respondSet adds its updates).
func buildResult(req as Message, errStatus as int, errIndex as int, out as list of Item) {
    def reply as bytes init encodeItems(
        $req.version,
        $req.community,
        PDU_RESPONSE,
        $req.requestId,
        $errStatus,
        $errIndex,
        $out);
    return ServeResult{reply: $reply, updates: []};
}

# KEY_WIDTH is the digits an OID component is padded to in its sort key: an
# int64 has at most 19.
def const KEY_WIDTH as int init 20;
def const KEY_ZEROS as string init "00000000000000000000";

# oidKey is an OID's sort key: each component as KEY_WIDTH zero-padded digits,
# joined by "." (which sorts before every digit), so string order is numeric
# OID order and a prefix sorts first. A malformed OID throws "snmp".
func oidKey(oid as string) as string {
    def out as list of string;
    for (def p in strings.split($oid, ".")) {
        def n as int init -1;
        try {
            $n = convert.toInt($p);
        } catch (e) { # lint-disable: L103
            # left -1: refused below
        }
        if ($n < 0) {
            fail("snmp: malformed OID '" + $oid + "'");
        }
        def digits as string init convert.toString($n);
        $out[] = KEY_ZEROS[..KEY_WIDTH - len($digits)] + $digits;
    }
    return strings.join($out, ".");
}

# indexMib sorts the bindings by OID once and keeps each one's sort key, so the
# agent answers GET and GETNEXT by binary search. Two bindings with the same OID
# are refused: a GET could not tell which one to answer. So is a binding that
# cannot be encoded: its reply could never be sent.
func indexMib(bindings as list of Varbind) as Mib {
    # Sort "key index" strings: " " sorts before ".", so a key still orders
    # before any key it prefixes.
    def tagged as list of string;
    def i as int init 0;
    while ($i < len($bindings)) {
        def n as string init convert.toString($i);
        $tagged[] = oidKey($bindings[$i].oid) + " " + KEY_ZEROS[..KEY_WIDTH - len($n)] + $n;
        $i = $i + 1;
    }
    def m as Mib init Mib{items: [], keys: []};
    for (def t in lists.sort($tagged)) {
        def key as string init $t[..len($t) - KEY_WIDTH - 1];
        def at as int init convert.toInt($t[len($t) - KEY_WIDTH..]);
        if (len($m.keys) > 0 and $m.keys[len($m.keys) - 1] == $key) {
            fail("snmp: two bindings for OID " + $bindings[$at].oid);
        }
        $m.keys[] = $key;
        $m.items[] = encodeItem($bindings[$at]);
    }
    return $m;
}

# encodeItem encodes one binding of the MIB; one that does not encode throws
# "snmp".
func encodeItem(vb as Varbind) as Item {
    try {
        def item as Item init Item{oid: $vb.oid, value: encodeValue($vb)};
        asn1.encode(asn1.sequence([asn1.oid($item.oid), $item.value]));
        return $item;
    } catch (e) {
        if (lists.contains(PASSED_ON, $e.kind)) {
            throw $e;
        }
        fail("snmp: cannot encode the binding for " + $vb.oid + ": " + $e.message);
    }
}

# lowerBound is the first position whose key is >= key (strictly greater when
# after is true), or len(keys) when there is none.
func lowerBound(keys as list of string, key as string, after as bool) as int {
    def lo as int init 0;
    def hi as int init len($keys);
    while ($lo < $hi) {
        def mid as int init ($lo + $hi) // 2;
        if ($keys[$mid] < $key or ($after and $keys[$mid] == $key)) {
            $lo = $mid + 1;
        } else {
            $hi = $mid;
        }
    }
    return $lo;
}

# findEntry returns the index of the exact-OID binding, or -1. A malformed OID
# in a request matches nothing.
func findEntry(mib as Mib, oid as string) as int {
    def key as string;
    try {
        $key = oidKey($oid);
    } catch (e) {
        return -1;
    }
    def at as int init lowerBound($mib.keys, $key, false);
    if ($at < len($mib.keys) and $mib.keys[$at] == $key) {
        return $at;
    }
    return -1;
}

# nextEntry returns the index of the binding with the smallest OID strictly
# greater than target (GETNEXT), or -1 if none (end of MIB).
func nextEntry(mib as Mib, target as string) as int {
    def at as int init lowerBound($mib.keys, oidKey($target), true);
    if ($at < len($mib.keys)) {
        return $at;
    }
    return -1;
}

# compareOid orders two dotted OIDs by numeric component (not string), so
# 1.3.6.1.2.1.1.10.0 sorts after 1.3.6.1.2.1.1.2.0. Returns -1 / 0 / 1.
func compareOid(a as string, b as string) {
    def pa as list of string init strings.split($a, ".");
    def pb as list of string init strings.split($b, ".");
    def i as int init 0;
    while ($i < len($pa) and $i < len($pb)) {
        def na as int init convert.toInt($pa[$i]);
        def nb as int init convert.toInt($pb[$i]);
        if ($na < $nb) {
            return -1;
        }
        if ($na > $nb) {
            return 1;
        }
        $i = $i + 1;
    }
    if (len($pa) < len($pb)) {
        return -1;
    }
    if (len($pa) > len($pb)) {
        return 1;
    }
    return 0;
}

# --- transport (private) ---

func request(c as Client, pduTag as int, vbs as list of Varbind) {
    # From the system's random source: it is what tells a reply from a spoofed one.
    def requestId as int init binary.readUint("be", crypto.randBytes(4), 0, 4) & 0x7fffffff;
    def nullValues as bool init ($pduTag != PDU_SET);
    # A malformed OID or value in a binding surfaces as an asn1 error while
    # encoding; normalise it to one snmp-kind error like the decode path.
    def payload as bytes;
    try {
        $payload = encodeMessage(
            $c.version,
            $c.community,
            $pduTag,
            $requestId,
            0,
            0,
            $vbs,
            $nullValues);
    } catch (e) {
        if ($e.kind == "snmp") {
            throw $e;
        }
        fail("cannot build SNMP request: " + $e.message);
    }
    # The transport (bind / send / receive) can raise a net error, e.g. an
    # unresolvable address on sendTo: a socket failure is a net.NetError, the
    # generic kind "net", passed on as it is, as are the other generic kinds (a
    # cancelled task above all); anything else is an snmp error.
    def resp as Message;
    try {
        $resp = exchange($c, $payload, $requestId);
    } catch (e) {
        if (lists.contains(PASSED_ON, $e.kind)) {
            throw $e;
        }
        fail("SNMP transport error to " + $c.address + ": " + $e.message);
    }
    if ($resp.community != $c.community) {
        fail("snmp: reply from " + $c.address + " carries another community");
    }
    if ($resp.errorStatus != 0) {
        throw agentError($resp.errorStatus, $resp.errorIndex);
    }
    checkBindings($pduTag, $vbs, $resp.varbinds);
    return $resp.varbinds;
}

# checkBindings refuses a successful reply whose bindings do not answer the
# request: one binding per requested OID, in order; for GET and SET the same
# OID, for GETNEXT a strictly greater one (or the same OID marked
# endOfMibView). An empty GETNEXT reply would otherwise end a walk as if the
# subtree were complete.
func checkBindings(pduTag as int, sent as list of Varbind, got as list of Varbind) as null {
    if (len($got) != len($sent)) {
        fail("snmp: reply has " + convert.toString(len($got)) + " binding(s) for " +
            convert.toString(len($sent)) + " requested");
    }
    def i as int init 0;
    while ($i < len($sent)) {
        def want as string init $sent[$i].oid;
        def oid as string init $got[$i].oid;
        if ($pduTag == PDU_GETNEXT) {
            def endOfMib as bool init $got[$i].type == "endOfMibView" and $oid == $want;
            if (not $endOfMib and compareOid($oid, $want) <= 0) {
                fail("snmp: GETNEXT reply did not advance past " + $want +
                    " (returned " + $oid + ")");
            }
        } elseif ($oid != $want) {
            fail("snmp: reply binding " + convert.toString($i + 1) + " is for " + $oid +
                ", not " + $want);
        }
        $i = $i + 1;
    }
}

# The kinds request passes on as they are: an snmp error, a socket failure, and
# the generic kinds every library shares.
def const PASSED_ON as list of string init [
    "snmp",
    "net",
    "timeout",
    "closed",
    "limit",
    "cancelled"
];

# MAX_STRAY bounds the datagrams one attempt discards (stray, late, spoofed or
# malformed), so a flood cannot keep re-arming the read deadline forever.
def const MAX_STRAY as int init 64;

# netTimeout turns a Client's timeoutMs into net's deadline: 0 is the default,
# math.MAX_INT none (net's 0), a negative value throws.
func netTimeout(ms as int) as int {
    if ($ms < 0) {
        fail("Client.timeoutMs must be >= 0 (0 = the {DEFAULT_TIMEOUT} default, " +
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

# exchange sends the request and returns the first reply that decodes as a
# Response PDU carrying requestId. Other datagrams on the socket are skipped, so
# a stray or spoofed packet cannot fail (or answer) the request.
func exchange(c as Client, payload as bytes, requestId as int) {
    def deadline as int init netTimeout($c.timeoutMs);
    if ($c.retries < 0) {
        fail("Client.retries must be >= 0, got {$c.retries}");
    }
    def sock as net.UDPSocket init net.listenUDP(":0");
    defer net.close($sock);
    def attempt as int init 0;
    def lastError as string init "";
    while ($attempt <= $c.retries) {
        net.setReadDeadline($sock, $deadline);
        net.sendTo($sock, $c.address, $payload);
        def skipped as int init 0;
        while ($skipped < MAX_STRAY) {
            def data as bytes;
            def timedOut as bool init false;
            try {
                $data = net.recvFrom($sock, 65535).data;
            } catch (e) {
                # only the read deadline ends the attempt; a cancelled task or a
                # socket failure ends the request
                if ($e.kind != "timeout") {
                    throw $e;
                }
                $timedOut = true;
            }
            if ($timedOut) {
                break;
            }
            try {
                def m as Message init decodeMessage($data);
                if ($m.requestId == $requestId and $m.pduTag == PDU_RESPONSE) {
                    return $m;
                }
                $lastError = "reply with request-id {$m.requestId} does not match {$requestId}";
            } catch (e) {
                $lastError = $e.message;
            }
            $skipped = $skipped + 1;
        }
        $attempt = $attempt + 1;
    }
    def why as string init "";
    if ($lastError != "") {
        $why = " (last discarded: " + $lastError + ")";
    }
    throw Error{
        kind: "timeout",
        message: "snmp: no response from {$c.address} after {$c.retries + 1} attempt(s)" + $why
    };
}

# --- message codec (private, pure) ---

func oidsToVarbinds(oids as list of string) {
    def vbs as list of Varbind;
    for (def o in $oids) {
        $vbs[] = Varbind{oid: $o, type: "null", value: "", number: 0};
    }
    return $vbs;
}

# encodeMessage builds a complete SNMP message. nullValues true encodes each
# binding's value as NULL (a GET / GETNEXT request); false encodes the actual
# typed value (a SET, or a simulated response).
func encodeMessage(
    version as int,
    community as string,
    pduTag as int,
    requestId as int,
    errStatus as int,
    errIndex as int,
    vbs as list of Varbind,
    nullValues as bool) {
    def items as list of Item;
    for (def vb in $vbs) {
        def valElem as asn1.Value;
        if ($nullValues) {
            $valElem = asn1.null();
        } else {
            $valElem = encodeValue($vb);
        }
        $items[] = Item{oid: $vb.oid, value: $valElem};
    }
    return encodeItems($version, $community, $pduTag, $requestId, $errStatus, $errIndex, $items);
}

# encodeItems is encodeMessage for values that are encoded already.
func encodeItems(
    version as int,
    community as string,
    pduTag as int,
    requestId as int,
    errStatus as int,
    errIndex as int,
    items as list of Item) {
    def bindings as list of asn1.Value;
    for (def item in $items) {
        $bindings[] = asn1.sequence([asn1.oid($item.oid), $item.value]);
    }
    def pduBody as asn1.Value init asn1.sequence([
        asn1.integer($requestId),
        asn1.integer($errStatus),
        asn1.integer($errIndex),
        asn1.sequence($bindings)
    ]);
    def message as asn1.Value init asn1.sequence([
        asn1.integer($version),
        asn1.octetString(encoding.encode("utf-8", $community)),
        asn1.retag("context", $pduTag, $pduBody)
    ]);
    return asn1.encode($message);
}

# MAX_UINT32 is the largest Counter32 / Gauge32 / TimeTicks (RFC 2578 7.1).
def const MAX_UINT32 as int init 4294967295;

# checkUnsigned refuses a number outside an unsigned type's range: 0..2^32-1 for
# counter32 / gauge32 / timeTicks, non-negative for counter64 (whose values from
# 2^63 do not fit `number`). Other types pass.
func checkUnsigned(oid as string, type as string, number as int) {
    def wide as bool init $type == "counter32" or $type == "gauge32" or $type == "timeTicks";
    def negative64 as bool init $type == "counter64" and $number < 0;
    if (($wide and ($number < 0 or $number > MAX_UINT32)) or $negative64) {
        fail("{$type} value {$number} for {$oid} is out of range");
    }
}

# unsignedValue is the INTEGER element of an unsigned-typed Varbind's number,
# range-checked first. A counter64 from 2^63 on, which a received binding holds
# as "0x" and 16 hex digits with number 0, is encoded from those.
func unsignedValue(vb as Varbind) {
    if ($vb.type == "counter64" and $vb.number == 0 and
        regex.matches('^0x[89a-fA-F][0-9a-fA-F]{15}$', $vb.value)) {
        return asn1.octetString(binary.join([
            binary.make(1),
            encoding.fromText("hex", $vb.value[2..])
        ]));
    }
    checkUnsigned($vb.oid, $vb.type, $vb.number);
    return asn1.integer($vb.number);
}

# encodeValue renders a Varbind's typed value as an asn1 element.
func encodeValue(vb as Varbind) {
    match ($vb.type) {
        when "null" { return asn1.null(); }
        when "integer" { return asn1.integer($vb.number); }
        when "octetString" { return asn1.octetString(encoding.encode("utf-8", $vb.value)); }
        when "oid" { return asn1.oid($vb.value); }
        when "counter32" { return asn1.retag("application", 1, unsignedValue($vb)); }
        when "gauge32" { return asn1.retag("application", 2, unsignedValue($vb)); }
        when "timeTicks" { return asn1.retag("application", 3, unsignedValue($vb)); }
        when "counter64" { return asn1.retag("application", 6, unsignedValue($vb)); }
        when "ipAddress" {
            return asn1.retag("application", 0, asn1.octetString(parseIp($vb.value)));
        }
        when "opaque" {
            return asn1.retag(
                "application",
                4,
                asn1.octetString(encoding.encode("utf-8", $vb.value)));
        }
        when "noSuchObject" { return asn1.retag("context", 0, asn1.null()); }
        when "noSuchInstance" { return asn1.retag("context", 1, asn1.null()); }
        when "endOfMibView" { return asn1.retag("context", 2, asn1.null()); }
        else { fail("cannot encode SNMP value of type '" + $vb.type + "'"); }
    }
}

# decodeMessage parses a response message into its fields and bindings, reporting
# any malformed input (including a raw ASN.1 error) as a single snmp-kind error.
func decodeMessage(data as bytes) {
    try {
        return parseMessage($data);
    } catch (e) {
        # a decoding cap stays kind "limit"
        if ($e.kind == "snmp" or $e.kind == "limit") {
            throw $e;
        }
        fail("malformed SNMP response: " + $e.message);
    }
}

func parseMessage(data as bytes) {
    def tree as asn1.Value init asn1.decode($data);
    if (asn1.typeOf($tree) != "sequence" or asn1.length($tree) != 3) {
        fail("malformed SNMP message (expected a 3-field SEQUENCE)");
    }
    def pdu as asn1.Value init asn1.get($tree, "/2");
    if (asn1.tagClass($pdu) != "context" or asn1.length($pdu) != 4) {
        fail("malformed SNMP PDU");
    }
    def vblist as asn1.Value init asn1.get($pdu, "/3");
    def n as int init asn1.length($vblist);
    def vbs as list of Varbind;
    def values as list of asn1.Value;
    def i as int init 0;
    while ($i < $n) {
        def vb as asn1.Value init asn1.get($vblist, "/{$i}");
        if (asn1.length($vb) != 2) {
            fail("malformed variable binding");
        }
        def value as asn1.Value init asn1.get($vb, "/1");
        $vbs[] = decodeValue(asn1.asOid($vb, "/0"), $value);
        $values[] = $value;
        $i = $i + 1;
    }
    return Message{
        version: asn1.asInt($tree, "/0"),
        community: asn1.asString($tree, "/1"),
        pduTag: asn1.tagNumber($pdu),
        requestId: asn1.asInt($pdu, "/0"),
        errorStatus: asn1.asInt($pdu, "/1"),
        errorIndex: asn1.asInt($pdu, "/2"),
        varbinds: $vbs,
        values: $values
    };
}

# decodeValue renders one asn1 value element as a typed Varbind.
func decodeValue(oid as string, v as asn1.Value) {
    def cls as string init asn1.tagClass($v);
    def num as int init asn1.tagNumber($v);
    if ($cls == "universal") {
        match ($num) {
            when 2 {
                def n as int init asn1.asInt($v);
                return Varbind{oid: $oid, type: "integer", value: convert.toString($n), number: $n};
            }
            when 4 { return octetVarbind($oid, "octetString", asn1.asBytes($v)); }
            when 6 { return Varbind{oid: $oid, type: "oid", value: asn1.asOid($v), number: 0}; }
            when 5 { return Varbind{oid: $oid, type: "null", value: "", number: 0}; }
            else { return octetVarbind($oid, asn1.typeOf($v), asn1.asBytes($v)); }
        }
    } elseif ($cls == "application") {
        match ($num) {
            when 0 {
                return Varbind{
                    oid: $oid,
                    type: "ipAddress",
                    value: renderIp(asn1.asBytes($v)),
                    number: 0
                };
            }
            when 1 { return unsignedVarbind($oid, "counter32", asn1.asBytes($v)); }
            when 2 { return unsignedVarbind($oid, "gauge32", asn1.asBytes($v)); }
            when 3 { return unsignedVarbind($oid, "timeTicks", asn1.asBytes($v)); }
            when 6 { return unsignedVarbind($oid, "counter64", asn1.asBytes($v)); }
            when 4 { return octetVarbind($oid, "opaque", asn1.asBytes($v)); }
            else { return octetVarbind($oid, "application", asn1.asBytes($v)); }
        }
    } elseif ($cls == "context") {
        match ($num) {
            when 0 { return Varbind{oid: $oid, type: "noSuchObject", value: "", number: 0}; }
            when 1 { return Varbind{oid: $oid, type: "noSuchInstance", value: "", number: 0}; }
            when 2 { return Varbind{oid: $oid, type: "endOfMibView", value: "", number: 0}; }
            else { return Varbind{oid: $oid, type: "context", value: "", number: 0}; }
        }
    }
    return octetVarbind($oid, "unknown", asn1.asBytes($v));
}

# unsignedVarbind decodes the content of an unsigned type, a BER INTEGER that
# must lie in the type's range: 0..2^32-1 (at most 5 octets, the fifth a leading
# 0) for counter32 / gauge32 / timeTicks, 0..2^64-1 (at most 9) for counter64. A
# negative value (top bit of the first octet set) or a longer one is out of
# range and throws. A Counter64 >= 2^63 does not fit a signed int64, so it is
# rendered as a "0x" hex string with number 0 instead - the value stays
# inspectable and is never silently corrupted.
func unsignedVarbind(oid as string, type as string, b as bytes) {
    def maxLen as int init 5;
    if ($type == "counter64") {
        $maxLen = 9;
    }
    if (len($b) == 0 or len($b) > $maxLen or ($b[0] & 0x80) != 0 or
        (len($b) == $maxLen and $b[0] != 0)) {
        fail("{$type} value 0x" + encoding.toText("hex", $b) + " for {$oid} is out of range");
    }
    def v as bytes init $b;
    if (len($v) == 9) {
        $v = $v[1..];
    }
    if (len($v) == 8 and ($v[0] & 0x80) != 0) {
        return Varbind{oid: $oid, type: $type, value: "0x" + encoding.toText("hex", $v), number: 0};
    }
    def n as int init 0;
    for (def x in $v) {
        $n = ($n << 8) | $x;
    }
    return Varbind{oid: $oid, type: $type, value: convert.toString($n), number: $n};
}

# octetVarbind renders content as text if it is all printable ASCII, else hex.
func octetVarbind(oid as string, type as string, b as bytes) {
    return Varbind{oid: $oid, type: $type, value: renderOctets($b), number: 0};
}

func renderOctets(b as bytes) {
    if (isPrintable($b)) {
        return encoding.decode("utf-8", $b);
    }
    return "0x" + encoding.toText("hex", $b);
}

func isPrintable(b as bytes) {
    def i as int init 0;
    while ($i < len($b)) {
        def c as int init $b[$i];
        if ($c < 32 or $c > 126) {
            return false;
        }
        $i = $i + 1;
    }
    return true;
}

func renderIp(b as bytes) {
    if (len($b) != 4) {
        return "0x" + encoding.toText("hex", $b);
    }
    return "{$b[0]}.{$b[1]}.{$b[2]}.{$b[3]}";
}

func parseIp(s as string) {
    def parts as list of string init strings.split($s, ".");
    if (len($parts) != 4) {
        fail("invalid IPv4 address: " + $s);
    }
    def b as bytes;
    for (def p in $parts) {
        def n as int init convert.toInt($p);
        if ($n < 0 or $n > 255) {
            fail("invalid IPv4 octet in: " + $s);
        }
        $b[] = $n;
    }
    return $b;
}

func inSubtree(oid as string, root as string) {
    return $oid == $root or strings.startsWith($oid, $root + ".");
}
