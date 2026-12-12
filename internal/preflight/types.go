package preflight

// Level is the severity of a single check result.
type Level string

const (
	Pass  Level = "PASS"
	Warn  Level = "WARN"
	Block Level = "BLOCK"
)

// ExitCode maps a level to the CLI exit code contract: 0 PASS, 1 WARN, 2 BLOCK.
func (l Level) ExitCode() int {
	switch l {
	case Block:
		return 2
	case Warn:
		return 1
	}
	return 0
}

// Evidence points at the file and line that triggered a result.
type Evidence struct {
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

// Result is one rule outcome.
//
// Skipped carries the structured complement of a pass list: for ci-branch it is
// the pull_request workflows the base branch does not trigger.
type Result struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Level      Level      `json:"level"`
	Message    string     `json:"message"`
	Evidence   []Evidence `json:"evidence,omitempty"`
	Skipped    []string   `json:"skipped,omitempty"`
	Suggestion string     `json:"suggestion,omitempty"`
}

// Report is the whole read-only preflight verdict.
type Report struct {
	Repo          string   `json:"repo"`
	Base          string   `json:"base"`
	DefaultBranch string   `json:"default_branch"`
	Issue         int      `json:"issue,omitempty"`
	Verdict       Level    `json:"verdict"`
	ExitCode      int      `json:"exit_code"`
	Results       []Result `json:"results"`
	NextSteps     []string `json:"next_steps"`
}

// Rule describes an id in the built-in rule set (used by `pr-preflight rules`
// and referenced by the `ignore:` list in .preflight.yml).
type Rule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Level   Level  `json:"level"`
	Summary string `json:"summary"`
}

// Rules is the built-in rule table, in report order.
var Rules = []Rule{
	{"policy-contribution", "贡献政策", Block, "CONTRIBUTING/README 明确拒收外部 PR"},
	{"policy-ai", "AI 政策", Warn, "提到 AI/LLM/自动化 PR 的政策，需人工核对"},
	{"policy-process", "前置流程", Warn, "要求先讨论、先开 issue 或 /claim 认领"},
	{"pr-template", "PR 模板", Warn, "存在模板时列出提交必含段落"},
	{"base-branch", "目标分支", Block, "CONTRIBUTING 指定的目标分支与 base 不一致"},
	{"default-branch", "默认分支", Pass, "仓库默认分支"},
	{"ci-branch", "CI 触发分支", Warn, "base 分支不会触发 pull_request 工作流"},
	{"issue-is-pr", "issue 实为 PR", Block, "--issue 指向的是 PR 编号"},
	{"issue-closed", "issue 已关闭", Block, "issue 状态为 closed"},
	{"issue-claimed", "issue 已被认领", Warn, "issue 已有 assignee"},
	{"issue-linked-pr", "已有联动 PR", Warn, "timeline 里有 open 的 cross-referenced PR"},
	{"issue-claim-comment", "评论中有人认领", Warn, "评论出现 /claim、认领、I'll take 等"},
	{"maintainer-activity", "维护者活跃度", Warn, "近 30 天合并数为 0 或近 20 个关闭 PR 全未合并"},
	{"github-access", "GitHub 访问", Warn, "部分 API 读取失败，结论可能不完整"},
}

// ruleByID returns the registry entry for id.
func ruleByID(id string) Rule {
	for _, r := range Rules {
		if r.ID == id {
			return r
		}
	}
	return Rule{ID: id, Name: id, Level: Warn}
}

// newResult builds a Result whose name comes from the registry.
func newResult(id string, level Level, msg string, ev ...Evidence) Result {
	r := ruleByID(id)
	return Result{ID: id, Name: r.Name, Level: level, Message: msg, Evidence: ev}
}

// Verdict folds every result into the worst level present.
func Verdict(results []Result) Level {
	v := Pass
	for _, r := range results {
		if r.Level == Block {
			return Block
		}
		if r.Level == Warn {
			v = Warn
		}
	}
	return v
}
