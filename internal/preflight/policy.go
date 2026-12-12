package preflight

import (
	"fmt"
	"regexp"
	"strings"
)

// repoFile is a fetched text file from the target repository.
type repoFile struct {
	Path    string
	Content string
}

// policyFiles is the read order from the spec: contribution docs first, then
// README, then PR templates. GitHub's contents API is case sensitive, so the
// common case variants are listed explicitly.
var policyFiles = []string{
	"CONTRIBUTING.md",
	".github/CONTRIBUTING.md",
	"docs/CONTRIBUTING.md",
	"README.md",
	".github/PULL_REQUEST_TEMPLATE.md",
	".github/pull_request_template.md",
	"pull_request_template.md",
}

// templateDir holds one file per PR template variant.
const templateDir = ".github/PULL_REQUEST_TEMPLATE"

// Phrase classes. Matching is case-insensitive substring per line so that the
// evidence line number is exact.
var (
	blockPhrases = []string{
		"no pull requests",
		"do not open",
		"not accepting contributions",
		"不接受 pr",
	}
	aiPhrases = []string{
		"ai-generated", "ai generated", "llm", "chatgpt", "copilot",
		"automated pr", "不要用 ai", "ai 生成",
	}
	processPhrases = []string{
		"human note", "本人说明", "discuss first", "open an issue first",
		"/claim", "先讨论", "先提 issue",
	}
)

const maxEvidence = 6

// prMention is used by the context guard: "do not open" alone is too generic
// (desktop-cc-gui uses it for security issues), so the line must also mention
// a PR.
var prMention = regexp.MustCompile(`(?i)\bprs?\b|pull request`)

// phraseContext lists phrases that only count when the line is about PRs.
var phraseContext = map[string]*regexp.Regexp{
	"do not open": prMention,
}

// hit is one phrase match: which phrase, and where.
type hit struct {
	phrase string
	ev     Evidence
}

// scanPolicy greps every policy file for the built-in phrase classes plus the
// user supplied extra block phrases. One Result per class, evidence in file
// order with real line numbers.
func scanPolicy(files []repoFile, extraBlock []string) []Result {
	blockHits := collect(files, append(append([]string{}, blockPhrases...), extraBlock...))
	aiHits := collect(files, aiPhrases)
	processHits := collect(files, processPhrases)

	var results []Result
	if len(blockHits) > 0 {
		ev, phrases := flatten(blockHits)
		r := newResult("policy-contribution", Block,
			"仓库声明不接受外部 PR："+strings.Join(phrases, ", "), ev...)
		r.Suggestion = "不要提交 PR；先开 issue 询问维护者是否有例外通道"
		results = append(results, r)
	}
	if len(aiHits) > 0 {
		ev, phrases := flatten(aiHits)
		r := newResult("policy-ai", Warn,
			"存在 AI/自动化政策（"+strings.Join(phrases, ", ")+"），提交前逐条核对原文", ev...)
		r.Suggestion = "人工改写并遵守政策；若禁止 AI 生成，PR 描述必须由本人撰写"
		results = append(results, r)
	}
	if len(processHits) > 0 {
		ev, phrases := flatten(processHits)
		r := newResult("policy-process", Warn,
			"存在前置流程要求（"+strings.Join(phrases, ", ")+"），按顺序完成再提 PR", ev...)
		r.Suggestion = "先按文档走流程：开 issue / 讨论 / /claim，拿到同意后再提 PR"
		results = append(results, r)
	}
	return results
}

// collect finds every occurrence of each phrase, in file then line order.
func collect(files []repoFile, phrases []string) []hit {
	var out []hit
	last := ""
	for _, f := range files {
		for i, line := range strings.Split(f.Content, "\n") {
			for _, phrase := range phrases {
				if !containsFold(line, phrase) {
					continue
				}
				if guard, ok := phraseContext[phrase]; ok && !guard.MatchString(line) {
					continue
				}
				key := fmt.Sprintf("%s:%d", f.Path, i+1)
				if key == last {
					continue // one evidence line per file:line
				}
				last = key
				out = append(out, hit{phrase, Evidence{File: f.Path, Line: i + 1, Text: excerpt(line)}})
			}
		}
	}
	if len(out) > maxEvidence {
		out = out[:maxEvidence]
	}
	return out
}

// flatten turns hits into evidence plus the distinct matched phrases.
func flatten(hits []hit) ([]Evidence, []string) {
	var ev []Evidence
	var phrases []string
	seen := map[string]bool{}
	for _, h := range hits {
		ev = append(ev, h.ev)
		if !seen[h.phrase] {
			seen[h.phrase] = true
			phrases = append(phrases, fmt.Sprintf("%q", h.phrase))
		}
	}
	return ev, phrases
}

func containsFold(line, phrase string) bool {
	return strings.Contains(strings.ToLower(line), strings.ToLower(phrase))
}

func excerpt(line string) string {
	s := strings.TrimSpace(strings.Trim(line, "\r"))
	s = strings.TrimLeft(s, "#>-*|  ")
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// isTemplatePath reports whether a repo path is a PR template candidate.
func isTemplatePath(p string) bool {
	lp := strings.ToLower(p)
	if strings.HasPrefix(lp, templateDir+"/") || strings.HasPrefix(lp, strings.ToLower(templateDir)+"/") {
		return true
	}
	base := lp
	if i := strings.LastIndex(lp, "/"); i >= 0 {
		base = lp[i+1:]
	}
	return base == "pull_request_template.md"
}

// templateInfo is what the template check reports.
type templateInfo struct {
	Path      string
	Sections  []string
	Checkbox  int
	HumanNote bool
}

// scanTemplate inspects the first PR template found and extracts its required
// sections (markdown headings) and checkbox count.
func scanTemplate(files []repoFile) *templateInfo {
	for _, f := range files {
		if !isTemplatePath(f.Path) {
			continue
		}
		ti := &templateInfo{Path: f.Path}
		seen := map[string]bool{}
		for _, line := range strings.Split(f.Content, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "#") {
				title := strings.TrimSpace(strings.TrimLeft(t, "#"))
				title = strings.TrimRight(title, "# ")
				if title != "" && !seen[title] {
					seen[title] = true
					ti.Sections = append(ti.Sections, title)
				}
			}
			if strings.HasPrefix(t, "- [") || strings.HasPrefix(t, "* [") || strings.HasPrefix(t, "+ [") {
				ti.Checkbox++
			}
			if containsFold(t, "human note") || containsFold(t, "本人说明") {
				ti.HumanNote = true
			}
		}
		return ti
	}
	return nil
}

// checkTemplate renders the PR template finding.
func checkTemplate(files []repoFile) Result {
	ti := scanTemplate(files)
	if ti == nil {
		return newResult("pr-template", Pass, "仓库没有 PR 模板，无需按段落填写")
	}
	msg := "提交时必须包含以下段落：" + strings.Join(ti.Sections, " / ")
	if ti.Sections == nil {
		msg = "仓库有 PR 模板（" + ti.Path + "），按模板原文填写"
	}
	if ti.HumanNote {
		msg += "（模板要求 Human Note / 本人说明）"
	}
	if ti.Checkbox > 0 {
		msg += fmt.Sprintf("；另有 %d 个 checkbox 需自检（不阻塞）", ti.Checkbox)
	}
	r := newResult("pr-template", Warn, msg, Evidence{File: ti.Path})
	r.Suggestion = "把上述段落逐条写进 PR 描述"
	return r
}

// Target branch detection. CONTRIBUTING may pin the PR base ("target the
// v1.2.9 branch"). These patterns are deliberately narrow.
var targetBranchPatterns = []*regexp.Regexp{
	regexp.MustCompile("(?i)\\b(?:base|target)\\s+branch\\b[^\\n]{0,30}?[`\"']([A-Za-z0-9][A-Za-z0-9._/-]*)[`\"']"),
	regexp.MustCompile("(?i)\\b(?:base|target)\\s+branch\\s*(?:is|:|=)\\s*`?([A-Za-z0-9][A-Za-z0-9._/-]*)"),
	regexp.MustCompile("(?i)\\b(?:against|onto|into|to|target)\\s+the\\s+[`\"']([A-Za-z0-9][A-Za-z0-9._/-]*)[`\"']\\s+branch"),
	regexp.MustCompile("(?i)[`\"']([A-Za-z0-9][A-Za-z0-9._/-]*v[0-9]+(?:\\.[0-9]+)*)[`\"']\\s+branch"),
}

// placeholderBranch matches doc templates such as vX.Y.Z or <branch>.
var placeholderBranch = regexp.MustCompile(`(?i)^v?x(\.y(\.z)?)?$|^[<{].*[>}]$`)

func isPlaceholderBranch(b string) bool { return placeholderBranch.MatchString(b) }

// targetBranch is the branch a contribution doc tells you to target.
type targetBranch struct {
	Branch string
	File   string
	Line   int
	Text   string
}

// detectTargetBranch returns the first pinned base branch found in file order.
// Docs order matters: CONTRIBUTING.md wins over README.
func detectTargetBranch(files []repoFile) (targetBranch, bool) {
	for _, f := range files {
		if isTemplatePath(f.Path) {
			continue
		}
		for i, line := range strings.Split(f.Content, "\n") {
			for _, re := range targetBranchPatterns {
				m := re.FindStringSubmatch(line)
				if m == nil {
					continue
				}
				return targetBranch{Branch: strings.Trim(m[1], "`\"'"), File: f.Path, Line: i + 1, Text: excerpt(line)}, true
			}
		}
	}
	return targetBranch{}, false
}
