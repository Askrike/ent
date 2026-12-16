package serverupdate

import (
	"errors"
	"time"
)

const TimerName = "ent-update.timer"

var errNotLinux = errors.New("ent server update runs on the Linux server")

func Lock() (func(), error) { return nil, errNotLinux }

func InstallTimer(exe string, args []string, every time.Duration) error { return errNotLinux }

func RemoveTimer() error { return errNotLinux }

func TimerInstalled() bool { return false }

func TimerSettings() (channel, from, publicKey string) { return "", "", "" }

func StartUpdate() error { return errNotLinux }
