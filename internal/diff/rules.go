package diff

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

const maxEvidence = 8

// ruleNames holds the display names of the diff rules. They are kept here
// instead of preflight.Rules so `pr-preflight rules` keeps listing only the
// remote check rules.
var ruleNames = map[string]string{
	"diff-tests":     "测试改动",
	"diff-i18n":      "i18n 同步",
	"diff-generated": "生成物",
	"diff-size":      "改动规模",
	"diff-empty":     "改动范围",
}

func newResult(id string, level preflight.Level, msg string, ev ...preflight.Evidence) preflight.Result {
	name := ruleNames[id]
	if name == "" {
		name = id
	}
	return preflight.Result{ID: id, Name: name, Level: level, Message: msg, Evidence: ev}
}

// Match reports whether a repo-relative path matches a glob pattern.
//
// The supported subset is small on purpose: ** crosses directories, * and ?
// stay inside one segment, and no pattern is anchored, so "dist/**" also
// matches "packages/web/dist/bundle.js". That mirrors how people read the
// default patterns and is documented as a known boundary.
func Match(pattern, p string) bool {
	p = strings.TrimPrefix(p, "./")
	ok, err := regexp.MatchString(globToRegexp(pattern), p)
	return err == nil && ok
}

// MatchAny reports whether any pattern matches p.
func MatchAny(patterns []string, p string) bool {
	for _, pattern := range patterns {
		if Match(pattern, p) {
			return true
		}
	}
	return false
}

// globToRegexp translates the mini glob into an anchored regular expression.
func globToRegexp(pattern string) string {
	pattern = strings.TrimPrefix(pattern, "./")
	if strings.HasSuffix(pattern, "/") {
		pattern += "**" // "dist/" reads as "everything under dist"
	}
	var b strings.Builder
	b.WriteString("^(?:.*/)?")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '.', '+', '(', ')', '|', '[', ']', '{', '}', '^', '$', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteString("$")
	return b.String()
}

// checkTests warns when source files changed but no test file did.
func checkTests(cs ChangeSet, cfg Config) preflight.Result {
	var sources, tests []string
	for _, f := range cs.Files {
		if MatchAny(cfg.TestPatterns, f.Path) {
			tests = append(tests, f.Path)
			continue
		}
		if MatchAny(cfg.SourcePatterns, f.Path) {
			sources = append(sources, f.Path)
		}
	}
	if len(sources) == 0 {
		return newResult("diff-tests", preflight.Pass, "改动里没有源码文件，无需测试改动")
	}
	if len(tests) > 0 {
		return newResult("diff-tests", preflight.Pass,
			fmt.Sprintf("改动了 %d 个源码文件，并同步改了 %d 个测试文件", len(sources), len(tests)))
	}
	r := newResult("diff-tests", preflight.Warn,
		fmt.Sprintf("改动了 %d 个源码文件但没有测试改动：%s；期望匹配 %s",
			len(sources), summarize(sources), strings.Join(cfg.TestPatterns, "、")),
		fileEvidence(sources)...)
	r.Suggestion = "补上覆盖这次改动的测试文件，或说明为什么不需要测试"
	return r
}

// checkI18n blocks a locale change that leaves sibling language files behind.
// Only files that already exist at HEAD are compared, and a directory with a
// single language file never triggers.
func checkI18n(cs ChangeSet, cfg Config, tracked []string) preflight.Result {
	changedByDir := map[string][]string{}
	for _, f := range cs.Files {
		if MatchAny(cfg.Locales, f.Path) {
			dir := path.Dir(f.Path)
			changedByDir[dir] = append(changedByDir[dir], f.Path)
		}
	}
	if len(changedByDir) == 0 {
		return newResult("diff-i18n", preflight.Pass,
			"改动未命中 locale 目录（"+strings.Join(cfg.Locales, "、")+"）")
	}

	dirs := make([]string, 0, len(changedByDir))
	for dir := range changedByDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var missing, detail, single []string
	for _, dir := range dirs {
		var siblings []string
		for _, p := range tracked {
			if path.Dir(p) == dir && MatchAny(cfg.Locales, p) {
				siblings = append(siblings, p)
			}
		}
		if len(siblings) <= 1 {
			single = append(single, dir)
			continue
		}
		changed := map[string]bool{}
		for _, p := range changedByDir[dir] {
			changed[p] = true
		}
		covered := 0
		for _, p := range siblings {
			if changed[p] {
				covered++
			}
		}
		if covered == len(siblings) {
			continue
		}
		for _, p := range siblings {
			if !changed[p] {
				missing = append(missing, p)
			}
		}
		detail = append(detail, fmt.Sprintf("%s 改了 %d/%d", dir, covered, len(siblings)))
	}

	sort.Strings(missing)
	if len(missing) == 0 {
		if len(detail) == 0 {
			if len(single) > 0 {
				return newResult("diff-i18n", preflight.Pass,
					"locale 目录只有 1 个语言文件，无需多语言同步")
			}
			return newResult("diff-i18n", preflight.Pass, "locale 文件改动已覆盖同目录下所有语言文件")
		}
		return newResult("diff-i18n", preflight.Pass,
			"locale 目录的语言文件已全部更新（"+strings.Join(detail, "、")+"）")
	}

	r := newResult("diff-i18n", preflight.Block,
		fmt.Sprintf("locale 目录的语言文件没有全部更新（%s），缺少：%s",
			strings.Join(detail, "、"), strings.Join(missing, "、")),
		fileEvidence(missing)...)
	r.Suggestion = "把同一目录下缺的语言文件一起改掉：" + strings.Join(missing, "、")
	return r
}

// checkGenerated blocks build output and generated files in the range.
func checkGenerated(cs ChangeSet, cfg Config) preflight.Result {
	var hits []string
	for _, f := range cs.Files {
		if MatchAny(cfg.Generated, f.Path) {
			hits = append(hits, f.Path)
		}
	}
	if len(hits) == 0 {
		return newResult("diff-generated", preflight.Pass,
			"没有生成物/构建产物（已检查 "+strings.Join(cfg.Generated, "、")+"）")
	}
	r := newResult("diff-generated", preflight.Block,
		fmt.Sprintf("改动包含 %d 个生成物/构建产物，不应提交：%s", len(hits), summarize(hits)),
		fileEvidence(hits)...)
	r.Suggestion = "把这些文件移出提交（git rm --cached）并加进 .gitignore；构建产物应由流水线生成"
	return r
}

// checkSize warns when the range is bigger than the configured thresholds.
func checkSize(cs ChangeSet, cfg Config) preflight.Result {
	added, deleted, binaries := 0, 0, 0
	for _, f := range cs.Files {
		added += f.Added
		deleted += f.Deleted
		if f.Binary {
			binaries++
		}
	}
	lines := added + deleted
	stats := fmt.Sprintf("%d 个文件、+%d/-%d 行（共 %d 行）", len(cs.Files), added, deleted, lines)
	if binaries > 0 {
		stats += fmt.Sprintf("，另有 %d 个二进制文件不计行数", binaries)
	}
	limits := fmt.Sprintf("阈值：文件 %d、行 %d", cfg.MaxFiles, cfg.MaxLines)
	if len(cs.Files) <= cfg.MaxFiles && lines <= cfg.MaxLines {
		return newResult("diff-size", preflight.Pass, stats+"，未超过"+limits)
	}
	r := newResult("diff-size", preflight.Warn, stats+"，超过"+limits)
	r.Suggestion = fmt.Sprintf("拆成多个小 PR：单个 PR 控制在 %d 个文件、%d 行以内", cfg.MaxFiles, cfg.MaxLines)
	return r
}

// summarize lists the first few paths for a one-line message.
func summarize(paths []string) string {
	const shown = 5
	if len(paths) <= shown {
		return strings.Join(paths, "、")
	}
	return strings.Join(paths[:shown], "、") + fmt.Sprintf(" 等 %d 个", len(paths))
}

func fileEvidence(paths []string) []preflight.Evidence {
	if len(paths) > maxEvidence {
		paths = paths[:maxEvidence]
	}
	ev := make([]preflight.Evidence, 0, len(paths))
	for _, p := range paths {
		ev = append(ev, preflight.Evidence{File: p})
	}
	return ev
}
