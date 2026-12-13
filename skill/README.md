# pr-preflight · Agent Skill

给 Claude Code / Orca 等 agent 用的可安装版本：开 PR 前读一遍目标仓库的贡献规则。
单文件 Node 脚本，零依赖，所有 GitHub 访问都走已登录的 `gh`。

与仓库根目录的 Go CLI 规则 id、结论分级、退出码一致；区别只有一条：这个版本不读
`.preflight.yml`（见文末「与 Go CLI 的差异」）。

## 安装

把整个 `skill/` 目录复制成 agent 的技能目录，`SKILL.md` 必须位于该目录根部。

### Claude Code

```sh
# 全局（所有项目可用）
cp -r skill ~/.claude/skills/pr-preflight

# 只给当前项目
cp -r skill .claude/skills/pr-preflight
```

Windows PowerShell：

```powershell
Copy-Item -Recurse skill "$env:USERPROFILE\.claude\skills\pr-preflight"
```

重启会话后，说「给 owner/repo 提 PR 前先检查一下」即可触发；也可以直接让 agent
读 `~/.claude/skills/pr-preflight/SKILL.md`。

### Orca

Orca 的共享技能目录是 `~/.agents/skills/`（它自带的 code-review、firecrawl 等都在
这里）：

```sh
cp -r skill ~/.agents/skills/pr-preflight
orca skills installed | grep pr-preflight   # 确认已注册
```

### 手动 / 任意 agent

不需要安装：把 `skill/` 放进 PATH 能到的地方，直接跑脚本，或让 agent 读
`skill/SKILL.md` 按步骤执行。

```sh
node /path/to/skill/scripts/preflight.mjs <owner/repo>
```

## 用法

```sh
node scripts/preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
```

| 参数 | 说明 |
| --- | --- |
| `<owner/repo>` | 必填，目标仓库；格式不对直接报错 |
| `--issue N` | 要跟进的 issue 编号；会被检查状态/认领/联动 PR |
| `--base BRANCH` | PR 目标分支，默认取仓库默认分支 |
| `--json` | 输出与 Go CLI `--json` 同构的结构化结果 |

| 退出码 | 含义 | agent 该做什么 |
| --- | --- | --- |
| 0 | PASS | 可以开 PR |
| 1 | WARN | 可以开，但每条 WARN 都要处理（填模板段落、自己写 Human Note、先 `/claim`、接受部分 CI 不跑） |
| 2 | BLOCK（或输入/网络错误） | 别开；把原因和证据回给用户 |

错误输出永远是 `错误: …` + 最多一行 `提示: …`，不打印堆栈：

```
$ node scripts/preflight.mjs nope
错误: 仓库格式不合法: nope（应为 owner/repo）

pr-preflight — 提 PR 前检查目标仓库的贡献规则
...

$ node scripts/preflight.mjs a/b --issue abc
错误: --issue 必须是正整数，例如 --issue 16830
```

`gh` 未安装 / 未登录时会得到 `错误: 未找到 gh CLI` 或 `GitHub 拒绝了请求: …`，并附
`提示: 安装 GitHub CLI … / 运行 gh auth login …`，退出码 2。

## 检查项

六条核心规则，id 与 Go CLI 相同；每条结果的 `evidence` 都是仓库内 `文件:行号` 或
`api:…` 字段：

| id | 级别 | 判定 |
| --- | --- | --- |
| `policy-contribution` | BLOCK | `no pull requests` / `do not open` / `not accepting contributions` / `不接受 pr`（`do not open` 要求同行出现 PR 字样） |
| `policy-ai` | WARN | `ai-generated` / `llm` / `chatgpt` / `copilot` / `automated pr` / `ai 生成` / `不要用 AI` |
| `policy-process` | WARN | `human note` / `本人说明` / `discuss first` / `open an issue first` / `/claim` / `先讨论` / `先提 issue` |
| `pr-template` | WARN | 模板的 markdown 标题即必填段落；统计 checkbox 数；标出 Human Note / 本人说明 |
| `base-branch` | BLOCK | 贡献文档钉的目标分支 ≠ `--base`；`vX.Y.Z` 占位符降 WARN |
| `ci-branch` | WARN | 解析每个 workflow 的 `on.pull_request[.branches\|branches-ignore]`，点名被 base 跳过的 |
| `issue-*` | BLOCK/WARN | `--issue` 是 PR / 已关闭 / 已认领 / 评论 `/claim` / 已有 open 联动 PR |
| `maintainer-activity` | WARN | 近 30 天合并数；近 20 个关闭 PR 的合并比例 |

## 真实输出（gh 已登录，只读）

### 1. `owner/cc-switch` — 模板要求 Human Note（WARN，exit 1）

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

### 2. `zhukunpenglinyutong/desktop-cc-gui --base v1.3.0` — CI 分支覆盖（WARN，exit 1）

```
WARN   目标分支  贡献文档要求目标分支是「vX.Y.Z」这类开发分支，而不是 v1.3.0，分支名需人工确认
       CONTRIBUTING.md:99  «Base branch**: the newest `vX.Y.Z` (see above).»
WARN   CI 触发分支  v1.3.0 会触发 2/3 个 pull_request 工作流：.github/workflows/frontend-invariants.yml, .github/workflows/pr-target-branch.yml；被分支过滤跳过 1 个：.github/workflows/windows-lib-tests.yml (branches: main)
       .github/workflows/windows-lib-tests.yml  «branches: main»
结论: WARN  (0 阻塞 / 4 警告 / 2 通过)
```

唯一跑 Rust 测试的 `windows-lib-tests.yml` 只挂 `main`，在 `v1.3.0` 上不会跑——PR 上
看不到那组 checks，所以这条必须降 WARN 并点名。

### 3. `t8y2/dbx --issue 16830` — issue 已被认领（WARN，exit 1）

```
WARN   前置流程  存在前置流程要求（"/claim"），按顺序完成再提 PR
       CONTRIBUTING.md:8  «2. Comment on the issue you want to work on so others do not duplicate the effort. Use `/claim` to claim it, or `/unclaim` …»
WARN   issue 已被认领  #16830 已被 @Evvvvvvvan 认领，先确认对方进度
       api:issues/#16830  «assignees: @Evvvvvvvan»
WARN   评论中有人认领  #16830 的评论里有人表达了认领意向（/claim）
       api:issues/#16830/comments:1  «@Evvvvvvvan: /claim»
结论: WARN  (0 阻塞 / 5 警告 / 4 通过)
```

注意第 1 条里 `policy-ai` 没有误报成 BLOCK：`desktop-cc-gui` 的 README 有
`do not open a public issue`（安全渠道），被「同行必须出现 PR 字样」的守卫排除了。

`--json` 的字段与 Go CLI 一致（`skipped` 只在有 workflow 被跳过时出现）：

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

## 测试

```sh
$ node --test skill/scripts/preflight.test.mjs
...
ℹ tests 33
ℹ pass 33
ℹ fail 0
```

不跑网络：`run()` 接收注入的 fetcher，`main()` 接收注入的 `exec`/`fetcher`，测试用固定
JSON 与固定仓库文件喂进去。覆盖政策关键词与精确行号、`do not open` 的 PR 语境守卫、
模板段落/Human Note/checkbox、workflow 的 branches 与 branches-ignore（行内列表、块列表、
`on:` 标量/序列/带引号键）、glob（`*` 不跨 `/`）、issue 的 PR/关闭/认领/评论认领/联动 PR、
排序与 verdict→退出码、`run` 端到端 JSON 结构与三种退出码、`--json` 可解析、非法输入
与 gh 失败的提示路径。

## 权限与只读保证

- 只用 `gh api --method GET`：仓库文件内容、issue、issue 评论、timeline、PR 搜索。
- 不发写请求（无 POST/PATCH/PUT/DELETE）、不 `gh pr create`、不 clone、不改目标仓库。
- 不读不存 token：直接复用 `gh` 自己的登录态；脚本里没有任何认证代码。
- 只读用户账号本来就能读的东西。

## 与 Go CLI 的差异

| | Go CLI（仓库根目录） | 本 Skill |
| --- | --- | --- |
| 运行时 | Go 1.22+，编译成二进制 | Node 18+，单文件直接跑 |
| 依赖 | `gopkg.in/yaml.v3` | 无（workflow 的 `on:` 块用缩进解析器） |
| 配置 | 读 `.preflight.yml`（`ignore` / `extra_block_phrases` / `base`） | 不读；需要屏蔽某条规则就忽略对应结果 |
| 规则 id / 级别 / 退出码 / `--json` 字段 | 同左 | 一致 |

## 已知边界

- 政策是整行子串匹配：README 里提到别的 AI 产品、或 `llm-*` 包名都会命中 `policy-ai`，
  所以只给 WARN，证据行要人看。
- workflow 只看 `on.pull_request` / `on.pull_request_target` 的分支维度，忽略 `paths`；
  `on: {pull_request: …}` 这种 flow mapping 当作「未知过滤」= 全部触发，宁可不报跳过。
- issue 评论与 timeline 只取第一页（`per_page=100`）。
- 目标分支靠正则抽（`base branch: X`、`against the \`X\` branch`、带引号的 `v1.2.9`），
  散文式写法的文档抽不到。
- PR 模板的「必填段落」= 模板里所有 markdown 标题，不区分必填与可选。
- 活跃度用 `search` API 的 `total_count`（上限 1000）。
