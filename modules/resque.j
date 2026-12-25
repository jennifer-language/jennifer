# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * Background jobs on Redis, wire-compatible with Resque. Schedule a job onto a
 * named queue now (`enqueue`), reserve and run it from a worker later
 * (`reserve`). The Redis layout is the de-facto Resque standard - queues are
 * lists at `resque:queue:NAME`, the queue registry is a set at `resque:queues`,
 * and a job is the JSON envelope `{"class":"WorkerName","args":[...]}` - so a
 * job Jennifer enqueues can be processed by a Ruby-resque / php-resque worker
 * and vice versa. `args` is a `list of string` mapping to Ruby-resque's
 * positional arguments; the class string is resolved on the worker's side.
 * Built on the `redis` module, so it needs the default `jennifer` binary.
 * @module resque
 * @note `reserve` returns an empty `class` once drained; a malformed job is a
 *   `"resque"` error, already popped, with the payload's start.
 * @example
 * import "resque.j" as resque;
 * import "redis.j" as redis;
 * import "transport.j" as transport;
 * def db as redis.Session init redis.connect(redis.Options{
 *     host: "127.0.0.1", port: 6379, security: transport.Security.None,
 *     user: "", password: "", db: 0});
 * resque.enqueue($db, "email", "SendWelcome", ["user@example.com", "en"]);
 * def job as resque.Job init resque.reserve($db, ["high", "email"]);
 */
use math;
use strings;
use convert;
use json;
use encoding;
use time;
import "./redis.j" as redis;

# The Redis key namespace (`resque` is the Resque default; both ends must agree).
def const NAMESPACE as string init "resque";

/**
 * A reserved job. A drained `reserve` returns an empty `Job` (`class` is "").
 * @field queue {string} the origin queue the job came from
 * @field class {string} the worker class to run
 * @field args {list of string} the job's positional string arguments
 */
export def struct Job {
    queue as string,
    class as string,
    args as list of string
};

# The on-the-wire job envelope, encoded to `{"class":...,"args":[...]}`.
def struct Payload {
    class as string,
    args as list of string
};

# The worker identity recorded on a failure. Resque uses "host:pid:queues";
# without a pid / hostname surface here, a stable module identifier is used.
def const WORKER as string init "jennifer-resque:1:*";

# --- keys (private) ------------------------------------------------

func queuesKey() {
    return NAMESPACE + ":queues";
}

func queueKey(queue as string) {
    return NAMESPACE + ":queue:" + $queue;
}

func failedKey() {
    return NAMESPACE + ":failed";
}

# queueFromKey recovers the queue name from a full `resque:queue:NAME` key (the
# inverse of queueKey), as BLPOP echoes the key it popped from.
func queueFromKey(key as string) {
    def prefix as string init NAMESPACE + ":queue:";
    if (strings.startsWith($key, $prefix)) {
        return $key[len($prefix)..];
    }
    return $key;
}

# --- envelope (private) --------------------------------------------

# encodePayload renders the Resque job envelope for `class` + `args`.
func encodePayload(class as string, args as list of string) {
    return json.encode(Payload{class: $class, args: $args});
}

# argAt reads one `args` element as a string, whatever JSON type it holds (so a
# job enqueued elsewhere with an int / bool arg still reserves cleanly). An
# integer keeps its digits, also one past the int range.
func argAt(node as json.Value, i as int) {
    def ptr as string init "/args/{$i}";
    def t as string init json.typeOf($node, $ptr);
    match ($t) {
        when "string" { return json.asString($node, $ptr); }
        when "float" { return convert.toString(json.asFloat($node, $ptr)); }
        when "bool" { return convert.toString(json.asBool($node, $ptr)); }
        else { return json.encode(json.get($node, $ptr)); }
    }
}

# malformedJob is the error of a popped envelope that is no job, with the first
# 200 characters of it.
func malformedJob(queue as string, shown as string) as Error {
    def head as string init $shown;
    if (len($head) > 200) {
        $head = $head[..200] + "...";
    }
    return Error{kind: "resque", message: "resque: malformed job on queue {$queue}: {$head}"};
}

# decodeRaw is decodeJob for a payload as it came off the queue, which need not
# be UTF-8 text (JSON is): one that is not is malformed, shown in hex.
func decodeRaw(queue as string, raw as bytes) {
    def text as string init "";
    try {
        $text = encoding.decode("utf-8", $raw);
    } catch (e) {
        throw malformedJob($queue, "not UTF-8, in hex: " + encoding.toText("hex", $raw));
    }
    return decodeJob($queue, $text);
}

# decodeJob parses a reserved envelope into a Job tagged with its origin queue.
func decodeJob(queue as string, raw as string) {
    # A malformed envelope (another producer's, or a poison message) is popped
    # already; report it as a resque error carrying the start of the payload,
    # so a worker can log it and move on, instead of a bare json error.
    def node as json.Value;
    try {
        $node = json.decode($raw);
        if (json.typeOf($node, "/class") != "string" or json.typeOf($node, "/args") != "list" or
            json.asString($node, "/class") == "") {
            throw Error{kind: "resque", message: "no class / args"};
        }
    } catch (e) {
        # a decoding cap stays kind "limit"
        if ($e.kind == "limit") {
            throw $e;
        }
        throw malformedJob($queue, $raw);
    }
    def args as list of string init [];
    def n as int init json.length($node, "/args");
    def i as int init 0;
    while ($i < $n) {
        $args[] = argAt($node, $i);
        $i = $i + 1;
    }
    return Job{queue: $queue, class: json.asString($node, "/class"), args: $args};
}

# checkReplies restores the fail-loud contract for a pipelined write batch:
# `redis.pipeline` returns each command's outcome instead of throwing on a
# `-ERR` (unlike `redis.command`), so a WRONGTYPE or other server error would be
# silently swallowed. Re-raise the first error reply as the RedisError
# `command` throws, so its `code` (WRONGTYPE, ...) stays readable.
func checkReplies(replies as list of redis.Reply) {
    for (def r in $replies) {
        if ($r.kind == "error") {
            def err as redis.RedisError init redis.errorOf($r);
            throw $err;
        }
    }
}

# --- producer (exported) -------------------------------------------

/**
 * Schedule a job: register the queue, then push the envelope onto it.
 * @param session {redis.Session} the open Redis session
 * @param queue {string} the queue name to push onto
 * @param class {string} the worker class the job names, not empty
 * @param args {list of string} the job's positional arguments
 * @throws {redis.RedisError} kind "redis" on a server error reply; kind "resque" (an `Error`) for
 *   an empty `class`, which `reserve` could not tell from a drained queue
 */
export func enqueue(
    session as redis.Session,
    queue as string,
    class as string,
    args as list of string) as null {
    if ($class == "") {
        throw Error{kind: "resque", message: "resque.enqueue: class must not be empty"};
    }
    # Register the queue and push the envelope in one round trip - Ruby-resque
    # pipelines the same SADD + RPUSH, and order is preserved on the single
    # connection (SADD executes before RPUSH). checkReplies keeps the fail-loud
    # behaviour `command` gave, which `pipeline` drops.
    def commands as list of list of string init [
        ["SADD", queuesKey(), $queue],
        ["RPUSH", queueKey($queue), encodePayload($class, $args)]
    ];
    checkReplies(redis.pipeline($session, $commands));
}

# --- consumer (exported) -------------------------------------------

/**
 * Pop the next job from the first non-empty queue, checking `queues` in the
 * given priority order.
 * @param session {redis.Session} the open Redis session
 * @param queues {list of string} the queue names to check, in priority order
 * @return {Job} the reserved job, or an empty `Job` (`class` "") when all drained
 * @throws {Error} kind "resque" for a payload that is no job (not UTF-8 or JSON, no or an empty
 *   `class`, no `args`); it has left the queue, and the message shows its start
 */
export func reserve(session as redis.Session, queues as list of string) as Job {
    for (def queue in $queues) {
        def r as list of bytes init redis.commandBytes($session, ["LPOP", queueKey($queue)]);
        if (len($r) > 0) {
            return decodeRaw($queue, $r[0]);
        }
    }
    return Job{queue: "", class: "", args: []};
}

/**
 * Reserve the next job, BLOCKING on the given queues until one has work or
 * `timeoutSec` elapses (Redis `BLPOP`) instead of polling with `reserve`. A
 * worker loop parks on the socket rather than spinning. Queues are honoured in
 * priority order (BLPOP returns from the first non-empty). `timeoutSec` 0 blocks
 * indefinitely (Redis semantics).
 * @param session {redis.Session} the open Redis session
 * @param queues {list of string} the queue names to watch, in priority order
 * @param timeoutSec {int} seconds to block; 0 blocks until a job arrives
 * @return {Job} the reserved job, or an empty `Job` (`class` "") on timeout
 * @throws {Error} kind "resque" for a payload that is no job, as `reserve`
 */
export func reserveBlocking(
    session as redis.Session,
    queues as list of string,
    timeoutSec as int) as Job {
    # No queues -> nothing to reserve (parity with reserve, and BLPOP with no key
    # is a server error).
    if (len($queues) == 0) {
        return Job{queue: "", class: "", args: []};
    }
    def args as list of string init ["BLPOP"];
    for (def queue in $queues) {
        $args[] = queueKey($queue);
    }
    $args[] = convert.toString($timeoutSec);
    # `command` re-arms Session.timeoutMs as a read deadline before each read, so a
    # server block longer than it would time the client out first. Widen the
    # deadline to outlast the BLPOP window (0 = block forever, so no deadline:
    # math.MAX_INT, since a Session.timeoutMs of 0 is redis's default, M32.20).
    # This mutates only the value-copy of the session passed in, never the
    # caller's; the widening lives for this one call.
    if ($timeoutSec > 0) {
        $session.timeoutMs = ($timeoutSec * 1000) + 5000;
    } else {
        $session.timeoutMs = math.MAX_INT;
    }
    def r as list of bytes init redis.commandBytes($session, $args);
    if (len($r) >= 2) {
        return decodeRaw(queueFromKey(encoding.decode("utf-8", $r[0])), $r[1]);
    }
    return Job{queue: "", class: "", args: []};
}

/**
 * Record a failed job on the failed list as a standard Resque failure record
 * (`failed_at`, `payload`, `exception`, `error`, `backtrace`, `worker`, `queue`),
 * which Ruby / PHP Resque failure UIs read.
 * @param session {redis.Session} the open Redis session
 * @param job {Job} the job that failed
 * @param message {string} the failure message
 */
export func fail(session as redis.Session, job as Job, message as string) as null {
    # Emit the standard Resque failure record (nested `payload`, plus
    # `failed_at` / `exception` / `error` / `backtrace` / `worker` / `queue`)
    # so a Ruby / PHP Resque failure UI can parse it. Built with the json write
    # API because the keys carry underscores, which struct fields cannot.
    def rec as json.Value init json.map();
    $rec = json.set($rec, "/failed_at", time.iso(time.utc()));
    $rec = json.set($rec, "/payload", json.map());
    $rec = json.set($rec, "/payload/class", $job.class);
    $rec = json.set($rec, "/payload/args", json.list());
    for (def a in $job.args) {
        $rec = json.append($rec, "/payload/args", $a);
    }
    $rec = json.set($rec, "/exception", $job.class);
    $rec = json.set($rec, "/error", $message);
    $rec = json.set($rec, "/backtrace", json.list());
    $rec = json.set($rec, "/worker", WORKER);
    $rec = json.set($rec, "/queue", $job.queue);
    redis.command($session, ["RPUSH", failedKey(), json.encode($rec)]);
}

# --- introspection (exported) --------------------------------------

/**
 * Return the number of pending jobs on one queue.
 * @param session {redis.Session} the open Redis session
 * @param queue {string} the queue name
 * @return {int} the number of pending jobs
 */
export func queueLength(session as redis.Session, queue as string) as int {
    return redis.command($session, ["LLEN", queueKey($queue)]).num;
}

/**
 * Return the registered queue names.
 * @param session {redis.Session} the open Redis session
 * @return {list of string} the registered queue names
 */
export func queues(session as redis.Session) as list of string {
    def out as list of string init [];
    for (def item in redis.command($session, ["SMEMBERS", queuesKey()]).items) {
        $out[] = $item.str;
    }
    return $out;
}

/**
 * Return the total number of pending jobs across every registered queue.
 * @param session {redis.Session} the open Redis session
 * @return {int} the total number of pending jobs
 */
export func size(session as redis.Session) as int {
    def qs as list of string init queues($session);
    if (len($qs) == 0) {
        return 0;
    }
    # One LLEN per queue, pipelined into a single round trip instead of N.
    def cmds as list of list of string init [];
    for (def queue in $qs) {
        $cmds[] = ["LLEN", queueKey($queue)];
    }
    def replies as list of redis.Reply init redis.pipeline($session, $cmds);
    checkReplies($replies);
    def total as int init 0;
    for (def r in $replies) {
        $total = $total + $r.num;
    }
    return $total;
}
