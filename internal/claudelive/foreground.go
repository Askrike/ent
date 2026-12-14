package claudelive

func InForeground(command string) string {
	return "set -m\n" + command + "\nstatus=$?\nwhile [ -n \"$(jobs -s)\" ]; do fg >/dev/null; status=$?; done\nexit $status"
}
