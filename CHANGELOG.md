# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.30.0 (unreleased)

Milestone M31.

### Fixed

- `jennifer debug`: `print` and `locals` in a spawned task see every global and
  every local around its `spawn`, as documented. A task copies only what its
  code reads (M30.7), so a global it never read printed `undefined name`;
  under the debugger a task now copies them all (M30.23).
- `jennifer debug`: `print` of a call into a library the program does not `use`
  names the missing `use`, and a function the library does not have is
  reported as such. Both were refused with a list of allowed libraries that
  named the library.
