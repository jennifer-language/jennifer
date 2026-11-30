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

### Fixed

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
