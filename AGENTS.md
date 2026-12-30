# fabrk

A small Go command-line program: it polls triggers, checks conditions and runs commands, all configured in HCL. `docs/spec.md` says what it must do.

## Structure

```
cmd/fabrk/                 # the commands
cmd/fabrk/screen/          # the screen: rows.go is pure, the rest is Bubble Tea
internal/app/              # wiring: creates the services and connects them
internal/core/             # all interfaces and shared errors
internal/core/model/       # the data
internal/services/         # the implementations, one package each
pkg/                       # reusable parts without knowledge of fabrk
testing/mock/              # fakes of the core interfaces
testing/integration/       # tests of the built program with a fake claude
examples/
```

- **Dependencies point inward:** `cmd` → `internal/app` → `internal/services/*` → `internal/core` → `internal/core/model`. A service never imports another service. `TestDependencyRule` checks this.
- Every implementation has `var _ core.X = (*T)(nil)` and a constructor `New(logger *slog.Logger, <services>, cfg Config) *T`. Services are constructor arguments; settings are in the type's own `Config` in the same file.
- Interfaces are small. A method that only one caller needs goes into that caller's package.
- **fabrk is for everybody.** The Go code knows nothing about Claude or Herdr, knows Linear only in the driver `internal/services/trigger/linear`, and knows GitHub only in the drivers `internal/services/trigger/github` and `internal/services/channel/github` (and in the scope check of `gh` commands in `internal/services/config/hcl`, and in `internal/services/releases/github` for the releases of fabrk itself). A driver knows its service, never the labels, repos or tools of one user: those belong in HCL.
- `docs/configuration.md`, `docs/github.md`, `docs/linear.md`, `docs/manual.md` and `docs/channels.md` name every field, and tests check this. A new field needs a line there.
- A new driver implements `core.Driver` and gets one line in `internal/app/trigger.go` and its own document in `docs/`. A new channel driver implements `core.ChannelDriver`, gets one line in `internal/app/channel.go` and a section in `docs/channels.md`.

## Style

- Shared errors live in `internal/core/errors.go`. Wrap with `fmt.Errorf("context: %w", err)`, match with `errors.Is` or `errors.AsType`, return early.
- `log/slog` with the `*Context` methods only. The logger gets its `service` attribute in the constructor. No secrets in logs.
- No fields, methods or environment variables that exist only for tests.
- Files under `.fabrk/` have mode 0600, folders 0700. JSON files are written to a temp file and renamed.

## Tests

- testify `assert` and `require`, in the same package. Write the failing test first.
- **No test may start a real `claude`, `agy`, `gh` or `hc`.** Tests that run commands set `PATH` to a folder of fakes plus `/usr/bin:/bin`, and `HOME` to a temp folder.

```bash
go build ./...
go vet ./... && golangci-lint run && go test -race ./...
```

## Releases

Every push to `main` that passes the tests is a release: `.github/release.sh` makes the tag, changes `Formula/fabrk.rb` and publishes a GitHub release. Never change the version in the formula by hand.

- The minor version goes up. With `[patch]` in the message of every new commit on `main` only the patch version does; for a PR, put it in the title.
- For any other version, push its tag by hand; the next release goes on from the highest tag.
