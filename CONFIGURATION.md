# Configuration and routing

Open the menu with the [configuration command](README.md#commands) after installation. Press **?** for shortcuts. The menu needs at least 36 columns and 10 rows.

## Provider keys

Use ↑ and ↓ to select a provider. Press Enter to add or replace a key. Input is masked as you type or paste. Press Enter to save or Esc to cancel. To remove a saved key, select the provider, press D and confirm with Y.

Windows protects saved keys under your Windows account. The router decrypts them in memory to authenticate provider requests. Other programs running as you can also request decryption. The menu shows only whether each key is saved.

**Data sharing and charges.** Automatic mode can send the text of your task and one preceding user message to an external provider. A fallback provider can receive the same input. Requests may incur charges under your account terms. Choose **off** to disable hosted requests.

## Routing preferences

Select **Routing mode** and press Enter to switch between Automatic and Off.

| Mode | Behavior |
| --- | --- |
| Automatic | Apply an eligible selection to the current turn. |
| Off | Use native settings for ordinary prompts. Manual routes remain available. |

Select **Preferred** to swap provider priority. Provider model IDs are defined in the routing configuration.

- **Both keys** use the preferred provider first. The other can take over after an eligible failure.
- **One key** uses that provider alone.
- **No keys** preserve native settings for ordinary prompts.

The menu saves changes immediately. Restart routed terminal sessions and reload VS Code to apply them. **Provider status** reads the last local observation without sending an inference request.

## Routing and intelligence data

The installed `codex-router.json` sits beside `codex-router.exe`. Fresh setup writes the build template, [defaults.json](internal/config/defaults.json). Reinstallation preserves configured routes, active policy, provider settings and protected credentials.

For the evidence behind these choices and a method for evaluating changes, see [routing research](ROUTING-RESEARCH.md).

Use the menu for credentials, routing mode and provider priority. For advanced changes, close routed clients, edit the installed JSON and restart the clients. The menu preserves these advanced settings when it saves.

| Field | Purpose |
| --- | --- |
| `routes.manual` | Manual directive names and their model–effort pairs. |
| `routes.auto.demandProfiles` | Provider-scoped mappings from assessed demand to model, effort and minimum quality. Quality levels are 1 for low, 2 for moderate and 3 for high. |
| `routes.auto` | Native-control precedence, allowed models, quality constraints, structured classification profiles and supplementary capability metadata. |
| `routes.intelligence.mode`, `routes.intelligence.order` | Routing mode and provider priority. |
| `routes.intelligence.providers` | Provider enablement, assessment model IDs, cooldowns and optional local request/token budgets. |
| `routes.intelligence.assessment` | Assessment instructions, demand descriptions, the Gemini procedure question and agreement threshold, procedure exclusions and follow-up detection. |
| `routes.intelligence.generation` | Groq temperature, reasoning effort and completion limit. |
| `routes.intelligence.deadlineMs`, `routes.intelligence.contextBytes`, `routes.intelligence.diagnostics` | Decision deadline, retained-context bound and diagnostic output. |

Demand names and provider adapters remain typed application contracts. Changed model IDs must support the configured provider API and output format. The router validates execution pairs against the live Codex catalog.

API keys remain in encrypted storage. Provider `keyEnv` fields supply environment-variable names for development fixtures. Installed execution uses keys saved through the menu.

## Automatic selection

The provider assesses reasoning demand. The router maps the result to a [configured pair](#manual-routes) and checks the current Codex catalog. Gemini requires an additional suitability check for focused work. A missing pair, incompatible provider or unclear decision preserves native settings.

Automatic routing can replace the composer’s model and effort. A manual directive or session pin takes priority.

Only a single plain text item of at most 4,096 bytes qualifies. Attachments, structured text, slash commands, detected credentials and recognizable follow-ups without prior context stay native. The router retains at most one preceding user message per thread, bounded by `routes.intelligence.contextBytes`. Oversized history is discarded. Resuming a conversation clears this context.

The decision deadline comes from `routes.intelligence.deadlineMs`. Each eligible provider gets at most one attempt. A valid abstention ends assessment. Rate limits, temporary errors and access failures can trigger failover. The router honors provider resets and cooldowns.

## Manual routes

The `routes.manual` section lists the available directives. The factory pairs are:

| Directive | Model | Effort | Automatic demand | Quality level |
| --- | --- | --- | --- | ---: |
| `#minimal` | `gpt-6-luna` | medium | Manual only | 1 |
| `#economy` | `gpt-6.1-terra` | medium | Focused | 1 |
| `#standard` | `gpt-6.2-sol` | low | Manual only | 2 |
| `#balanced` | `gpt-6.2-sol` | medium | Routine | 2 |
| `#quality` | `gpt-6.2-sol` | high | Difficult | 3 |
| `#deep` | `gpt-6.3-astra` | high | Consequential | 3 |

Quality levels describe the intended profile. The automatic policy enforces the configured floors. Manual directives select a pair directly and require native catalog support. Custom manual and automatic mappings can differ.

Start a new turn with a directive followed by the task. For example, enter `#economy Summarize this file.` The router checks the pair against the native model catalog. An unavailable manual selection produces an error.

Use `#pin economy <task>` to keep a route for the session and `#unpin <task>` to clear it. A one-turn directive takes priority over a pin. Codex may retain the last execution settings after a pin is cleared or routing is disabled.
