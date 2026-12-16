//go:build !linux

package worker

import (
	"context"
	"errors"
)

var errLinuxOnly = errors.New("ent workers only run on Linux with KVM")

type JoinOptions struct {
	URL          string
	Token        string
	Name         string
	Group        string
	Root         string
	Subnet       string
	NoUnit       bool
	InsecureHTTP bool
}

func Run(ctx context.Context, root string) error { return errLinuxOnly }

func Join(ctx context.Context, opts JoinOptions) error { return errLinuxOnly }

func Leave(ctx context.Context, root string, purge bool) error { return errLinuxOnly }

func InstallUnit(root string) error { return errLinuxOnly }

func InstallUpdate(root, sum string) error { return errLinuxOnly }

func WriteUnits(root, dir string) error { return errLinuxOnly }
