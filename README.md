# Parallel Pens

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/parallel-pens-dark.png">
  <img src="docs/brand/parallel-pens.png" width="128" height="128" alt="Two fountain pens drawing parallel lines">
</picture>

Parallel Pens combines independent perspectives from Google, OpenAI, and Anthropic into one plan or code review.

Type `*plan` or `*review` in Antigravity, Codex, or Claude Code. All three draft independently. Your assistant combines the strongest ideas and explains what changed and why.

![Antigravity, Codex, and Claude Code each draw a separate line that weaves into one shared checklist.](docs/brand/three-perspectives-equal-type.webp)

The Go executable includes the shared [Agent Skill](skills/cross-model/SKILL.md), the model preferences and the installer. Use the signed-in CLIs for the hosts and reviewers you choose. Code reviews also need Git. See the [verification record](docs/go-verification.md) for tested platforms and known limits.

## Install

Choose the apps where you want to type shortcuts. Install and sign in to the command-line clients you want as reviewers. Their commands are `codex`, `claude` and `agy` (Antigravity). A bare shortcut uses both other clients. If you only have two apps, name the reviewer, for example `*review codex` in Claude Code.

**From a download** — Look for a signed Go ZIP for your platform in [Releases](https://github.com/ParallelPens/parallel-pens/releases). If only Python betas or source archives are listed, use the source instructions below. [Verify the download](docs/go-guide.md#checking-a-download), extract it and open a terminal in the extracted folder. No Go or Python runtime is required.

**From a clone or source ZIP** — Use Go 1.25 or later to build once in the repository root with `go build -trimpath -o parallel-pens .` (Windows: `go build -trimpath -o parallel-pens.exe .`).

**Run the wizard** — On macOS or Linux, run the command below. In Windows PowerShell use `.\parallel-pens.exe setup`.

```sh
./parallel-pens setup
```

Review the detected clients, select hosts and confirm the changes. The wizard offers optional Codex services, a Unix command link and [Full access trust](#full-access). Press Return at the trust question to leave it off. Type `TRUST` only if you want Full access agents to read scoped files and send potentially billed requests without extra Parallel Pens prompts. If you select Claude Code, a second question lets you [skip its approvals](#claude-code-without-approvals).

Restart the selected hosts and start a fresh chat. Run `./parallel-pens doctor` for local checks or `./parallel-pens doctor --online` to check sign-in and model listings without requesting any model answers. For scripted installs and recovery see the [Go guide](docs/go-guide.md#installation).

**Claude Code with a sandbox?** Its sandbox for shell commands blocks saved runs and the reviewers' sign-ins. The wizard offers an exception for plan and review commands. To add it later, run this once in your own terminal:

```sh
parallel-pens sandbox claude
```

It shows the exact entries and asks for a code before changing `~/.claude/settings.json`. Your approvals stay the same. Undo it with `parallel-pens sandbox claude --remove`. See [how the exception works](docs/go-guide.md#claude-codes-sandbox).

**Switching from the Python beta?** Finish open jobs there first. Use `setup --migrate` for a recognized installation. Keep the old checkout and server directories for rollback. Follow the [installation and recovery guide](docs/go-guide.md) for upgrades and conflicts.

## Try one review

Use Claude Code as your host and Codex as the reviewer. Sign in to both clients (`claude` and `codex`). Antigravity uses `agy`. Each account needs access to the requested model.

Start a **fresh Claude Code chat**, in any project. Send this first:

> My proposed archive policy is to delete each local file as soon as its upload starts. Review the policy for data loss. What happens if the upload fails?

Then send the following as a message on its own:

```text
*review codex
```

Approve the request when asked, unless you turned approvals off. On macOS a window appears. On Linux and Windows the host gives you a command to [approve in your own terminal](docs/go-guide.md#approving-without-a-mac-window).

Look for an actual Codex response and the host's explanation of what changed. A useful finding for this example is that deletion should follow confirmation of a successful, complete upload. The host reports unavailable reviewers and any partial result. One named reviewer costs one external model call for a successful plain review.

## Compare proposed fixes

With all three tools available, send `*review table` for the upload policy above. Reviewers score the current policy separately. In the final round, they score the three proposed fixes and the combined plan using the same weights, without seeing who wrote each one.

![Illustrative upload safety scores out of 100. Antigravity scores 82, Codex 84, Claude Code 80 and the combined plan 96.](docs/brand/review-table.svg)

In this example, Codex proposes retrying uploads without creating duplicates. The combined plan adds Antigravity’s checksum verification and Claude Code’s tests for interrupted uploads. The extra check adds complexity, but it keeps the local file safe if the uploaded copy is incomplete.

## How `discuss` works

Imagine a shop that lets you preview a gift with your pet’s photo on it. Would you pay more to promote the ad that gets the most people to try it?

In a real Parallel Pens run, Codex suggested judging ads by sales. Gemini Neon suggested giving each ad the same budget and counting how many people tried the preview.

With `discuss`, the host asks one follow-up when a disagreement could change the decision. Claude Code asked both reviewers the same question, and each answered independently.

Here’s a plain-English recap. Gemini used hypothetical numbers to show how the shop could pick the wrong ad.

![Claude Code asks whether to count previews or purchases. Codex points out that a funny pet ad can attract people who just want to play. Gemini Neon shows how the ad with 27 previews could outsell the one with 34. The combined plan compares equal budgets, shopping carts, orders and profit.](docs/brand/discuss.svg)

<details>
<summary>Read the original excerpts from 25 December 2026</summary>

**Claude Code on the two proposals**
> Codex would run several ads together and judge them on purchases. Antigravity would give each idea its own small budget and judge it on how many visitors start customising.

**Claude Code asked both reviewers**
> …which option, or which mix of the two, gives the shop the most profit per dollar of testing?

**Codex**
> A playful pet ad might attract people who enjoy making a preview, while a gift-oriented ad attracts people prepared to pay.

**Gemini Neon** (via Antigravity)
> …the preview tourist averages **34 starts** vs. the true winner’s **27 starts**—so judging on Cost per Start actively promotes the wrong ad.

**Claude Code’s combined plan**
> Judge on add-to-carts and orders together. An add-to-cart requires an uploaded photo, a viewed preview and an accepted price, so it is closer to a sale than a start.

> Decide on contribution after advertising per dollar, once late orders have arrived.

</details>

## Review from Codex

After installing both optional services, restart Codex. Describe the change and send `*review max discuss` on its own or include the scope in the same request. Check the selected scope before approving any transfer. The Go service shows the recipients, evidence and possible charges. Look for two independent answers and check which models the clients confirmed.

In prompted mode, Codex handles approvals for `*plan max discuss`, `*plan max discuss table` and `*review max discuss` through the configured services. You can keep a protected profile. For a plan table, approve each transfer separately in Codex. The first round shares the brief and rubric. Only the blind ballots include your assistant’s draft.

Other commands use the executable directly. On macOS, `--desktop` requires a visible screen. You can also approve CLI transfers in your own terminal.

### Claude Code without approvals

By default you approve every stage of a plan or review. To skip this in all of your Claude Code chats, type `TRUST` at that question in setup, or run this once in your own terminal:

```sh
parallel-pens update --trust-claude-code
```

Claude can then read the files it selects and send them to the other providers on your accounts without showing you first. Calls may cost money. This works in open chats too, but finish any plan or review you already started. Bring the approvals back with `parallel-pens update --no-trust-claude-code`. Read [what this covers](docs/go-guide.md#claude-code-without-approvals).

### Full access

On macOS, run `parallel-pens doctor` inside Antigravity Desktop to check the current chat. A Turbo preset can come from the conversation, project or global settings. The `antigravity_preset` field shows which setting applied. No environment override is needed.

The default for Full access is display-only. To trust the agent on this machine with scoped file reads and potentially billed plan and review calls, run `parallel-pens update --trust-full-access` using your installed executable. Check `parallel-pens doctor` for `active_mode` equal to `trusted-full-access` in a Full access shell. This mode uses the Go CLI without separate Parallel Pens prompts. Use `parallel-pens update --disable-full-access` to revoke trust. Restricted sessions keep their normal approvals. Read the [trust and billing details](docs/go-guide.md#full-access) before opting in.

## Commands

You can put `*plan max discuss` or `*review max discuss` at the beginning, middle or end of one direct request. For example, try any of these messages.

- `*review max discuss for the changes in this branch`
- `Please run *plan max discuss on the upload retry design.`
- `For all unreviewed changes in this chat *review max discuss`
- `Run it with *plan max discuss`

The host uses your words to select the scope locally. The same reviewers and approvals apply as for the standalone shortcut. Both commands also work in a single fenced block.

```text
*plan max discuss
```

Use three backticks with no label, `text`, or `plaintext`. An escaped asterisk works too. Keep the request to one sentence. Quoted examples, inline code, negations, questions about the command and conflicting instructions stay inactive. Other shortcuts still require a standalone command.

| Whole message | What you get |
| --- | --- |
| `*plan` | Independent plans from the host and the other two tools, followed by the host's combined plan. |
| `*review` | Independent findings on the work under discussion and the evidence behind the host's conclusions. |
| `*plan max` or `*review max` | The other two flagship families at `xhigh`. Your current chat supplies the host draft. |
| `*review codex` | One external reviewer. Choose a tool other than the current host. |
| `*plan table` | A rubric frozen before drafting. Reviewers rank anonymous plans, then score the originals and the synthesis together. |
| `*review table` | Scores for the current work, followed by a separate blind comparison of proposed fixes. |
| `*review discuss` | One additional discussion round when a disagreement could change the decision. |
| `*plan auto` | Public benchmark evidence informs the choice of available models. |

Send `*plan max discuss table` as the whole message. Each reviewer drafts independently. If a disagreement could change the plan, the reviewers discuss it before blind ranking and scoring. The final table includes the combined plan. The same flags work with `*review max`.

| Current chat | External reviewers for `max` |
|---|---|
| Codex | Fable xhigh and Neon xhigh |
| Claude Code | Astra xhigh and Neon xhigh |
| Antigravity | Astra xhigh and Fable xhigh |

The [model preferences](skills/cross-model/models.json) define the flagship families. Use `max` with `discuss` and/or `table`. Use a separate shortcut for an explicit reviewer or for benchmark-based selection with `auto`.

**When models refresh.** The first shortcut that calls a reviewer after its 24-hour cache expires refreshes that provider’s catalog. Ordinary chat messages do not trigger a lookup. Codex and Antigravity use their signed-in CLI catalogs. Claude uses the current API IDs from Anthropic, requests an exact release and checks Claude Code’s response for that ID. If the response names another release, the answer is kept with a warning. Fable 5.2 is the configured minimum. A newer listed Fable is picked up on refresh. If Anthropic’s page cannot be reached, a list of up to seven days old is used and the preview says so. If another lookup fails, the other reviewer can still finish. Discussion and scoring keep the same judges within a run. Only `auto` consults benchmark rankings. [Anthropic model catalog](https://platform.claude.com/docs/en/models/overview)

**Verified December 10, 2026.** Both shortcuts prepared the expected external pair through each of the three installed hosts’ skill paths. A live Codex-hosted `*plan max discuss table` fixture completed drafting, discussion, blind ranking and final scoring. Claude Code 2.1.341 reported `claude-fable-5-2` and Antigravity reported `gemini-4-neon-xhigh` in all four rounds. The final comparison included all three originals and the combined plan.

You can combine selectors and flags, for example `*review codex xhigh table` from Claude Code. The [skill](skills/cross-model/SKILL.md) lists valid forms and the [model preferences](skills/cross-model/models.json) define default families. With two available peers, a plain run requests two external calls. A completed table requests six before retries or optional discussion.

## How the review uses evidence

Every author checks the same assumptions, clarity, fit with the project and feasibility. The runner saves the first-round questions at preparation so a retry after an update uses the original questions. A plan includes an acceptance case. A review ties consequential findings to a requirement or source location, describes severity and flags hypotheses. Each reviewer considers what the tests actually exercise, even when only one reviewer is available.

For code reviews the host can share up to five short test summaries with the initial question. Each names a check, its observed pass or fail result and the behavior it covers. The host keeps commands and raw logs local. For example, a passing local-offset test leaves UTC conversion open. The host can check that path locally, report what happened and identify any remaining uncertainty. The review stays read-only through discussion, synthesis and any final scoring. If you also request a fix, the host then applies it and reruns the focused check and the original tests.

These checks use the existing calls. A material disagreement with `discuss` adds one call per participating peer. Later local results inform the final recommendation outside the frozen ballots.

## Time and token usage

When the host supports background work, it can start the selected reviewers while writing its own draft. The runner returns their answers only after it saves the host draft. A host without background execution drafts first. The number of reviewers and the blind scoring rounds stay the same.

The shared skill uses `prepare --summary` to return the scope, check summaries and evidence hash. The host can still retrieve the full snapshot with `material --run RUN`. Git reads are batched. For text-based reviews the runner places unified diff hunks between unchanged source sections when the result is smaller and the current lines match. It keeps the original snapshot, privacy checks and size limit.

Before cleanup, `metrics --run RUN` returns elapsed seconds and a row per external attempt with the tool, model family, effort, prompt bytes and available CLI usage. Cache counts are included in input, reasoning in output. Missing fields are unknown. Cached replies add no model calls. A stage can overlap other work, so adding its duration to each model’s time double counts. The host chat and its billing are outside this runner. `finish` deletes this run's metrics along with the drafts. One line per external attempt stays on this machine in `~/.parallel-pens/calls.jsonl`, so you can compare slow or failing reviewers later. It holds the start time, command, stage, reviewer, model, result, duration, sizes and token counts. It holds no prompts, answers, file names or run IDs. You can delete the file at any time.

## What goes to the reviewers

For prose, the host sends the question and scoped artifact. For code, it prepares the chosen diff and relevant source, including unchanged files selected to explain behavior. Each client receives only the scoped prompt via standard input in a disposable working directory. Review the scope before using a private project. The runner screens for common credential patterns and excluded paths. It checks test summaries for sensitive fields and screens saved evidence again before retries. Keep sensitive data out of summaries. Each selected CLI uses your account and its provider's data and billing settings. A private directory under `~/.parallel-pens/runs` holds drafts and receipts until the host finishes the run. A minimal receipt remains for uncertain deliveries.

## Evidence and contributions

All three tools have hosted independent reviews on macOS. In a separate eight-bug experiment, Luna retries and a mixed-model workflow each fixed seven bugs under hidden tests. The [results and costs](docs/experiments.md) explain the shared failure and the limits of that experiment.

See the [eight-patch performance comparison](docs/review-performance.md) for measured token use, cost, latency, verified findings and misses.

Bug reports, adapters, portability fixes and reproducible experiments are welcome. See [Contributing](CONTRIBUTING.md) and the [MIT license](LICENSE).

## Uninstall

Run `./parallel-pens uninstall` to restore the previous rules, settings and links, then reopen the hosts. For a single update use `./parallel-pens rollback`. Keep any old installation needed for restoration. The [guide](docs/go-guide.md) explains how the installer handles intervening edits.
