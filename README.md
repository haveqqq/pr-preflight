# pr-preflight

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
pr-preflight rules      # 列出内置规则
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
ok  	github.com/pr-preflight/pr-preflight/internal/preflight	0.085s
```

37 个用例（含子测试），全部离线：`testdata/` 里是 6 个假仓库 + issue 的固定 JSON（PR / 被认领 / 已关闭 / 有联动 PR），`Run` 通过 `Fetcher` 接口注入一个读目录的假 client，不发任何请求。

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

## 代码结构

```
cmd/pr-preflight/main.go        CLI、退出码、人类可读输出
internal/preflight/
  types.go      Level/Result/Report + 规则表
  policy.go     政策短语扫描、模板解析、目标分支抽取
  workflow.go   on.pull_request 分支过滤解析（用 yaml.Node，绕开 YAML 1.1 把 on 解析成 true 的坑）
  issue.go      issue 规则（纯函数，喂 JSON）
  activity.go   活跃度判定
  github.go     gh 子进程 / HTTP 回退
  run.go        编排、配置、排序、下一步建议
```

`On` 的坑单独说明：`yaml.v3` 解码成 `map[string]any` 时会把裸 `on:` 解析成布尔 `true` 键，因此工作流解析直接走 `yaml.Node` 按原始键名取值。
