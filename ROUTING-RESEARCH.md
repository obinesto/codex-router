# Routing research and factory defaults

The [factory configuration](internal/config/defaults.json) separates two decisions. An assessment model estimates how much reasoning the task needs. The [routing policy](internal/routing/demand.go) checks the proposed execution profile against the current Codex catalog and configured constraints. This lets contributors change an execution pair without changing the assessment prompt.

The goal is **lower resource use per successfully completed task**. The studies below measured different things. A suitable route met a reference requirement. Only the OpenHands comparison measured task completion and tokens together. Its results apply to that harness. The figures here are historical summaries based on personal experiments, with the denominators available for each comparison.

## Why the router assesses demand

| Approach | Evidence | Design implication |
| --- | --- | --- |
| Local classification | On a Windows i7-8665U with 16 GB RAM and two CPU threads, S1 LLM Auto Router and S1D1 Router Small took 25 and 18 ms at the warm median. Both lacked required risk and context fields. GLiNER2.5-Decide and Decima-base-clean returned the full schema but produced zero usable routes on 27 pilot cases. Their medians were 5,728 and 1,654 ms. Decima missed all 16 high-risk holdout cases. | Fast inference alone cannot justify a reduction. Evaluate the information each model actually supplies. |
| Smaller classification contracts | Complexity, security and data integrity reproduced 117/117 original quality floors but only 17/22 fresh known cases. Qwen3.5-0.8B missed all eight high-risk cases and took 2,525 ms at the median. Gemini Decision 2 produced three accepted decisions per contract, all incorrect. | Keep scope, uncertainty, dependencies and prior work in the assessment. Measure coverage alongside accuracy. |
| Selective reductions | S1 and S1D1 abstained on all 101 cases. Gemini detected 16/18 high-risk tasks but used none of 25 economy opportunities. | A policy that always retains the incumbent can avoid unsafe reductions while providing no savings. |
| Outcome prediction | On 80 matched SWE-bench Verified tasks at medium effort, S1 and the controls-only policy each resolved 62. S1 switched on every task. Its 1.20% improvement in tokens per success had a 95% interval spanning a 2.71% loss to a 5.76% gain. Weiche-395M matched the controls and took 3,985 ms at the median. | Compare a predictor with the same policy without that predictor. The study did not establish an incremental benefit. |
| Direct profile selection | Groq GPT-OSS 20B selected adequate settings on 21/37 accepted known cases and missed 11/14 high-risk tasks. JevStyle 0.8B Decision v3 missed all five required escalations and used 3.50 GB of steady memory. | Keep model selection in the policy. Test increases in capability as well as reductions. |
| Additional model descriptions | Across Groq, Gemini, GLiNER, Decima and JevStyle, both the baseline and the capability-enriched track produced 43/60 suitable choices. Decima reached 12/12 by selecting expensive profiles. | Check excess resource use separately. More detail in the prompt did not improve aggregate suitability. |

## Why Groq leads and Gemini provides fallback

The 12-case context-first pilot compared direct selection with demand assessment. The demand prompt included the task and relevant context while withholding the incumbent and profile descriptions. The policy mapped the answer to a route. Both providers met **10/11 known requirements** and distinguished **4/5 matched pairs**.

- **Groq `openai/gpt-oss-20b`** passed the pilot screen with an 881 ms warm median and zero unsafe reductions. It underestimated a cross-package refactor. The [adapter](internal/intelligence/decisions.go) requires one valid choice from a strict JSON schema.
- **Gemini `gemini-decision-2`** had a 371 ms warm median but reduced an implementation plan to the lowest profile. Its Decisions request now includes a second question about whether the procedure is narrowly defined. Focused requires a score of at least 0.90 and no exclusion match. Conflicting evidence yields Unclear. The [guard tests](internal/intelligence/decisions_test.go) cover the planning case and a prescribed edit.

The pilot used earlier execution pairs. The guard protects the tested case. Its score measures agreement with the procedure question and gives no calibrated probability of task success.

## Why four automatic demands remain active

Variant A uses Focused, Routine, Difficult and Consequential. Unclear preserves native settings. The [profile table](CONFIGURATION.md#manual-routes) lists the corresponding directives and quality floors.

| Contract | Result and decision |
| --- | --- |
| A and B, four levels | On 13 known diagnostic cases, A produced 13/13 acceptable Groq labels and 11/13 Gemini labels. B changed instructions alone. It corrected one Gemini case but missed a Groq deadline. A remains the baseline. |
| C and D, six levels | C added Mechanical and Moderate with concise definitions. D also changed the instructions and definitions. Both repeatedly underestimated engineering work as Moderate. Gemini confused Mechanical with Focused. |
| E, five levels | Merging Moderate into Routine corrected three recurring errors. Actual results reached 15/18 acceptable labels for Groq and 13/18 for Gemini. Both scored 3/6 strict pairs against a required 5/6. Both underestimated the planning case. Neither qualified. |

The five-level trial also illustrates why timing matters. Groq returned 19/20 timely decisions and Gemini returned 20/20. Groq exceeded the 2,000 ms deadline once despite a 1,151 ms median. A median alone can hide failures.

The diagnostic sets differ. Compare variants on matched cases with the same acceptance criteria. Relabeling older predictions cannot establish how a new prompt will perform.

**Minimal and Standard remain manual-only** because the additional distinctions were unreliable. **Economy and Focused use Terra medium** to allow more reasoning for bounded tasks that still need inspection. This is a conservative choice. The evidence does not establish that medium beats low on actual Codex tasks. Balanced and Quality vary effort on Sol. Deep reserves Astra high for consequential work. The quality floors are policy constraints. Native catalog checks establish availability, while task outcomes establish suitability.

## How to improve the defaults

1. **Isolate the change.** Test an assessment prompt, provider, safeguard or execution pair separately. Use a separate configuration through `CODEX_ROUTER_CONFIG`. The [contributor guide](CONTRIBUTING.md#build-and-verify) covers the local workflow.
2. **Freeze the comparison.** Set aside independent cases before tuning. Include prescribed edits, planning, uncertain debugging, consequential changes and identical follow-ups with different histories. Define acceptable alternatives and unsafe reductions in advance. Keep the incumbent and a deterministic baseline.
3. **Measure decisions and reliability separately.** Record raw labels, guard rejections, final routes, abstentions, timeouts and provider failures. Report counts, denominators, coverage, severe under-routing, unnecessary increases and end-to-end median and p95 latency. Test each provider independently against the configured deadline.
4. **Verify execution.** Check the pair against native discovery and confirm effective settings in Codex turn records. For a savings claim, compare matched disposable tasks with the same harness and independent completion checks. Include failed attempts, recovery work, switching costs and cached input. Count reasoning tokens once. Report uncertainty and keep subscription consumption separate from API estimates.
5. **Review the change.** Update the [factory tests](internal/config/profiles_test.go) and [provider tests](internal/intelligence/decisions_test.go) when the contract changes. Run `task check` and verify both clients. Preserve manual precedence and native fallback. Use synthetic inputs and mock responses by default. Hosted experiments require explicit authorization and a bounded request budget.
