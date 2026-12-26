# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.32.0 (unreleased)

Milestone M33.

### Added

- `resque` reads and writes php-resque's jobs (M33.30): `resque.enqueueNamed`
  queues a job with named arguments and returns its id, `resque.namedArgs`
  reads them, and `Job` has `id` and `raw` (the envelope as popped). `enqueue`
  still writes Ruby-resque's positional form.

### Fixed

- `resque.fail` records a reserved job's payload unchanged. Its arguments had
  become strings and php-resque's `id` was lost, so a retry from the failed
  list ran a different job (M33.30).
