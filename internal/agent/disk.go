package agent

import (
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var partRe = regexp.MustCompile(`^(/dev/[a-z]+?)(p?)([0-9]+)$`)

func GrowRootFS() {
	out, err := exec.Command("findmnt", "-n", "-o", "SOURCE", "/").Output()
	if err != nil {
		return
	}
	src := strings.TrimSpace(string(out))
	m := partRe.FindStringSubmatch(src)
	if m == nil {
		return
	}
	disk, part := m[1], m[3]
	if _, err := exec.LookPath("growpart"); err == nil {
		exec.Command("growpart", disk, part).Run()
	}
	for i := 0; i < 5; i++ {
		exec.Command("partx", "-u", disk).Run()
		time.Sleep(time.Duration(i+1) * time.Second)
		if exec.Command("resize2fs", src).Run() == nil {
			return
		}
	}
}
