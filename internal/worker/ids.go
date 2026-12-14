package worker

import (
	"fmt"
	"regexp"
)

var (
	sandboxIDRe   = regexp.MustCompile(`^[a-z0-9]{1,64}$`)
	sandboxNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62})?$`)
)

func checkSandboxID(id string) error {
	if !sandboxIDRe.MatchString(id) {
		return fmt.Errorf("invalid sandbox id %q", id)
	}
	return nil
}

func checkSandboxName(name string) error {
	if !sandboxNameRe.MatchString(name) {
		return fmt.Errorf("invalid sandbox name %q", name)
	}
	return nil
}
