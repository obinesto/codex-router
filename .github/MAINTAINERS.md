# Codex Router maintenance

The repository owner controls updates to `main` and initiates releases. Contributors propose changes through [pull requests](../CONTRIBUTING.md#submit-a-change). A successful test run makes a change eligible for review. The owner makes the final merge decision.

## Branch access and review

The [branch access ruleset](rulesets/main-owner.json) restricts updates to repository administrators. The owner-only policy relies on the owner being the sole administrator. The separate [required checks ruleset](rulesets/main-checks.json) applies to every update, including updates by the owner.

The [platform tests](workflows/test.yml) cover Windows x64, Windows ARM64, Linux x64 and macOS ARM64. A failed check blocks merging. The [owner review workflow](workflows/review.yml) checks the latest approval against the current pull request commit. A new commit requires fresh approval. A dismissed approval or a request for changes also blocks merging.

The repository variable `OWNER` identifies the GitHub account authorized to approve changes and start release runs. Direct updates follow a separate path. The owner runs both the platform tests and the approval check on the proposed branch before updating `main`.

## Release a version

Pushes and merges to `main` run the platform checks. The owner decides when the accumulated changes warrant a new distributable. Documentation and minor changes can wait for the next release.

The owner starts [Build release](workflows/build.yml) on `main` and answers **Do the changes on main need a new distributable?**

- **No** is the default. The run ends after verifying the owner. The version field can stay empty.
- **Yes** requires a new version in the form `vMAJOR.MINOR.PATCH`. The workflow tests the selected commit on all four platforms. It builds the Windows x64 executable `codex-router.exe`, generates `SHA256SUMS` and signs GitHub build attestations for both files.

The build uploads the files to a draft release and verifies their digests before creating the tag at the tested commit. An existing tag or release blocks reuse of the version.

The [publication workflow](workflows/release.yml) checks the new tag after a successful build. A release-note change pushed or merged to `main` by the owner also triggers a check of pending drafts. For example, `v1.0.0` uses [`.github/release/v1.0.0.md`](release/v1.0.0.md). Missing or empty notes leave the draft pending until another event. Once a note is available, the workflow verifies the tag and asset digests, publishes the draft and skips that release on future runs. The owner can also start a check manually.
