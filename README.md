# Codex Router

Codex Router selects a model and reasoning effort for eligible text prompts in Codex CLI and the official VS Code extension. Both integrations support local use on Windows x64.

The Linux x64 and macOS ARM64 builds provide the App Server relay over standard input and output. The installer, configuration menu and interactive CLI routing require Windows.

## Install on Windows

1. Install Codex CLI or the official Codex extension for VS Code.
2. Download `codex-router.exe` and `SHA256SUMS` from the same GitHub release. Check the executable before opening it.
3. Wait for **Setup complete**, then press Enter to close the installer.
4. Open a new terminal and run `codex-router --config`. Start with Off to check [manual routes](CONFIGURATION.md#manual-routes). For automatic routing, add at least one provider key and select Automatic. Review [data sharing and charges](CONFIGURATION.md#provider-keys) first.
5. Run `codex-router` or reload the VS Code window and use the Codex extension.

## Verify a download

In PowerShell, compare the hash of the executable with its entry in `SHA256SUMS`. Run the installer only if the hashes match.

```powershell
Get-FileHash .\codex-router.exe -Algorithm SHA256
Select-String -Path .\SHA256SUMS -Pattern ' \*codex-router\.exe$'
```

For build provenance, use GitHub CLI with the repository name from the release page. Replace `OWNER` with the publishing account.

```powershell
gh attestation verify .\codex-router.exe --repo OWNER/codex-router
```

## Commands

| Command | Action |
| --- | --- |
| `codex-router` | Start the native interactive Codex session. |
| `codex-router resume <id>` | Resume a conversation by thread ID. |
| `codex-router --config` | Open the configuration menu. |
| `codex-router --status` | Check provider availability and fallback. Add `--json` for scripts. |
| `codex-router --help` | List commands. |
| `codex-router --reinstall` | Refresh client paths and preserve routing settings. |
| `codex-router --uninstall` | Remove the router and saved credentials. |

Other Codex arguments pass through. Use `codex` to launch the original CLI directly.

## Update or remove

Close VS Code and routed terminal sessions before setup. To update the executable, run the newly downloaded copy. See [configuration and upgrades](CONFIGURATION.md#routing-and-intelligence-data) for how setup handles existing settings.

Uninstallation restores the user PATH and VS Code setting managed by setup. It removes the saved keys, router files and provider cache. After removal, Windows cannot resolve `codex-router`, including `codex-router --uninstall`. Reload VS Code to use its native Codex integration.

## Documentation

- [Configuration and routing](CONFIGURATION.md)
- [Architecture](ARCHITECTURE.md)
- [Routing research and factory defaults](ROUTING-RESEARCH.md)
- [Contributing](CONTRIBUTING.md)
- [MIT License](LICENSE)
