# Codex Router Architecture

Codex Router is a local Go executable that applies manual or optional automatic model and reasoning-effort selections at turn boundaries. The original Codex executable owns execution, authentication, tools, permissions, and conversation storage. Hosted assessment uses direct HTTPS requests from the router.

## Repository tree

```text
.
├── .gitattributes
├── .github/
│   ├── release/
│   │   └── v1.0.0.md
│   ├── rulesets/
│   │   ├── main-checks.json
│   │   └── main-owner.json
│   ├── scripts/
│   │   ├── release.cjs
│   │   └── release.test.cjs
│   ├── MAINTAINERS.md
│   └── workflows/
│       ├── build.yml
│       ├── macos.yml
│       ├── release.yml
│       ├── review.yml
│       └── test.yml
├── .gitignore
├── ARCHITECTURE.md
├── CONFIGURATION.md
├── CONTRIBUTING.md
├── README.md
├── ROUTING-RESEARCH.md
├── Taskfile.yml
├── go.mod
├── go.sum
├── cmd/
│   └── codex-router/
│       ├── main.go
│       ├── main_test.go
│       └── main_windows_test.go
└── internal/
    ├── appserver/
    │   ├── adapter.go
    │   ├── adapter_test.go
    │   ├── cancellation.go
    │   ├── catalog.go
    │   ├── intelligence.go
    │   ├── intelligence_test.go
    │   ├── relay.go
    │   ├── relay_test.go
    │   ├── session.go
    │   ├── turn.go
    │   ├── turn_routing.go
    │   └── turn_routing_test.go
    ├── atomicfile/
    │   ├── write.go
    │   └── write_test.go
    ├── codex/
    │   ├── arguments.go
    │   ├── arguments_test.go
    │   ├── discovery.go
    │   ├── discovery_test.go
    │   ├── job_windows.go
    │   ├── remote_other.go
    │   ├── remote_windows.go
    │   ├── remote_windows_test.go
    │   ├── run.go
    │   └── socket_windows.go
    ├── config/
    │   ├── assessment.go
    │   ├── assessment_test.go
    │   ├── config.go
    │   ├── config_test.go
    │   ├── credentials.go
    │   ├── credentials_other.go
    │   ├── credentials_windows.go
    │   ├── credentials_windows_test.go
    │   ├── defaults.json
    │   ├── intelligence.go
    │   ├── intelligence_test.go
    │   ├── preferences.go
    │   ├── profiles.go
    │   └── profiles_test.go
    ├── intelligence/
    │   ├── decisions.go
    │   ├── decisions_test.go
    │   ├── http.go
    │   ├── lock_unix.go
    │   ├── lock_windows.go
    │   ├── manager.go
    │   ├── manager_test.go
    │   ├── quota.go
    │   ├── quota_test.go
    │   ├── state.go
    │   └── status.go
    ├── process/
    │   ├── process_unix.go
    │   ├── process_windows.go
    │   └── result.go
    ├── routing/
    │   ├── catalog.go
    │   ├── classification.go
    │   ├── config.go
    │   ├── demand.go
    │   ├── demand_test.go
    │   ├── policy.go
    │   └── policy_test.go
    ├── tui/
    │   ├── menu.go
    │   ├── menu_test.go
    │   ├── terminal_other.go
    │   ├── terminal_windows.go
    │   └── view.go
    └── winsetup/
        ├── cleanup_windows.go
        ├── discovery_windows.go
        ├── files_windows.go
        ├── install_windows.go
        ├── launch_windows.go
        ├── launch_windows_test.go
        ├── path_windows.go
        ├── settings.go
        ├── settings_test.go
        ├── setup_other.go
        ├── setup_windows.go
        ├── setup_windows_test.go
        └── uninstall_windows.go
```

## Runtime

The entry point separates setup, terminal settings and native launch. `internal/tui` owns the configuration screen. It reads the attached Windows console with echo disabled and restores the original console modes on exit. `internal/codex` owns the native client lifecycle.

`internal/config/defaults.json` is embedded during the build. The configuration adapter translates the installed JSON into internal routing and provider types. It validates the assessment labels, provider settings and execution profiles. Native executable paths come from the installation record. The credential store uses Windows DPAPI in current-user scope. It restricts the temporary file to the current account before writing ciphertext and replacing `%LOCALAPPDATA%\CodexRouter\credentials.dat`. The [configuration guide](CONFIGURATION.md) describes the fields and user-facing controls.

Both client paths enter the same relay in `internal/appserver`. It owns the App Server wire format, catalog requests, and connection-local session state. The relay passes structured inputs to `internal/routing`, which depends only on the Go standard library. `internal/process` supplies the native process primitives used by launch and relay.

The router starts the original Codex processes with the working directory and inherited environment, excluding intelligence credentials. For the supported local VS Code launch, it selects the extension’s bundled executable when configured. The Windows terminal path selects native Codex and attaches it to the same console. App Server launches without active routing configuration and CLI modes outside the interactive launcher use native passthrough.

```mermaid
flowchart LR
    Client["VS Code or stdio App Server client"] <-->|JSONL| Router["Codex Router"]
    TUI["Native Windows Codex TUI"] <-->|Private Unix socket| Router
    Router <-->|JSONL| Codex["Original Codex App Server"]
    Config["Installed routing configuration and protected keys"] --> Router
    Router <-->|Task and bounded context| Intelligence["Demand assessment"]
    Intelligence <-->|HTTPS| Providers["Groq or Gemini Decisions"]
    Intelligence <-->|Health and quotas| State["Per-user cache"]
    Router <-->|Classification or demand and decision| Policy["Deterministic routing policy"]
```

## Turn routing

Both clients send new prompts through the same `turn/start` handler. The relay resolves user controls before it considers sending text to an intelligence provider.

```mermaid
flowchart TD
    VSCode["VS Code"] -->|stdio| Relay["App Server relay<br/>Read prompt and thread state"]
    Terminal["Windows Codex terminal"] -->|Private Unix socket| Relay
    Relay --> Controls{"Which control applies?"}
    Controls -->|Directive or session pin| Manual["Resolve the requested model and effort"]
    Controls -->|Named classification| Profile["Load the configured task profile"]
    Controls -->|Ordinary text| Eligible{"Key available<br/>and turn eligible?"}
    Eligible -->|No| Native["Keep native settings"]
    Eligible -->|Yes| Assess["Assess demand from the prompt<br/>and bounded thread context"]
    Assess --> Providers["Groq or Gemini Decisions<br/>Try the fallback once if eligible"]
    Providers -->|Abstention or unavailable| Native
    Profile --> Policy["Deterministic policy<br/>Select a model and reasoning effort"]
    Providers -->|Validated demand| Policy
    Manual --> Catalog
    Policy --> Catalog{"Pair allowed by the active<br/>Codex model catalog and policy?"}
    Catalog -->|Unavailable directive or pin| Error["Return an error to the client"]
    Catalog -->|No eligible policy route| Native
    Catalog -->|Validated selection| Apply["Set model and effort<br/>Preserve collaboration mode"]
    Apply --> Send["Forward the task with its original thread ID"]
    Native --> Send
    Send --> Codex["Original Codex App Server"]
```

The relay obtains a provider-scoped `model/list` snapshot. It tracks thread settings, requested selections, accepted pins and completed classification context. The deterministic policy uses this state and the catalog to validate a requested pair or translate a classification or demand into a supported route.

The relay removes recognized control prefixes and adjusts structured text offsets. When a collaboration mode is present, it updates the model and effort in both representations and preserves the remaining settings. See the [configuration guide](CONFIGURATION.md) for precedence and session lifecycle.

The relay forwards ordinary requests, responses, notifications, and cancellation. Its internal catalog replies stay within the relay. When a protocol stream closes, the relay allows Codex time to exit, drains final output, and propagates the child’s exit status. Router diagnostics use stderr.

## Hosted assessment

The relay checks manual controls, session pins and native precedence before invoking the assessor. Each eligible request contains one text item and at most one preceding completed user message. The relay keeps this context in the thread's existing bounded session record. It clears unavailable history on resume, interruption, closure and eviction. It never reads project files for assessment.

`internal/intelligence` implements the assessor interface. It validates the provider's typed answer and returns a demand label to the relay. The provider adapter has no authority to select an execution model.

The provider manager tracks quota usage under an OS file lock before dispatch and reconciles reported usage afterward. Its per-user cache contains counters, reset times and status codes. The lock is released before network calls. A shared deadline bounds inference and catalog validation. The relay reads ahead to cancel pending HTTP requests while retaining a single ordered writer. A cancelled pending turn receives a local error before dispatch. Active Codex turns retain native cancellation.

## Windows terminal launcher

Each console invocation creates its own Unix socket in an owner-only directory under Windows Local AppData. The launcher listens before starting the native TUI with the socket address. WebSocket text messages map to the same stdio relay used by VS Code. The launcher rejects browser-origin and authorization headers and accepts one connection at a time on each private socket.

The initial connection and shutdown have deadlines. An established connection can stay idle or run a turn without a session deadline. A Windows job owns the TUI, the App Server, and their job-managed descendants. The launcher closes the connection and removes the socket on exit. Windows closes the job if the launcher is forcibly terminated, though a stale socket file or its directory can remain when Windows skips application cleanup.

The WebSocket framing uses `github.com/coder/websocket`. Windows access controls and job supervision use `golang.org/x/sys/windows`.

## Windows setup

An executable outside its registered installation path runs setup when launched without arguments. The registered executable starts the native Codex terminal. `internal/winsetup` serializes changes with a setup lock and records ownership in `%LOCALAPPDATA%\CodexRouter\installation.json`. It records the previous extension setting and whether it added a PATH entry. The installer writes the registration first and rolls back completed changes on failure. The config package prepares the [installed configuration](CONFIGURATION.md#routing-and-intelligence-data) for setup and upgrades.

The uninstaller uses the registration to reverse its edits and remove managed files. It moves the running executable out of command lookup before returning. A bounded cleanup process removes the renamed file after exit.

See the [installation guide](README.md#install-on-windows) for setup and the [contributor guide](CONTRIBUTING.md) for builds.
