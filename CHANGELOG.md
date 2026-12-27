# Changelog

User-visible changes to the Jennifer interpreter, its built-in libraries and
its bundled modules in the current release. Earlier releases are described in
the release notes of each tag at
<https://github.com/jennifer-language/jennifer/releases>. Versions are the git
tags (bare semver, no `v`). Each `(Mxx.n)` reference points at the entry in
[docs/roadmap.md](docs/roadmap.md) (or [docs/milestones.md](docs/milestones.md)
once the release is tagged) that explains the change in depth.


## 0.31.1

A bug-fix release for 0.31.0.

### Fixed

- `fs.walk`, `fs.walkBytes` and `fs.watch` report the right paths below a root
  that is not in its shortest form (`.`, `./src`, `a//b`). In 0.31.0 the names
  lost characters (`./src.j` for `src/a.j`), and a root such as `./././src`
  crashed the interpreter. `jvc publish` failed on any deck because of it
  (`fs.readString: ./srcopics/core.j: no such file or directory`).
