# Contributing to pgview

Thank you for your interest in pgview. Contributions are welcome — bug reports,
feature ideas, documentation improvements, and code changes all help.

**All communication happens through GitHub Issues and Pull Requests.**
There is no Slack, Discord, or email list. This keeps the conversation
searchable and visible to everyone.

---

## Table of Contents

- [Code of Conduct](#code-of-conduct)
- [How to report a bug](#how-to-report-a-bug)
- [How to suggest a feature](#how-to-suggest-a-feature)
- [Development setup](#development-setup)
- [Making a pull request](#making-a-pull-request)
- [CI checks](#ci-checks)
- [Code style](#code-style)
- [Project structure](#project-structure)

---

## Code of Conduct

Be respectful and constructive. Harassment of any kind will not be tolerated.

---

## How to report a bug

1. Search [existing issues](https://github.com/sibasismukherjee/pgview/issues)
   first — the bug may already be known.
2. Open a new issue and include:
   - pgview version (`pgview -version`)
   - Operating system and terminal emulator
   - PostgreSQL version (if relevant)
   - Steps to reproduce
   - What you expected vs. what happened
   - Any error output or screenshots

---

## How to suggest a feature

Open an issue with the label **enhancement** and describe:
- The problem you're trying to solve (not just the solution)
- The proposed behaviour, with examples
- Any trade-offs or alternatives you considered

Features are more likely to land if they align with the core goal: a fast,
keyboard-driven PostgreSQL viewer that stays out of the way.

---

## Development setup

### Prerequisites

| Tool | Version | Install |
|------|---------|---------|
| Go | ≥ 1.25 | https://go.dev/dl/ |
| golangci-lint | latest | https://golangci-lint.run/usage/install/ |

A running PostgreSQL instance (local or via a proxy) is needed for manual
testing; the automated tests are unit tests and do not require one.

### Developing on Windows

pgview does not ship a Windows binary; users run it from WSL2. The code base
does build and test on Windows, so you can develop from there using Cygwin or
Git Bash with the regular Windows Go toolchain:

- `make build` writes `bin/pgview.exe`. Without `make`, run `go build -o bin/ .`
- Go resolves `~` from `%USERPROFILE%`, not from Cygwin's `$HOME`. Your config is
  in `C:\Users\<you>\.pgview\`, even when the Cygwin home is somewhere else.
- `go test -race` needs a C compiler (cgo). Plain `go test ./...` does not, and CI
  runs the race detector on every PR.
- Check the shipped platforms before pushing:
  `GOOS=linux go vet ./... && GOOS=darwin go vet ./...`

Keep the code portable: use `os.Stdin.Fd()` rather than `syscall.Stdin`,
`filepath.Join` for paths, and `setTestHome` in TUI tests that need a home
directory. `.gitattributes` keeps LF line endings on every platform.

### Clone and build

```bash
git clone https://github.com/sibasismukherjee/pgview.git
cd pgview
go mod download
make build          # produces ./pgview binary
```

### Run tests

```bash
make test           # go test -race -count=1 ./...
```

Integration tests need PostgreSQL, and pgBouncer in transaction mode for the
query timeout tests (skipped when `PGBOUNCER_ADDR` is not set):

```bash
PGHOST=localhost PGPORT=5432 PGBOUNCER_ADDR=localhost:6432 \
  go test -tags integration ./internal/db/... ./internal/tui/...
```

### Run the linter

```bash
make lint           # golangci-lint run
```

### Install locally

```bash
make install        # go install — places binary in $(go env GOPATH)/bin
```

---

## Making a pull request

1. **Open an issue first** for anything beyond a trivial fix.
   Discuss the approach before writing code.

2. Fork the repo and create a branch from `main`:
   ```bash
   git checkout -b feat/short-description
   ```

3. Write your code. Follow the [Code style](#code-style) guidelines.

4. Add or update tests. PRs that reduce test coverage will not be merged.

5. Make sure all CI checks pass locally before pushing:
   ```bash
   make test
   make lint
   make build
   ```

6. Push your branch and open a PR against `main`. Fill in the PR template:
   - **What** — a concise description of the change
   - **Why** — the motivation or linked issue
   - **How tested** — which tests cover the change

7. Address review feedback. Keep commits focused; squash fixups before the
   PR is merged.

### Documentation checklist

For every user-visible change, update in the same PR:

- `README.md` and `.github/wiki/`
- `CHANGELOG.md`, under `[Unreleased]`
- `RELEASE.md`, under `Unreleased`: highlights and upgrade notes only
- `.github/pgview-features.yml`, for a new feature
- The [demo recording](#demo-recording), if it shows the changed feature or should show the new one

The [documentation site](https://sibasismukherjee.github.io/pgview.html) is in
[its own repository](https://github.com/sibasismukherjee/sibasismukherjee.github.io).
Merging to `main` syncs the feature cards, version, logo, demo GIF, and the
releases in `RELEASE.md`, so keep the layout of that file. Everything else in `pgview.html` and `try-pgview.html` (flags, key bindings, guides) is
written by hand and needs its own PR there.

For a release, rename `Unreleased` to the version in `CHANGELOG.md` and
`RELEASE.md`, and add the date, binaries, and links. The GitHub release text is
taken from `CHANGELOG.md`.

### Demo recording

`assets/demo.gif` is recorded with [VHS](https://github.com/charmbracelet/vhs)
from the scenes in `demo/recording/scenes/`. To update it:

1. Change a scene, or add a file and list it in `demo/recording/demo.tape`.
   Use `Wait+Screen /text/` after each step that changes the screen: if the
   text does not appear, the recording fails and shows the screen.
2. Run `make demo-gif`, or `bash demo/recording/record.sh` without `make`. It
   builds pgview from your working tree and records it against a fresh database
   with `demo/seed.sql`. Only Docker or Podman is needed.
3. Watch the GIF and commit it together with the scene.

Each new GIF stays in the git history, so record once per PR, not per commit.

### What makes a good PR

- Solves one problem (not three)
- Has tests for the new behaviour
- Does not introduce new linter warnings
- Keeps the binary size and startup time small

---

## CI checks

Every PR must pass three GitHub Actions workflows:

| Workflow | What it does |
|----------|-------------|
| **Build** | `go build ./...` — the code must compile |
| **Test** | `go test -race -count=1 ./...` — all tests must pass |
| **Lint** | `golangci-lint run` — no new lint warnings |

These run automatically on every push to a PR branch. You can see their status
directly on the PR page.

---

## Code style

- Follow standard Go conventions (`gofmt`, `goimports`).
- Keep functions short and focused. If a function needs a long comment to
  explain what it does, consider splitting it.
- No `init()` functions.
- Error strings are lower-case and do not end with a period (Go convention).
- TUI-related code lives in `internal/tui/`. Keep each view in its own file
  (`tableview.go`, `dataview.go`, etc.).
- Database queries live in `internal/db/client.go`. Never construct raw SQL strings in the TUI layer — use `pgIdent()` for identifier quoting and `sqlLiteral()` for value quoting.
- Filter SQL generation lives in `internal/tui/filter.go`. SQL completion lives in `internal/tui/completion.go` and `context.go`.
- Database work that can take long goes through `runInBackground` in `internal/tui/operation.go`. Undo statements are built in `restore.go` and `cascade.go`.
- Compare typed characters with `typed(event)`, not `event.Rune()`, which is also set for `Ctrl` with a letter.

---

## Project structure

```
pgview/
├── main.go                  Entry point — flag parsing, prompts, connects to DB
├── addconnection.go         `pgview add-connection` subcommand
├── Makefile                 Build, install, test, lint targets
├── CHANGELOG.md             All changes, per release
├── RELEASE.md               Summary and upgrade notes per release
├── demo/                    Demo kit: database, seed data, start script
│   └── recording/           Scenes and script for assets/demo.gif
├── internal/
│   ├── config/
│   │   ├── connections.go   Saved connection profiles
│   │   └── bookmarks.go     Saved queries
│   ├── db/
│   │   ├── client.go        PostgreSQL connection, Query, Exec, TableInfo
│   │   ├── timeout.go       Query timeout
│   │   └── client_test.go
│   └── tui/
│       ├── app.go           App struct, layout, cmdBar, header/footer helpers
│       ├── theme.go         Colour palette, OID constants, hotkey strings
│       ├── connectionpicker.go  Connection picker and add/edit form
│       ├── tableview.go     Table list page
│       ├── dataview.go      Data rows page with filter prompt and cell viewer
│       ├── gridstate.go     Filters and sort order → WHERE and ORDER BY
│       ├── filterbar.go     Filter builder
│       ├── filter.go        Filter DSL parser → SQL WHERE fragment
│       ├── context.go       SQL clause detection, operator type-matching
│       ├── completion.go    Tab-completion engine for the SQL editor
│       ├── descview.go      Column describe page
│       ├── sqlview.go       SQL editor with history panel
│       ├── help.go          Help screen; add new keys here as well
│       ├── rowview.go       Row viewer and editor
│       ├── planview.go      Query plan view
│       ├── bookmarks.go     Save and search bookmarks
│       ├── restore.go       Audited writes and their restore SQL
│       ├── sqlparse.go      SQL tokenizer for restore SQL
│       ├── filter_test.go
│       ├── context_test.go
│       ├── completion_test.go
│       └── helpers_test.go
└── .github/
    ├── ISSUE_TEMPLATE/      Bug report and feature request forms
    ├── pull_request_template.md
    └── workflows/
        ├── build.yml
        ├── ci.yml
        └── lint.yml
```
