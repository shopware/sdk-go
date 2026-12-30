# Changelog & Releases

This repository automates releases from small **changelog fragments**.
Contributors drop one JSON file per user-visible change. A maintainer then runs a
workflow that turns the pending fragments into a release pull request with the new
versions and the release notes. Merging it tags the modules and publishes a GitHub
Release.

```
 feature PR                    release PR                      published
 ┌──────────────┐   merge     ┌────────────────────┐  merge   ┌──────────────────┐
 │ + .changelog │ ──────────▶ │ versions, go.sum,  │ ───────▶ │ module tags and  │
 │   /<id>.json │  Prepare    │ go.work, notes     │ Release  │ GitHub Release   │
 └──────────────┘  release ▸  └────────────────────┘          └──────────────────┘
```

This page describes the fragments and how versions follow from them. The release process,
the tag conventions and the GitHub setup are described in [RELEASING.md](RELEASING.md). The
tooling lives in [`tools/changelog`](../tools/changelog).

---

## For contributors: adding a changelog entry

A fragment is **required** for pull requests whose title type is `feat`, `fix`,
`docs`, or `perf` (enforced by the `Changelog entry required` CI job). It is not
required for `chore`, `ci`, `test`, `style`, or `build`. To bypass in a genuine
edge case, apply the `skip-changelog` label to the PR.

### Create a fragment

Interactive (recommended) — it prompts for module(s), type, and description, and
assumes a **non-breaking** change:

```bash
make changelog-new
```

For a **breaking change** (forces a `major` bump), use the dedicated target:

```bash
make changelog-new-major
```

Non-interactive:

```bash
make changelog ARGS='new --type feature --modules . --description "Add slog-based request logging middleware."'
```

All wrap `go run ./tools/changelog` (see the [Makefile](../Makefile)); you can
also call the tool directly, e.g. `cd tools && go run ./changelog new` (add
`--major` for a major bump). Other targets: `make changelog-validate`,
`make changelog-plan`, `make changelog-gen` (what the next release would contain).

This writes `.changelog/<random-id>.json`. Commit it in your PR. Do not edit or
delete fragments after merge — they are the historical record and are collected
by the next release.

### Fragment schema

```json
{
  "type": "feature",
  "bump": "minor",
  "description": "Add slog-based request logging middleware.",
  "modules": ["."]
}
```

| Field | Required | Meaning |
|-------|----------|---------|
| `type` | yes | Category → note label. One of `feature`, `bugfix`, `documentation`, `dependency`, `release`. |
| `bump` | no | Version increment: `patch`, `minor`, `major`. Defaults from `type` (below). Set `major` only for breaking changes. |
| `description` | yes | Single-line markdown, shown verbatim in the notes. |
| `modules` | yes | Repo-relative module dirs the change affects: `clients/adminapi`, `.` (core), `integrations/gin`. List several for a cross-module change. |

**Type → label / default bump:**

| `type` | Label in notes | Default `bump` |
|--------|----------------|----------------|
| `feature` | **Feature** | minor |
| `bugfix` | **Bug Fix** | patch |
| `documentation` | **Documentation** | patch |
| `dependency` | **Dependency** | patch |
| `release` | **Release** | minor |

### General Highlights

The **General Highlights** section (repo-wide headline notes at the top of a
release — e.g. "the SDK was split into independently versioned modules") is not
driven by changelog fragments. It comes only from optional free text the
maintainer enters when running the *Prepare release* workflow, and is omitted when
left blank. Every fragment belongs to one or more modules and renders under
**Module Highlights**.

### Examples

Single module:

```json
{ "type": "bugfix", "description": "Fix HMAC validation for empty request bodies.", "modules": ["."] }
```

Spanning several modules (one file, listed in each module's notes):

```json
{ "type": "feature", "description": "Support context cancellation end to end.", "modules": [".", "integrations/gin"] }
```

Admin API client change. Core and Gin are released as patches on their own, so list them
only if the change is visible in their API as well:

```json
{ "type": "feature", "description": "Add Sync API helpers.", "modules": ["clients/adminapi"] }
```

---

## How versions are derived

The release contains the fragments added since the previous `release-*` tag.

- A module's next version is its latest tag, bumped by the highest level among its
  fragments.
- A module without fragments is released as a **patch** when a module it depends on is
  released, and its notes say which version it now requires:

  | Fragment for | Released |
  |--------------|----------|
  | `clients/adminapi` | client, core, Gin |
  | `.` (core) | core, Gin |
  | `integrations/gin` | Gin |

- A released module requires the newest version of its dependencies: the one released
  with it, or else the latest tag. The examples are updated too.
- A **major** bump stops the preparation. Major versions need a manual `/vN` module-path
  migration (see [RELEASING.md](RELEASING.md#major-versions-v2)).
- Without fragments there is nothing to release.

Dependency updates by Dependabot (`chore(deps)`) do not require a fragment, so they do not
cause a release. To ship them, add a `dependency` fragment.

Run `make changelog-plan` to see the result for the current branch.

Fragments stay in `.changelog/` after the release (append-only history). An optional
cleanup PR can delete old ones without changing any later release.

---

## Adding a new module to the tooling

Follow the checklist in [RELEASING.md → Adding a new module](RELEASING.md#adding-a-new-module).
For the release tooling, register the module in the `Modules` registry in
[`tools/changelog/changelog.go`](../tools/changelog/changelog.go) (dir, import
path, tag prefix, and `DependsOn`). The registry order is the tagging order, so
place the module **after** every module in its `DependsOn` (a unit test enforces
this). A module that was never tagged starts from `v0.0.0`, so its first release
is `v0.1.0` (`feature`) or `v0.0.1` (`bugfix`).
