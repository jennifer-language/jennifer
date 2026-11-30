# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.29.0 (unreleased)

Milestone M30.

### Breaking changes

- **A task started in a module cannot change the entry program's globals**
  (M30.17). A `web` handler or a `jsonrpc` method assigning a top-level
  variable, or writing into the map or list one holds, throws `"runtime"`;
  state shared between requests goes into a `kv` store, the `session` module or
  a channel. Such tasks still read the globals, without a copy, while the main
  program changes them. A task the entry program spawned reaches it through
  `meta.callMain` or a module-called `func` value against its own snapshot,
  as the rest of the task does, and no longer changes the main program's
  globals.

### Fixed

- Tasks re-entering the entry program through a module no longer crash with
  Go's `concurrent map writes` (two handlers writing one global, or a handler
  and the main program), and a `meta.callMain` handler waiting on a task that
  also called `meta.callMain` no longer deadlocks (M30.17).
- Tasks are waited for at exit wherever they were spawned: one spawned in a
  module function was neither waited for nor reported (exit code 0), nor was
  one a task spawned after the exit-time scan began. `jennifer profile` now
  waits for running tasks and reports unwaited errors as `run` does, and
  `jennifer test` waits after each test for the tasks it left unobserved and
  fails that test on the first error one ended with.
- A value is the one its expression had when it was evaluated, also when
  code evaluated after it changes the global it read in place: the left
  operand of an operator, the value of an index, field or append write, a
  `match` subject, the target of an index or slice, and a call's result
  passed as an argument. `defer clear(); return $buf;` returns `$buf` as it
  was before the deferred call.
- A write over the task allocation budget changes nothing; the budget was
  charged after an index, field or append write had already changed the
  value in place.
- A struct of a module the program reaches only through another module
  (`outer.Wrap` holding an `inner.Thing`) takes field writes; they failed
  with an internal "definition missing" error.
- The variable of a for-each over a collection without an element type (a
  literal, a function's result) has the type of its element, and a catch
  variable bound to a thrown non-`Error` value the type of that value; both
  had no type, so no value could be assigned to them.
- The "call stack too deep" and recursion-memory `"limit"` errors raised at a
  module boundary carry a position.
- A `channel.send` racing `channel.close` either fails or delivers: a receiver
  could find the channel closed and drained just before the send's value
  landed, which was then never received.
- `net.readN` and `net.readAll` that time out put the bytes they had read
  back in front of the stream; the start of the frame was lost. A read
  deadline set by another task while a read is in flight is no longer
  replaced by the one that read started with.
- `fs.watch` takes its baseline before it returns, so a change made right
  after the call is reported. `fs.next` refuses a path that is not valid
  UTF-8 (kind `"fs"`). `fs.close` on a handle another task is blocked reading
  (a pipe) wakes that read with kind `"closed"`; it hung. `fs.exists`,
  `isFile` and `isDir` answer false for a path through a regular file
  (`f.txt/x`). `fs.Stat.mtimeNanos` outside the years 1678 to 2262 is an
  error instead of a wrapped number. `fs.readLine` keeps a `\r` that ends an
  unterminated last line.
- Parser: postfix chains (`$x.a.a...`, `f()()...`, `$x[0][0]...`) and index
  operands nested in index brackets (`$xs[$xs[...]]`) count against the
  expression nesting cap (1000, 64 on `jennifer-tiny`). A long enough chain
  crashed `run`, `lint` and `ast` with a Go stack overflow.
- Runaway recursion nested in call arguments, list / map / struct
  literals, index operands, `len`, `try` / `catch` or for-each bodies throws
  the catchable `"limit"` ("call stack too deep"). Each of these constructs
  now counts toward the call-depth cap, as operators and blocks did; about 45
  nested arguments or 60 nested `try` blocks reached the Go stack limit
  first, an uncatchable crash.
- `images.decode` and `images.info` refuse an image whose header declares a
  width or height of 0 (`"images"`); a 0x0 GIF decoded to an image that
  `resize` crashed on. `images.fit` with a huge bound on one side (the "width
  only" call) scaled by the wrong side.
- The entry source (a file, or stdin for `-`) and module files are refused
  over 64 MiB (8 MiB on `jennifer-tiny`), the cap `include`d files had, in
  every subcommand; a 300 MB stdin to `jennifer tokens -` took 3.4 GB. The
  tokens of all interpolation slots of a source count against one budget of
  1,048,576 (262,144); each slot was lexed with a fresh one. `jennifer fmt`
  refuses bracket nesting past 1000 levels, whose indented output grew with
  the square of the depth.
