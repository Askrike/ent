package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

var stoppedSandbox = regexp.MustCompile(`^sandbox (\S+) is stopped$`)

var runningMove = regexp.MustCompile(`^(\S+) is running; stop it before moving it$`)

var freeMemory = regexp.MustCompile(`(\d+) MB memory free`)

var unknownTopCommand = regexp.MustCompile(`^unknown command "[^"]*" for "bat"$`)

func errorHint(err error) string {
	if unknownTopCommand.MatchString(err.Error()) {
		return "bat --help lists every command"
	}
	if m := stoppedSandbox.FindStringSubmatch(err.Error()); m != nil {
		return "start it with: bat start " + m[1]
	}
	if m := runningMove.FindStringSubmatch(err.Error()); m != nil {
		return "bat stop " + m[1] + " && bat move " + m[1]
	}
	if strings.HasPrefix(err.Error(), "a copy of running ") {
		if strings.Contains(err.Error(), "fork it again") {
			return ""
		}
		return "stop a sandbox you are not using on that worker (bat ls, bat stop NAME), or stop this one and fork it again"
	}
	if strings.HasPrefix(err.Error(), "no worker has room to start ") || strings.HasPrefix(err.Error(), "no worker has room for a copy of ") || strings.Contains(err.Error(), " cannot start because ") && strings.Contains(err.Error(), "no other worker can take ") {
		return "stop a sandbox you are not using to make room (bat ls, bat stop NAME)"
	}
	if strings.Contains(err.Error(), "no other worker can take ") {
		if strings.Contains(err.Error(), " is offline") {
			return "stop a sandbox you are not using on another worker (bat ls, bat stop NAME) or wait until the offline worker is back (bat worker ls)"
		}
		return "stop a sandbox you are not using on another worker to make room (bat ls, bat stop NAME)"
	}
	if strings.Contains(err.Error(), "no worker can take this sandbox") {
		if fit := customSizeThatFits(err.Error()); fit != "" {
			return "a smaller sandbox fits: " + fit + ", or stop a sandbox you are not using (bat ls, bat stop NAME)"
		}
		if strings.Contains(err.Error(), " is offline") {
			return "stop a sandbox you are not using (bat ls, bat stop NAME) or wait until the offline worker is back (bat worker ls)"
		}
		if noSizeFits(err.Error()) {
			return "no worker has the 1 GB of memory the smallest sandbox needs; stop a sandbox you are not using (bat ls, bat stop NAME)"
		}
		return "stop a sandbox you are not using (bat ls, bat stop NAME) or pick a smaller --size"
	}
	var ae *client.APIError
	hasSandbox := errors.As(err, &ae) && ae.Sandbox != ""
	if strings.Contains(err.Error(), "worker is offline") {
		if hasSandbox {
			if worker := sandboxWorker(ae.Sandbox); worker != "" {
				return "its worker " + worker + " is offline; bat worker ls shows when it is back"
			}
		}
		return "its worker is offline; bat worker ls shows when it is back"
	}
	if !hasSandbox {
		return ""
	}
	switch {
	case ae.Status == http.StatusNotFound && ae.Message == fmt.Sprintf("sandbox %q not found", ae.Sandbox):
		if name := closestSandbox(ae.Sandbox); name != "" {
			return "did you mean " + name + "? (bat ls lists your sandboxes)"
		}
		return "bat ls lists your sandboxes"
	case ae.Status == http.StatusConflict && (ae.Message == "sandbox is not running" || strings.HasSuffix(ae.Message, " is stopped; start it first")):
		return "start it with: bat start " + ae.Sandbox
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

func customSizeThatFits(message string) string {
	most := 0
	for _, m := range freeMemory.FindAllStringSubmatch(message, -1) {
		if mb, err := strconv.Atoi(m[1]); err == nil && mb > most {
			most = mb
		}
	}
	memory := most / 512 * 512
	if memory < 1024 {
		return ""
	}
	return fmt.Sprintf("--cpus 1 --memory %d --disk 20", min(memory, 2048))
}
