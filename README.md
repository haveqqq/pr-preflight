# pr-preflight

简体中文 | [English](README.en.md)

在提交 PR **之前**，读一遍目标仓库的贡献规则：它到底收不收 PR、要不要 Human Note、base 分支会不会跑 CI、issue 是不是已经被别人认领。

真实踩过的坑（工具就是为这些场景写的）：

- cc-switch 的模板要求 `Human Note / 本人说明`，缺了会被维护者直接关闭；
- lazygit 的 CONTRIBUTING 明确写不收 PR；
- 有些仓库的 CI 只挂 `pull_request: branches: [main]`，向别的分支提 PR 永远没有 checks；
- 有些仓库要求先 `/claim` issue，而 issue 可能已被别人认领或已有联动 PR。

## 安装

需要 Go 1.22+。

```sh
git clone <this repo> && cd pr-preflight
go build -o dist/pr-preflight.exe ./cmd/pr-preflight   # Windows
go build -o dist/pr-preflight ./cmd/pr-preflight       # Linux/macOS
```

依赖只有 `gopkg.in/yaml.v3`（解析 GitHub Actions 工作流）。源码树内构建：

```sh
GOPROXY=https://goproxy.cn,direct GOSUMDB=sum.golang.google.cn go build ./...
```

## 用法

```sh
pr-preflight check <owner/repo> [--issue N] [--base BRANCH] [--json] [--config FILE]
pr-preflight diff [--base BRANCH] [--json] [--config FILE]   # 推送前检查自己分支的改动
pr-preflight rules      # 列出内置规则
pr-preflight ui [--port 8788] [--host 127.0.0.1] [--no-open]   # 本地网页
pr-preflight version
```

| 退出码 | 含义 |
| --- | --- |
| 0 | PASS，没有需要处理的事项 |
| 1 | WARN，有需要人工核对/准备的事项 |
| 2 | BLOCK，大概率白费力气，先别提 |

`--base` 不填时依次取：`.preflight.yml` 的 `base` → 仓库默认分支。

### 示例

```sh
$ pr-preflight check owner/repo
pr-preflight  owner/repo  base=main  default=main
------------------------------------------------
WARN   前置流程  存在前置流程要求（"open an issue first", "human note", …），按顺序完成再提 PR
       CONTRIBUTING.md:198  «1. **Open an issue first** for new features — PRs for features that are not a good fit may be closed.»
       …
WARN   PR 模板  提交时必须包含以下段落：Human Note / 本人说明 / Summary / Overview / Related Issue / Screenshots / Checklist（模板要求 Human Note / 本人说明）；另有 4 个 checkbox 需自检（不阻塞）
PASS   CI 触发分支  main 会触发 3/3 个 pull_request 工作流：.github/workflows/ci.yml, …
------------------------------------------------
结论: WARN  (0 阻塞 / 3 警告 / 4 通过)
下一步建议:
  1. 人工改写并遵守政策；若禁止 AI 生成，PR 描述必须由本人撰写
  2. 先按文档走流程：开 issue / 讨论 / /claim，拿到同意后再提 PR
  3. 把上述段落逐条写进 PR 描述
```

`--json` 输出结构化结果，字段稳定（`skipped` 只在有 workflow 被分支过滤跳过时出现）：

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
      "name": "CI 触发分支",
      "level": "WARN",
      "message": "v1.2.9 会触发 2/3 个 pull_request 工作流：…/frontend-invariants.yml, …/pr-target-branch.yml；被分支过滤跳过 1 个：…/windows-lib-tests.yml (branches: main)",
      "evidence": [{ "file": ".github/workflows/windows-lib-tests.yml", "text": "branches: main" }],
      "skipped": [".github/workflows/windows-lib-tests.yml"],
      "suggestion": "被跳过的工作流不会在 PR 上产生 checks；若它含关键测试，换用会触发它的 base"
    }
  ],
  "next_steps": ["…"]
}
```

`evidence.file` 是仓库内路径时 `line` 为真实行号；来自 API 时 file 形如 `api:issues/#12/comments`。

### 配置

工作目录下的 `.preflight.yml`（或 `--config`）：

```yaml
ignore: [ai-policy]                     # 规则 id，见 `pr-preflight rules`
extra_block_phrases: ["no unsolicited PRs"]
base: v1.2.9
```

注意 `ignore` 用的是本工具的规则 id（`policy-ai`、`pr-template`…），不是文档里的短语。

## 推送前检查自己的改动（diff）

`check` 回答「这个 PR 该不该提」，`diff` 回答「自己这串提交有没有踩到常见坑」。纯本地 git，只读，不发网络请求。

```sh
pr-preflight diff                          # base 按下面的顺序自动解析
pr-preflight diff --base master            # 指定基准分支
pr-preflight diff --base master --json     # 结构化输出
pr-preflight diff --config .preflight.yml  # 指定配置文件
```

base 解析顺序：`--base` → `.preflight.yml` 的 `diff.base` → `origin/HEAD` → `main`。显式 `--base` 不存在直接报错；自动解析时缺失的候选会跳过，全都找不到才报错并列出试过的名字。

检查范围是 `git merge-base <base> HEAD` 到 `HEAD` 的已提交改动，未提交/暂存区不看。退出码与 `check` 相同：0 PASS / 1 WARN / 2 BLOCK（参数、配置、git 错误也是 2）。

### 示例（feat/diff 对比 master 的真实输出）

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

这次改动含 5 个源码文件和 2 个测试文件，所以 `diff-tests` PASS；唯一 WARN 来自 `diff-size`（1957 行 > 400）。上面是提交 `1107877` 的快照，随后补文档会让文件数和行数变化，结论不变。

`--json` 在 `check` 的字段之外多两个：`merge_base` 和 `files`（每项 `{path, status, added, deleted, binary?}`，`status` 取 `A/M/D/T`，二进制文件 `binary: true` 且行数记 0）：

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

### 四条规则

| ID | 级别 | 触发条件 | 输出 |
| --- | --- | --- | --- |
| `diff-tests` | WARN | 改动命中源码模式（默认按语言家族：Web/JS-TS `src/**`、`packages/*/src/**`、`apps/*/src/**`；Go `*.go`、`cmd/**`、`internal/**`、`pkg/**`），但没有任何测试文件改动 | 列改到的源码文件 + 期望的测试模式 |
| `diff-i18n` | BLOCK | 改动命中 locale 模式（默认 `locales/*.yml`、`locales/*.yaml`、`src/i18n/locales/*.json`），同目录下已存在的语言文件没有全部改到 | 缺哪些语言文件 |
| `diff-generated` | BLOCK | 改动包含生成物：`target/**`、`dist/**`、`node_modules/**`、`*.exe`、`*.dll`、`*.so`、`*.dylib`、`__pycache__/**` | 命中的文件列表 |
| `diff-size` | WARN | 改动文件数 > `max_files`（默认 10）或新增+删除行数 > `max_lines`（默认 400） | 实际数字与阈值 |

locale 目录里只有一个语言文件时不触发；只比较同一目录、同属 locale 模式的已存在文件。范围为空时出一条 PASS 提示，不跑四条规则。

### 配置

`diff` 读同一个 `.preflight.yml` 的 `diff:` 段，没写的字段用默认值：

```yaml
diff:
  base: main                 # --base 优先级更高
  max_files: 10
  max_lines: 400
  test_patterns: ["tests/**", "*_test.go", "*.test.ts"]
  # 按语言家族给的默认值；其他布局（lib/、app/、services/…）需要自己补
  sources: ["src/**", "packages/*/src/**", "apps/*/src/**", "*.go", "cmd/**", "internal/**", "pkg/**"]
  generated: ["target/**", "dist/**", "node_modules/**", "*.exe"]
  locales: ["locales/*.yml", "src/i18n/locales/*.json"]
```

解析失败（YAML 坏、阈值负数、显式 `--config` 不存在）直接报错退出 2，不会带着半套配置继续跑。

### 已知边界

- 默认 `sources` 按语言家族给：Web/JS-TS 用 `src/**`、`packages/*/src/**`、`apps/*/src/**`，Go 用 `*.go`、`cmd/**`、`internal/**`、`pkg/**`。`lib/`、`app/`、`services/` 这类布局不在默认值里，需要自己在 `sources` 里补；`*_test.go` 先按测试分类，所以 `*.go` 不用写排除。
- 只看已提交的 `merge-base..HEAD`；未提交、暂存区、`git stash` 都不算。
- 关闭了重命名检测：改名按「删除 + 新增」计，`diff-size` 会偏大，重命名的生成物也会被拦住。
- glob 只支持 `*`、`**`、`?`，没有 `[...]`、`{a,b}`、`!` 取反；模式不锚定仓库根，`dist/**` 也会匹配 `packages/web/dist/...`——这是刻意的，`node_modules/**`、`__pycache__/**` 这类嵌套目录才不会漏。结尾写 `/` 视同 `/**`。
- 二进制文件统计不了行数，`diff-size` 只算文件数；`.png`/`.zip` 这类靠 `diff-generated` 显式拦截。
- `diff-i18n` 只比较同目录下已存在的语言文件：新增一个语言（比如新加 `locales/ja.yml`）不会反过来要求改其他语言，除非同目录的旧文件有没改到的。
- 文件名含制表符或引号时 git 会给路径加引号，v0 不解析（正常项目遇不到）。
- 生成物规则只看路径模式，不读 `.gitignore`；被 ignore 的文件本来也不会进 diff。
- `--json` 复用 `check` 的 `Report` 形状，`default_branch` 为空（本地检查没有远端默认分支的概念），额外字段见上。

## Agent Skill

`skill/` 是可安装的 Agent Skill：把它复制进 agent 的技能目录，准备提 PR 前让 agent 先跑
一遍检查。它读目标仓库的 CONTRIBUTING / README / PR 模板 / workflow / issue，给出
PASS / WARN / BLOCK 结论和 `文件:行号` 证据，回答「这个 PR 到底该不该提、base 选哪个、
描述里必须有哪些段落、这个 issue 是不是已经有人在做」。

**依赖**：Node 18+（只 import `node:child_process`、`node:url`，不需要 `npm install`）
和**已登录的 `gh`**（`gh auth status` 能看到账号，且该账号能读目标仓库）。
**只读**：全部请求都是 `gh api --method GET`，不发写请求、不 `gh pr create`、不 clone、
不改目标仓库，也不读不存任何 token（直接用 `gh` 自己的登录态）。

**与 Go CLI 的规则差异**：规则 id、级别、退出码（0/1/2）和 `--json` 字段完全一致，唯独
不读 `.preflight.yml`——`ignore` / `extra_block_phrases` / `base` 只在 Go CLI 生效。

```sh
# Claude Code（全局；项目内用 .claude/skills/）
cp -r skill ~/.claude/skills/pr-preflight
# Orca（bot 读取的共享 skills 目录）
cp -r skill ~/.agents/skills/pr-preflight
# 不安装也能直接用
node skill/scripts/preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
```

退出码同样是 0 PASS / 1 WARN / 2 BLOCK（非法输入与 `gh` 未登录/网络失败也是 2，只打印
`错误: …` 加一行 `提示: …`，不堆栈）。真实输出（`gh` 已登录，只读）：

```
$ node skill/scripts/preflight.mjs t8y2/dbx --issue 16830
WARN   前置流程  存在前置流程要求（"/claim"），按顺序完成再提 PR
       CONTRIBUTING.md:8  «2. Comment on the issue you want to work on so others do not duplicate the effort. Use `/claim` to claim it, …»
WARN   issue 已被认领  #16830 已被 @Evvvvvvvan 认领，先确认对方进度
       api:issues/#16830  «assignees: @Evvvvvvvan»
WARN   评论中有人认领  #16830 的评论里有人表达了认领意向（/claim）
       api:issues/#16830/comments:1  «@Evvvvvvvan: /claim»
结论: WARN  (0 阻塞 / 5 警告 / 4 通过)
```

测试不需要网络（注入假 fetcher/exec）：

```sh
$ node --test skill/scripts/preflight.test.mjs
ℹ tests 33
ℹ pass 33
ℹ fail 0
```

Skill 版与 Go CLI 的差异只有一条（不读 `.preflight.yml`），规则本身没动。安装细节、规则表、
三个仓库的实测输出和已知边界见 [`skill/README.md`](skill/README.md)，给 agent 的操作说明在
[`skill/SKILL.md`](skill/SKILL.md)。

## 图形界面

```sh
pr-preflight ui                    # http://127.0.0.1:8788/，自动打开浏览器
pr-preflight ui --port 8791        # 换端口
pr-preflight ui --no-open          # 不自动开浏览器
pr-preflight ui --host 0.0.0.0     # 对局域网开放，页面顶部会挂警告
```

单页、离线：HTML/CSS/JS 用 `go:embed` 编进二进制，不引前端框架、不用 CDN，断网也能开；深/浅色跟随系统的 `prefers-color-scheme`。

页面能做的事：

- 填 `owner/repo`（可选 Issue / Base）点「检查」，顶部结论条给出 PASS/WARN/BLOCK 和阻塞/警告/通过计数；
- 每条规则一张卡片：级别、名称、消息、`文件:行号` 证据与原文片段；被 CI 跳过的 workflow 单独列出；
- 底部「下一步建议」，以及导出 JSON、复制等价的 CLI 命令、打开仓库页；
- 右上角「中文 / EN」切换：标题、表头、按钮、提示、错误、空状态和 tooltip 都有中英两份，点一下即时生效并记在 `localStorage`；第一次打开时按浏览器语言选（中文→中文，其余→英文），同时更新 `<html lang>`，页面文案表就是 `assets/i18n.json`，测试校验中英键集合一致、页面引用的键都存在；
- 最近 10 次检查存在浏览器 `localStorage`，点一下就回看当时的结果；
- 加载中显示耗时进度；`gh` 未登录、仓库不存在（404）、网络失败都会给出具体错误和排查提示，不会白屏。

页面用的就是两个接口：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/check` | 请求 `{repo, issue?, base?}`，返回 `results[].{id,name,level,message,suggestion,evidence[].{file,line,snippet}}`、`verdict`、`counts`、`suggestions` |
| GET | `/api/health` | `{ok: true, exposed: <bool>}`；`exposed` 为 true 时页面顶部显示非本机监听的警告 |

错误统一是 `{"error": "..."}`：400 输入非法（repo 不是 `owner/name`、issue 不是正整数）、405 方法不对、429 已有检查在跑、502 GitHub / `gh` 读取失败。服务端直接复用 `internal/preflight` 的检查，不复制规则；同一时刻只跑一个检查。

## 规则列表

`pr-preflight rules` 的输出来自代码里的同一张表。

| id | 级别 | 判定方式 |
| --- | --- | --- |
| `policy-contribution` | BLOCK | 在文档里逐行找 `no pull requests` / `do not open` / `not accepting contributions` / `不接受 pr` / 自定义短语；`do not open` 要求同行出现 PR 字样 |
| `policy-ai` | WARN | `ai-generated` / `ai generated` / `llm` / `chatgpt` / `copilot` / `automated pr` / `ai 生成` / `不要用 AI` |
| `policy-process` | WARN | `human note` / `本人说明` / `discuss first` / `open an issue first` / `/claim` / `先讨论` / `先提 issue` |
| `pr-template` | WARN | 找到模板时列出所有 markdown 标题作为必填段落，统计 checkbox 数（不阻塞） |
| `base-branch` | BLOCK | 从 CONTRIBUTING/README 抽目标分支；与 base 不一致即 BLOCK；`vX.Y.Z` 这类占位符降级为 WARN |
| `default-branch` | PASS | 仓库默认分支 |
| `ci-branch` | WARN | 解析 `.github/workflows/*.y(a)ml` 的 `on.pull_request[.branches\|branches-ignore]`，分别列出「会触发」与「被分支过滤跳过」的 workflow；**只要有 pull_request 工作流被 base 过滤掉就 WARN**（不只是全部跳过时），全部命中才 PASS |
| `issue-is-pr` | BLOCK | `--issue N` 对应的对象带 `pull_request` 字段 |
| `issue-closed` | BLOCK | issue `state == closed` |
| `issue-claimed` | WARN | `assignee`/`assignees` 非空 |
| `issue-linked-pr` | WARN | timeline 里 `cross-referenced` 且源为 **open** 的 PR |
| `issue-claim-comment` | WARN | 评论命中 `/claim`、`认领`、`I'll take`、`我来了` |
| `maintainer-activity` | WARN | search API 统计近 30 天合并数；为 0 或最近 20 个关闭 PR 全未合并 → WARN |
| `github-access` | WARN | 有 API 读取失败，提示结论可能不完整 |

读取的文件顺序：`CONTRIBUTING.md` → `.github/CONTRIBUTING.md` → `docs/CONTRIBUTING.md` → `README.md` → `.github/PULL_REQUEST_TEMPLATE.md` → `.github/pull_request_template.md` → `pull_request_template.md` → `.github/PULL_REQUEST_TEMPLATE/*`。

两个 PR 模板大小写变体都要探测：GitHub 的 contents API 区分大小写，实际仓库里两种都存在（cc-switch 用的是小写）。

## 真实仓库跑出来的结论

三条命令都是 `gh` 已登录状态下直接跑的，输出做了截断/脱敏。

### 1. `owner/cc-switch` — 有 Human Note 要求（WARN，exit 1）

```
WARN   AI 政策  存在 AI/自动化政策（"copilot", "ai-generated", "ai 生成"），提交前逐条核对原文
       CONTRIBUTING.md:233  «4. **Open an issue first.** Drive-by PRs with no prior discussion — especially AI-generated ones — may be closed without review.»
       CONTRIBUTING.md:503  «6. **本人说明须亲自写。** PR 模板里的「Human Note / 本人说明」必须用你自己的话说清楚你想做什么，不允许 AI 生成。»
WARN   前置流程  存在前置流程要求（"open an issue first", "human note", "先讨论"），按顺序完成再提 PR
       CONTRIBUTING.md:198  «1. **Open an issue first** for new features …»
       CONTRIBUTING.md:235  «6. **Write the Human Note yourself.** …»
       .github/pull_request_template.md:1  «Human Note / 本人说明»
WARN   PR 模板  提交时必须包含以下段落：Human Note / 本人说明 / Summary / 概述 / … / Checklist / 检查清单（模板要求 Human Note / 本人说明）；另有 4 个 checkbox 需自检（不阻塞）
PASS   CI 触发分支  main 会触发 3/3 个 pull_request 工作流：ci.yml, labeler.yml, schema-version.yml
PASS   维护者活跃度  近 30 天合并 388 个 PR，近 20 个关闭 PR 中 17 个被合并，涉及 38 位作者
结论: WARN  (0 阻塞 / 3 警告 / 4 通过)
```

结论合理：必须先开 issue 讨论，PR 描述里必须自己写 `Human Note / 本人说明`。

### 2. `zhukunpenglinyutong/desktop-cc-gui` — base 不是 main（WARN，exit 1）

```
$ pr-preflight check zhukunpenglinyutong/desktop-cc-gui --base v1.2.9
WARN   PR 模板  提交时必须包含以下段落：Base branch / Description / Testing
WARN   目标分支  贡献文档要求目标分支是「vX.Y.Z」这类开发分支，而不是 v1.2.9，分支名需人工确认
       CONTRIBUTING.md:99  «Base branch**: the newest `vX.Y.Z` (see above).»
PASS   默认分支  仓库默认分支 main
WARN   CI 触发分支  v1.2.9 会触发 2/3 个 pull_request 工作流：frontend-invariants.yml, pr-target-branch.yml；被分支过滤跳过 1 个：windows-lib-tests.yml (branches: main)
       .github/workflows/windows-lib-tests.yml  «branches: main»
PASS   维护者活跃度  近 30 天合并 59 个 PR，近 20 个关闭 PR 中 18 个被合并，涉及 14 位作者
结论: WARN  (0 阻塞 / 4 警告 / 2 通过)
```

这条是 `ci-branch` 规则的典型场景：默认分支是 `main`（跑 `--base main` 是 3/3 全命中），但日常 PR 要提到最新的 `vX.Y.Z` 开发分支，而唯一跑 Rust 测试的 `windows-lib-tests.yml` 只挂 `main`——它在 `v1.2.9` 上不会跑，PR 上看不到那组 checks。只报「有 2 个会跑」会让人误判成没问题，所以必须降 WARN 并点名被跳过的那一个。仓库自己还有 `pr-target-branch.yml` 专门拦「把功能 PR 提到 main」。

### 3. `t8y2/dbx` — `/claim` 流程（WARN，exit 1）

```
WARN   前置流程  存在前置流程要求（"/claim"），按顺序完成再提 PR
       CONTRIBUTING.md:8  «2. Comment on the issue you want to work on so others do not duplicate the effort. Use `/claim` to claim it, or `/unclaim` …»
WARN   PR 模板  提交时必须包含以下段落：变更说明 / Change Description / 变更类型 / Change Type / 涉及前端 / Frontend Changes / 验证 / Validation / 关联 Issue / Related Issue；另有 10 个 checkbox 需自检（不阻塞）
PASS   CI 触发分支  main 会触发 6/6 个 pull_request 工作流：ci.yml, database-environments.yml, …
PASS   维护者活跃度  近 30 天合并 914 个 PR，近 20 个关闭 PR 中 11 个被合并，涉及 23 位作者
结论: WARN  (0 阻塞 / 3 警告 / 4 通过)
```

带 `--issue` 再跑一次（真实 payload，非 fixture）：

```
$ pr-preflight check t8y2/dbx --issue 16903        # 已被认领的 issue
WARN   issue 已被认领  #16903 已被 @furina1365 认领，先确认对方进度
WARN   评论中有人认领  #16903 的评论里有人表达了认领意向（/claim）
       api:issues/#16903/comments:1  «@furina1365: /claim»

$ pr-preflight check t8y2/dbx --issue 16911        # 这是个 PR 编号
BLOCK  issue 实为 PR  #16911 是一个 PR 编号，不是 issue
       api:issues/#16911  «https://github.com/t8y2/dbx/pull/16911»
结论: BLOCK  (1 阻塞 / 3 警告 / 4 通过)
```

## 测试

```sh
$ go test ./...
?   	github.com/pr-preflight/pr-preflight/cmd/pr-preflight	[no test files]
ok  	github.com/pr-preflight/pr-preflight/internal/diff	11.853s
ok  	github.com/pr-preflight/pr-preflight/internal/preflight	0.082s
ok  	github.com/pr-preflight/pr-preflight/internal/ui	0.123s
```

118 个用例（含子测试），全部离线。`internal/preflight` 用 `testdata/` 里 6 个假仓库 + issue 的固定 JSON（PR / 被认领 / 已关闭 / 有联动 PR），`Run` 通过 `Fetcher` 接口注入一个读目录的假 client，不发任何请求；`internal/ui` 有 19 个页面/接口用例：`httptest` + 注入的 runner，不碰网络，覆盖正常返回、非法 repo/issue/base、runner 报错（502）、方法不对（405）、并发只跑一个（429）、`/api/health`、`go:embed` 里的表单与结果容器，以及 `i18n.json`（严格 JSON、中英键集合一致、页面与脚本引用的键都存在且没有无人引用的键）。

`internal/diff` 的 62 个用例分两层：纯函数（numstat/name-status 解析含二进制 `-`、glob 匹配表、locale 集合比较、阈值边界、生成物识别、配置解析与错误）和在临时 git 仓库里造分支与提交的集成用例（`TestAnalyzeRules` 14 组场景覆盖四条规则的 PASS/WARN/BLOCK 与退出码，含 Go 布局下改 `internal/x.go` 不改测试必须 WARN、同时改 `x_test.go` 必须 PASS；另有 base 解析顺序、merge-base 范围、无改动、非 git 目录、空仓库、坏配置、无共同历史）。

```
testdata/
  repo-forbidden/      CONTRIBUTING 明确拒收 PR
  repo-human-note/     PR 模板要求 Human Note
  repo-ci-main/        CI 只挂 main（base=dev 全部跳过）
  repo-ci-mixed/       一个只挂 main + 一个挂全部分支（base=dev 部分跳过）
  repo-clean/          on: [push, pull_request]，无模板
  repo-base-pin/       CONTRIBUTING 指定 base 为 stable
  issue_*.json         issue 固定 JSON
  config.yml           .preflight.yml 解析用例
```

覆盖点：政策扫描（行号精确）、`do not open` 的 PR 语境守卫、模板段落/checkbox、workflow 的 branches / branches-ignore / 列表与映射两种写法、glob 匹配、base 不一致与占位符、issue 五种状态、config 的 ignore 生效、ci-branch 的三种结局（全命中 / 部分跳过 / 全跳过）及 JSON 里的 `skipped` 列表。

## 限制与已知边界

**实现取舍**

- 访问层优先 `gh api` 子进程（复用本机登录态），没有 `gh` 时回退 `GITHUB_TOKEN`/`GH_TOKEN` + HTTP。一次完整检查约 12–15 次 API 调用，冷启动 10–20 秒。
- 只读：不 clone、不改仓库、不发任何写请求。

**已知误报**

- `llm` / `copilot` / `ai-generated` 是整行子串匹配，命中 README 里介绍别的 AI 产品、或 `llm-pi-ai` 这类包名（cc-switch、dbx 都有这种噪声）。所以这类只能给 WARN，证据行要人看。
- `do not open` 已加「同行必须出现 PR 字样」的守卫，否则会把 `do not open a public issue`（安全问题渠道）判成拒收 PR——这是 desktop-cc-gui 上实测到的误报，改完才复测通过。
- 目标分支是正则抽的（`base branch: X`、`against the \`X\` branch`、带引号的 `v1.2.9`），文档用散文写「请提到我们的开发线」抽不到；`vX.Y.Z` 这种占位符降级成 WARN，不冒充精确答案。
- PR 模板的「必填段落」= 模板里所有 markdown 标题，不区分哪些是可选说明。

**已知漏报**

- 只探测上面列出的路径；`docs/pull_request_template.md`、`PULL_REQUEST_TEMPLATE.txt`、企业自定义模板都不看。
- 评论与 timeline 只取第一页（`per_page=100`），超长 issue 会漏。
- workflow 只看 `on.pull_request` / `on.pull_request_target` 的分支维度，忽略 `paths`、`types` 过滤——「分支命中但 paths 不命中所以不会跑」判不出来。
- `branches` 用了 GitHub 的 glob（`*` 不跨 `/`，`**` 跨），但不支持排除组合与 `!` 前缀。
- 活跃度：`search` API 的 `total_count` 上限 1000；「外部作者」用 repo owner 近似，组织仓库下会把 org 成员算成外部。
- 不检查 CODEOWNERS、DCO/sign-off、CLA、commit message 规范、issue 模板。
- 私有仓库/无权限仓库只会落一条 `github-access` WARN，不会假装通过。

**图形界面的边界**

- `ui` 是长驻进程，不读启动目录的 `.preflight.yml`（否则结果会被“从哪儿启动”绑住）；`ignore` / `extra_block_phrases` 目前只在 CLI 生效。
- 检查开始后不能取消，只能等它跑完（一次完整检查约 12–15 次 API 调用）。同一时刻只允许一个检查，并发提交会收到 429。
- 「最近 10 次检查」只是浏览器 `localStorage`：换浏览器或清缓存就没了；记录里含仓库 README 片段，不建议在共享电脑上留。
- 页面没有鉴权，`--host 0.0.0.0` 时同一网络的人都能用它消耗你的 GitHub 配额——页面会显示警告，但这只是提醒，不是访问控制。

## 代码结构

```
cmd/pr-preflight/
  main.go       CLI、退出码、人类可读输出、ui 子命令启动
  diff.go       diff 子命令：本地 git 检查
internal/diff/
  diff.go       配置、Analyze、四条规则的编排
  git.go        git plumbing（merge-base / diff / ls-tree）+ numstat 与 name-status 解析
  rules.go      glob 匹配与 diff-tests / diff-i18n / diff-generated / diff-size
internal/preflight/
  types.go      Level/Result/Report + 规则表
  policy.go     政策短语扫描、模板解析、目标分支抽取
  workflow.go   on.pull_request 分支过滤解析（用 yaml.Node，绕开 YAML 1.1 把 on 解析成 true 的坑）
  issue.go      issue 规则（纯函数，喂 JSON）
  activity.go   活跃度判定
  github.go     gh 子进程 / HTTP 回退
  run.go        编排、配置、排序、下一步建议
internal/ui/
  ui.go         HTTP 服务（/api/check、/api/health、静态页）、Report → 页面 JSON、浏览器启动
  assets/       index.html / app.css / app.js / i18n.json，go:embed 进二进制
```

`On` 的坑单独说明：`yaml.v3` 解码成 `map[string]any` 时会把裸 `on:` 解析成布尔 `true` 键，因此工作流解析直接走 `yaml.Node` 按原始键名取值。
