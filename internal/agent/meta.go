package agent

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/metadata"
)

type githubToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	Account   string    `json:"account"`
}

func GitCredential(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] != "get" {
		return nil
	}
	attrs := map[string]string{}
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			attrs[k] = v
		}
	}
	if attrs["host"] != "" && attrs["host"] != "github.com" {
		return nil
	}
	path := "/v1/github-token"
	if owner, repo := repoOwnerAndName(attrs["path"]); owner != "" {
		query := url.Values{"owner": {owner}}
		if repo != "" {
			query.Set("repo", repo)
		}
		path += "?" + query.Encode()
	}
	var tok githubToken
	if err := metadata.Request(http.MethodGet, path, nil, &tok); err != nil {
		fmt.Fprintf(os.Stderr, "ent: no GitHub credentials: %v\n", err)
		return nil
	}
	fmt.Fprintf(out, "username=x-access-token\npassword=%s\n", tok.Token)
	return nil
}

func Expose(req api.HostPortRequest) (api.Port, error) {
	var p api.Port
	err := metadata.Request(http.MethodPost, "/v1/ports", req, &p)
	return p, err
}

func Unexpose(port int) error {
	return metadata.Request(http.MethodDelete, "/v1/ports/"+strconv.Itoa(port), nil, nil)
}

func ShareFile(path string) (api.FileLink, error) {
	var link api.FileLink
	err := metadata.Request(http.MethodPost, "/v1/files", api.FileLinkRequest{Path: path}, &link)
	return link, err
}

const (
	githubRefreshInterval = 20 * time.Minute
	githubRetryInterval   = 2 * time.Minute
	rotationPickupDelay   = 15 * time.Second
)

func (a *Agent) RefreshGitHubLoop() {
	for {
		expires, err := refreshGitHub()
		next := nextGitHubRefresh(expires, time.Now())
		if err != nil {
			next = githubRetryInterval
		}
		select {
		case <-a.background.Done():
			return
		case <-time.After(next):
		}
	}
}

func nextGitHubRefresh(expires, now time.Time) time.Duration {
	if expires.IsZero() {
		return githubRefreshInterval
	}
	untilRotation := expires.Add(-api.GitHubUserTokenRotationLead).Add(rotationPickupDelay).Sub(now)
	return max(rotationPickupDelay, min(githubRefreshInterval, untilRotation))
}

func fetchCLIGitHubToken() (githubToken, error) {
	var tok githubToken
	if err := metadata.Request(http.MethodGet, "/v1/github-user-token", nil, &tok); err == nil {
		return tok, nil
	}
	err := metadata.Request(http.MethodGet, "/v1/github-token", nil, &tok)
	return tok, err
}

func refreshGitHub() (time.Time, error) {
	tok, err := fetchCLIGitHubToken()
	if err != nil {
		acc, aerr := lookupAccount(DefaultUser)
		if aerr == nil {
			p := filepath.Join(acc.home, ".config", "gh", "hosts.yml")
			if b, rerr := os.ReadFile(p); rerr == nil && bytes.Contains(b, []byte("# ent-managed")) {
				os.Remove(p)
			}
		}
		return time.Time{}, err
	}
	acc, err := lookupAccount(DefaultUser)
	if err != nil {
		return time.Time{}, err
	}
	user := tok.Account
	if user == "" {
		user = "x-access-token"
	}
	hosts := fmt.Sprintf("# ent-managed\ngithub.com:\n    oauth_token: %s\n    user: %s\n    git_protocol: https\n", tok.Token, user)
	dir := filepath.Join(acc.home, ".config", "gh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return time.Time{}, err
	}
	os.Chown(filepath.Join(acc.home, ".config"), int(acc.uid), int(acc.gid))
	os.Chown(dir, int(acc.uid), int(acc.gid))
	return tok.ExpiresAt, writeAtomic(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600, int(acc.uid), int(acc.gid))
}

func collectStats() agentproto.Stats {
	var st agentproto.Stats
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			st.Uptime, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			st.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	total, avail := meminfo()
	st.MemTotalMB = total / 1024
	st.MemUsedMB = (total - avail) / 1024
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		bs := float64(fs.Bsize)
		st.DiskTotalGB = float64(fs.Blocks) * bs / (1 << 30)
		st.DiskUsedGB = float64(fs.Blocks-fs.Bavail) * bs / (1 << 30)
	}
	st.Desktop = portListening("/proc", desktopPort)
	return st
}

func meminfo() (int, int) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var total, avail int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.Atoi(fields[1])
		switch fields[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	return total, avail
}

func repoOwnerAndName(path string) (string, string) {
	owner, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	name, _, _ := strings.Cut(rest, "/")
	return owner, strings.TrimSuffix(name, ".git")
}
