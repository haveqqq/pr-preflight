---
name: pr-preflight
description: Check a repository's contribution rules before opening a pull request. Use when about to open, push, or draft a PR against any GitHub repository — reads CONTRIBUTING/README/PR templates for policy and /claim requirements, lists the template sections a PR must contain, checks whether the base branch actually triggers CI, and reports issue state plus maintainer activity.
---

### What this does

Reads a target repository's contribution rules over the logged-in `gh` CLI and
prints a PASS / WARN / BLOCK verdict with evidence, before a pull request is
opened. Read-only: it never writes to the repository, never clones, never opens
a PR.

### When to use it

Run it before any of these, especially on a repository you do not own:

- opening or drafting a PR (to decide whether the PR is welcome at all);
- choosing `--base` (docs may pin a `v*` development branch instead of `main`);
- writing the PR body (the template may require sections such as `Human Note / 本人说明`);
- picking an issue to work on (`--issue N` shows whether it closed, is actually a
  PR, is assigned to someone, has a `/claim` comment, or already has an open
  linked PR).

Skip it for code review, CI debugging, or your own repository's merge button.

### Requirements

- Node 18 or newer (`node --version`).
- `gh` CLI installed and logged in (`gh auth status`), with read access to the
  target repository. The script shells out to `gh`; it never handles tokens.
- Network access to `api.github.com`.

### Steps

1. Run the script (path relative to this skill directory, or absolute):

   ```sh
   node scripts/preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
   ```

2. Read the last lines first: `结论: <VERDICT> (… 阻塞 / … 警告 / … 通过)` and the
   `下一步建议` list. Every WARN/BLOCK line carries evidence: either
   `文件:行号` inside the repository, or an `api:…` field name.
3. Act on the verdict:

   | Verdict | Exit | Meaning | What you do |
   | --- | --- | --- | --- |
   | PASS | 0 | nothing to handle | proceed with the PR |
   | WARN | 1 | the PR is acceptable only if each line is handled | satisfy every WARN: fill the listed template sections, write the Human Note yourself, follow the discussion/`/claim` flow, or accept that some CI checks will not run |
   | BLOCK | 2 | the PR would very likely be closed or ignored | do not open it; report the reason and evidence to the user and ask how to proceed |

4. If an item is ambiguous (e.g. a policy line is about something else), quote
   the evidence line back to the user instead of deciding for them.
5. Use `--json` when you need to branch on fields programmatically:
   `verdict`, `exit_code`, `results[].{id,name,level,message,evidence,skipped,suggestion}`,
   `next_steps`. `skipped` lists the workflows the base branch filters out.

Exit code 2 is also returned for invalid input (bad `owner/repo`, non-numeric
`--issue`) and for `gh`/network failures; in that case read stderr, fix the
argument or ask the user to run `gh auth login`.

### Checks performed

| id | level | what it reads |
| --- | --- | --- |
| `policy-contribution` | BLOCK | CONTRIBUTING / README lines that refuse outside PRs |
| `policy-ai` | WARN | lines with an AI / automation contribution policy |
| `policy-process` | WARN | lines requiring prior discussion, an issue first, or `/claim` |
| `pr-template` | WARN | the PR template's headings (required sections) and checkbox count |
| `base-branch` | BLOCK | the base branch pinned by the docs vs `--base` (`vX.Y.Z` placeholders only WARN) |
| `default-branch` | PASS | the repository's default branch |
| `ci-branch` | WARN | `on.pull_request[.branches\|branches-ignore]` of every workflow; names the ones the base branch skips |
| `issue-is-pr` / `issue-closed` | BLOCK | the `--issue` target is a PR / is closed |
| `issue-claimed` / `issue-claim-comment` / `issue-linked-pr` | WARN | assignees, `/claim` comments, open cross-referenced PRs |
| `maintainer-activity` | WARN | merged PRs in the last 30 days, merge ratio of the last 20 closed PRs |
| `github-access` | WARN | a read failed, so the verdict is incomplete |

### Permissions and safety

- Every GitHub read is `gh api --method GET` (repository contents, issues,
  pull-request search). No POST/PATCH/PUT/DELETE, no `gh pr create`, no clone.
- The skill never reads, prints or stores a token; it reuses the user's existing
  `gh` login.
- It reads only what the user's account can already see.
- On failure it prints `错误: …` plus one `提示: …` line and exits 2 — no stack
  trace, and nothing is retried in a loop.

### Files

- `scripts/preflight.mjs` — the single-file CLI, Node standard library only.
- `scripts/preflight.test.mjs` — offline tests: `node --test scripts/preflight.test.mjs`.

### Known noise

Phrase scanning is per-line substring matching, so a README that merely mentions
`LLM` or `Copilot` produces a `policy-ai` WARN; read the evidence line before
asking the user to change anything. Workflow parsing reads branch filters only
(`paths` filters are ignored), and issue comments/timeline use the first page.
See `README.md` in this directory for the full boundary list.

### 中文备注

- **触发条件**：准备对任何仓库（尤其是别人的仓库）开 PR 之前；要定 `--base`、要写 PR 描述、
  要挑一个 issue 开工时。只读审阅、CI 排查、自己仓库的合并按钮不需要它。
- **只读权限**：只用 `gh api --method GET` 读仓库文件、issue、评论、timeline 和 PR 搜索；
  不发写请求、不 clone、不 `gh pr create`；不读不存 token，直接复用 `gh` 的登录态。
- **依赖**：Node 18+（只用标准库，无需 `npm install`）+ 已登录的 `gh`（`gh auth status`
  正常且能读目标仓库）+ 可访问 `api.github.com`。缺 `gh` 或未登录时只输出 `错误:` 和一行
  `提示:`，退出码 2，不打印堆栈。
