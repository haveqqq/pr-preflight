# pr-preflight

[简体中文](README.md) | English

Read a repository's contribution rules **before** you open a pull request: does it accept PRs at all, does it require a Human Note, will CI even run on your base branch, and has someone already claimed the issue?

Real incidents this tool was built for:

- cc-switch's template requires `Human Note / 本人说明`; without it the maintainer closes the PR;
- lazygit's CONTRIBUTING says plainly that it does not accept PRs;
- some repositories only run CI on `pull_request: branches: [main]`, so a PR against any other branch never gets checks;
- some require claiming the issue first with `/claim`, and the issue may already be claimed or have a linked PR.

## Install

Go 1.22+.

```sh
git clone <this repo> && cd pr-preflight
go build -o dist/pr-preflight.exe ./cmd/pr-preflight   # Windows
go build -o dist/pr-preflight ./cmd/pr-preflight       # Linux/macOS
```

The only dependency is `gopkg.in/yaml.v3` (to parse GitHub Actions workflows). Building from the source tree:

```sh
GOPROXY=https://goproxy.cn,direct GOSUMDB=sum.golang.google.cn go build ./...
```

## Usage

```sh
pr-preflight check <owner/repo> [--issue N] [--base BRANCH] [--json] [--config FILE]
pr-preflight diff [--base BRANCH] [--json] [--config FILE]   # check your branch before pushing
pr-preflight rules      # list the built-in rules
pr-preflight ui [--port 8788] [--host 127.0.0.1] [--no-open]   # local web UI
pr-preflight version
```

| exit code | meaning |
| --- | --- |
| 0 | PASS, nothing to address |
| 1 | WARN, something needs a human check or preparation |
| 2 | BLOCK, likely wasted effort — do not open the PR yet |

When `--base` is omitted: `.preflight.yml`'s `base` → the repository's default branch.

### Example

```sh
$ pr-preflight check owner/repo
pr-preflight  owner/repo  base=main  default=main
------------------------------------------------
WARN   Pre-flight process  the repo requires a step first ("open an issue first", "human note", …); follow it before opening a PR
       CONTRIBUTING.md:198  «1. **Open an issue first** for new features — PRs for features that are not a good fit may be closed.»
       …
WARN   PR template  the PR description must contain: Human Note / 本人说明 / Summary / Overview / Related Issue / Screenshots / Checklist (the template requires Human Note / 本人说明); 4 more checkboxes are self-checks (not blocking)
PASS   CI branches  main triggers 3/3 pull_request workflows: .github/workflows/ci.yml, …
------------------------------------------------
Verdict: WARN  (0 blocking / 3 warnings / 4 passed)
Next steps:
  1. Rewrite the description yourself and follow the policy; if AI is forbidden, the PR body must be written by you
  2. Follow the documented flow: open an issue / discuss / /claim, then open the PR once approved
  3. Include each listed section in the PR description
```

`--json` returns the same data with a stable shape (`skipped` only appears when workflows are filtered out by branch):

```json
{
  "repo": "zhukunpenglinyutong/desktop-cc-gui",
  "base": "v1.2.9",
  "default_branch": "main",
  "verdict": "WARN",
  "exit_code": 1,
  "results": [
    {
      "id": "ci-branch",
      "name": "CI branches",
      "level": "WARN",
      "message": "v1.2.9 triggers 2/3 pull_request workflows: …/frontend-invariants.yml, …/pr-target-branch.yml; 1 is skipped by its branch filter: …/windows-lib-tests.yml (branches: main)",
      "evidence": [{ "file": ".github/workflows/windows-lib-tests.yml", "text": "branches: main" }],
      "skipped": [".github/workflows/windows-lib-tests.yml"],
      "suggestion": "skipped workflows never report checks on the PR; if one carries the key tests, use a base that triggers it"
    }
  ],
  "next_steps": ["…"]
}
```

`evidence.file` is a repository path (with a real `line`) or an API-shaped reference such as `api:issues/#12/comments`.

### Configuration

`.preflight.yml` in the working directory (or `--config`):

```yaml
ignore: [ai-policy]                     # rule ids, see `pr-preflight rules`
extra_block_phrases: ["no unsolicited PRs"]
base: v1.2.9
```

`ignore` uses this tool's rule ids (`policy-ai`, `pr-template`, …), not phrases from the documents.

## Diff (check your own changes before pushing)

`check` answers "should this PR exist"; `diff` answers "does this commit range hit the usual pitfalls". Local git only, read-only, no network requests.

```sh
pr-preflight diff                          # base resolved in the order below
pr-preflight diff --base master            # explicit base branch
pr-preflight diff --base master --json     # structured output
pr-preflight diff --config .preflight.yml  # explicit config file
```

Base resolution order: `--base` → `diff.base` in `.preflight.yml` → `origin/HEAD` → `main`. An explicit `--base` that does not exist is an error; missing fallback candidates are skipped, and only when none exist does it fail and list what it tried.

The checked range is the committed `git merge-base <base> HEAD`..`HEAD`; uncommitted and staged changes are not included. Exit codes match `check`: 0 PASS / 1 WARN / 2 BLOCK (argument, config and git errors also exit 2).

### Example (real run of feat/diff against master)

```sh
$ pr-preflight diff --base master
pr-preflight diff  pr-preflight-diff  base=master  merge-base=1d6acb7  9 个文件
----------------------------------------------------------------------------
PASS   测试改动  改动了 5 个源码文件，并同步改了 2 个测试文件
PASS   i18n 同步  改动未命中 locale 目录（locales/*.yml、locales/*.yaml、src/i18n/locales/*.json）
PASS   生成物  没有生成物/构建产物（已检查 target/**、dist/**、node_modules/**、*.exe、*.dll、*.so、*.dylib、__pycache__/**）
WARN   改动规模  9 个文件、+1947/-10 行（共 1957 行），超过阈值：文件 10、行 400
----------------------------------------------------------------------------
结论: WARN  (0 阻塞 / 1 警告 / 3 通过)
下一步建议:
  1. 拆成多个小 PR：单个 PR 控制在 10 个文件、400 行以内
```

The rule messages are Chinese in the CLI today; the layout is what `check` prints too. This range holds 5 source files and 2 test files, so `diff-tests` passes, and the only WARN comes from `diff-size` (1957 lines > 400). That output is a snapshot of commit `1107877`; the documentation commits that follow change the file and line counts, not the verdict.

`--json` adds two fields to the `check` shape: `merge_base` and `files` (each `{path, status, added, deleted, binary?}` with `status` in `A/M/D/T`; binary files set `binary: true` and count 0 lines):

```json
{
  "repo": "pr-preflight-diff",
  "base": "master",
  "default_branch": "",
  "verdict": "WARN",
  "exit_code": 1,
  "results": [ "…" ],
  "next_steps": [ "拆成多个小 PR：单个 PR 控制在 10 个文件、400 行以内" ],
  "merge_base": "1d6acb7",
  "files": [
    { "path": "internal/diff/diff.go", "status": "A", "added": 258, "deleted": 0 },
    { "path": "cmd/pr-preflight/main.go", "status": "M", "added": 15, "deleted": 2 }
  ]
}
```

### The four rules

| ID | level | when it fires | output |
| --- | --- | --- | --- |
| `diff-tests` | WARN | changed files match the source patterns (defaults by language family — web/JS-TS: `src/**`, `packages/*/src/**`, `apps/*/src/**`; Go: `*.go`, `cmd/**`, `internal/**`, `pkg/**`) but no test file changed | the changed source files plus the expected test patterns |
| `diff-i18n` | BLOCK | changed files match a locale pattern (default `locales/*.yml`, `locales/*.yaml`, `src/i18n/locales/*.json`) and not every existing language file in the same directory changed | the missing language files |
| `diff-generated` | BLOCK | the range contains build output: `target/**`, `dist/**`, `node_modules/**`, `*.exe`, `*.dll`, `*.so`, `*.dylib`, `__pycache__/**` | the matching files |
| `diff-size` | WARN | more than `max_files` files (default 10) or more than `max_lines` added+deleted lines (default 400) | actual numbers and thresholds |

A locale directory holding a single language file never fires; only existing files in the same directory and matching the locale patterns are compared. An empty range produces one PASS note instead of running the four rules.

### Configuration

`diff` reads the `diff:` section of the same `.preflight.yml`; anything omitted keeps its default:

```yaml
diff:
  base: main                 # --base wins
  max_files: 10
  max_lines: 400
  test_patterns: ["tests/**", "*_test.go", "*.test.ts"]
  # defaults grouped by language family; other layouts (lib/, app/, services/…) need their own entry
  sources: ["src/**", "packages/*/src/**", "apps/*/src/**", "*.go", "cmd/**", "internal/**", "pkg/**"]
  generated: ["target/**", "dist/**", "node_modules/**", "*.exe"]
  locales: ["locales/*.yml", "src/i18n/locales/*.json"]
```

A parse failure (bad YAML, negative threshold, explicit `--config` that does not exist) exits 2 instead of running on half a config.

### Known boundaries

- Default `sources` are grouped by language family: web/JS-TS gets `src/**`, `packages/*/src/**`, `apps/*/src/**`; Go gets `*.go`, `cmd/**`, `internal/**`, `pkg/**`. Layouts such as `lib/`, `app/` or `services/` are not covered and need an explicit `sources` entry; `*_test.go` is classified as a test before sources are considered, so `*.go` needs no exclusion.
- Only the committed `merge-base..HEAD` range is checked; uncommitted changes, the index and `git stash` are ignored.
- Rename detection is off: a rename counts as delete plus add, so `diff-size` skews high and a renamed generated file is still caught.
- Globs support `*`, `**` and `?` only — no `[...]`, `{a,b}` or `!` negation; patterns are not anchored to the repository root, so `dist/**` also matches `packages/web/dist/...`. That is deliberate so `node_modules/**` and `__pycache__/**` catch nested directories. A trailing `/` means `/**`.
- Binaries have no line counts, so `diff-size` counts them as files only; `.png`/`.zip` payloads should be caught explicitly by `diff-generated`.
- `diff-i18n` only compares existing language files in the same directory: adding a new language (say `locales/ja.yml`) does not force edits to the others, unless an older sibling was left untouched.
- Paths containing tabs or quotes are quoted by git; v0 does not unquote them (rare in practice).
- The generated rule is path-based and does not read `.gitignore`; ignored files never enter the diff anyway.
- `--json` reuses the `check` `Report` shape, so `default_branch` is empty (a local check has no remote default branch); the extra fields are described above.

## Web UI

```sh
pr-preflight ui                    # http://127.0.0.1:8788/, opens the browser
pr-preflight ui --port 8791        # another port
pr-preflight ui --no-open          # do not open a browser
pr-preflight ui --host 0.0.0.0     # expose to the LAN; the page shows a warning
```

Single page, offline: HTML/CSS/JS are embedded with `go:embed`, no frontend framework and no CDN, so it works without a network; light/dark follows `prefers-color-scheme`.

What the page does:

- enter `owner/repo` (optionally Issue / Base) and press Check; the verdict bar shows PASS/WARN/BLOCK and the blocking/warning/passed counts;
- one card per rule: level, name, message, `file:line` evidence and the quoted text; skipped CI workflows are listed separately;
- "next steps" at the bottom, plus export JSON, copy the equivalent CLI command, and open the repository;
- a "中文 / EN" toggle in the top-right corner: titles, section headers, buttons, hints, errors, empty states and tooltips all ship in both languages, the switch applies instantly and is remembered in `localStorage`; the first visit follows the browser language (Chinese → Chinese, anything else → English) and updates `<html lang>`. The copy table is `assets/i18n.json`; tests assert that both languages carry the same key set and that every key the page references exists;
- the last 10 checks live in browser `localStorage`; click one to see the result again;
- progress while running; missing `gh` login, a 404 repository and network failures each produce a concrete error instead of a blank page.

It uses two endpoints:

| method | path | description |
| --- | --- | --- |
| POST | `/api/check` | body `{repo, issue?, base?}` → `results[].{id,name,level,message,suggestion,evidence[].{file,line,snippet}}`, `verdict`, `counts`, `suggestions` |
| GET | `/api/health` | `{ok: true, exposed: <bool>}`; `exposed` is true when not bound to localhost and the page shows a warning |

Errors are always `{"error": "..."}`: 400 for invalid input (repo not `owner/name`, issue not a positive integer), 405 for the wrong method, 429 when a check is already running, 502 when GitHub / `gh` fails. The server reuses `internal/preflight` instead of duplicating rules, and only one check runs at a time.

## Rules

`pr-preflight rules` prints the same table that lives in the code.

| id | level | how it is decided |
| --- | --- | --- |
| `policy-contribution` | BLOCK | scans documents line by line for `no pull requests` / `do not open` / `not accepting contributions` / `不接受 pr` / configured phrases; `do not open` must share the line with a PR word |
| `policy-ai` | WARN | `ai-generated` / `ai generated` / `llm` / `chatgpt` / `copilot` / `automated pr` / `ai 生成` / `不要用 AI` |
| `policy-process` | WARN | `human note` / `本人说明` / `discuss first` / `open an issue first` / `/claim` / `先讨论` / `先提 issue` |
| `pr-template` | WARN | when a template exists, every markdown heading becomes a required section; counts checkboxes (not blocking) |
| `base-branch` | BLOCK | extracts the target branch from CONTRIBUTING/README; a mismatch with base blocks; placeholders such as `vX.Y.Z` degrade to WARN |
| `default-branch` | PASS | the repository default branch |
| `ci-branch` | WARN | parses `on.pull_request[.branches\|branches-ignore]` in `.github/workflows/*.y(a)ml` and lists both triggering and skipped workflows; **any pull_request workflow filtered out by the base produces WARN**, not only when all are skipped; PASS only when every one matches |
| `issue-is-pr` | BLOCK | the object behind `--issue N` carries a `pull_request` field |
| `issue-closed` | BLOCK | issue `state == closed` |
| `issue-claimed` | WARN | non-empty `assignee`/`assignees` |
| `issue-linked-pr` | WARN | timeline has a `cross-referenced` event whose source is an **open** PR |
| `issue-claim-comment` | WARN | a comment matches `/claim`, `认领`, `I'll take`, `我来了` |
| `maintainer-activity` | WARN | search API counts merges in the last 30 days; zero, or none of the last 20 closed PRs merged → WARN |
| `github-access` | WARN | an API read failed, so the verdict may be incomplete |

Files are read in this order: `CONTRIBUTING.md` → `.github/CONTRIBUTING.md` → `docs/CONTRIBUTING.md` → `README.md` → `.github/PULL_REQUEST_TEMPLATE.md` → `.github/pull_request_template.md` → `pull_request_template.md` → `.github/PULL_REQUEST_TEMPLATE/*`.

Both case variants of the PR template are probed: GitHub's contents API is case-sensitive and real repositories use both (cc-switch uses the lowercase one).

## Real-repository results

All three commands were run with `gh` already authenticated; output is truncated/redacted.

### 1. `owner/cc-switch` — Human Note required (WARN, exit 1)

```
WARN   AI policy  an AI/automation policy exists ("copilot", "ai-generated", "ai 生成"); read it before submitting
       CONTRIBUTING.md:233  «4. **Open an issue first.** Drive-by PRs with no prior discussion — especially AI-generated ones — may be closed without review.»
       CONTRIBUTING.md:503  «6. **本人说明须亲自写。** …»
WARN   Pre-flight process  the repo requires a step first ("open an issue first", "human note", "先讨论")
       CONTRIBUTING.md:198  «1. **Open an issue first** for new features …»
       CONTRIBUTING.md:235  «6. **Write the Human Note yourself.** …»
       .github/pull_request_template.md:1  «Human Note / 本人说明»
WARN   PR template  must contain: Human Note / 本人说明 / Summary / 概述 / … / Checklist / 检查清单; 4 more checkboxes are self-checks
PASS   CI branches  main triggers 3/3 pull_request workflows: ci.yml, labeler.yml, schema-version.yml
PASS   Maintainer activity  388 PRs merged in 30 days; 17 of the last 20 closed merged; 38 authors
Verdict: WARN  (0 blocking / 3 warnings / 4 passed)
```

The result is correct: discuss in an issue first, and write the Human Note yourself.

### 2. `zhukunpenglinyutong/desktop-cc-gui` — base is not main (WARN, exit 1)

```
$ pr-preflight check zhukunpenglinyutong/desktop-cc-gui --base v1.2.9
WARN   PR template  must contain: Base branch / Description / Testing
WARN   Target branch  CONTRIBUTING requires a `vX.Y.Z` development branch, not v1.2.9; confirm the branch name
       CONTRIBUTING.md:99  «Base branch**: the newest `vX.Y.Z` (see above).»
PASS   Default branch  main
WARN   CI branches  v1.2.9 triggers 2/3 pull_request workflows: frontend-invariants.yml, pr-target-branch.yml; skipped 1: windows-lib-tests.yml (branches: main)
       .github/workflows/windows-lib-tests.yml  «branches: main»
PASS   Maintainer activity  59 PRs merged in 30 days; 18 of the last 20 closed merged; 14 authors
Verdict: WARN  (0 blocking / 4 warnings / 2 passed)
```

This is the canonical `ci-branch` case: the default branch is `main` (3/3 with `--base main`), but day-to-day PRs target the newest `vX.Y.Z` development branch, while the only Rust test workflow, `windows-lib-tests.yml`, is pinned to `main` — it never runs on `v1.2.9`, so that group of checks is absent from the PR. Reporting only "2 workflows will run" would mislead, hence WARN naming the skipped one. The repository also has `pr-target-branch.yml` to reject feature PRs into `main`.

### 3. `t8y2/dbx` — `/claim` flow (WARN, exit 1)

```
WARN   Pre-flight process  the repo requires a step first ("/claim")
       CONTRIBUTING.md:8  «2. Comment on the issue you want to work on so others do not duplicate the effort. Use `/claim` …»
WARN   PR template  must contain: 变更说明 / Change Description / 变更类型 / Change Type / 涉及前端 / Frontend Changes / 验证 / Validation / 关联 Issue / Related Issue; 10 more checkboxes are self-checks
PASS   CI branches  main triggers 6/6 pull_request workflows: ci.yml, database-environments.yml, …
PASS   Maintainer activity  914 PRs merged in 30 days; 11 of the last 20 closed merged; 23 authors
Verdict: WARN  (0 blocking / 3 warnings / 4 passed)
```

With `--issue` (real payload, not a fixture):

```
$ pr-preflight check t8y2/dbx --issue 16903        # an issue claimed by someone else
WARN   Issue already claimed  #16903 is assigned to @furina1365; check their progress first
WARN   Claim comment          a comment expresses intent to claim (/claim)
       api:issues/#16903/comments:1  «@furina1365: /claim»

$ pr-preflight check t8y2/dbx --issue 16911        # this number is a PR
BLOCK  Issue is a PR  #16911 is a pull request number, not an issue
       api:issues/#16911  «https://github.com/t8y2/dbx/pull/16911»
Verdict: BLOCK  (1 blocking / 3 warnings / 4 passed)
```

## Tests

```sh
$ go test ./...
?   	github.com/pr-preflight/pr-preflight/cmd/pr-preflight	[no test files]
ok  	github.com/pr-preflight/pr-preflight/internal/diff	11.853s
ok  	github.com/pr-preflight/pr-preflight/internal/preflight	0.082s
ok  	github.com/pr-preflight/pr-preflight/internal/ui	0.123s
```

118 cases including subtests, all offline. `internal/preflight` uses the six fake repositories in `testdata/` plus fixed issue JSON (PR / claimed / closed / linked PR), and `Run` gets a directory-reading fake client through the `Fetcher` interface, so no request is made; `internal/ui` has 19 page/API cases: `httptest` with an injected runner, covering normal results, invalid repo/issue/base, runner failure (502), wrong method (405), concurrency limit (429), `/api/health`, the embedded form/result containers, and `i18n.json` (strict JSON, identical key sets in both languages, every referenced key present and no unused key).

The 62 cases in `internal/diff` come in two layers: pure functions (numstat/name-status parsing including binary `-`, the glob matching table, locale set comparison, threshold boundaries, generated-file detection, config parsing and its errors) and integration cases that create branches and commits in throwaway git repositories (`TestAnalyzeRules` runs 14 scenarios covering PASS/WARN/BLOCK and exit codes for the four rules, including a Go layout where changing `internal/x.go` alone must WARN and changing `internal/x_test.go` as well must pass, plus base resolution order, the merge-base range, empty ranges, non-git directories, repositories without commits, bad configs and unrelated histories).

```
testdata/
  repo-forbidden/      CONTRIBUTING refuses PRs
  repo-human-note/     template requires Human Note
  repo-ci-main/        CI only on main (base=dev skips everything)
  repo-ci-mixed/       one workflow on main + one on all branches (base=dev partially skips)
  repo-clean/          on: [push, pull_request], no template
  repo-base-pin/       CONTRIBUTING pins base to stable
  issue_*.json         fixed issue JSON
  config.yml           .preflight.yml parsing cases
```

Coverage: policy scanning (exact line numbers), the PR-context guard for `do not open`, template sections/checkboxes, workflow `branches` / `branches-ignore` in list and mapping forms, glob matching, base mismatch and placeholders, five issue states, config `ignore`, all three `ci-branch` outcomes (all match / partially skipped / all skipped) and the `skipped` list in JSON.

## Limitations

**Implementation choices**

- GitHub access prefers the `gh api` subprocess (reusing your login) and falls back to `GITHUB_TOKEN`/`GH_TOKEN` over HTTP. A full check is roughly 12–15 API calls, 10–20 s cold.
- Read-only: no cloning, no repository writes, no mutating requests.

**Known false positives**

- `llm` / `copilot` / `ai-generated` match anywhere in a line, so they also hit READMEs that mention other AI products or packages such as `llm-pi-ai` (both cc-switch and dbx have this noise). That is why they only produce WARN, with the evidence line for a human to judge.
- `do not open` has a guard requiring a PR word on the same line; otherwise `do not open a public issue` (a security channel) would be read as refusing PRs — a real false positive found on desktop-cc-gui.
- The target branch is extracted with regexes (`base branch: X`, `against the \`X\` branch`, quoted `v1.2.9`); prose such as "please target our development line" is not extracted. Placeholders like `vX.Y.Z` degrade to WARN rather than pretending to be an exact answer.
- A template's "required sections" are all markdown headings; optional and required sections are not distinguished.

**Known false negatives**

- Only the paths listed above are probed; `docs/pull_request_template.md`, `PULL_REQUEST_TEMPLATE.txt` and company-specific templates are ignored.
- Comments and timeline read the first page only (`per_page=100`); very long issues are truncated.
- Workflows only consider the branch dimension of `on.pull_request` / `on.pull_request_target`; `paths` and `types` filters are ignored, so "branch matches but paths do not, therefore it will not run" cannot be detected.
- `branches` uses GitHub's globs (`*` does not cross `/`, `**` does) but does not support exclusion combinations or `!` prefixes.
- Activity: the search API's `total_count` caps at 1000; "external authors" approximates by the repo owner, so org members count as external.
- CODEOWNERS, DCO/sign-off, CLA, commit message conventions and issue templates are not checked.
- Private or unauthorized repositories only produce a single `github-access` WARN; the tool never pretends they passed.

**Web UI limits**

- `ui` is a long-running process and does not read `.preflight.yml` from the launch directory (the result should not depend on where it was started); `ignore` / `extra_block_phrases` currently apply to the CLI only.
- A running check cannot be cancelled; wait for it (12–15 API calls). Only one check at a time; concurrent submissions get 429.
- "Last 10 checks" is browser `localStorage`: another browser or a cleared cache loses them, and the records contain README snippets, so avoid shared machines.
- The page has no authentication; with `--host 0.0.0.0` anyone on the same network can spend your GitHub quota — the warning is a reminder, not access control.

## Code layout

```
cmd/pr-preflight/
  main.go       CLI, exit codes, human output, ui subcommand
  diff.go       diff subcommand: local git checks
internal/diff/
  diff.go       config, Analyze, orchestration of the four rules
  git.go        git plumbing (merge-base / diff / ls-tree) + numstat and name-status parsing
  rules.go      glob matching and diff-tests / diff-i18n / diff-generated / diff-size
internal/preflight/
  types.go     Level/Result/Report + rule table
  policy.go    policy phrase scan, template parsing, target branch extraction
  workflow.go  on.pull_request branch filtering (yaml.Node, avoiding YAML 1.1 turning `on` into true)
  issue.go     issue rules (pure functions over JSON)
  activity.go  maintainer activity
  github.go    gh subprocess / HTTP fallback
  run.go       orchestration, config, ordering, next steps
internal/ui/
  ui.go        HTTP server (/api/check, /api/health, static page), Report → page JSON, browser launch
  assets/      index.html / app.css / app.js / i18n.json, embedded with go:embed
```

The `on` gotcha deserves a note: decoding with `yaml.v3` into `map[string]any` turns the bare `on:` key into boolean `true`, so workflow parsing walks a `yaml.Node` and reads the original key names.
