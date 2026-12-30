# Releasing

This repository is a **multi-module Go workspace**. Each module is versioned and
released independently. See [ADR 0001](adr/0001-multi-module-repository-structure.md).

> **In short:** feature PRs add `.changelog/*.json` fragments and never touch versions.
> A maintainer runs **Actions → Prepare release**, reviews the generated pull request and
> merges it. Merging publishes the release. How to write fragments is described in
> [CHANGELOG_AND_RELEASES.md](CHANGELOG_AND_RELEASES.md).

## Modules

| Module                | Import path                                          | Tag prefix             |
|-----------------------|------------------------------------------------------|------------------------|
| Core SDK              | `github.com/shopware/sdk-go`                     | `vX.Y.Z`                  |
| Gin integration       | `github.com/shopware/sdk-go/integrations/gin`    | `integrations/gin/vX.Y.Z` |
| Admin API client      | `github.com/shopware/sdk-go/clients/adminapi`    | `clients/adminapi/vX.Y.Z` |

The `examples/*` modules are not published and carry no tags.

## Tagging convention

Go derives the module version from a tag whose prefix is the module's path **inside the
repository**:

- Core: `git tag -a v1.0.0 -m "sdk-go v1.0.0"`
- Gin integration: `git tag -a integrations/gin/v1.0.0 -m "integrations/gin v1.0.0"`
- Admin API client: `git tag -a clients/adminapi/v1.0.0 -m "clients/adminapi v1.0.0"`

Use annotated (`-a`) or signed (`-s`) tags. A tag is permanent: once a version has been
pushed (and fetched by the Go proxy), it cannot be moved or reused — fix mistakes with
a new patch version.

A module is released when it changed or when a module it depends on is released. In the
second case it gets a patch version that requires the new dependency; otherwise
`go get .../integrations/gin@latest` would keep installing the old core. It does not work
the other way round: an integration release does not cause a core release, and a core
release does not cause a client release.

### Major versions (v2+)

Go requires the major version suffix in the module path for `v2` and above. Before
tagging `v2.0.0` of a module, its `go.mod` module path must end with `/v2`, e.g.:

```
module github.com/shopware/sdk-go/integrations/fiber/v2
```

then tag `integrations/fiber/v2.0.0`. The same applies to the core module.

Major versions are not automated. CI rejects a breaking change until a maintainer sets the
label `major-release`, because from its merge on no module can be released with the
workflows. To publish a major version:

1. Release everything else first with the normal workflow, so that the major fragment is the
   only one left.
2. Merge the breaking PR. It contains a `major` fragment, the new module path with all
   imports, the updated modules that depend on it, and the new `ImportPath` in the `Modules`
   registry in `tools/changelog/changelog.go`.
3. Tag the module, and every other module that changed with it, on the merge commit.
4. Create the [GitHub Release](#github-releases) with its `release-YYYY-MM-DD` tag on the
   same commit. This tag marks the fragments as released; without it, the workflows stay
   blocked.

## Dependency order

The modules depend on each other in one direction only
([ADR 0003](adr/0003-admin-api-client-module.md)):

```
clients/adminapi  ←  sdk-go (core)  ←  integrations/gin  ←  examples/*
```

The client never imports the core, and the core never imports an integration.
All tags of a release point at the same commit, and its `go.mod` files require exactly the
versions released with it. The tags are pushed in one atomic operation, so there is no
moment when a module requires a version that does not exist.

## Release workflow

1. **Feature PRs** contain code and a changelog fragment. They do not change the versions
   of this repository's modules in `go.mod`, and they do not add a `replace`: `go.work`
   builds everything from local source.
2. **Prepare.** Run **Actions → Prepare release → Run workflow**, optionally with text for
   the *General Highlights*. The workflow opens the pull request `chore(release): …` from
   the branch `release/next`. It contains everything the release needs in one commit:

   | File | Change |
   |------|--------|
   | `go.mod` of the released modules and the examples | `require` the new versions |
   | `go.sum` | checksums of the new versions, computed before they are published |
   | `go.work` | a `replace` for each new version, see [below](#the-replace-directives-in-gowork) |
   | `.release/manifest.json` | the versions to tag |
   | `.release/notes.md` | the release notes, also shown in the PR description |

3. **Review and merge** it like any other PR. Do not edit the branch by hand. To change the
   release, merge a PR with another fragment into `main`; the release PR is rebuilt on every
   push to `main`. GitHub only allows merging it when it is based on the latest `main`, and
   the CI job *Release PR is consistent* verifies its content. A rebuild does not dismiss an
   approval, so check the versions in the title again before merging.
4. **Publish.** Merging starts the **Release** workflow. It verifies the merge commit, tags
   every module and the umbrella release on it, creates the
   [GitHub Release](#github-releases) and requests the new versions from
   `proxy.golang.org`.

To cancel a release, close the pull request.

### When something fails

- **The Release workflow failed.** Re-run it. Either all tags were pushed or none, and
  existing tags are left alone.
- **The release commit does not verify.** Nothing was tagged. Run *Prepare release* again
  and merge the new PR. If only checksums changed, merging does not start the Release
  workflow; the PR description then asks you to start it with **Run workflow**.
- **Prepare release failed.** Nothing was changed. A build error such as `undefined: ...`
  usually means that a module uses new code of another module that has no fragment and is
  therefore not released: add the missing fragment.
- **A published version is broken.** Release a new patch version. Tags are never moved.

### Without the workflows

A maintainer who may create release tags can do the same from a clean, up-to-date checkout:

```bash
git switch -c release/next origin/main
make release-prepare                  # writes the files listed above
git add --all && git commit -m "chore(release): ..."
# open a PR, merge it, then:
git switch main && git pull
make changelog ARGS="publish"         # verifies and lists the tags
make changelog ARGS="publish --push"  # creates and pushes them
```

Then create the GitHub Release for the `release-*` tag with `.release/notes.md` as its
description.

### One-time GitHub setup

`main` accepts only pull requests, and the *Release tags* ruleset restricts who may create
tags. The workflows therefore use a GitHub App instead of `GITHUB_TOKEN`:

1. Create a GitHub App with the repository permissions **Contents: write** and
   **Pull requests: write**, and install it on this repository only.
2. Add the app to the bypass list of the *Release tags* ruleset. It needs **no** bypass for
   `main`.
3. Create the environment `release`, limited to the branch `main`, with the variable
   `RELEASE_APP_CLIENT_ID` and the secret `RELEASE_APP_PRIVATE_KEY`.
4. Add *Release PR is consistent*, *Validate changelog fragments*, *Changelog entry
   required* and *Lint (tools)* to the required status checks.
5. Create the labels `skip-changelog` and `major-release`.

## Local development & `go.work`

Local development uses the committed [`go.work`](../go.work). It lists every module of
the repository in `use`, so builds and tests always run against the local source. No
module `go.mod` carries a `replace` directive: it would reach consumers.

### The `replace` directives in `go.work`

Go still reads the `go.mod` of every version a module lists in `require` to build the
module graph. The release PR requires versions that are not tagged yet, so Go cannot
download them, and the PR adds a `replace` for each:

```
replace github.com/shopware/sdk-go v1.4.0 => .
```

They stay in `go.work` after the release, where they have no effect: the workspace uses the
local source anyway. The next release replaces them. Do not edit them by hand.

The only `replace` to add yourself is for a **new module** that another module requires
before its first release. Pin the exact version: Go rejects a versionless `replace` for a
module that is already in `use`.

## GitHub Releases

In addition to the Go module tags above, every release gets a single **umbrella
GitHub Release** covering all modules released that day. The umbrella tag is not a
Go module version — Go tooling ignores it; it exists only for release notes.

### Tag naming

- One release per day: `release-YYYY-MM-DD`, e.g. `release-2026-07-08`.
- Several releases on the same day: append a sub-release counter after a dot,
  e.g. `release-2026-07-08.2` for the second release of that day.

### Release title

`Release (YYYY-MM-DD)` — matching the tag, including the sub-release counter:
`Release (2026-07-08.2)`.

### Release description

The body lists every module released under a **Module Highlights** heading. Each
entry names the module import path with its new version, followed by one bullet
per change, labeled **Feature**, **Bug Fix**, **Documentation**, **Dependency**, or **Release**:

```markdown
## Module Highlights

* `github.com/shopware/sdk-go`: v1.1.0
  * **Feature**: Add slog-based request logging middleware.
  * **Bug Fix**: Fix HMAC validation for empty request bodies.
* `github.com/shopware/sdk-go/integrations/gin`: integrations/gin/v1.0.1
  * **Documentation**: Document router group usage.
```

## CI

`.github/workflows/ci.yml` runs lint, test, vulnerability scan, benchmarks and build per
module via a matrix. Coverage gating runs for the core module and `clients/adminapi`. It also validates
changelog fragments and checks that a release PR is up to date. `.github/workflows/changelog.yml`
requires a fragment on user-visible PRs.

## Adding a new module

A new module (for example `integrations/fiber` or `clients/storeapi`) is added in its
own PR, before the code that uses it:

1. Create `<path>/go.mod` with `module github.com/shopware/sdk-go/<path>` and the
   same `go` directive as the other modules, plus `README.md` and a copy of `LICENSE`
   (pkg.go.dev looks for a license in each module).
2. Add it to `use` in [`go.work`](../go.work). Until its first tag exists, a module
   that requires it needs a `replace` (see
   [The `replace` directives in `go.work`](#the-replace-directives-in-gowork)).
3. Register it in CI and tooling:
   - the module matrices in `.github/workflows/ci.yml` (lint, vuln, test, benchmarks,
     build);
   - `MODULES` in `.github/scripts/ci.sh` (also used by `compatibility.yml`);
   - the `vet` loop in the `Makefile`;
   - the `go_modules` directories in `.github/dependabot.yml`;
   - the `Modules` registry in `tools/changelog/changelog.go`, after the modules it
     depends on (see [CHANGELOG_AND_RELEASES.md](CHANGELOG_AND_RELEASES.md#adding-a-new-module-to-the-tooling)).
4. Document it: the [Modules](#modules) table and [Tagging convention](#tagging-convention)
   above, the architecture tree in the [README](../README.md), and an ADR when the
   module changes the dependency direction.
5. Decide the first version: start at `v0.x` while the API may still change, and reach
   `v1.0.0` before a stable module exposes its types in its public API.
6. Add a changelog fragment for it. A module without any tag is only released when a
   fragment names it, never because a dependency was released.
