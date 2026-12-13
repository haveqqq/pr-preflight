# pr-preflight · Agent Skill

Installable Agent Skill for Claude Code, Orca and any other agent: read a
repository's contribution rules *before* a pull request is opened. One Node file,
zero dependencies, and every GitHub read goes through the already logged-in `gh`.

Rule ids, severity levels, exit codes and the `--json` shape match the Go CLI in
the repository root. The single difference: this version does not read
`.preflight.yml` (see [Differences from the Go CLI](#differences-from-the-go-cli)).

## 快速开始

复制 `skill/` 到 agent 的技能目录（见下一节），或直接跑脚本：

```sh
node skill/scripts/preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
```

先看最后两段：`结论: <VERDICT> (… 阻塞 / … 警告 / … 通过)` 和 `下一步建议`。每条
WARN / BLOCK 都带证据——仓库内是 `文件:行号`，来自 API 的是 `api:issues/#42` 这类字段。

- **PASS（退出码 0）**：没有需要处理的事项，可以开 PR。
- **WARN（1）**：可以开，但每条 WARN 都要落实：补齐模板段落、自己写 Human Note、
  先 `/claim` 或先讨论、接受某些 CI 不会跑。
- **BLOCK（2）**：大概率被关掉或忽略，别开；把原因和证据回给用户。
- 退出码 2 也可能是输入非法或 `gh` 失败，此时读 stderr 的 `错误: … / 提示: …`。

## 安装

把整个 `skill/` 目录复制成技能目录，`SKILL.md` 必须位于该目录根部。

### Claude Code — `~/.claude/skills/`

```sh
# 全局：所有项目可用
cp -r skill ~/.claude/skills/pr-preflight

# 只给当前项目
cp -r skill .claude/skills/pr-preflight
```

Windows PowerShell：

```powershell
Copy-Item -Recurse skill "$env:USERPROFILE\.claude\skills\pr-preflight"
```

重启会话后，说「给 owner/repo 提 PR 前先检查一下」即可触发；也可以直接让 agent 读
`~/.claude/skills/pr-preflight/SKILL.md`。

### Orca — bot 的 `skills/` 目录

Orca 的 agent/bot 从共享技能目录 `~/.agents/skills/` 读取技能（它自带的 code-review、
firecrawl 等都在这里）：

```sh
cp -r skill ~/.agents/skills/pr-preflight
orca skills installed | grep pr-preflight   # 确认已注册
```

Windows 上目标目录是 `%USERPROFILE%\.agents\skills\pr-preflight`。

### 手动 — 不安装，直接跑

把 `skill/` 放在任意路径，脚本本身不依赖自身位置：

```sh
node /path/to/skill/scripts/preflight.mjs <owner/repo> --json
```

给 agent 用时让它读 `SKILL.md` 按步骤执行即可；脚本的 `--help` 也自带用法。

## Requirements

- Node 18 or newer (`node --version`). No `npm install`: the script imports only
  `node:child_process` and `node:url`.
- `gh` CLI installed and logged in: `gh auth status` shows the account, and that
  account can read the target repository.
- Network access to `api.github.com`.

## Usage

```sh
node scripts/preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
```

| Flag | Meaning |
| --- | --- |
| `<owner/repo>` | required; a malformed value fails immediately |
| `--issue N` | issue to follow up on; also checks state, assignment and linked PRs |
| `--base BRANCH` | PR target branch; defaults to the repository default branch |
| `--json` | structured output with the same fields as the Go CLI |

Exit codes:

| Code | Meaning | What the agent should do |
| --- | --- | --- |
| 0 | PASS | open the PR |
| 1 | WARN | open it only after handling every WARN line |
| 2 | BLOCK, or invalid input / gh failure | do not open; report reason and evidence |

Errors are always one `错误: …` line plus at most one `提示: …` hint — never a stack trace:

```
$ node scripts/preflight.mjs nope
错误: 仓库格式不合法: nope（应为 owner/repo）

pr-preflight — 提 PR 前检查目标仓库的贡献规则
...

$ node scripts/preflight.mjs a/b --issue abc
错误: --issue 必须是正整数，例如 --issue 16830
```

If `gh` is missing or logged out you get `错误: 未找到 gh CLI` or
`GitHub 拒绝了请求: …` followed by an actionable hint, and exit code 2.

## What it checks

Six core rules, with the same ids as the Go CLI. Every result carries evidence:
`file:line` inside the repository, or an `api:…` field name.

| id | Level | Detection |
| --- | --- | --- |
| `policy-contribution` | BLOCK | `no pull requests` / `do not open` / `not accepting contributions` / `不接受 pr` (`do not open` only counts when the same line mentions a PR) |
| `policy-ai` | WARN | `ai-generated` / `llm` / `chatgpt` / `copilot` / `automated pr` / `ai 生成` / `不要用 AI` |
| `policy-process` | WARN | `human note` / `本人说明` / `discuss first` / `open an issue first` / `/claim` / `先讨论` / `先提 issue` |
| `pr-template` | WARN | markdown headings of the PR template = required sections; checkbox count; Human Note / 本人说明 marker |
| `base-branch` | BLOCK | branch pinned by the docs ≠ `--base`; `vX.Y.Z` placeholders downgrade to WARN |
| `ci-branch` | WARN | `on.pull_request[.branches\|branches-ignore]` of each workflow; names the workflows the base branch skips |
| `issue-*` | BLOCK / WARN | `--issue` is a PR / closed / assigned / has a `/claim` comment / already has an open linked PR |
| `maintainer-activity` | WARN | merged PRs in the last 30 days; merge ratio of the last 20 closed PRs |

## Sample output (real repositories, read-only)

The CLI's human output is Chinese (the project language); `--json` field names are
stable and ASCII. All three runs below used the logged-in `gh`, read-only.

### 1. `owner/cc-switch` — template requires a Human Note (WARN, exit 1)

```
WARN   前置流程  存在前置流程要求（"open an issue first", "human note", "先讨论"），按顺序完成再提 PR
       CONTRIBUTING.md:235  «6. **Write the Human Note yourself.** The "Human Note / 本人说明" section of the PR template must say, in your own words, what you want to do. It must not be AI-gen…»
       .github/pull_request_template.md:1  «Human Note / 本人说明»
WARN   PR 模板  提交时必须包含以下段落：Human Note / 本人说明 / Summary / 概述 / Related Issue / 关联 Issue / Screenshots / 截图 / Checklist / 检查清单（模板要求 Human Note / 本人说明）；另有 4 个 checkbox 需自检（不阻塞）
       .github/pull_request_template.md
PASS   CI 触发分支  main 会触发 3/3 个 pull_request 工作流：.github/workflows/ci.yml, .github/workflows/labeler.yml, .github/workflows/schema-version.yml
PASS   维护者活跃度  近 30 天合并 383 个 PR，近 20 个关闭 PR 中 17 个被合并，涉及 38 位作者
结论: WARN  (0 阻塞 / 3 警告 / 4 通过)
```

### 2. `zhukunpenglinyutong/desktop-cc-gui --base v1.3.0` — CI branch coverage (WARN, exit 1)

```
WARN   目标分支  贡献文档要求目标分支是「vX.Y.Z」这类开发分支，而不是 v1.3.0，分支名需人工确认
       CONTRIBUTING.md:99  «Base branch**: the newest `vX.Y.Z` (see above).»
WARN   CI 触发分支  v1.3.0 会触发 2/3 个 pull_request 工作流：.github/workflows/frontend-invariants.yml, .github/workflows/pr-target-branch.yml；被分支过滤跳过 1 个：.github/workflows/windows-lib-tests.yml (branches: main)
       .github/workflows/windows-lib-tests.yml  «branches: main»
结论: WARN  (0 阻塞 / 4 警告 / 2 通过)
```

`windows-lib-tests.yml` is the only workflow running the Rust tests, and it only
triggers on `main` — so on `v1.3.0` those checks never appear on the PR. That is
why a partially triggered CI is still a WARN.

### 3. `t8y2/dbx --issue 16830` — issue already claimed (WARN, exit 1)

```
WARN   前置流程  存在前置流程要求（"/claim"），按顺序完成再提 PR
       CONTRIBUTING.md:8  «2. Comment on the issue you want to work on so others do not duplicate the effort. Use `/claim` to claim it, or `/unclaim` …»
WARN   issue 已被认领  #16830 已被 @Evvvvvvvan 认领，先确认对方进度
       api:issues/#16830  «assignees: @Evvvvvvvan»
WARN   评论中有人认领  #16830 的评论里有人表达了认领意向（/claim）
       api:issues/#16830/comments:1  «@Evvvvvvvan: /claim»
结论: WARN  (0 阻塞 / 5 警告 / 4 通过)
```

Note that run 2's README contains `do not open a public issue` (a security
channel) and it is *not* reported as `policy-contribution` BLOCK: the phrase only
counts when the same line mentions a PR.

`--json` matches the Go CLI (note `skipped` appears only when a workflow is
filtered out):

```json
{
  "repo": "owner/cc-switch",
  "base": "main",
  "default_branch": "main",
  "verdict": "WARN",
  "exit_code": 1,
  "results": [
    {
      "id": "pr-template",
      "name": "PR 模板",
      "level": "WARN",
      "message": "提交时必须包含以下段落：Human Note / 本人说明 / Summary / 概述 / …",
      "evidence": [{ "file": ".github/pull_request_template.md" }],
      "suggestion": "把上述段落逐条写进 PR 描述"
    }
  ],
  "next_steps": ["…"]
}
```

## Tests

```sh
$ node --test skill/scripts/preflight.test.mjs
...
ℹ tests 33
ℹ pass 33
ℹ fail 0
```

Nothing hits the network: `run()` takes an injected fetcher and `main()` takes an
injected `exec`/`fetcher`, so the tests feed fixed repository files and fixed
JSON. Covered: policy phrases with exact line numbers, the PR-context guard for
`do not open`, template sections / Human Note / checkboxes, workflow `branches`
and `branches-ignore` (inline lists, block lists, `on:` scalar / sequence / quoted
key), globs (`*` does not cross `/`), issues (is-PR, closed, assigned, `/claim`
comment, linked PR), ordering and verdict→exit-code, `run()` end to end with the
JSON shape and all three exit codes, `--json` parseability, and the invalid-input
and gh-failure hint paths.

## Permissions and read-only guarantee

- Only `gh api --method GET`: repository file contents, issues, issue comments,
  timeline, pull-request search.
- No write requests (no POST/PATCH/PUT/DELETE), no `gh pr create`, no clone, no
  change to the target repository.
- No token is read, printed or stored: it reuses the `gh` login; the script has no
  auth code of its own.
- It can only see what the user's account can already see.

## Differences from the Go CLI

| | Go CLI (repository root) | This skill |
| --- | --- | --- |
| Runtime | Go 1.22+, compiled binary | Node 18+, single file |
| Dependencies | `gopkg.in/yaml.v3` | none (the workflow `on:` block is parsed by an indentation reader) |
| Config | reads `.preflight.yml` (`ignore` / `extra_block_phrases` / `base`) | not read; ignore the corresponding result instead |
| Rule ids / levels / exit codes / `--json` fields | — | identical |

## Known boundaries

- Policy matching is per-line substring matching: a README mentioning another AI
  product, or an `llm-*` package name, will hit `policy-ai` — hence WARN, with the
  evidence line left for a human to judge.
- Workflows are read only for `on.pull_request` / `on.pull_request_target` branch
  filters; `paths` is ignored, and an `on: {pull_request: …}` flow mapping is
  treated as "unknown filter" = triggers everywhere, so a skip is never invented.
- Issue comments and timeline are the first page only (`per_page=100`).
- The target branch is extracted by regex (`base branch: X`, ``against the `X` branch``,
  a quoted `v1.2.9`); prose-only docs are not detected.
- Template "required sections" = every markdown heading in the template, with no
  distinction between required and optional.
- Activity uses the `search` API `total_count` (capped at 1000).
