package diff

import (
	"bytes"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// runGit runs git inside dir. core.quotePath=false keeps non-ASCII paths
// readable instead of octal-escaped.
func runGit(dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.quotePath=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return out.String(), nil
}

// RepoRoot returns the work tree root, or a clear error when dir is not a
// git working tree.
func RepoRoot(dir string) (string, error) {
	out, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s 不在 git 仓库内（git rev-parse --show-toplevel 失败）: %v", dir, err)
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", fmt.Errorf("%s 不在 git 仓库内", dir)
	}
	return root, nil
}

// HeadCommit verifies HEAD exists, so a branch without commits gets a hint
// instead of a raw git error.
func HeadCommit(dir string) (string, error) {
	out, err := runGit(dir, "rev-parse", "--verify", "--quiet", "HEAD")
	sha := strings.TrimSpace(out)
	if err != nil || sha == "" {
		return "", fmt.Errorf("当前分支还没有提交，无法比较（HEAD 不存在）")
	}
	return sha, nil
}

// refExists reports whether ref resolves to a commit.
func refExists(dir, ref string) bool {
	out, err := runGit(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil && strings.TrimSpace(out) != ""
}

// ResolveBase picks the base branch in the documented order: explicit --base,
// then diff.base from the config, then origin/HEAD, then main. Missing
// fallback candidates are skipped; an explicitly requested base must exist.
func ResolveBase(dir, flagBase, configBase string) (string, error) {
	if flagBase = strings.TrimSpace(flagBase); flagBase != "" {
		if !refExists(dir, flagBase) {
			return "", fmt.Errorf("基准分支 %q 不存在；确认分支名，或先 git fetch origin", flagBase)
		}
		return flagBase, nil
	}
	var tried []string
	candidates := make([]string, 0, 3)
	if configBase = strings.TrimSpace(configBase); configBase != "" {
		candidates = append(candidates, configBase)
	}
	candidates = append(candidates, "origin/HEAD", "main")
	for _, c := range candidates {
		if refExists(dir, c) {
			return c, nil
		}
		tried = append(tried, c)
	}
	return "", fmt.Errorf("找不到基准分支（尝试过 %s）；用 --base 指定，例如 --base master", strings.Join(tried, "、"))
}

// MergeBase returns the commit where base and HEAD diverged.
func MergeBase(dir, base string) (string, error) {
	out, err := runGit(dir, "merge-base", base, "HEAD")
	sha := strings.TrimSpace(out)
	if err != nil || sha == "" {
		return "", fmt.Errorf("计算 %s 与 HEAD 的分叉点失败（两个分支可能没有共同历史）: %v", base, err)
	}
	return sha, nil
}

// DiffFiles reads the committed range from..to as a file list with line
// counts. Rename detection is off, so a rename counts as delete plus add and
// the two git outputs line up by path.
func DiffFiles(dir, from, to string) ([]File, error) {
	rangeArg := from + ".." + to
	statOut, err := runGit(dir, "diff", "--numstat", "--no-renames", "--no-ext-diff", rangeArg)
	if err != nil {
		return nil, err
	}
	nameOut, err := runGit(dir, "diff", "--name-status", "--no-renames", "--no-ext-diff", rangeArg)
	if err != nil {
		return nil, err
	}
	stats, err := ParseNumstat(statOut)
	if err != nil {
		return nil, err
	}
	names, err := ParseNameStatus(nameOut)
	if err != nil {
		return nil, err
	}
	return Assemble(names, stats), nil
}

// TrackedFiles lists every path in HEAD.
func TrackedFiles(dir string) ([]string, error) {
	out, err := runGit(dir, "ls-tree", "-r", "--name-only", "-z", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("读取 HEAD 文件列表失败: %w", err)
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p = strings.TrimRight(p, "\r\n"); p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// ParseNumstat parses `git diff --numstat` output. Binary files carry "-"
// instead of line counts.
func ParseNumstat(out string) ([]File, error) {
	var files []File
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			return nil, fmt.Errorf("numstat 第 %d 行无法解析: %q", i+1, line)
		}
		f := File{Path: parts[2]}
		if parts[0] == "-" || parts[1] == "-" {
			f.Binary = true
		} else {
			added, err := strconv.Atoi(parts[0])
			if err != nil {
				return nil, fmt.Errorf("numstat 第 %d 行的新增行数不是数字: %q", i+1, line)
			}
			deleted, err := strconv.Atoi(parts[1])
			if err != nil {
				return nil, fmt.Errorf("numstat 第 %d 行的删除行数不是数字: %q", i+1, line)
			}
			f.Added, f.Deleted = added, deleted
		}
		files = append(files, f)
	}
	return files, nil
}

// ParseNameStatus parses `git diff --name-status` output. With rename
// detection off, every line is "<status>\t<path>".
func ParseNameStatus(out string) ([]File, error) {
	var files []File
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 || parts[1] == "" {
			return nil, fmt.Errorf("name-status 第 %d 行无法解析: %q", i+1, line)
		}
		status := strings.TrimSpace(parts[0])
		if status == "" {
			return nil, fmt.Errorf("name-status 第 %d 行缺少状态: %q", i+1, line)
		}
		files = append(files, File{Path: parts[1], Status: status[:1]})
	}
	return files, nil
}

// Assemble merges the status list (order, status) with the numstat counts.
func Assemble(names, stats []File) []File {
	byPath := make(map[string]File, len(stats))
	for _, s := range stats {
		byPath[s.Path] = s
	}
	out := make([]File, 0, len(names)+len(stats))
	for _, n := range names {
		if s, ok := byPath[n.Path]; ok {
			n.Added, n.Deleted, n.Binary = s.Added, s.Deleted, s.Binary
			delete(byPath, n.Path)
		}
		out = append(out, n)
	}
	// numstat entries without a name-status line should not happen; keeping
	// them sorted makes the output stable if it ever does.
	extra := make([]string, 0, len(byPath))
	for p := range byPath {
		extra = append(extra, p)
	}
	sort.Strings(extra)
	for _, p := range extra {
		out = append(out, byPath[p])
	}
	return out
}
