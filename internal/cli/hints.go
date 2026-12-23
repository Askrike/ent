package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

var stoppedSandbox = regexp.MustCompile(`^sandbox (\S+) is stopped$`)

var runningMove = regexp.MustCompile(`^(\S+) is running; stop it before moving it$`)

var freeMemory = regexp.MustCompile(`(\d+) MB memory free`)

var unknownTopCommand = regexp.MustCompile(`^unknown command "[^"]*" for "ent"$`)

func errorHint(err error) string {
	if unknownTopCommand.MatchString(err.Error()) {
		return "ent --help lists every command"
	}
	if strings.HasPrefix(err.Error(), "unknown size ") {
		return "ent sizes lists them with what each one has and costs"
	}
	if m := stoppedSandbox.FindStringSubmatch(err.Error()); m != nil {
		return "start it with: ent start " + m[1]
	}
	if m := runningMove.FindStringSubmatch(err.Error()); m != nil {
		return "ent stop " + m[1] + " && ent move " + m[1]
	}
	if strings.HasPrefix(err.Error(), "a copy of running ") {
		if strings.Contains(err.Error(), "fork it again") {
			return ""
		}
		return "stop a sandbox you are not using on that worker (ent ls, ent stop NAME), or stop this one and fork it again"
	}
	if strings.HasPrefix(err.Error(), "no worker has room to start ") || strings.HasPrefix(err.Error(), "no worker has room for a copy of ") || strings.Contains(err.Error(), " cannot start because ") && strings.Contains(err.Error(), "no other worker can take ") {
		return "stop a sandbox you are not using to make room (ent ls, ent stop NAME)"
	}
	if strings.Contains(err.Error(), "no other worker can take ") {
		if strings.Contains(err.Error(), " is offline") {
			return "stop a sandbox you are not using on another worker (ent ls, ent stop NAME) or wait until the offline worker is back (ent worker ls)"
		}
		return "stop a sandbox you are not using on another worker to make room (ent ls, ent stop NAME)"
	}
	if noRoom(err) {
		var refusal *client.APIError
		if errors.As(err, &refusal) && refusal.Fits != nil {
			fit := refusal.Fits
			if fit.Name != "" && fit.Name != api.CustomSizeName {
				return fmt.Sprintf("a smaller sandbox fits: --size %s, or stop a sandbox you are not using (ent ls, ent stop NAME)", fit.Name)
			}
			return fmt.Sprintf("a smaller sandbox fits: --cpus %d --memory %d --disk %d, or stop a sandbox you are not using (ent ls, ent stop NAME)", fit.CPUs, fit.MemoryMB, fit.DiskGB)
		}
		if strings.HasPrefix(err.Error(), "There's no room") {
			if !strings.Contains(err.Error(), "Stop a sandbox") {
				return ""
			}
			return "ent ls lists your sandboxes; ent stop NAME stops one you are not using"
		}
		if strings.Contains(err.Error(), " is offline") {
			if growthHeld(err.Error()) {
				return "stop a sandbox you are not using, which frees its memory and the disk it may still grow into (ent ls, ent stop NAME), or wait until the offline worker is back (ent worker ls)"
			}
			return "stop a sandbox you are not using (ent ls, ent stop NAME) or wait until the offline worker is back (ent worker ls)"
		}
		if onlyDiskShort(err.Error()) {
			if growthHeld(err.Error()) {
				return "running sandboxes hold the disk they may still grow into: stop one you are not using, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"
			}
			return "the workers are short of disk, which stopping does not free: delete a sandbox you no longer need (ent ls, ent rm NAME)"
		}
		if noSizeFits(err.Error()) {
			return "no worker has the 1 GB of memory the smallest sandbox needs; stop a sandbox you are not using (ent ls, ent stop NAME)"
		}
		if noSizeFitsMemoryOrDisk(err.Error()) {
			if growthHeld(err.Error()) {
				return "no size fits on any worker right now: stop a sandbox you are not using, which frees its memory and the disk it may grow into, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"
			}
			return "no size fits on any worker right now: stop a sandbox you are not using to free memory, or delete one you no longer need to free disk (ent ls, ent stop NAME, ent rm NAME)"
		}
		if errors.As(err, &refusal) && refusal.Code == api.ErrorNoRoom {
			if growthHeld(err.Error()) {
				return "no size fits on any worker right now: stop a sandbox you are not using, which frees its memory and the disk it may grow into, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"
			}
			return "no size fits on any worker right now: stop a sandbox you are not using (ent ls, ent stop NAME)"
		}
		return "stop a sandbox you are not using (ent ls, ent stop NAME) or pick a smaller --size"
	}
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound && strings.HasPrefix(ae.Message, "routine \"") {
		return "ent routine ls lists your routines"
	}
	hasSandbox := errors.As(err, &ae) && ae.Sandbox != ""
	if strings.Contains(err.Error(), "worker is offline") {
		if hasSandbox {
			if worker := sandboxWorker(ae.Sandbox); worker != "" {
				return "its worker " + worker + " is offline; ent worker ls shows when it is back"
			}
		}
		return "its worker is offline; ent worker ls shows when it is back"
	}
	if !hasSandbox {
		return ""
	}
	switch {
	case ae.Status == http.StatusNotFound && ae.Message == fmt.Sprintf("sandbox %q not found", ae.Sandbox):
		if os.Getenv("ENT_SANDBOX_TOKEN") != "" && ae.Sandbox == os.Getenv("ENT_SANDBOX_NAME") {
			return ae.Sandbox + " is this sandbox, and the ent CLI here only reaches sandboxes created from it; run claude or other commands here directly"
		}
		if name := closestSandbox(ae.Sandbox); name != "" {
			return "did you mean " + name + "? (ent ls lists your sandboxes)"
		}
		return "ent ls lists your sandboxes"
	case ae.Status == http.StatusConflict && (ae.Message == "sandbox is not running" || strings.HasSuffix(ae.Message, " is stopped; start it first")):
		return "start it with: ent start " + ae.Sandbox
	}
	return ""
}

func sandboxWorker(name string) string {
	c, err := mustClient()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, err := c.GetSandbox(ctx, name)
	if err != nil {
		return ""
	}
	return s.NodeName
}

func closestSandbox(name string) string {
	c, err := mustClient()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return ""
	}
	return closestName(name, list)
}

func closestName(name string, list []api.Sandbox) string {
	best, bestDistance := "", max(2, len([]rune(name))/3)+1
	for _, s := range list {
		d := editDistance(name, s.Name)
		if d < bestDistance {
			best, bestDistance = s.Name, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func noSizeFits(message string) bool {
	shortfalls := strings.Split(strings.TrimPrefix(message, "no worker can take this sandbox: "), "; ")
	for _, shortfall := range shortfalls {
		m := freeMemory.FindStringSubmatch(shortfall)
		if m == nil {
			return false
		}
		if mb, err := strconv.Atoi(m[1]); err != nil || mb >= 1024 {
			return false
		}
	}
	return len(shortfalls) > 0
}

func noSizeFitsMemoryOrDisk(message string) bool {
	_, reasons, ok := strings.Cut(message, "no worker can take this sandbox: ")
	if !ok {
		return false
	}
	for _, reason := range strings.Split(reasons, "; ") {
		if strings.Contains(reason, " GB disk free") {
			continue
		}
		if !noSizeFits("no worker can take this sandbox: " + reason) {
			return false
		}
	}
	return true
}

func growthHeld(msg string) bool {
	return strings.Contains(msg, " can still grow by ")
}

func onlyDiskShort(msg string) bool {
	_, reasons, ok := strings.Cut(msg, "no worker can take this sandbox: ")
	if !ok {
		return false
	}
	for _, reason := range strings.Split(reasons, "; ") {
		if !strings.Contains(reason, " GB disk free") {
			return false
		}
	}
	return true
}
