# Parallel Pens for Go

Parallel Pens ships as one executable per OS and processor. Git supports project reviews. Each AI client you want to use must already be installed and signed in. The program includes its instructions and model defaults. Running it needs no Python, Go compiler, package manager or source checkout.

**Qualification status**

This branch uses Go for the runner, installation and testing. See [verified platforms](go-verification.md) before rollout. Complete unfinished jobs in the runner that created them. A Go run uses its own storage and never imports a Python delivery record.

## Installation

Run `./parallel-pens setup` from a terminal in the extracted folder or `.\parallel-pens.exe setup` in Windows PowerShell. Select host names separated by spaces, type `all`, or accept the detected clients. You can configure a desktop host even if its CLI is missing. That CLI is needed to use the same provider as a reviewer. Existing host choices and trust are kept. Setup can add hosts. To start over, uninstall and run setup again.

The wizard asks about optional Codex services and, on Unix, a command link. Full access trust requires typing `TRUST` on first setup. So does skipping the approvals in Claude Code, which is a separate question. Review the installation command before applying it. Cancelling at the final question leaves your settings unchanged. Restart the apps and begin fresh chats.

### Checking a download

Choose `darwin` for macOS, `linux` for Linux or `windows` for Windows. Select `arm64` for Apple silicon and other 64-bit Arm devices or `amd64` for 64-bit Intel and AMD machines. GitHub's automatic source ZIPs require a build. Local packages with a `LOCAL-TEST-KEY` use disposable keys and are for testing only.

For a first installation, obtain the publisher's trusted Ed25519 public key separately. With OpenSSL 3 or later, verify the signed checksum list, then compare the SHA-256 of your ZIP against its exact entry. Substitute your archive name in the second command. Stop on any error or mismatch. In PowerShell you can also use `Get-FileHash` to calculate the ZIP digest.

```sh
openssl pkeyutl -verify -pubin -inkey trusted-public-key.pem -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
openssl dgst -sha256 parallel-pens-darwin-arm64.zip
```

Use an executable from a trusted source. For a signed download, verify the exact executable before running it. With a previously trusted copy of Parallel Pens, run `parallel-pens verify NEW_BINARY TRUSTED_PUBLIC_KEY_HEX SIGNATURE_FILE`. Supply a separately authenticated 32-byte Ed25519 public key in hex and the publisher's raw 64-byte signature over the finished executable. Verification also returns the SHA-256. A checksum packaged with the executable only detects accidental corruption. Local test builds have no publisher signature.

### Diagnostics

| Command | What it checks |
| --- | --- |
| `doctor` | Whether this shell can save runs (`state`), local clients, Git, managed files, installed executable hash, selected hosts and effective permissions. Runs offline. An absent installation is expected before setup. |
| `doctor --online` | Verifies that Git launches and checks sign-in and fresh model listings for installed clients. Optionally append `codex`, `claude` or `antigravity` to limit the client check. No model requests. |
| `doctor --live claude codex --allow-billing` | One potentially billed high-effort synthetic timer plan from Claude's route to Codex. Substitute distinct host and peer names. Checks the peer adapter independently of desktop shortcut recognition. |

`doctor` and `prepare` warn if `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` or `CODEX_API_KEY` is set for a client you use. They name the variable, never its value. [Claude Code always uses `ANTHROPIC_API_KEY`](https://code.claude.com/docs/en/authentication) in the mode that reviews need, so the calls are charged to that key instead of a subscription.

Online checks use `codex login status`, `claude auth status --json` and `agy usage --json` in an empty temporary directory. Only the sign-in result is returned. A failed check can mean a client version or connectivity problem. The listing comes from `codex debug models`, `agy models` or the public Claude model page. A listed model may still require account access. A live check uses the usual permissions, sends only a fixed example, and returns a receipt without model text. Never repeat an uncertain delivery automatically.

Run diagnostics inside the host to check its active mode. A normal terminal can report `native` even if a desktop chat has Full access. For `installation.status=attention`, inspect the reported file or permission mismatch before attempting an update. If `pending`, run `update` to complete recovery, then recheck. If a command is missing, install its CLI or make it visible on the host's PATH and restart the app.

### Claude Code's sandbox

Claude Code can run shell commands in a [sandbox](https://code.claude.com/docs/en/sandboxing). A sandboxed command cannot write to `~/.parallel-pens` or use the reviewers' sign-ins and network. `doctor` then reports `"state":"blocked"`, and every command that needs a run stops before it reads, asks or sends anything.

`parallel-pens sandbox claude` adds exceptions to [`sandbox.excludedCommands`](https://code.claude.com/docs/en/settings-reference#sandbox-excludedcommands) in `~/.claude/settings.json`. It needs the command link, so run `parallel-pens update --link` first if you skipped it.

- **What is excluded** — One entry each for `doctor`, `prepare`, `prefetch`, `first`, `discuss`, `rank`, `score`, `status`, `material`, `metrics`, `finish` and `benchmarks`, only at `~/.local/bin/parallel-pens`. These run with your normal access. Setup, installation, updates, trust changes and this command stay in the sandbox.
- **What stays the same** — Claude Code's permission rules still decide whether a command runs. In prompted mode, Parallel Pens still asks before it reads project files and before each transfer.
- **Who can add it** — Only you, by typing a code in your own terminal. The command refuses to run from Claude Code. The rest of the file is kept as it is.
- **How to call it** — Claude Code matches the text of the command. A quoted program path, `cd`, a variable, a pipe, a redirect or a second command keeps the call in the sandbox. The skill and `doctor` tell the agent which form to use.

Remove the entries with `parallel-pens sandbox claude --remove`. Uninstalling removes them too. An organization's managed settings can overrule them. For another host with a sandbox, allow the command to run outside it with that host's own setting.

### Scripted installation

```sh
./parallel-pens doctor
./parallel-pens install codex claude antigravity
```

Select just the hosts you need. On Windows use `.\parallel-pens.exe`. The installer reports the exact executable and its hash. It installs under `~/.parallel-pens/versions/<sha256>/`. Save the executable path for management commands. Running `doctor` checks availability offline. It leaves login and account access untested.

For an existing stock Python installation add `--migrate`. This explicitly permits replacing recognized legacy skill links and marked rules. Other versions and customizations require review. To replace both stock Codex servers and the matching personal planner rule, use the full migration command below. Existing scripts remain dormant for rollback. The installer rejects changes to a customized stanza. The matching server flags are required to migrate those servers.

```sh
./parallel-pens install codex claude antigravity --link --migrate --codex-plan --codex-review
```

The optional `--link` creates `~/.local/bin/parallel-pens` on Unix. Omit it on Windows. Restart Codex and start fresh chats in Claude Code and Antigravity. Check `codex mcp get parallel_pens_plan` and `codex mcp get parallel_pens_review` for the versioned executable.  Pick one route for a request and finish that run there.

For optional Codex services, add `--codex-plan` and/or `--codex-review` to an installation that includes Codex. The installer checks the pinned program's tool list offline before changing configuration. Restart the host to pick up the installation. The new services have distinct names, `parallel_pens_plan` and `parallel_pens_review`. They use prompt-based approval. See the [installed workflow](../skills/cross-model/SKILL.md) for the exact protocol.

### Update and undo

- Run `./parallel-pens update` from a trusted replacement executable. Existing host and service selections carry forward. Updates never download or execute arbitrary URLs.
- Run `./parallel-pens rollback` to restore the preceding batch of settings and links. Rolling back the first install restores the pre-install state.
- Run `./parallel-pens uninstall` to restore the configuration from before the first installation. Old version directories and private journals remain available for recovery. Uninstallation does not delete user data.
- Edit the text around the marked Parallel Pens sections freely. Updates, rollback and uninstall change only those sections. If a section itself was edited, the installer names the file and stops. Restore the section, or delete all of it and run `update` to add it again. It preflights all paths, saves the previous contents locally, atomically replaces individual files and uses a recovery journal across files. If interrupted, the next management command first completes the pending transaction and reports that outcome. Check the result before issuing another command.

## First plan

The installed [skill](../skills/cross-model/SKILL.md) describes the stages, available hosts and evidence rules. In a trusted terminal, prepare a text-only request with a literal shortcut. The following shell example uses no paid calls until the user approves the preview during `first`.

```sh
printf '%s\n' '{"brief":"Design a kitchen timer that pauses and resumes. Include a test."}' |
  ./parallel-pens prepare --summary --host codex --shortcut '*plan'
# Copy the returned run ID into RUN. Draft your own plan independently.
printf '%s\n' '{"host_draft":"Freeze the remaining duration on pause. Check resume after ten seconds."}' |
  ./parallel-pens first --run "$RUN"
./parallel-pens status --run "$RUN"
./parallel-pens metrics --run "$RUN"
./parallel-pens finish --run "$RUN"
```

Use a private JSON file with `--input-file FILE` instead of stdin when needed. Delete the input after use. Never paste credentials into a prompt. For an overview run `parallel-pens help`. Add `--help` to a command for its options and the JSON it reads.

| Stage | What to check |
|---|---|
| `parse` and `propose` | Supply only the entire direct user message. `parse` recognizes standalone commands and single affirmative requests with `*plan max discuss` or `*review max discuss`. Use the normalized `shortcut` and resolve any `scope_hint` locally. The hint is excluded from saved runs and peer requests. If a message is refused, the error gives the reason and, where possible, the exact command to send. `propose` always requires separate confirmation. Neither command contacts a reviewer. |
| `prepare` | Supply a neutral `brief`. For reviews add a prose `artifact` or explicit Git `files`. Optional `base`, tracked `source_dirs` and up to five `checks` refine the scope. Symlinks, large files and files with a possible credential in `source_dirs` are left out and listed under `skipped`. A file you name yourself stops preparation instead, with its name and the reason. Preparation reads only local Git data. In a partial clone, download the base version first. Confirm scope before the CLI reads project files. Table runs require positive `rubric` weights totaling 100, for example `{"safety":80,"speed":20}`. Every ballot repeats the material and adds all plans, so with two reviewers a table accepts about 191,000 bytes. |
| `material` | Inspect the frozen evidence before drafting. Shared evidence has a hard 240,000-byte UTF-8 limit. Check recipients and the actual rendered prompt in the transfer preview. |
| `prefetch` and `first` | Optionally prefetch blind. Freeze `host_draft` before disclosing answers or metrics. For a table, the plan you will share in the ballots is checked for size and possible credentials first. A refused draft is not frozen. Review tables require the host's `scores` and separate `host_plan`. |
| `discuss` | With the flag, submit one neutral `claim` only if a disagreement affects the decision. |
| `rank` and `score` | Submit `{}` to rank the originals. Use a leading `base` and a fixed `combined` plan for the final round. A plan that is too long or contains a possible credential stops the ballot before anything is sent. The message names the plan. You can still correct the combined one. Only complete ballots count. Each judge can see its own plan anonymously. |
| `benchmarks` | For `auto` compare feeds using the same task and effort. Pass justified `auto_choices` to preparation. A failed refresh preserves stale data with an error. |
| `status`, `metrics` and `finish` | Report requested versus returned IDs, missing replies and usage. `status` also works while reviewers are answering and shows who is still `waiting`, never what they wrote. Other commands for that run report that it is busy and send nothing. Capture needed results before closing. Raw evidence and drafts are deleted on close. Unknown deliveries retain a minimal local receipt. |

### Consent and delivery

On macOS a restricted shell can select `--desktop` on `prepare` for file reads and on each sending stage. AppKit displays the exact JSON in a scrollable view with Cancel as the default. The window closes as soon as you answer. Replies can then take up to eight minutes, so keep the host open until they arrive. `doctor --check-window` checks screen availability and constructs a large offline example without opening a visible prompt. If the process sees no screens, both paths stop before opening the dialog. Neither action grants permission to later stages.

For terminal operation you review the exact outgoing requests and enter a one-use confirmation at the controlling terminal. A command cannot take the code from stdin, a flag or a file. This protects against accidental sends. It does not prove that a person answered, because a program that controls the terminal can read the code and type it. Your host's permission rules are what keep an agent from doing that. Each external stage requires fresh approval. For the optional Codex max discussion services, use the host's own prompted tool calls. The prepare step returns a preview. The subsequent `send_once` is bound to the ticket and the approved digest. An approval after the five-minute limit sends nothing. Prepare again with the same text for a new preview. A wrong digest closes that stage. The service trusts the host to enforce its prompt. Never host it in an environment that allows unapproved calls.

For `*plan max discuss table`, even when the protected shell cannot save runs, use the configured `parallel_pens_plan` service from start to finish. Each row below returns a preview. Use a separately approved `send_once` for each before moving on.

| Tool | Inputs | What the reviewers see |
| --- | --- | --- |
| `prepare_plan_table` | Sanitized `brief`, independent `host_draft` and a `rubric` string such as `{"safety":80,"speed":20}` | Brief and frozen weights |
| `prepare_discussion` (optional) | `ticket` and one neutral `claim` | The disputed claim and frozen material |
| `prepare_rank` | `ticket` | Anonymized originals including the host draft, with the frozen material |
| `prepare_score` | `ticket`, a ranking leader as `base` and the `combined` plan | All originals and the synthesis, anonymized again with the same rubric |

Keep the same ticket through the rounds. Use `finish` to close the ticket even if you stop early. After updating, restart Codex if the plan service lacks the table tools. Never retry through a different route after denial or uncertain delivery.

### Approving without a Mac window

An agent's shell usually has no terminal, and only macOS has the approval window. On Linux and Windows, approve each sending stage yourself.

1. Ask the agent to save its input in a private file and give you the full command, for example `parallel-pens first --run RUN --input-file FILE`.
2. Run it in your own terminal. Check the recipients and content, then type the code.
3. Ask the agent to run the same command. It returns the saved answers without sending anything again.

A code review also asks before `prepare` reads project files. Run that command from the project folder. If there is no terminal, nothing is sent and the run stays open. If you decline, that stage is closed.

### Full access

Trust is off by default. On a machine where you trust the Full access agent with your signed-in accounts, add `--trust-full-access` to installation or run this with the installed version.

```sh
parallel-pens update --trust-full-access
parallel-pens doctor
```

This is a standing delegation. The agent may select Git files, send private material and incur charges for requested plans, reviews, discussions and ballots without another Parallel Pens dialog. A process with the same permissions can also act on this trust. Independent human approval is absent. Use prompted mode if you need it. Host and organization restrictions continue to apply.

`doctor` shows both the saved preference (`full_access`) and the effective route (`active_mode`). The trusted workflow uses the CLI from the outset for every stage, including max discussions. Prompted sessions retain native services, terminal and Mac approvals.

Codex's `:danger-full-access` profile selects this route automatically. In Antigravity Desktop for macOS, run `doctor` from the agent shell without setting any variables. Parallel Pens checks the active conversation's preset first, then the project settings if applicable, then the user default. Only Turbo with local trust selects `trusted-full-access`. Look for `conversation-turbo`, `project-turbo` or `global-turbo` in `antigravity_preset`. Request Review and Auto keep normal approvals even under a Turbo default.

This check uses the local settings layout observed in Antigravity Desktop 2.41.1 under `~/.gemini`. It reads the current chat's annotation and the necessary settings, without reading transcripts or sending identifiers to peers. It binds a trusted run to that chat and project and rechecks before sending. If the metadata is missing or ambiguous, stop and check the app version and preset. A future format change may require updating the detector.

Claude Code has [its own setting](#claude-code-without-approvals). For other explicitly Full access hosts without a Codex profile, use `PARALLEL_PENS_MODE=full-access` consistently. The marker identifies the route and cannot enable trust on its own. A conflicting restricted profile or unknown mode blocks the request.

The installer manages `~/.parallel-pens/full-access.json` privately. Run `parallel-pens update --disable-full-access` to revoke, or roll back the enabling installation. A rollback restores the previous preference, including trust if undoing revocation. Already dispatched calls cannot be recalled. A pending run cannot gain or lose authorization and continue under a different mode. Check its receipts before making another request. Never switch routes after denial.

### Claude Code without approvals

Claude Code does not tell the commands it runs which permission mode a chat uses. Parallel Pens therefore asks before every stage, even if you trust Full access agents. To skip this, type `TRUST` at the Claude Code question in setup, add `--trust-claude-code` to installation, or run this in your own terminal:

```sh
parallel-pens update --trust-claude-code
```

- **What it covers** — Every Claude Code chat of your user account, in any permission mode, including chats that are already open. The delegation is the same as for [Full access](#full-access). `doctor` reports `trusted-full-access` as `active_mode` in those chats and shows the choice as `claude_code`.
- **What stays the same** — Claude Code's own permission rules, its sandbox, and the approvals in Codex and Antigravity. A run that started with approvals cannot continue without them, so finish it first or start again.
- **Who can turn it on** — Only you. The command refuses to run from Claude Code. An agent may turn it off.
- **How to undo it** — Run `parallel-pens update --no-trust-claude-code`. Uninstalling removes it too.

Parallel Pens recognizes Claude Code by the `CLAUDECODE` variable that it sets for its commands. Like the other markers, this selects a route and does not prove who started a command. The choice is stored privately in `~/.parallel-pens/claude-code.json`.

### Delivery and recovery

An attempt starts as `unsent`. A policy or user refusal blocks dispatch. Immediately before launching clients the runner durably marks each selected attempt `unknown`. A complete answer changes that peer to `received`, with a `warning` if the client names another model. A client that never started returns to `unsent`. A crash, timeout or client error leaves `unknown` even if no charge occurred. `status` shows the likely cause without repeating client output. After a timeout it names the reviewer, stage, time limit, prompt size and how many bytes had arrived. The file `calls.jsonl` in `~/.parallel-pens` keeps one line per external attempt with times, sizes, token counts and the result, and no text from the run. At 1 MB it moves to `calls.old.jsonl`, which replaces the previous one. Reopening the stage with the same inputs reuses completed work. Only definitely unsent peers are eligible for a new transfer under the same authorization mode. Preserve partial results. Reconcile unknown outcomes with the account before explicitly starting any new request. Malformed ballots are excluded. A failed validation never triggers another purchase.

## Verification for contributors

```sh
go mod verify
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run TestFrozenReference -v
```

The [offline workflow](../.github/workflows/tests.yml) uses Go alone. The last command rebuilds a synthetic Git fixture and compares the output with frozen reference data from 624f6b1. The original runner remains in Git history. CI never enables paid trials.

| Requirement | Executable evidence | Remaining release check |
|---|---|---|
| Existing shortcuts and strict exclusions | `TestCommands`, `TestFrozenReference` compare 120 host and command combinations. `TestScopedDiscussions`, `TestDiscussionMentionsStayInactive` and `TestScopeHintStaysLocal` check scoped requests, exclusions and local handling. `TestRefusedShortcutsAreExplained`, `TestHelpForEveryCommand` and `TestInputShapesAreExplained` check the messages and that they start nothing. | Test direct user turn provenance in each real host. |
| Frozen review scope and privacy | `TestSnapshotScope`, `TestEvidenceBoundary`, `TestReviewCompaction` and a byte comparison of changed, unchanged, deleted, added and UTF-8 source against Python. | Qualify actual Windows ACLs, links and Git paths. |
| Installation and recovery | `TestEditsAroundSectionsSurvive` and `TestEditDuringInterruptedInstall` keep user edits. `TestInstalledBinary` runs the built binary in a temporary home with recording fixtures and without Python or Go on PATH. `TestMigration`, `TestRecoverInterruptedInstall` and `TestStagedUpgradeAndRollback` cover links and transactions. | Confirm upgrade from a signed public build on each native target. |
| Claude Code's sandbox | `TestBlockedShellStopsBeforeAskingAnything`, `TestOnlyTheUserAddsTheException`, `TestExceptionsNameOnlyReviewCommands`, `TestExceptionEditsKeepUserSettings` and `TestUninstallRemovesTheException` use a read-only run folder and disposable settings. | Confirm in a real sandboxed session that Claude Code honors the entries and the Mac window opens. |
| Claude Code without approvals | `TestClaudeCodeTrust`, `TestSetupOffersClaudeCodeTrust` and `TestUnattendedClaudeCode` cover opt-in, refusal from an agent, revocation and a run without a terminal. | Complete one real request in a fresh chat. |
| Client selection | `TestClientsAndUsage`, `TestCatalogRefreshAndChoice`, `TestPublishers`, `TestStaleBenchmarkCache`. `TestCodexReviewer` runs Codex as a reviewer through every stage with a fixture that rejects missing restrictions. | Verify fresh sign-in and endpoint changes using consenting accounts. |
| Concurrent drafts, discussion and scoring | `TestApprovalAndPartialDelivery`, `TestBallots`, `TestPartialJudgeAndRecovery` and 12 seeded reference scores. `TestStatusWhileReviewersAnswer` follows a run without taking its lock. `TestTableMaterialLeavesRoomForPlans`, `TestHostPlanIsCheckedBeforeTheFirstCall`, `TestBallotNamesThePlanThatStopsIt` and `TestRefusedCombinedPlanCanBeCorrected` check that problems surface before a paid call or a frozen draft. | Exercise real host UI approvals separately. |
| Replay, denial and uncertain delivery | `TestLateApprovalCanBePreparedAgain`, `TestServiceRespondsWhileSending`, `TestReceiptKeepsPaidAnswer`, `TestFailureReasons`, `TestTimeoutIsExplained`, `TestCallLogHoldsNoText`, `TestAnswerSurvivesFailedSave`, `TestServiceBoundaries`, `TestExpiredPreviewAndDeniedPolicy`, `TestJournalOnRealClientTermination`, `TestRetryOnlyUnsent`. | Check host policy propagation in a fresh session. Full access delegates trust only after explicit opt-in. |
| Full access | `TestFullAccessPolicy`, `TestUnattendedFullAccess`, `TestTrustedHosts` and `TestRunCannotChangeAuthority` exercise opt-in, local fixture clients, revocation, and blocked mode changes. On macOS, `TestAntigravity*` covers preset precedence, invalid settings and changes before dispatch. | Check the effective profile on each host. |
| Artifact integrity | `TestReleaseSignature` exercises valid, modified and wrong-key fixtures. | Authenticate release keys and sign each actual release artifact. |

The optional `penslive` test requires explicit permission for six potentially billed high-effort planning or review calls per trial. It uses a fixed synthetic timer question, a new private receipt directory and the real clients. Each host selection invokes its two peers. The harness does not exercise the desktop UI. Never enable that test in CI or repeat an uncertain delivery automatically.

On a Mac, `PENS_WINDOW=1 go test -count=1 -run TestAnsweredWindowIsGone .` opens two real approval windows with synthetic text, answers them itself and sends nothing.

## Building release archives

Run `go run ./cmd/package -local -out dist` from the repository root for six archives, raw executable signatures and a signed checksum list. The output directory must be new. The disposable test key is identified by `LOCAL-TEST-KEY.hex`. It establishes no publisher identity. For a local smoke test, verify the test set and extract only the native binary to a new path.

```sh
go run ./cmd/package -out dist -check "$(cat dist/LOCAL-TEST-KEY.hex)" -extract "$PWD/parallel-pens"
PENS_TEST_BINARY="$PWD/parallel-pens" go test -count=1 ./...
```

Use `-native` on both package commands to check only the current platform. The offline CI matrix uses the native ZIP on all six targets, including Windows with the `.exe` suffix. It tests setup, both peer workflows with fixtures, opt-in, rollback and removal. The packaged documents link to the repository for files outside the archive. Packaging stops if a link has no target, and `TestPackagedLinks` checks the result. `-check` rejects an incorrect key, altered checksum list, changed ZIP or invalid executable signature.

For a publisher build, omit `-local` and supply an Ed25519 PKCS#8 PEM through protected standard input. Authenticate the public key independently. Never commit signing material. Verify the resulting executables and the checksum list using a previously trusted verifier. A cross-build establishes compilation only. Before publishing for each platform, qualify signed downloads, native permissions, upgrade, rollback and real host approvals.
