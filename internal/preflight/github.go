package preflight

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ErrNotFound is returned by JSON when the API answers 404.
var ErrNotFound = errors.New("not found")

// Fetcher is the read surface the checks need. Paths are repo-relative
// ("CONTRIBUTING.md"); a leading "/" means an absolute GitHub API path.
type Fetcher interface {
	File(path string) (content string, found bool, err error)
	Dir(path string) (names []string, found bool, err error)
	JSON(path string, out any) error
}

// Client reads a GitHub repository, preferring the logged-in `gh` CLI and
// falling back to GITHUB_TOKEN over HTTP.
type Client struct {
	Repo  string
	useGH bool
	token string
	http  *http.Client
	base  string
}

// NewClient picks the transport: gh CLI when installed, else an HTTP token.
func NewClient(repo string) (*Client, error) {
	c := &Client{
		Repo: repo,
		http: &http.Client{Timeout: 30 * time.Second},
		base: "https://api.github.com",
	}
	if _, err := exec.LookPath("gh"); err == nil {
		c.useGH = true
		return c, nil
	}
	c.token = os.Getenv("GITHUB_TOKEN")
	if c.token == "" {
		c.token = os.Getenv("GH_TOKEN")
	}
	if c.token == "" {
		return nil, errors.New("未找到 gh CLI，也未设置 GITHUB_TOKEN/GH_TOKEN")
	}
	return c, nil
}

// contentsPath maps a repo-relative file path to the contents API path.
func (c *Client) contentsPath(p string) string {
	if strings.HasPrefix(p, "/") {
		return p[1:]
	}
	return "repos/" + c.Repo + "/contents/" + p
}

// repoPath maps a repo-relative API subpath (issues/1, pulls?state=closed)
// to the full API path.
func (c *Client) repoPath(p string) string {
	if strings.HasPrefix(p, "/") {
		return p[1:]
	}
	if p == "" {
		return "repos/" + c.Repo
	}
	return "repos/" + c.Repo + "/" + p
}

// File reads a file's text. found is false on 404.
func (c *Client) File(path string) (string, bool, error) {
	body, status, err := c.do(c.contentsPath(path), "application/vnd.github.raw", false)
	if err != nil {
		return "", false, err
	}
	if status == http.StatusNotFound {
		return "", false, nil
	}
	return string(body), true, nil
}

// Dir lists the file names directly inside a directory. found is false on 404.
func (c *Client) Dir(path string) ([]string, bool, error) {
	body, status, err := c.do(c.contentsPath(path), "application/vnd.github+json", false)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	var entries []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, true, fmt.Errorf("列目录 %s: %w", path, err)
	}
	var names []string
	for _, e := range entries {
		if e.Type == "file" {
			names = append(names, e.Name)
		}
	}
	return names, true, nil
}

// JSON decodes an API response into out. 404 becomes ErrNotFound.
func (c *Client) JSON(path string, out any) error {
	body, status, err := c.do(c.repoPath(path), "application/vnd.github+json", false)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析 %s: %w", path, err)
	}
	return nil
}

// do runs the request through gh or HTTP and returns the body plus status.
func (c *Client) do(path, accept string, paginate bool) ([]byte, int, error) {
	if c.useGH {
		return c.gh(path, accept, paginate)
	}
	return c.rest(path, accept)
}

func (c *Client) gh(path, accept string, paginate bool) ([]byte, int, error) {
	args := []string{"api", "--method", "GET"}
	if paginate {
		args = append(args, "--paginate", "--slurp")
	}
	if accept != "" {
		args = append(args, "-H", "Accept: "+accept)
	}
	args = append(args, path)

	cmd := exec.Command("gh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "Not Found") {
			return nil, http.StatusNotFound, nil
		}
		return nil, 0, fmt.Errorf("gh api %s: %v: %s", path, err, strings.TrimSpace(msg))
	}
	return stdout.Bytes(), http.StatusOK, nil
}

func (c *Client) rest(path, accept string) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodGet, c.base+"/"+path, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
		return nil, resp.StatusCode, fmt.Errorf("GET %s: HTTP %d: %s", path, resp.StatusCode, truncate(string(body), 200))
	}
	return body, resp.StatusCode, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
