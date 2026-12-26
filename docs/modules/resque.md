# `resque` - background jobs on Redis

Import with `import "resque.j" as resque;`. Schedule background jobs onto named
queues now and process them from a worker later, over the [`redis`](redis.md)
module. **Resque wire-compatible**: queues are Redis lists at
`resque:queue:NAME`, the queue registry is a set at `resque:queues`, and a job
is the JSON envelope `{"class":"WorkerName","args":[...]}`. Ruby-resque and
php-resque share that layout but fill `args` differently; the module writes and
reads [both forms](#ruby-and-php-jobs). Built on `redis` (which uses
`net`), so this module needs the default **`jennifer`** binary.

> **On `jennifer-tiny`:** "needs the default `jennifer` binary" refers to the
> **stock** tiny build, which ships without a network driver - not a TinyGo
> limitation. A `jennifer-tiny` rebuilt with a network stack runs this module
> too; see the
> [note on `net` and TinyGo](../technical/tinygo.md#net-on-tinygo-is-a-build-choice-not-a-hard-limit).

```jennifer
import "resque.j" as resque;
import "redis.j" as redis;
import "transport.j" as transport;

def db as redis.Session init redis.connect(redis.Options{host: "127.0.0.1",
    port: 6379, security: transport.Security.None, user: "", password: "", db: 0});

# producer: schedule a job
resque.enqueue($db, "email", "SendWelcome", ["user@example.com", "en"]);
```

Runnable: [`examples/modules/resque_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/resque_demo.j).

## Surface

The module works over an existing `redis.Session` - it adds no transport of its
own.

| Call / type                                  | Notes                                                             |
| -------------------------------------------- | ----------------------------------------------------------------- |
| `resque.Job`                                 | A reserved job: `queue`, `class`, `args` (`list of string`), `id` (set by php-resque, else `""`), `raw` (the envelope as popped). |
| `resque.enqueue(session, queue, class, args)` | Register `queue` and push a job (`class` + string `args`) onto it, in one pipelined round trip (SADD + RPUSH, as Ruby-resque does). An empty `class` throws kind `"resque"`. |
| `resque.enqueueNamed(session, queue, class, args)` | Push a job in php-resque's form and return its `id`; `args` is a `json.Value` map. An empty `class` or another `args` throws kind `"resque"`. |
| `resque.namedArgs(job)`                      | The named arguments of a php-resque job as a `json.Value` map, empty for a job without any; kind `"resque"` when the job has positional ones. |
| `resque.reserve(session, queues)`            | Pop the next job from the first non-empty queue (priority order), non-blocking; an empty `Job` when all are drained. |
| `resque.reserveBlocking(session, queues, timeoutSec)` | Like `reserve`, but **blocks** on the queues (Redis `BLPOP`) until one has work or `timeoutSec` elapses (0 = block forever); an empty `Job` on timeout. |
| `resque.queueLength(session, queue)`         | Pending jobs on one queue.                                        |
| `resque.queues(session)`                     | Registered queue names (`list of string`).                       |
| `resque.size(session)`                       | Total pending jobs across every queue (one pipelined batch of LLENs). |
| `resque.fail(session, job, message)`         | Record a failed job on the failed list as a standard Resque failure record (`failed_at`, `payload`, `exception`, `error`, `backtrace` (empty), `worker`, `queue`). The `payload` is the envelope as popped, so a retry runs the same job. |

`args` is a `list of string` - it maps to Ruby-resque's *positional* arguments
(`perform(a, b)`). A job enqueued elsewhere with a numeric or boolean arg still
reserves cleanly (each arg is read back as its string form, an integer of any
size with all its digits). A malformed envelope (no or an empty `class` string,
no `args` list, invalid JSON, or not UTF-8) is already popped
when `reserve` / `reserveBlocking` reads it; they throw `Error{kind: "resque"}`
with the start of the payload (in hex when it is not UTF-8), so a worker can log it and continue. A server
error reply is the `redis.RedisError` (kind `"redis"`, its `code` kept) on
every call, the pipelined `enqueue` and `size` included.

## Ruby and PHP jobs

| | Ruby-resque | php-resque |
| --- | --- | --- |
| `args` | positional: `["user@example.com","en"]` | one map of named values: `[{"email":"user@example.com","lang":"en"}]` |
| Other fields | none | `id`, `queue_time`, `prefix` |
| Write | `enqueue` | `enqueueNamed` |
| Read | `job.args` | `resque.namedArgs(job)` |

Choose the form by the worker that runs the job: php-resque reads only the first
element of `args` and needs a map there. `reserve` takes both forms, also mixed in one queue.

```jennifer
use io;
use json;
import "resque.j" as resque;
import "redis.j" as redis;

def db as redis.Session init redis.connect(redis.Options{host: "127.0.0.1", port: 6379});
def id as string init resque.enqueueNamed($db, "email", "SendWelcome",
    json.map({"email": "user@example.com", "lang": "en"}));

def job as resque.Job init resque.reserve($db, ["email"]);
def args as json.Value init resque.namedArgs($job);
io.printf("%s -> %s\n", $job.id, json.asString($args, "/email"));
```

The worker decides per class which form it expects: a Ruby job whose only
argument is a hash looks the same as a php-resque job. Values keep their JSON
types in `namedArgs`; for a positional argument that is no string, decode
`job.raw`.

## Producer and worker

The **producer** is one call. The **worker** is your loop: `reserve`, then
dispatch on the `class` string. Jennifer can't call a function by a name
computed at runtime, so the module returns the decoded `Job` and the worker
branches on it, the same class lookup a Ruby worker does:

```jennifer
use io;
import "resque.j" as resque;
import "redis.j" as redis;
import "transport.j" as transport;

def db as redis.Session init redis.connect(redis.Options{host: "127.0.0.1",
    port: 6379, security: transport.Security.None, user: "", password: "", db: 0});
while (true) {
    def job as resque.Job init resque.reserve($db, ["high", "email"]);
    if (len($job.class) == 0) {
        # every queue drained (`reserveBlocking` parks on BLPOP instead)
        break;
    }
    try {
        if ($job.class == "SendWelcome") {
            io.printf("welcome -> %s\n", $job.args[0]);
        } elseif ($job.class == "Ping") {
            io.printf("pong\n");
        } else {
            resque.fail($db, $job, "unknown class");
        }
    } catch (e) {
        resque.fail($db, $job, $e.message);
    }
}
```

`reserve` checks the queues in the order you pass, so put higher-priority queue
names first. Within one queue jobs are FIFO. For a worker that should sleep
rather than spin when the queues are empty, use `reserveBlocking`, which parks on
the socket (Redis `BLPOP`) until a job arrives or `timeoutSec` elapses; it widens
the session's read deadline for the duration of that one call so the client does
not give up before the server does.

## Compatibility notes

Two behaviours are inherent to Resque, not added here:

- **The `class` is resolved on the worker's side.** `enqueue` only ships the
  string; the runtime that pops the job must define a job by that name. So a
  Ruby worker runs a Jennifer-enqueued job only when its codebase has that
  class.
- **The namespace must match.** Keys use the `resque:` prefix (the Resque
  default); both ends must agree.

## Out of scope

- **Scheduled / delayed jobs and retries.**
- **php-resque's job status tracking** (`resque:job:ID:status`).
- **A configurable namespace** (fixed to `resque:`).

## See also

- [redis.md](redis.md) - the client this module runs on.
- [json.md](../libraries/json.md) - the envelope encode / decode.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Dynamic workloads: autoscaling Resque workers with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/autoscale/) | queues and workers that a controller scales up and drains |
| [Queues and messaging: Resque, AMQP, MQTT and ZeroMQ](https://academy.jennifer-lang.dev/talks/mplx/queues/) | enqueueing jobs and a worker loop with retries |

## API reference

Every exported function, struct and constant of `resque`, with its signature, generated
from the module's doc comments: [the `resque` API reference](../api/resque.md).
