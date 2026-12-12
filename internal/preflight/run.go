package preflight

import (
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the optional .preflight.yml in the working directory.
type Config struct {
	Ignore            []string `yaml:"ignore"`
	ExtraBlockPhrases []string `yaml:"extra_block_phrases"`
	Base              string   `yaml:"base"`
}

// LoadConfig reads .preflight.yml (or the explicit path). A missing default
// file is not an error.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		for _, candidate := range []string{".preflight.yml", ".preflight.yaml"} {
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
		}
	}
	if path == "" {
		return Config{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	return c, nil
}

// Options is one check invocation.
type Options struct {
	Repo   string
	Issue  int
	Base   string
	Config Config
}

// Run performs every check and returns the report. It only reads.
func Run(f Fetcher, opts Options) (*Report, error) {
	ignore := map[string]bool{}
	for _, id := range opts.Config.Ignore {
		if id = strings.TrimSpace(id); id != "" {
			ignore[id] = true
		}
	}

	var info struct {
		DefaultBranch string `json:"default_branch"`
		FullName      string `json:"full_name"`
	}
	if err := f.JSON("", &info); err != nil {
		return nil, fmt.Errorf("读取仓库信息失败: %w", err)
	}

	base := strings.TrimSpace(opts.Base)
	if base == "" {
		base = strings.TrimSpace(opts.Config.Base)
	}
	if base == "" {
		base = info.DefaultBranch
	}
	if base == "" {
		base = "main"
	}

	var access []string
	files := fetchDocs(f, &access)

	rs := scanPolicy(files, opts.Config.ExtraBlockPhrases)
	rs = append(rs, checkTemplate(files))
	rs = append(rs, checkBaseBranch(files, base))
	rs = append(rs, newResult("default-branch", Pass, "仓库默认分支 "+info.DefaultBranch,
		Evidence{File: "api:repos/" + opts.Repo, Text: "default_branch=" + info.DefaultBranch}))
	rs = append(rs, checkCI(f, base, &access)...)
	if opts.Issue > 0 {
		rs = append(rs, checkIssueRemote(f, opts.Issue, &access)...)
	}
	rs = append(rs, checkActivityRemote(f, opts.Repo, &access)...)
	if len(access) > 0 {
		rs = append(rs, newResult("github-access", Warn, "部分数据读取失败，结论可能不完整", accessEvidence(access)...))
	}

	rs = filterIgnored(rs, ignore)
	rs = orderResults(rs)

	report := &Report{
		Repo:          opts.Repo,
		Base:          base,
		DefaultBranch: info.DefaultBranch,
		Issue:         opts.Issue,
		Verdict:       Verdict(rs),
		Results:       rs,
	}
	report.ExitCode = report.Verdict.ExitCode()
	report.NextSteps = nextSteps(rs)
	return report, nil
}

// fetchDocs loads contribution docs, README and every PR template variant.
func fetchDocs(f Fetcher, access *[]string) []repoFile {
	var files []repoFile
	for _, p := range policyFiles {
		content, ok, err := f.File(p)
		if err != nil {
			*access = append(*access, p+": "+err.Error())
			continue
		}
		if ok {
			files = append(files, repoFile{Path: p, Content: content})
		}
	}
	names, ok, err := f.Dir(templateDir)
	if err != nil {
		*access = append(*access, templateDir+": "+err.Error())
		return files
	}
	if !ok {
		return files
	}
	sort.Strings(names)
	for _, n := range names {
		path := templateDir + "/" + n
		content, ok, err := f.File(path)
		if err != nil {
			*access = append(*access, path+": "+err.Error())
			continue
		}
		if ok {
			files = append(files, repoFile{Path: path, Content: content})
		}
	}
	return files
}

func checkBaseBranch(files []repoFile, base string) Result {
	tb, ok := detectTargetBranch(files)
	if !ok {
		return newResult("base-branch", Pass, "贡献文档未指定目标分支，按 base="+base+" 处理")
	}
	ev := Evidence{File: tb.File, Line: tb.Line, Text: tb.Text}
	if isPlaceholderBranch(tb.Branch) {
		r := newResult("base-branch", Warn,
			"贡献文档要求目标分支是「"+tb.Branch+"」这类开发分支，而不是 "+base+"，分支名需人工确认", ev)
		r.Suggestion = "找最新的 v* 开发分支，用 --base 指定"
		return r
	}
	if tb.Branch != base {
		r := newResult("base-branch", Block,
			"贡献文档指定目标分支 "+tb.Branch+"，当前 base="+base, ev)
		r.Suggestion = "改用 --base " + tb.Branch
		return r
	}
	return newResult("base-branch", Pass, "贡献文档指定的目标分支与 base 一致（"+base+"）", ev)
}

// checkCI verifies that base actually triggers a pull_request workflow.
func checkCI(f Fetcher, base string, access *[]string) []Result {
	names, ok, err := f.Dir(".github/workflows")
	if err != nil {
		*access = append(*access, ".github/workflows: "+err.Error())
	}
	if !ok || len(names) == 0 {
		r := newResult("ci-branch", Warn, "仓库没有 .github/workflows，该分支不会触发远端 CI（base="+base+"）")
		r.Suggestion = "确认 CI 是否在别处（CircleCI / Azure / 本地脚本），否则合并前没有自动检查兜底"
		return []Result{r}
	}
	sort.Strings(names)

	var wfs []*Workflow
	for _, n := range names {
		ln := strings.ToLower(n)
		if !strings.HasSuffix(ln, ".yml") && !strings.HasSuffix(ln, ".yaml") {
			continue
		}
		path := ".github/workflows/" + n
		content, ok, err := f.File(path)
		if err != nil {
			*access = append(*access, path+": "+err.Error())
			continue
		}
		if !ok {
			continue
		}
		w, err := ParseWorkflow(path, []byte(content))
		if err != nil {
			*access = append(*access, path+": "+err.Error())
			continue
		}
		if w != nil {
			wfs = append(wfs, w)
		}
	}

	if len(wfs) == 0 {
		r := newResult("ci-branch", Warn, "没有工作流监听 pull_request，该分支不会触发远端 CI（base="+base+"）")
		r.Suggestion = "接受无远端 checks，或先问维护者 CI 是否在别处"
		return []Result{r}
	}

	var hit, miss []*Workflow
	for _, w := range wfs {
		if w.Triggers(base) {
			hit = append(hit, w)
		} else {
			miss = append(miss, w)
		}
	}

	if len(hit) == 0 {
		r := newResult("ci-branch", Warn,
			fmt.Sprintf("该分支不会触发远端 CI：%s 被全部 %d 个 pull_request 工作流跳过 — %s",
				base, len(wfs), describeWorkflows(miss)))
		r.Skipped = workflowNames(miss)
		r.Evidence = skippedEvidence(miss)
		r.Suggestion = "换用会触发 CI 的 base，或接受 PR 上没有 checks"
		return []Result{r}
	}

	// A skipped workflow still matters: the one CI job that actually tests the
	// changed code may be exactly the one the base branch filters out.
	if len(miss) > 0 {
		r := newResult("ci-branch", Warn,
			fmt.Sprintf("%s 会触发 %d/%d 个 pull_request 工作流：%s；被分支过滤跳过 %d 个：%s",
				base, len(hit), len(wfs), strings.Join(workflowNames(hit), ", "),
				len(miss), describeWorkflows(miss)))
		r.Skipped = workflowNames(miss)
		r.Evidence = skippedEvidence(miss)
		r.Suggestion = "被跳过的工作流不会在 PR 上产生 checks；若它含关键测试，换用会触发它的 base"
		return []Result{r}
	}

	r := newResult("ci-branch", Pass,
		fmt.Sprintf("%s 会触发 %d/%d 个 pull_request 工作流：%s", base, len(hit), len(wfs), strings.Join(workflowNames(hit), ", ")),
		Evidence{File: hit[0].File, Text: base + " 命中 " + strings.Join(workflowNames(hit), ", ")})
	return []Result{r}
}

func workflowNames(ws []*Workflow) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.File)
	}
	return out
}

// describeWorkflows renders "file.yml (branches: main)" per workflow.
func describeWorkflows(ws []*Workflow) string {
	parts := make([]string, 0, len(ws))
	for _, w := range ws {
		parts = append(parts, w.File+" ("+w.Filter()+")")
	}
	return strings.Join(parts, "; ")
}

func skippedEvidence(ws []*Workflow) []Evidence {
	ev := make([]Evidence, 0, len(ws))
	for _, w := range ws {
		ev = append(ev, Evidence{File: w.File, Text: w.Filter()})
	}
	return ev
}

// checkIssueRemote loads the issue, its comments and its timeline.
func checkIssueRemote(f Fetcher, number int, access *[]string) []Result {
	var issue Issue
	if err := f.JSON(fmt.Sprintf("issues/%d", number), &issue); err != nil {
		*access = append(*access, fmt.Sprintf("issues/%d: %v", number, err))
		return nil
	}
	var comments []Comment
	if err := f.JSON(fmt.Sprintf("issues/%d/comments?per_page=100", number), &comments); err != nil {
		*access = append(*access, fmt.Sprintf("issues/%d/comments: %v", number, err))
	}
	var events []TimelineEvent
	if err := f.JSON(fmt.Sprintf("issues/%d/timeline?per_page=100", number), &events); err != nil {
		*access = append(*access, fmt.Sprintf("issues/%d/timeline: %v", number, err))
	}
	return CheckIssue(&issue, comments, events)
}

// checkActivityRemote samples merge behaviour over the last 30 days.
func checkActivityRemote(f Fetcher, repo string, access *[]string) []Result {
	since := time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	q := url.Values{}
	q.Set("q", fmt.Sprintf("repo:%s is:pr is:merged merged:>=%s", repo, since))
	q.Set("per_page", "100")

	var search struct {
		TotalCount int `json:"total_count"`
		Items      []struct {
			User GitUser `json:"user"`
		} `json:"items"`
	}
	if err := f.JSON("/search/issues?"+q.Encode(), &search); err != nil {
		*access = append(*access, "search/issues(merged 30d): "+err.Error())
		return nil
	}

	var closed []struct {
		MergedAt *string `json:"merged_at"`
		User     GitUser `json:"user"`
	}
	if err := f.JSON("pulls?state=closed&per_page=20&sort=updated&direction=desc", &closed); err != nil {
		*access = append(*access, "pulls(closed 20): "+err.Error())
		return nil
	}

	owner := repo
	if i := strings.Index(repo, "/"); i > 0 {
		owner = repo[:i]
	}
	authors := map[string]bool{}
	for _, it := range search.Items {
		if l := it.User.Login; l != "" && !strings.EqualFold(l, owner) {
			authors[l] = true
		}
	}
	a := Activity{MergedLast30: search.TotalCount, ClosedRecent: len(closed), DistinctAuthors: len(authors)}
	for _, p := range closed {
		if p.MergedAt != nil {
			a.MergedRecent++
		}
	}
	return []Result{CheckActivity(a)}
}

func accessEvidence(access []string) []Evidence {
	var ev []Evidence
	for i, a := range access {
		if i >= 4 {
			break
		}
		ev = append(ev, Evidence{File: "api", Text: truncate(a, 160)})
	}
	return ev
}

// filterIgnored drops rules listed in .preflight.yml ignore.
func filterIgnored(rs []Result, ignore map[string]bool) []Result {
	out := rs[:0]
	for _, r := range rs {
		if ignore[r.ID] {
			continue
		}
		out = append(out, r)
	}
	return out
}

// orderResults sorts results into the registry order so output is stable.
func orderResults(rs []Result) []Result {
	rank := map[string]int{}
	for i, r := range Rules {
		rank[r.ID] = i
	}
	key := func(id string) int {
		if r, ok := rank[id]; ok {
			return r
		}
		return len(Rules)
	}
	sort.SliceStable(rs, func(i, j int) bool { return key(rs[i].ID) < key(rs[j].ID) })
	return rs
}

// nextSteps collects actionable suggestions, deduped and capped.
func nextSteps(rs []Result) []string {
	seen := map[string]bool{}
	var steps []string
	for _, r := range rs {
		if r.Level == Pass || r.Suggestion == "" || seen[r.Suggestion] {
			continue
		}
		seen[r.Suggestion] = true
		steps = append(steps, r.Suggestion)
		if len(steps) == 5 {
			break
		}
	}
	if len(steps) == 0 {
		steps = []string{"没有发现阻塞项，可以开 PR"}
	}
	return steps
}
