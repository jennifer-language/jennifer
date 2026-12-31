# Release checklist

Cutting a new Jennifer release. The CI pipeline does most of the work
automatically; this document covers the steps a human still has to do.

## What CI handles automatically

Triggered by pushing a bare-semver git tag (e.g. `0.14.1`, no `v`
prefix per project convention), `.github/workflows/release.yml`:

1. Builds both binaries (`jennifer` standard Go - default;
   `jennifer-tiny` TinyGo - constrained) for six Linux architectures:
   `amd64`, `arm64` (on GitHub's native arm64 runner), `armv7`,
   `armv6`, `386` and `riscv64` (`jennifer` only: TinyGo has no
   riscv64 target). QEMU user-mode emulation smoke-tests each build
   that is not native to its runner.
2. Smoke-tests both binaries on each arch (`hello.j` plus the
   recursion-limit check) and, on the native `linux/amd64` entry,
   runs the full Go suite (JUnit report + coverage attached to the
   release) and every golden example under the shipped
   `jennifer-tiny`. A failure blocks the release. Benchmarks are not
   run here (CI-runner numbers are too noisy); `test.yml` runs
   `bench/benchmark.j` as a regression check on every push.
3. Packages per arch:
   - `jennifer-<TAG>-linux-<ARCH>.tar.gz`: the binaries, the bundled
     modules, man pages, the MIME definition, bash completion, the
     Vim / Neovim and Sublime syntaxes, README, JENNIFER.md and
     `symbols.json` (the layout is in
     [docs/user-guide/installing.md](docs/user-guide/installing.md)),
     plus a sidecar `.sha256`.
   - `jennifer_<TAG>_<ARCH>.deb` via `scripts/build-deb.sh` for amd64,
     arm64, armhf (the armv6 binary), i386 and riscv64. Sidecar
     `.sha256` next to the `.deb`.
   - an OpenWrt `.ipk` via `scripts/build-ipk.sh` for all six
     architectures, from the static `jennifer`.
   - `jennifer-<TAG>-symbols.json`, the symbol index of the tag.
4. Runs jvc's suite (every overlay, lint, a launcher smoke test)
   against the `linux/amd64` tarball from step 3, with jvc checked out
   at the tag the container image bundles (`ARG JVC_REF` in
   `packaging/docker/Dockerfile`, the one pin). A red suite blocks the
   release. For an intended language break, move the pin to a jvc
   release that is already green against the candidate, in the same
   change; if jvc cannot keep up, the release waits.
5. Generates a release-ready `PKGBUILD-bin` with the real `pkgver`
   and `sha256sums_*` filled in, attaches it to the release.
6. Composes release notes from a template: the binary overview, the
   tag's section of `CHANGELOG.md` as "What's new", the test results
   and coverage figure, and the artifact list. A tag with no section,
   or one whose heading still says "(unreleased)", fails the release.
7. Publishes the GitHub Release directly (not a draft) with every
   artifact attached and the notes filled in. Every `0.x.y` tag is
   flagged as a pre-release; `1.0.0` and later publish as full releases.

The release is live as soon as the workflow finishes, so anything that
should be in the notes has to land before the tag is pushed.

Separately, `.github/workflows/docker.yml` (same bare-semver tag trigger)
builds and pushes the container images to GHCR for `linux/amd64`,
`linux/arm64`, `linux/arm/v7`, `linux/386` and `linux/riscv64` (Alpine
also `linux/arm/v6`, the distroless `:static` only the first three):
`ghcr.io/<owner>/jennifer` `:latest` / `:<ver>` /
`:<major>.<minor>` (Debian-slim), `:alpine` / `:<ver>-alpine` (Alpine) and
`:static` / `:<ver>-static` (distroless). Every push to `main` also pushes
the Debian-slim image as `:dev` and `:main`.
It is independent of `release.yml` and needs no secrets beyond the built-in
`GITHUB_TOKEN`.

## What you still have to do

### Before tagging

1. **Check the milestone is shippable.**
   - `go test ./...` is green locally.
   - `make build` produces both binaries cleanly.
   - `bench/run.sh` (suite v5) runs to completion under both binaries
     and the numbers look healthy; a perf-relevant release records them in
     `docs/technical/benchmark.md` from the reference machine
     (`bench/record.sh`).
   - `grep -rPn '\xe2\x80\x94|\xe2\x80\x93'` is empty (CI also
     enforces this; doing it locally first avoids a wasted CI run).
2. **No version markers to bump by hand.** `meta.VERSION` and the
   binaries' `version` output derive from `git describe`, and the
   packaging versions are filled in from the tag by CI. Do check that
   any module whose `# pragma-jennifer-version` floor should move
   with this release has been raised.
3. **Finalize the release's section of `CHANGELOG.md`.** Rename its
   heading from `## X.Y.Z (unreleased)` to `## X.Y.Z (YYYY-MM-DD)` (or
   plain `## X.Y.Z`), and check that it lists every user-visible change
   since the last tag, breaking changes first with a migration hint each.
   The release workflow publishes that section as the release notes and
   refuses a tag without it. Start the next `## X.Y.Z (unreleased)`
   section after tagging.

### Tagging

```sh
git tag -a 0.14.1 -m "0.14.1"
git push origin 0.14.1
```

(Project convention: bare semver tags, no `v` prefix.)

The annotated tag triggers `release.yml`. Watch the run on GitHub
Actions; most of its time goes to the test report and coverage run,
the golden examples, and the QEMU smoke tests on the foreign arch.

### After CI completes

1. **Review the published Release on GitHub.** It already has every
   artifact attached and the generated notes filled in. Verify the
   artifact list covers what you expect; edit the notes afterwards
   (Edit release) if something is missing or wrong.
2. **Publish the AUR packages** with the publish scripts. The canonical
   copies live in this repo at `packaging/arch/publish-bin.sh` and
   `packaging/arch/publish-git.sh`; each is copied into its AUR clone as
   `publish.sh` and run there. This step can't run from GitHub Actions: the AUR publishes via SSH-key-authenticated
   `git push` to `aur.archlinux.org`, and storing that key in CI secrets
   adds blast-radius for limited benefit at our scale.

   The scripts expect the two AUR clones as siblings of this repo (they
   sync `jennifer.install` from `../jennifer-lang/packaging/arch/`, and
   refuse to run outside an AUR clone):

   ```
   <workdir>/
     jennifer-lang/   # this repo
     jennifer-bin/    # AUR clone; publish.sh copied from packaging/arch/
     jennifer-git/    # AUR clone; publish.sh copied from packaging/arch/
   ```

   First time only, from your `jennifer-lang` checkout: clone both AUR
   repos as siblings and copy the publish scripts in.

   ```sh
   git clone ssh://aur@aur.archlinux.org/jennifer-bin.git ../jennifer-bin
   git clone ssh://aur@aur.archlinux.org/jennifer-git.git ../jennifer-git
   cp packaging/arch/publish-bin.sh ../jennifer-bin/publish.sh
   cp packaging/arch/publish-git.sh ../jennifer-git/publish.sh
   chmod +x ../jennifer-bin/publish.sh ../jennifer-git/publish.sh
   ```

   (Re-copy after either canonical script changes, to keep the clones
   current.)

   Each release, refresh `jennifer-bin`:

   ```sh
   ../jennifer-bin/publish.sh
   ```

   The script resolves the newest release from the GitHub API (the
   `/releases/latest/` alias can't be used: every `0.x` tag is a
   pre-release and that alias excludes pre-releases), downloads its
   `PKGBUILD-bin`, syncs `jennifer.install`, regenerates `.SRCINFO`,
   then commits and pushes to `master`; a no-op if the release is
   unchanged. Re-run it after every release, because `-bin` pins
   `pkgver` / `sha256sums` to the tarball. To smoke-test the install
   first, run `makepkg -si` in the clone (the script
   itself does not build).

   `jennifer-git` does **not** need a per-release update: its
   `pkgver()` derives from `git describe`, so AUR users get the new
   version automatically on their next rebuild. Its `publish.sh` is
   optional, run only to refresh the version shown on the AUR page:

   ```sh
   ../jennifer-git/publish.sh
   ```

3. **Publish the Homebrew tap** (best-effort, unsupported macOS). Not
   active yet: the `homebrew-tap` repo has not been created, so skip this
   step until the tap is first published. Same
   shape as the AUR `-bin` publish: the canonical formula lives at
   `packaging/homebrew/jennifer.rb`, copied nowhere - `publish.sh` is
   copied into the `homebrew-tap` clone and run there. It resolves the
   newest release, downloads the source tarball, computes its `sha256`,
   renders `Formula/jennifer.rb`, and pushes. First time only, clone the
   tap as a sibling and copy the script in:

   ```sh
   git clone git@github.com:jennifer-language/homebrew-tap.git ../homebrew-tap
   cp packaging/homebrew/publish.sh ../homebrew-tap/publish.sh
   chmod +x ../homebrew-tap/publish.sh
   ```

   Then, after each release:

   ```sh
   ../homebrew-tap/publish.sh
   ```

   A clean no-op if unchanged. Like AUR, this can't run from GitHub
   Actions without a cross-repo PAT; the manual script needs no secret.
   See `packaging/homebrew/README.md`.

### Post-release

- Move the release's section from `docs/roadmap.md` to the end of
  `docs/milestones.md` (with its `CHANGELOG.md` section, in one commit), mark
  any entry still **Planned** there as moved to the next release, and compact
  it like the earlier shipped entries.
- Open the next release-cycle tracking issue if relevant.

## Smoke test commands

Run on a clean machine after the release is live:

```sh
# Debian / Ubuntu
sudo dpkg -i jennifer_0.14.1_amd64.deb
jennifer version
jennifer-tiny version
echo 'use io; io.printf("ok\n");' | jennifer run -

# Arch
yay -S jennifer-bin   # or paru, or any AUR helper
# (jennifer-git for the built-from-source variant)
jennifer version

# Tarball
tar -xzf jennifer-0.14.1-linux-amd64.tar.gz
cd jennifer-0.14.1-linux-amd64
./jennifer run -
```

## Known manual gaps (not currently CI-automated)

- AUR push (see above).
- Homebrew tap push (see above) - a manual `publish.sh` like AUR, best-effort
  unsupported macOS.
- Snap / Nix flake / `.pacman` standalone artefact - not planned for a
  release: extra packaging formats ship when a user asks and a maintainer
  keeps one green (roadmap, [M35](docs/roadmap.md#m35---multiplatform-promote-macos--windows-to-supported-was-m34)).
- macOS / Windows: the best-effort **unsupported** binaries and the
  Windows `setup.exe` installer (the `build-unsupported` and
  `build-windows-installer` jobs) are CI-automated and attach to the
  Release automatically. Promoting either platform to **supported**
  waits on the platform-portability work tracked separately.
