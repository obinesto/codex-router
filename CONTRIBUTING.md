# Contributing to Codex Router

Use Go 1.24 or later for development. [Task](https://taskfile.dev/docs/installation) provides build shortcuts.

## Submit a change

1. Fork the repository and create a branch for your change.
2. Run `task check` locally. Open a pull request against `main` and describe the change and how you tested it.
3. Review the four [platform checks](#platform-tests) on the pull request. A failed check blocks merging. Push a fix to your branch to run the checks again.
4. Once the checks pass, the repository owner reviews the change and decides whether to approve and merge it. New commits require another approval.

Only the repository owner can update `main` or merge pull requests.

## Build and verify

| Command | Result |
| --- | --- |
| `task build` | Build all three local targets listed below. |
| `task build:windows` | Build Windows x64 to `dist/codex-router.exe`. |
| `task build:linux` | Cross-compile Linux x64 to `dist/codex-router-linux-amd64`. |
| `task build:darwin` | Cross-compile macOS ARM64 to `dist/codex-router-darwin-arm64`. |
| `task check` | Run the Go tests and vet on the current host. |

`darwin` is Go's platform name for macOS. Cross-compilation verifies compilation for that target. Runtime and installation support are described in the [architecture](ARCHITECTURE.md).

To work without Task, run `go test ./...` and `go vet ./...` from the repository root. On Windows, run `go build -trimpath -o dist/codex-router.exe ./cmd/codex-router` for a native build.

## Platform tests

The [platform workflow](.github/workflows/test.yml) runs on pushes to `main` and pull requests targeting `main`. Select **Actions → Platform tests → Run workflow** to check a branch manually.

- Windows x64, Windows ARM64 and Linux x64 run the Go suite and vet on native runners.
- `darwin/arm64 build` cross-compiles the macOS executable on Linux. For runtime checks, start [Native macOS tests](.github/workflows/macos.yml) manually from Actions.

Run `go test -count=1 -v ./cmd/codex-router` locally to exercise a temporary build. The [executable test](cmd/codex-router/main_test.go) checks help, JSON status, invalid arguments and a routed turn against a synthetic App Server. It verifies the selected pair, forwarded text, thread ID and child exit code.

The [Windows command test](cmd/codex-router/main_windows_test.go) launches the compiled executable with `--config` in a pseudoconsole. It resizes the menu from 24×5 to 80×24, opens Help and exits using the keyboard. The [layout tests](internal/tui/menu_test.go) cover six additional screen sizes. These checks use disposable settings and require no Codex account or provider keys.

Live Codex CLI and VS Code acceptance require separate checks. Public releases include the Windows x64 executable. Linux and macOS builds are available for local development.

## Change routing defaults

Before editing [defaults.json](internal/config/defaults.json), read the [routing research](ROUTING-RESEARCH.md) for the evidence behind the model, effort and assessment choices. The [configuration guide](CONFIGURATION.md#routing-and-intelligence-data) defines the shared build and installation schema.

For development fixtures, set `CODEX_ROUTER_CONFIG` to an absolute path to a separate configuration file. A fixture can also supply native executable paths. Test provider adapters with synthetic inputs and mock responses. Keep credentials out of committed files.

## Source layout

See the [repository tree](ARCHITECTURE.md#repository-tree) and [runtime design](ARCHITECTURE.md#runtime) for package ownership.

Keep command dispatch at the entry point. Put native launch changes in `internal/codex`, and put protocol changes in `internal/appserver` so VS Code and the terminal use the same behavior. Keep routing policy independent from both, and colocate Go tests with the package whose behavior they cover. [Go module layout guide](https://go.dev/doc/modules/layout)

Organize folders around responsibilities that form a Go package. Keep related implementation and tests in the same package directory. When a test covers one source file or responsibility, use matching names such as `turn_routing.go` and `turn_routing_test.go`. Go discovers tests from files ending in `_test.go`. Use platform suffixes and build constraints for OS-specific code, and run `gofmt` on changed Go files.

Prefer the standard library in production and explain any new runtime dependency in the change description.

## Review a change

- Check the normal client entry point and the failure path. Routing changes should cover mismatched or unavailable catalog entries and preserve ordinary turns, replies, and unrelated settings.
- Review process changes for shutdown in both directions, final output and original process exit status. The stdio relay gives Codex a short grace period once a protocol stream closes. Active turns keep running while both streams remain connected.
- Keep protocol stdout machine-readable. Put router diagnostics on stderr and omit prompt and credential contents from diagnostics and fixtures.
- Record the tested Codex versions, clients, platforms and outstanding checks when behavior changes. Treat a cross-build as a compile check for that target.
