package preflight

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Workflow is the pull_request trigger surface of one workflow file.
type Workflow struct {
	File           string   `json:"file"`
	Trigger        string   `json:"trigger"` // pull_request or pull_request_target
	AllBranches    bool     `json:"all_branches"`
	Branches       []string `json:"branches,omitempty"`
	BranchesIgnore []string `json:"branches_ignore,omitempty"`
}

// Triggers reports whether the workflow runs for a pull request into branch.
func (w *Workflow) Triggers(branch string) bool {
	if w.AllBranches {
		return true
	}
	if len(w.Branches) > 0 {
		for _, p := range w.Branches {
			if matchBranch(p, branch) {
				return true
			}
		}
		return false
	}
	for _, p := range w.BranchesIgnore {
		if matchBranch(p, branch) {
			return false
		}
	}
	return true
}

// Filter renders the branch filter that decided the trigger, for humans.
func (w *Workflow) Filter() string {
	if len(w.Branches) > 0 {
		return "branches: " + strings.Join(w.Branches, ", ")
	}
	if len(w.BranchesIgnore) > 0 {
		return "branches-ignore: " + strings.Join(w.BranchesIgnore, ", ")
	}
	return "所有分支"
}

// ParseWorkflow extracts the pull_request trigger from a workflow file. It
// returns nil when the file has no pull_request trigger (or is not a mapping).
//
// The `on:` key is read from yaml.Node values rather than a decoded map, because
// YAML 1.1 resolves bare `on` to the boolean true and breaks map decoding.
func ParseWorkflow(file string, data []byte) (*Workflow, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	root := &doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, nil
		}
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return nil, nil
	}
	on := mappingValue(root, "on")
	if on == nil {
		return nil, nil
	}
	w := &Workflow{File: file}
	for _, name := range []string{"pull_request", "pull_request_target"} {
		pr := triggerValue(on, name)
		if pr == nil {
			continue
		}
		w.Trigger = name
		if pr.Kind != yaml.MappingNode {
			w.AllBranches = true
			break
		}
		w.Branches = scalarList(mappingValue(pr, "branches"))
		w.BranchesIgnore = scalarList(mappingValue(pr, "branches-ignore"))
		w.AllBranches = len(w.Branches) == 0 && len(w.BranchesIgnore) == 0
		break
	}
	if w.Trigger == "" {
		return nil, nil
	}
	return w, nil
}

// triggerValue finds `name` in the `on:` node, which may be a scalar, a
// sequence of event names, or a mapping of event -> filters.
func triggerValue(on *yaml.Node, name string) *yaml.Node {
	switch on.Kind {
	case yaml.ScalarNode:
		if on.Value == name {
			return &yaml.Node{Kind: yaml.ScalarNode}
		}
	case yaml.SequenceNode:
		for _, n := range on.Content {
			if n.Value == name {
				return &yaml.Node{Kind: yaml.ScalarNode}
			}
		}
	case yaml.MappingNode:
		return mappingValue(on, name)
	}
	return nil
}

func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func scalarList(n *yaml.Node) []string {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		var out []string
		for _, part := range strings.Split(n.Value, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		return out
	case yaml.SequenceNode:
		var out []string
		for _, c := range n.Content {
			if c.Kind == yaml.ScalarNode && c.Value != "" {
				out = append(out, c.Value)
			}
		}
		return out
	}
	return nil
}

// matchBranch implements GitHub's branch filter globs: `*` does not cross `/`,
// `**` does, `?` matches one non-slash byte.
func matchBranch(pattern, branch string) bool {
	re, err := globRegexp(pattern)
	if err != nil {
		return pattern == branch
	}
	return re.MatchString(branch)
}

func globRegexp(p string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch c {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				b.WriteString(".*")
				i++
				continue
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '+', '.', '(', ')', '|', '[', ']', '{', '}', '^', '$', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
