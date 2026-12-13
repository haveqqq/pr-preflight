package diff

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

// testRepo builds throwaway git repositories on disk. The tests use the real
// git binary on purpose: the parsing code is only worth testing end to end.
type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("未找到 git，跳过集成测试")
	}
	r := &testRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.git("symbolic-ref", "HEAD", "refs/heads/main")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	full := append([]string{
		"-c", "user.name=test", "-c", "user.email=test@example.com",
		"-c", "commit.gpgsign=false", "-c", "core.autocrlf=false",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s 失败: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatalf("创建目录 %s: %v", path, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatalf("写入 %s: %v", path, err)
	}
}

func (r *testRepo) writeAll(files map[string]string) {
	for p, c := range files {
		r.write(p, c)
	}
}

func (r *testRepo) commit(msg string) {
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg, "--no-verify")
}

// configFile writes a .preflight.yml outside the repository so it stays out of
// the diff.
func configFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".preflight.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("写配置: %v", err)
	}
	return path
}

func TestAnalyzeRules(t *testing.T) {
	const en = "hello: hi\n"
	const zh = "hello: 你好\n"

	cases := []struct {
		name     string
		base     map[string]string
		change   map[string]string
		config   string
		levels   map[string]preflight.Level
		exit     int
		contains string
		evidence []string
	}{
		{
			name:     "source without test warns",
			change:   map[string]string{"src/app.ts": "export const a = 1\n"},
			levels:   map[string]preflight.Level{"diff-tests": preflight.Warn},
			exit:     1,
			contains: "没有测试改动",
			evidence: []string{"src/app.ts"},
		},
		{
			name: "source with test passes",
			change: map[string]string{
				"src/app.ts":        "export const a = 1\n",
				"tests/app.test.ts": "import '../src/app'\n",
			},
			levels: map[string]preflight.Level{
				"diff-tests": preflight.Pass, "diff-i18n": preflight.Pass,
				"diff-generated": preflight.Pass, "diff-size": preflight.Pass,
			},
			exit: 0,
		},
		{
			name:     "go source without test warns",
			change:   map[string]string{"internal/x.go": "package internal\n"},
			levels:   map[string]preflight.Level{"diff-tests": preflight.Warn},
			exit:     1,
			contains: "没有测试改动",
			evidence: []string{"internal/x.go"},
		},
		{
			name: "go source with test passes",
			change: map[string]string{
				"internal/x.go":      "package internal\n",
				"internal/x_test.go": "package internal\n",
			},
			levels:   map[string]preflight.Level{"diff-tests": preflight.Pass},
			exit:     0,
			contains: "同步改了 1 个测试文件",
		},
		{
			name:     "partial locale change blocks",
			base:     map[string]string{"locales/en.yml": en, "locales/zh-CN.yml": zh},
			change:   map[string]string{"locales/en.yml": "hello: hello\n"},
			levels:   map[string]preflight.Level{"diff-i18n": preflight.Block},
			exit:     2,
			contains: "locales/zh-CN.yml",
			evidence: []string{"locales/zh-CN.yml"},
		},
		{
			name: "complete locale change passes",
			base: map[string]string{"locales/en.yml": en, "locales/zh-CN.yml": zh},
			change: map[string]string{
				"locales/en.yml":    "hello: hello\n",
				"locales/zh-CN.yml": "hello: 哈喽\n",
			},
			levels: map[string]preflight.Level{"diff-i18n": preflight.Pass},
			exit:   0,
		},
		{
			name:     "single locale file does not trigger",
			base:     map[string]string{"locales/en.yml": en},
			change:   map[string]string{"locales/en.yml": "hello: hello\n"},
			levels:   map[string]preflight.Level{"diff-i18n": preflight.Pass},
			exit:     0,
			contains: "只有 1 个语言文件",
		},
		{
			name:     "generated file blocks",
			change:   map[string]string{"dist/app.js": "console.log(1)\n"},
			levels:   map[string]preflight.Level{"diff-generated": preflight.Block},
			exit:     2,
			evidence: []string{"dist/app.js"},
		},
		{
			name:     "nested generated directory blocks",
			change:   map[string]string{"packages/web/dist/app.js": "console.log(1)\n"},
			levels:   map[string]preflight.Level{"diff-generated": preflight.Block},
			exit:     2,
			evidence: []string{"packages/web/dist/app.js"},
		},
		{
			name:     "too many files warns",
			change:   docsFiles(11),
			levels:   map[string]preflight.Level{"diff-size": preflight.Warn},
			exit:     1,
			contains: "11 个文件",
		},
		{
			name:   "higher configured file limit passes",
			change: docsFiles(11),
			config: "diff:\n  max_files: 20\n",
			levels: map[string]preflight.Level{"diff-size": preflight.Pass},
			exit:   0,
		},
		{
			name:     "too many lines warns",
			change:   map[string]string{"docs/long.md": lines(401)},
			levels:   map[string]preflight.Level{"diff-size": preflight.Warn},
			exit:     1,
			contains: "共 401 行",
		},
		{
			name:   "exactly at the line limit passes",
			change: map[string]string{"docs/long.md": lines(400)},
			levels: map[string]preflight.Level{"diff-size": preflight.Pass},
			exit:   0,
		},
		{
			name:   "docs only passes everything",
			change: map[string]string{"README.md": "改一行\n"},
			levels: map[string]preflight.Level{
				"diff-tests": preflight.Pass, "diff-i18n": preflight.Pass,
				"diff-generated": preflight.Pass, "diff-size": preflight.Pass,
			},
			exit: 0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newTestRepo(t)
			r.writeAll(c.base)
			if len(c.base) > 0 {
				r.commit("base")
			} else {
				r.write("README.md", "base\n")
				r.commit("base")
			}
			r.git("switch", "-q", "-c", "feat")
			r.writeAll(c.change)
			r.commit("feat work")

			cfgPath := ""
			if c.config != "" {
				cfgPath = configFile(t, c.config)
			}
			out, err := Analyze(Options{Dir: r.dir, Base: "main", ConfigPath: cfgPath})
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			if out.Base != "main" {
				t.Errorf("Base = %q，想要 main", out.Base)
			}
			if out.Report.ExitCode != c.exit {
				t.Errorf("ExitCode = %d，想要 %d（verdict %s）", out.Report.ExitCode, c.exit, out.Report.Verdict)
			}
			for id, want := range c.levels {
				got := resultByID(out.Report.Results, id)
				if got.Level != want {
					t.Errorf("%s = %s，想要 %s（%s）", id, got.Level, want, got.Message)
				}
			}
			if c.contains != "" {
				found := false
				for _, res := range out.Report.Results {
					if strings.Contains(res.Message, c.contains) {
						found = true
					}
				}
				if !found {
					t.Errorf("没有任何结果包含 %q: %+v", c.contains, out.Report.Results)
				}
			}
			for _, want := range c.evidence {
				found := false
				for _, res := range out.Report.Results {
					for _, ev := range res.Evidence {
						if ev.File == want {
							found = true
						}
					}
				}
				if !found {
					t.Errorf("证据里缺 %q: %+v", want, out.Report.Results)
				}
			}
			if len(out.Report.NextSteps) == 0 {
				t.Error("NextSteps 不应为空")
			}
		})
	}
}

func docsFiles(n int) map[string]string {
	files := make(map[string]string, n)
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("docs/f%02d.md", i)] = "一行\n"
	}
	return files
}

func lines(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "第 %d 行\n", i+1)
	}
	return b.String()
}

func TestAnalyzeUsesMergeBase(t *testing.T) {
	r := newTestRepo(t)
	r.write("src/a.ts", "a\n")
	r.write("README.md", "base\n")
	r.commit("base")

	r.git("switch", "-q", "-c", "feat")
	r.write("src/a.ts", "a changed\n")
	r.commit("feat work")

	// The base branch moves on after the fork; those commits must not count.
	r.git("switch", "-q", "main")
	r.write("docs/later.md", "later\n")
	r.commit("main later")
	r.git("switch", "-q", "feat")

	out, err := Analyze(Options{Dir: r.dir, Base: "main"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(out.Files) != 1 || out.Files[0].Path != "src/a.ts" {
		t.Fatalf("应只看到 feat 的改动，得到 %+v", out.Files)
	}
	if tip := r.git("rev-parse", "--short", "main"); tip == out.MergeBase {
		t.Errorf("MergeBase %s 不应等于 main 的最新提交", out.MergeBase)
	}
	if out.MergeBase == "" || len(out.MergeBase) > 7 {
		t.Errorf("MergeBase 应是短 sha，得到 %q", out.MergeBase)
	}
}

func TestResolveBaseOrder(t *testing.T) {
	r := newTestRepo(t)
	r.write("README.md", "base\n")
	r.commit("base")
	sha := r.git("rev-parse", "HEAD")
	r.git("update-ref", "refs/remotes/origin/main", sha)
	r.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	r.git("branch", "develop")

	cases := []struct {
		name   string
		flag   string
		config string
		want   string
	}{
		{"flag wins", "develop", "main", "develop"},
		{"config beats origin/HEAD", "", "develop", "develop"},
		{"origin/HEAD beats main", "", "", "origin/HEAD"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ResolveBase(r.dir, c.flag, c.config)
			if err != nil {
				t.Fatalf("ResolveBase: %v", err)
			}
			if got != c.want {
				t.Errorf("ResolveBase = %q，想要 %q", got, c.want)
			}
		})
	}

	t.Run("unknown flag base", func(t *testing.T) {
		if _, err := ResolveBase(r.dir, "nope", ""); err == nil || !strings.Contains(err.Error(), "不存在") {
			t.Errorf("不存在的 --base 应报错，得到 %v", err)
		}
	})

	t.Run("no candidate exists", func(t *testing.T) {
		bare := newTestRepo(t)
		bare.write("README.md", "base\n")
		bare.commit("base")
		bare.git("branch", "-m", "main", "dev")
		if _, err := ResolveBase(bare.dir, "", ""); err == nil || !strings.Contains(err.Error(), "找不到基准分支") {
			t.Errorf("没有候选分支时应报错，得到 %v", err)
		}
	})
}

func TestAnalyzeDefaultsToOriginHead(t *testing.T) {
	r := newTestRepo(t)
	r.write("src/a.ts", "a\n")
	r.commit("base")
	sha := r.git("rev-parse", "HEAD")
	r.git("update-ref", "refs/remotes/origin/main", sha)
	r.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	r.git("switch", "-q", "-c", "feat")
	r.write("src/a.ts", "b\n")
	r.commit("feat work")

	out, err := Analyze(Options{Dir: r.dir})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if out.Base != "origin/HEAD" {
		t.Errorf("Base = %q，想要 origin/HEAD", out.Base)
	}
	if len(out.Files) != 1 {
		t.Errorf("应看到 1 个改动，得到 %+v", out.Files)
	}
}

func TestAnalyzeNoChanges(t *testing.T) {
	r := newTestRepo(t)
	r.write("README.md", "base\n")
	r.commit("base")

	out, err := Analyze(Options{Dir: r.dir, Base: "main"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(out.Files) != 0 {
		t.Fatalf("不应有改动: %+v", out.Files)
	}
	if out.Report.Verdict != preflight.Pass || out.Report.ExitCode != 0 {
		t.Errorf("无改动应 PASS/0，得到 %s/%d", out.Report.Verdict, out.Report.ExitCode)
	}
	if !strings.Contains(out.Report.Results[0].Message, "没有改动") {
		t.Errorf("应明确提示没有改动: %q", out.Report.Results[0].Message)
	}
}

func TestAnalyzeErrors(t *testing.T) {
	t.Run("outside git", func(t *testing.T) {
		_, err := Analyze(Options{Dir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "不在 git 仓库内") {
			t.Errorf("非 git 目录应报错，得到 %v", err)
		}
	})

	t.Run("no commit yet", func(t *testing.T) {
		r := newTestRepo(t)
		_, err := Analyze(Options{Dir: r.dir})
		if err == nil || !strings.Contains(err.Error(), "还没有提交") {
			t.Errorf("空仓库应报错，得到 %v", err)
		}
	})

	t.Run("bad config", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("README.md", "base\n")
		r.commit("base")
		cfg := configFile(t, "diff: [oops\n")
		_, err := Analyze(Options{Dir: r.dir, ConfigPath: cfg})
		if err == nil || !strings.Contains(err.Error(), "解析配置") {
			t.Errorf("坏配置应报错，得到 %v", err)
		}
	})

	t.Run("unrelated history", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("README.md", "base\n")
		r.commit("base")
		r.git("switch", "-q", "--orphan", "unrelated")
		r.write("other.txt", "other\n")
		r.commit("unrelated root")
		_, err := Analyze(Options{Dir: r.dir, Base: "main"})
		if err == nil || !strings.Contains(err.Error(), "分叉点") {
			t.Errorf("没有共同历史应报错，得到 %v", err)
		}
	})
}

func TestTrackedFilesAndDiffFiles(t *testing.T) {
	r := newTestRepo(t)
	r.writeAll(map[string]string{
		"locales/en.yml":    "a: 1\n",
		"locales/zh-CN.yml": "a: 1\n",
		"bin/tool.exe":      "\x00MZ",
	})
	r.commit("base")
	mb := r.git("rev-parse", "HEAD")

	r.git("switch", "-q", "-c", "feat")
	r.write("src/app.ts", "x\n")
	r.write("locales/en.yml", "a: 2\n")
	r.write("bin/tool.exe", "\x00MZ2")
	r.commit("feat work")

	files, err := DiffFiles(r.dir, mb, "HEAD")
	if err != nil {
		t.Fatalf("DiffFiles: %v", err)
	}
	byPath := map[string]File{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	if len(files) != 3 {
		t.Fatalf("想要 3 个改动，得到 %+v", files)
	}
	if f := byPath["src/app.ts"]; f.Status != "A" || f.Added != 1 {
		t.Errorf("src/app.ts = %+v", f)
	}
	if f := byPath["locales/en.yml"]; f.Status != "M" || f.Added != 1 || f.Deleted != 1 {
		t.Errorf("locales/en.yml = %+v", f)
	}
	if f := byPath["bin/tool.exe"]; !f.Binary {
		t.Errorf("二进制文件应标记: %+v", f)
	}

	tracked, err := TrackedFiles(r.dir)
	if err != nil {
		t.Fatalf("TrackedFiles: %v", err)
	}
	if len(tracked) != 4 {
		t.Errorf("HEAD 应有 4 个文件，得到 %v", tracked)
	}
}
