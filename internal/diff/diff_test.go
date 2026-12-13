package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

func TestParseNumstat(t *testing.T) {
	out := "12\t3\tinternal/diff/rules.go\n" +
		"0\t0\tsrc/新 文件.ts\n" +
		"-\t-\tassets/logo.png\n" +
		"7\t0\tREADME.md\r\n" +
		"\n"
	files, err := ParseNumstat(out)
	if err != nil {
		t.Fatalf("ParseNumstat: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("想要 4 个文件，得到 %d: %+v", len(files), files)
	}
	if f := files[0]; f.Path != "internal/diff/rules.go" || f.Added != 12 || f.Deleted != 3 || f.Binary {
		t.Errorf("第一个文件解析错误: %+v", f)
	}
	if f := files[1]; f.Path != "src/新 文件.ts" || f.Lines() != 0 {
		t.Errorf("带空格/中文的路径解析错误: %+v", f)
	}
	if f := files[2]; !f.Binary || f.Path != "assets/logo.png" {
		t.Errorf("二进制文件应标记 Binary: %+v", f)
	}
	if f := files[3]; f.Path != "README.md" || f.Added != 7 {
		t.Errorf("CRLF 行尾解析错误: %+v", f)
	}
}

func TestParseNumstatInvalid(t *testing.T) {
	for _, in := range []string{"只一列\n", "x\t2\tfoo.go\n", "1\ty\tfoo.go\n"} {
		if _, err := ParseNumstat(in); err == nil {
			t.Errorf("ParseNumstat(%q) 应该报错", in)
		}
	}
}

func TestParseNameStatus(t *testing.T) {
	files, err := ParseNameStatus("A\tsrc/new.go\nM\tREADME.md\nD\told.txt\n")
	if err != nil {
		t.Fatalf("ParseNameStatus: %v", err)
	}
	want := []File{
		{Path: "src/new.go", Status: "A"},
		{Path: "README.md", Status: "M"},
		{Path: "old.txt", Status: "D"},
	}
	if len(files) != len(want) {
		t.Fatalf("想要 %d 个文件，得到 %d", len(want), len(files))
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("第 %d 项 = %+v，想要 %+v", i, files[i], want[i])
		}
	}
	if _, err := ParseNameStatus("M\n"); err == nil {
		t.Error("缺少路径应该报错")
	}
}

func TestAssemble(t *testing.T) {
	names := []File{{Path: "b.go", Status: "M"}, {Path: "a.go", Status: "A"}}
	stats := []File{
		{Path: "a.go", Added: 3, Deleted: 0},
		{Path: "b.go", Added: 1, Deleted: 2},
		{Path: "extra.go", Added: 9},
	}
	got := Assemble(names, stats)
	if len(got) != 3 {
		t.Fatalf("想要 3 个文件，得到 %d: %+v", len(got), got)
	}
	if got[0] != (File{Path: "b.go", Status: "M", Added: 1, Deleted: 2}) {
		t.Errorf("b.go = %+v", got[0])
	}
	if got[1] != (File{Path: "a.go", Status: "A", Added: 3}) {
		t.Errorf("a.go = %+v", got[1])
	}
	if got[2].Path != "extra.go" || got[2].Added != 9 {
		t.Errorf("多余的 numstat 项应追加在末尾: %+v", got[2])
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"src/**", "src/main.go", true},
		{"src/**", "src/deep/nested/app.ts", true},
		{"src/**", "testdata/src/x.go", true}, // 不锚定：任意层级
		{"src/**", "srcx/main.go", false},
		{"packages/*/src/**", "packages/core/src/index.ts", true},
		{"packages/*/src/**", "packages/core/lib/index.ts", false},
		{"apps/*/src/**", "apps/web/src/app.tsx", true},
		{"tests/**", "tests/a/b_test.go", true},
		{"*_test.go", "internal/diff/rules_test.go", true},
		{"*_test.go", "internal/diff/rules.go", false},
		{"*.test.ts", "src/a/b.test.ts", true},
		{"*.spec.tsx", "src/b.spec.tsx", true},
		{"*.spec.tsx", "src/b.spec.ts", false},
		{"dist/**", "packages/web/dist/bundle.js", true},
		{"node_modules/**", "a/node_modules/x/index.js", true},
		{"__pycache__/**", "pkg/__pycache__/m.pyc", true},
		{"*.exe", "bin/tool.exe", true},
		{"*.dll", "tool.dll", true},
		{"locales/*.yml", "locales/en.yml", true},
		{"locales/*.yml", "locales/sub/en.yml", false},
		{"src/i18n/locales/*.json", "src/i18n/locales/en.json", true},
		{"dist/", "dist/bundle.js", true},
		{"dist/", "dist", false},
		{"**/*.go", "a/b/c.go", true},
		{"**/*.go", "c.go", true},
	}
	for _, c := range cases {
		if got := Match(c.pattern, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v，想要 %v", c.pattern, c.path, got, c.want)
		}
	}
}

func changeset(paths ...string) ChangeSet {
	cs := ChangeSet{Base: "main", MergeBase: "abc1234"}
	for _, p := range paths {
		cs.Files = append(cs.Files, File{Path: p, Status: "M", Added: 1})
	}
	return cs
}

func resultByID(results []preflight.Result, id string) preflight.Result {
	for _, r := range results {
		if r.ID == id {
			return r
		}
	}
	return preflight.Result{}
}

func TestCheckTests(t *testing.T) {
	cfg := DefaultConfig()
	cases := []struct {
		name   string
		paths  []string
		want   preflight.Level
		substr string
	}{
		{"source without test", []string{"src/app.ts"}, preflight.Warn, "没有测试改动"},
		{"go source without test", []string{"internal/x.go"}, preflight.Warn, "没有测试改动"},
		{"go root main.go without test", []string{"main.go"}, preflight.Warn, "没有测试改动"},
		{"go root main.go with test", []string{"main.go", "main_test.go"}, preflight.Pass, "同步改了 1 个测试文件"},
		{"source with test", []string{"src/app.ts", "tests/app.test.ts"}, preflight.Pass, "同步改了 1 个测试文件"},
		{"go source with go test", []string{"internal/diff/git.go", "internal/diff/git_test.go"}, preflight.Pass, "同步改了 1 个测试文件"},
		{"docs only", []string{"README.md", "docs/guide.md"}, preflight.Pass, "没有源码文件"},
		{"package source with spec", []string{"packages/core/src/a.ts", "packages/core/src/a.spec.ts"}, preflight.Pass, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := checkTests(changeset(c.paths...), cfg)
			if r.Level != c.want {
				t.Errorf("Level = %s，想要 %s（%s）", r.Level, c.want, r.Message)
			}
			if c.substr != "" && !strings.Contains(r.Message, c.substr) {
				t.Errorf("Message %q 不含 %q", r.Message, c.substr)
			}
		})
	}

	r := checkTests(changeset("src/app.ts", "src/lib.ts"), cfg)
	if len(r.Evidence) != 2 || r.Evidence[0].File != "src/app.ts" {
		t.Errorf("应列出全部源码文件作为证据: %+v", r.Evidence)
	}
	if !strings.Contains(r.Message, "tests/**") {
		t.Errorf("Message 应包含期望的测试模式: %q", r.Message)
	}
}

func TestCheckI18n(t *testing.T) {
	cfg := DefaultConfig()
	tracked := []string{
		"locales/en.yml", "locales/zh-CN.yml", "src/app.ts",
		"src/i18n/locales/en.json", "src/i18n/locales/zh-CN.json",
	}

	t.Run("partial change blocks", func(t *testing.T) {
		r := checkI18n(changeset("locales/en.yml"), cfg, tracked)
		if r.Level != preflight.Block {
			t.Fatalf("Level = %s，想要 BLOCK（%s）", r.Level, r.Message)
		}
		if len(r.Evidence) != 1 || r.Evidence[0].File != "locales/zh-CN.yml" {
			t.Errorf("证据应只列缺失的 locales/zh-CN.yml: %+v", r.Evidence)
		}
		if !strings.Contains(r.Message, "locales/zh-CN.yml") {
			t.Errorf("Message 应点名缺失文件: %q", r.Message)
		}
	})

	t.Run("all changed passes", func(t *testing.T) {
		r := checkI18n(changeset("locales/en.yml", "locales/zh-CN.yml"), cfg, tracked)
		if r.Level != preflight.Pass {
			t.Errorf("Level = %s，想要 PASS（%s）", r.Level, r.Message)
		}
	})

	t.Run("json locales are a separate directory", func(t *testing.T) {
		r := checkI18n(changeset("src/i18n/locales/en.json"), cfg, tracked)
		if r.Level != preflight.Block || len(r.Evidence) != 1 || r.Evidence[0].File != "src/i18n/locales/zh-CN.json" {
			t.Errorf("应只比较同目录的 json: %s %+v", r.Level, r.Evidence)
		}
	})

	t.Run("single language file does not trigger", func(t *testing.T) {
		single := []string{"locales/en.yml", "src/app.ts"}
		r := checkI18n(changeset("locales/en.yml"), cfg, single)
		if r.Level != preflight.Pass {
			t.Errorf("Level = %s，想要 PASS（%s）", r.Level, r.Message)
		}
	})

	t.Run("no locale change passes", func(t *testing.T) {
		r := checkI18n(changeset("src/app.ts"), cfg, tracked)
		if r.Level != preflight.Pass || !strings.Contains(r.Message, "未命中") {
			t.Errorf("Level = %s，Message = %q", r.Level, r.Message)
		}
	})
}

func TestCheckGenerated(t *testing.T) {
	cfg := DefaultConfig()
	r := checkGenerated(changeset("dist/app.js", "src/app.ts"), cfg)
	if r.Level != preflight.Block {
		t.Fatalf("Level = %s，想要 BLOCK（%s）", r.Level, r.Message)
	}
	if len(r.Evidence) != 1 || r.Evidence[0].File != "dist/app.js" {
		t.Errorf("证据应只列生成物: %+v", r.Evidence)
	}
	for _, p := range []string{"target/debug/app.exe", "node_modules/a/index.js", "__pycache__/x.pyc", "bin/x.dll"} {
		if got := checkGenerated(changeset(p), cfg); got.Level != preflight.Block {
			t.Errorf("%s 应命中生成物规则，得到 %s", p, got.Level)
		}
	}
	if got := checkGenerated(changeset("src/app.ts", "README.md"), cfg); got.Level != preflight.Pass {
		t.Errorf("普通文件不应命中生成物规则: %s", got.Message)
	}
}

func TestCheckSizeBoundaries(t *testing.T) {
	cfg := DefaultConfig() // 10 个文件 / 400 行

	files := func(n, lines int) ChangeSet {
		cs := ChangeSet{Base: "main"}
		for i := 0; i < n; i++ {
			cs.Files = append(cs.Files, File{Path: "docs/f" + string(rune('a'+i)) + ".md", Added: lines})
		}
		return cs
	}

	if r := checkSize(files(10, 40), cfg); r.Level != preflight.Pass {
		t.Errorf("10 个文件 400 行应在阈值内，得到 %s（%s）", r.Level, r.Message)
	}
	if r := checkSize(files(11, 1), cfg); r.Level != preflight.Warn {
		t.Errorf("11 个文件应 WARN，得到 %s", r.Level)
	}
	if r := checkSize(files(1, 401), cfg); r.Level != preflight.Warn {
		t.Errorf("401 行应 WARN，得到 %s", r.Level)
	}
	if r := checkSize(files(1, 400), cfg); r.Level != preflight.Pass {
		t.Errorf("400 行应 PASS，得到 %s", r.Level)
	}

	deleteAndAdded := ChangeSet{Files: []File{{Path: "docs/a.md", Added: 300, Deleted: 100}}}
	if r := checkSize(deleteAndAdded, cfg); r.Level != preflight.Pass {
		t.Errorf("增 300 删 100 共 400 行应 PASS，得到 %s（%s）", r.Level, r.Message)
	}
	deleteAndAdded.Files[0].Deleted = 101
	if r := checkSize(deleteAndAdded, cfg); r.Level != preflight.Warn {
		t.Errorf("增 300 删 101 共 401 行应 WARN，得到 %s", r.Level)
	}

	binary := ChangeSet{Files: []File{{Path: "assets/logo.png", Binary: true}}}
	r := checkSize(binary, cfg)
	if r.Level != preflight.Pass || !strings.Contains(r.Message, "二进制") {
		t.Errorf("二进制度量应 PASS 并说明不计行数: %s %q", r.Level, r.Message)
	}

	custom := DefaultConfig()
	custom.MaxFiles = 2
	custom.MaxLines = 10
	if r := checkSize(files(3, 1), custom); r.Level != preflight.Warn || !strings.Contains(r.Message, "阈值：文件 2、行 10") {
		t.Errorf("自定义阈值应生效: %s %q", r.Level, r.Message)
	}
	if strings.Contains(r.Message, "改动规模 改动规模") {
		t.Errorf("提示语不应重复规则名: %q", r.Message)
	}
}

func TestEvaluateEmptyRange(t *testing.T) {
	rs := Evaluate(ChangeSet{Base: "main", MergeBase: "abc1234"}, DefaultConfig(), nil)
	if len(rs) != 1 || rs[0].Level != preflight.Pass || !strings.Contains(rs[0].Message, "没有改动") {
		t.Fatalf("空范围应给一条 PASS 提示: %+v", rs)
	}
	if preflight.Verdict(rs) != preflight.Pass {
		t.Errorf("空范围结论应为 PASS")
	}
}

func TestEvaluateRunsEveryRule(t *testing.T) {
	rs := Evaluate(changeset("src/app.ts"), DefaultConfig(), nil)
	want := []string{"diff-tests", "diff-i18n", "diff-generated", "diff-size"}
	if len(rs) != len(want) {
		t.Fatalf("想要 %d 条结果，得到 %d: %+v", len(want), len(rs), rs)
	}
	for i, id := range want {
		if rs[i].ID != id {
			t.Errorf("第 %d 条 = %s，想要 %s", i, rs[i].ID, id)
		}
		if rs[i].Name == "" || rs[i].Name == id {
			t.Errorf("%s 缺少显示名", id)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".preflight.yml")

	t.Run("defaults without file", func(t *testing.T) {
		cfg, err := LoadConfig("")
		if err != nil {
			t.Fatalf("缺省配置不应报错: %v", err)
		}
		if cfg.MaxFiles != 10 || cfg.MaxLines != 400 {
			t.Errorf("默认阈值 = %d/%d，想要 10/400", cfg.MaxFiles, cfg.MaxLines)
		}
		if len(cfg.TestPatterns) != 6 || len(cfg.SourcePatterns) != 7 || len(cfg.Generated) != 8 || len(cfg.Locales) != 3 {
			t.Errorf("默认模式数量不对: %+v", cfg)
		}
	})

	t.Run("override", func(t *testing.T) {
		body := `diff:
  base: develop
  max_files: 3
  max_lines: 50
  test_patterns: ["tests/**", "  ", "*_test.go"]
  generated: ["dist/**"]
`
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if cfg.Base != "develop" || cfg.MaxFiles != 3 || cfg.MaxLines != 50 {
			t.Errorf("标量覆盖失败: %+v", cfg)
		}
		if len(cfg.TestPatterns) != 2 || cfg.TestPatterns[1] != "*_test.go" {
			t.Errorf("test_patterns 应去掉空白项: %+v", cfg.TestPatterns)
		}
		if len(cfg.Generated) != 1 || cfg.Generated[0] != "dist/**" {
			t.Errorf("generated 覆盖失败: %+v", cfg.Generated)
		}
		if len(cfg.Locales) != 3 {
			t.Errorf("未配置的 locales 应保留默认值: %+v", cfg.Locales)
		}
	})

	t.Run("partial diff section keeps defaults", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("diff:\n  max_files: 5\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MaxFiles != 5 || cfg.MaxLines != 400 || len(cfg.TestPatterns) != 6 {
			t.Errorf("只覆盖 max_files 时其余应保持默认: %+v", cfg)
		}
	})

	t.Run("blank pattern list keeps defaults", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("diff:\n  generated: [\"  \", \"\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Generated) != 8 {
			t.Errorf("全空白的模式列表应保留默认值，得到 %+v", cfg.Generated)
		}
	})

	t.Run("bad yaml", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("diff: [oops\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "解析配置") {
			t.Errorf("坏 YAML 应返回解析错误，得到 %v", err)
		}
	})

	t.Run("negative thresholds", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("diff:\n  max_files: -1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil {
			t.Error("负阈值应报错")
		}
	})

	t.Run("missing explicit path", func(t *testing.T) {
		if _, err := LoadConfig(filepath.Join(dir, "nope.yml")); err == nil {
			t.Error("显式指定但不存在的配置应报错")
		}
	})
}
