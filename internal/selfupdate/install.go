package selfupdate

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const cgroupRoot = "/sys/fs/cgroup"

type Install struct {
	Binary   string
	Version  string
	SHA256   string
	Handover bool
}

func ParseInstallArgs(args []string) (Install, error) {
	fs := flag.NewFlagSet(InstallCommand, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var in Install
	fs.StringVar(&in.Version, "version", "", "")
	fs.StringVar(&in.SHA256, "sha256", "", "")
	fs.BoolVar(&in.Handover, "handover", false, "")
	if err := fs.Parse(args); err != nil {
		return in, err
	}
	if fs.NArg() != 1 || in.Version == "" || in.SHA256 == "" {
		return in, fmt.Errorf("usage: bat-agent %s --version <version> --sha256 <sum> [--handover] <binary>", InstallCommand)
	}
	in.Binary = fs.Arg(0)
	return in, nil
}

func (in Install) Verify(runningVersion string) error {
	if runningVersion != in.Version {
		return fmt.Errorf("the new agent reports version %s, expected %s", runningVersion, in.Version)
	}
	sum, err := FileSum(in.Binary)
	if err != nil {
		return err
	}
	if !strings.EqualFold(sum, in.SHA256) {
		return fmt.Errorf("checksum mismatch: got %s, expected %s", sum, in.SHA256)
	}
	return nil
}

func (in Install) Run(runningVersion string, log io.Writer) error {
	if err := in.Verify(runningVersion); err != nil {
		return err
	}
	if sum, ok := seedAgentSum(); ok {
		os.MkdirAll(filepath.Dir(SupersededSeedPath), 0o755)
		if err := os.WriteFile(SupersededSeedPath, []byte(sum+"\n"), 0o644); err != nil {
			return fmt.Errorf("remember the boot agent: %w", err)
		}
	}
	if changed, err := EnsureLoadAgent(LoadAgentPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(log, "could not update %s: %v\n", LoadAgentPath, err)
	} else if changed {
		fmt.Fprintf(log, "updated %s\n", LoadAgentPath)
	}
	if changed, err := EnsureUnitDropIn(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("update %s: %w", AgentUnit, err)
	} else if changed {
		fmt.Fprintf(log, "enabled graceful handover in %s\n", AgentUnit)
	}
	if in.Handover {
		err := in.handOver(log)
		if err == nil {
			return nil
		}
		fmt.Fprintf(log, "handover failed, restarting instead: %v\n", err)
	}
	if err := AdoptStrays(AgentUnit, log); err != nil {
		return fmt.Errorf("move processes out of %s: %w", AgentUnit, err)
	}
	if err := in.install(); err != nil {
		return err
	}
	fmt.Fprintf(log, "installed bat-agent %s, restarting %s\n", in.Version, AgentUnit)
	if err := AdoptStrays(AgentUnit, log); err != nil {
		fmt.Fprintf(log, "second pass: %v\n", err)
	}
	if out, err := exec.Command("systemctl", "restart", "--no-block", AgentUnit).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

func (in Install) install() error {
	if sum, err := FileSum(AgentPath); err == nil && strings.EqualFold(sum, in.SHA256) {
		return nil
	}
	if err := os.Chmod(in.Binary, 0o755); err != nil {
		return err
	}
	return os.Rename(in.Binary, AgentPath)
}

func (in Install) handOver(log io.Writer) error {
	if err := in.install(); err != nil {
		return err
	}
	fmt.Fprintf(log, "installed bat-agent %s, handing over through systemctl reload %s\n", in.Version, AgentUnit)
	if out, err := exec.Command("systemctl", "reload", AgentUnit).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl reload: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

func seedAgentSum() (string, bool) {
	dev := seedDevice()
	if dev == "" {
		return "", false
	}
	dir, err := os.MkdirTemp("", "bat-seed-")
	if err != nil {
		return "", false
	}
	defer os.Remove(dir)
	if exec.Command("mount", "-o", "ro", dev, dir).Run() != nil {
		return "", false
	}
	defer exec.Command("umount", dir).Run()
	sum, err := FileSum(filepath.Join(dir, "bat-agent"))
	return sum, err == nil
}

func seedDevice() string {
	for _, label := range []string{"batagent", "cidata", "CIDATA"} {
		out, err := exec.Command("blkid", "-L", label).Output()
		if dev := strings.TrimSpace(string(out)); err == nil && dev != "" {
			return dev
		}
	}
	return ""
}

func AdoptStrays(unit string, log io.Writer) error {
	out, err := exec.Command("systemctl", "show", "-p", "ControlGroup", "-p", "MainPID", unit).Output()
	if err != nil {
		return fmt.Errorf("systemctl show: %w", err)
	}
	cgroup, mainPID, err := parseUnitShow(out)
	if err != nil {
		return err
	}
	procsPath := filepath.Join(cgroupRoot, cgroup, "cgroup.procs")
	for attempt := 0; attempt < 3; attempt++ {
		pids, err := readStrays(procsPath, mainPID)
		if err != nil {
			return err
		}
		if len(pids) == 0 {
			return nil
		}
		for _, group := range groupByOwner(pids, "/proc") {
			adoptGroup(group, log)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if left, err := readStrays(procsPath, mainPID); err != nil || len(left) == 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	left, err := readStrays(procsPath, mainPID)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("%d processes are still in %s", len(left), unit)
	}
	return nil
}

func readStrays(procsPath string, mainPID int) ([]int, error) {
	procs, err := os.ReadFile(procsPath)
	if err != nil {
		return nil, err
	}
	return strayPIDs(procs, mainPID), nil
}

func adoptGroup(group ownedPIDs, log io.Writer) {
	name := scopeName(group.uid)
	if err := startScope(name, group.pids); err == nil {
		fmt.Fprintf(log, "moved %d processes of uid %d to %s\n", len(group.pids), group.uid, name)
		return
	}
	for _, pid := range group.pids {
		name := scopeName(group.uid)
		if err := startScope(name, []int{pid}); err == nil {
			fmt.Fprintf(log, "moved process %d of uid %d to %s\n", pid, group.uid, name)
		}
	}
}

func scopeName(uid int) string {
	return fmt.Sprintf("bat-adopted-%d-%d.scope", uid, time.Now().UnixNano())
}

func parseUnitShow(out []byte) (string, int, error) {
	var cgroup string
	mainPID := 0
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "ControlGroup":
			cgroup = value
		case "MainPID":
			mainPID, _ = strconv.Atoi(value)
		}
	}
	if cgroup == "" || !strings.HasPrefix(cgroup, "/") || strings.Contains(cgroup, "..") {
		return "", 0, errors.New("the agent unit has no control group")
	}
	return cgroup, mainPID, nil
}

func strayPIDs(procs []byte, mainPID int) []int {
	var out []int
	sc := bufio.NewScanner(bytes.NewReader(procs))
	for sc.Scan() {
		pid, err := strconv.Atoi(strings.TrimSpace(sc.Text()))
		if err != nil || pid <= 0 || pid == mainPID {
			continue
		}
		out = append(out, pid)
	}
	return out
}

type ownedPIDs struct {
	uid  int
	pids []int
}

func groupByOwner(pids []int, procRoot string) []ownedPIDs {
	byUID := map[int][]int{}
	for _, pid := range pids {
		uid, ok := processUID(filepath.Join(procRoot, strconv.Itoa(pid), "status"))
		if !ok {
			continue
		}
		byUID[uid] = append(byUID[uid], pid)
	}
	out := make([]ownedPIDs, 0, len(byUID))
	for uid, ps := range byUID {
		out = append(out, ownedPIDs{uid: uid, pids: ps})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].uid < out[j].uid })
	return out
}

func processUID(statusPath string) (int, bool) {
	b, err := os.ReadFile(statusPath)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				return 0, false
			}
			uid, err := strconv.Atoi(fields[0])
			return uid, err == nil
		}
	}
	return 0, false
}

func transientScopeArgs(name string, pids []int) []string {
	args := []string{
		"call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager",
		"StartTransientUnit", "ssa(sv)a(sa(sv))", name, "fail", "4",
		"Description", "s", "processes started by bat-agent",
		"Slice", "s", SessionSlice,
		"CollectMode", "s", "inactive-or-failed",
		"PIDs", "au", strconv.Itoa(len(pids)),
	}
	for _, pid := range pids {
		args = append(args, strconv.Itoa(pid))
	}
	return append(args, "0")
}

func startScope(name string, pids []int) error {
	out, err := exec.Command("busctl", transientScopeArgs(name, pids)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
