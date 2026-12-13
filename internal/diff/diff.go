// Package diff checks the local commits of a branch against its merge base
// with the target branch. Everything here is local and read-only: it runs git
// plumbing commands and never touches the network.
package diff

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
	"gopkg.in/yaml.v3"
)

// Config is the `diff:` section of .preflight.yml. Zero values mean "not
// configured" and fall back to the defaults below.
type Config struct {
	Base           string   `yaml:"base"`
	MaxFiles       int      `yaml:"max_files"`
	MaxLines       int      `yaml:"max_lines"`
	TestPatterns   []string `yaml:"test_patterns"`
	SourcePatterns []string `yaml:"sources"`
	Generated      []string `yaml:"generated"`
	Locales        []string `yaml:"locales"`
}

// DefaultConfig is what `diff` uses without any configuration.
func DefaultConfig() Config {
	return Config{
		MaxFiles: 10,
		MaxLines: 400,
		TestPatterns: []string{
			"tests/**", "*_test.go",
			"*.test.ts", "*.test.tsx", "*.spec.ts", "*.spec.tsx",
		},
		// Source patterns are grouped by language family, so a project that does
		// not use a src/ layout still gets diff-tests. *_test.go is classified as
		// a test before sources are considered, so "*.go" never needs an
		// explicit exclusion.
		SourcePatterns: []string{
			// Web / JS-TS layouts.
			"src/**", "packages/*/src/**", "apps/*/src/**",
			// Go layouts.
			"*.go", "cmd/**", "internal/**", "pkg/**",
		},
		Generated: []string{
			"target/**", "dist/**", "node_modules/**",
			"*.exe", "*.dll", "*.so", "*.dylib", "__pycache__/**",
		},
		Locales: []string{"locales/*.yml", "locales/*.yaml", "src/i18n/locales/*.json"},
	}
}

// LoadConfig reads the `diff:` section of .preflight.yml. A missing default
// file is not an error; a missing explicit path or a parse error is.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		for _, candidate := range []string{".preflight.yml", ".preflight.yaml"} {
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
		}
	}
	if path == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	var file struct {
		Diff Config `yaml:"diff"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		return cfg, fmt.Errorf("解析配置 %s: %w", path, err)
	}

	d := file.Diff
	if base := strings.TrimSpace(d.Base); base != "" {
		cfg.Base = base
	}
	if d.MaxFiles != 0 {
		if d.MaxFiles < 0 {
			return cfg, fmt.Errorf("配置 %s: diff.max_files 必须是正数，当前 %d", path, d.MaxFiles)
		}
		cfg.MaxFiles = d.MaxFiles
	}
	if d.MaxLines != 0 {
		if d.MaxLines < 0 {
			return cfg, fmt.Errorf("配置 %s: diff.max_lines 必须是正数，当前 %d", path, d.MaxLines)
		}
		cfg.MaxLines = d.MaxLines
	}
	// An explicitly empty list is treated as "not configured" too: the checks
	// need patterns to say anything useful, and a blank list must not silently
	// turn off a BLOCK rule.
	overridePatterns(&cfg.TestPatterns, d.TestPatterns)
	overridePatterns(&cfg.SourcePatterns, d.SourcePatterns)
	overridePatterns(&cfg.Generated, d.Generated)
	overridePatterns(&cfg.Locales, d.Locales)
	return cfg, nil
}

// overridePatterns replaces dst only when src holds at least one real pattern.
func overridePatterns(dst *[]string, src []string) {
	if cleaned := cleanPatterns(src); len(cleaned) > 0 {
		*dst = cleaned
	}
}

func cleanPatterns(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// File is one changed path with its line counts.
type File struct {
	Path    string `json:"path"`
	Status  string `json:"status,omitempty"` // A, M, D, T
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary,omitempty"`
}

// Lines is the total added plus deleted lines of one file.
func (f File) Lines() int { return f.Added + f.Deleted }

// ChangeSet is the committed range merge-base..HEAD.
type ChangeSet struct {
	Base      string
	MergeBase string
	Files     []File
}

// Options is one `pr-preflight diff` invocation.
type Options struct {
	Dir        string // working directory, "." when empty
	Base       string // --base
	ConfigPath string // --config
}

// Outcome is everything the CLI needs to render the result.
type Outcome struct {
	Root      string // work tree root
	Repo      string // root directory name
	Base      string // resolved base ref
	MergeBase string // commit the range starts at
	Files     []File
	Report    *preflight.Report
}

// Analyze resolves the base, reads merge-base..HEAD and runs the rules.
func Analyze(opts Options) (*Outcome, error) {
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	root, err := RepoRoot(dir)
	if err != nil {
		return nil, err
	}
	if _, err := HeadCommit(root); err != nil {
		return nil, err
	}
	cfg, err := LoadConfig(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	base, err := ResolveBase(root, opts.Base, cfg.Base)
	if err != nil {
		return nil, err
	}
	mergeBase, err := MergeBase(root, base)
	if err != nil {
		return nil, err
	}
	files, err := DiffFiles(root, mergeBase, "HEAD")
	if err != nil {
		return nil, err
	}
	var tracked []string
	if len(files) > 0 {
		if tracked, err = TrackedFiles(root); err != nil {
			return nil, err
		}
	}

	cs := ChangeSet{Base: base, MergeBase: shortSHA(mergeBase), Files: files}
	results := Evaluate(cs, cfg, tracked)
	report := &preflight.Report{
		Repo:    filepath.Base(root),
		Base:    base,
		Verdict: preflight.Verdict(results),
		Results: results,
	}
	report.ExitCode = report.Verdict.ExitCode()
	report.NextSteps = nextSteps(results)
	return &Outcome{
		Root:      root,
		Repo:      filepath.Base(root),
		Base:      base,
		MergeBase: shortSHA(mergeBase),
		Files:     files,
		Report:    report,
	}, nil
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// Evaluate runs the four v0 rules over a change set. tracked lists every file
// in HEAD; the i18n rule needs it to know the sibling locale files.
func Evaluate(cs ChangeSet, cfg Config, tracked []string) []preflight.Result {
	if len(cs.Files) == 0 {
		return []preflight.Result{newResult("diff-empty", preflight.Pass,
			fmt.Sprintf("merge-base..HEAD 没有改动（base=%s，merge-base=%s）", cs.Base, cs.MergeBase))}
	}
	return []preflight.Result{
		checkTests(cs, cfg),
		checkI18n(cs, cfg, tracked),
		checkGenerated(cs, cfg),
		checkSize(cs, cfg),
	}
}

func nextSteps(rs []preflight.Result) []string {
	var steps []string
	seen := map[string]bool{}
	for _, r := range rs {
		if r.Level == preflight.Pass || r.Suggestion == "" || seen[r.Suggestion] {
			continue
		}
		seen[r.Suggestion] = true
		steps = append(steps, r.Suggestion)
		if len(steps) == 5 {
			break
		}
	}
	if len(steps) == 0 {
		return []string{"没有发现阻塞项，可以推送"}
	}
	return steps
}
