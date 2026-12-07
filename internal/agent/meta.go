package agent

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
)

func Gateway() (string, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		ip := net.IPv4(b[3], b[2], b[1], b[0])
		return ip.String(), nil
	}
	return "", errors.New("no default route")
}

func MetaURL() (string, error) {
	if v := os.Getenv("BAT_META_URL"); v != "" {
		return v, nil
	}
	gw, err := Gateway()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://%s:%d", gw, api.MetadataPort), nil
}

var metaHTTP = &http.Client{Timeout: 20 * time.Second}

func MetaRequest(method, path string, body, out any) error {
	base, err := MetaURL()
	if err != nil {
		return err
	}
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := metaHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e api.Error
		raw, _ := io.ReadAll(resp.Body)
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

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
	if owner := repoOwner(attrs["path"]); owner != "" {
		path += "?owner=" + url.QueryEscape(owner)
	}
	var tok githubToken
	if err := MetaRequest(http.MethodGet, path, nil, &tok); err != nil {
		fmt.Fprintf(os.Stderr, "båt: no GitHub credentials: %v\n", err)
		return nil
	}
	fmt.Fprintf(out, "username=x-access-token\npassword=%s\n", tok.Token)
	return nil
}

func Expose(port int, public bool) (api.Port, error) {
	var p api.Port
	err := MetaRequest(http.MethodPost, "/v1/ports", api.HostPortRequest{Port: port, Public: public}, &p)
	return p, err
}

func (a *Agent) RefreshGitHubLoop() {
	for {
		next := 20 * time.Minute
		if err := refreshGitHub(); err != nil {
			next = 2 * time.Minute
		}
		time.Sleep(next)
	}
}

func refreshGitHub() error {
	var tok githubToken
	if err := MetaRequest(http.MethodGet, "/v1/github-token", nil, &tok); err != nil {
		acc, aerr := lookupAccount(DefaultUser)
		if aerr == nil {
			p := filepath.Join(acc.home, ".config", "gh", "hosts.yml")
			if b, rerr := os.ReadFile(p); rerr == nil && bytes.Contains(b, []byte("# bat-managed")) {
				os.Remove(p)
			}
		}
		return err
	}
	acc, err := lookupAccount(DefaultUser)
	if err != nil {
		return err
	}
	user := tok.Account
	if user == "" {
		user = "x-access-token"
	}
	hosts := fmt.Sprintf("# bat-managed\ngithub.com:\n    oauth_token: %s\n    user: %s\n    git_protocol: https\n", tok.Token, user)
	dir := filepath.Join(acc.home, ".config", "gh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	os.Chown(filepath.Join(acc.home, ".config"), int(acc.uid), int(acc.gid))
	os.Chown(dir, int(acc.uid), int(acc.gid))
	return writeAtomic(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600, int(acc.uid), int(acc.gid))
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
	if c, err := net.DialTimeout("tcp", "127.0.0.1:5901", 300*time.Millisecond); err == nil {
		c.Close()
		st.Desktop = true
	}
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

func repoOwner(path string) string {
	owner, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return owner
}
