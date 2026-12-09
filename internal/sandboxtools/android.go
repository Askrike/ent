package sandboxtools

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	AndroidImage           = "redroid/redroid:14.0.0-latest"
	AndroidContainer       = "bat-android"
	AndroidSerial          = "127.0.0.1:5555"
	AndroidDevToolsPort    = 9223
	androidBootTimeout     = 3 * time.Minute
	androidDevToolsTimeout = 20 * time.Second
	webViewBrowser         = "org.chromium.webview_shell"
	webViewActivity        = webViewBrowser + "/.WebViewBrowserActivity"
	platformToolsURL       = "https://dl.google.com/android/repository/platform-tools-latest-linux.zip"
	platformToolsDir       = "/opt/platform-tools"
)

const androidUsage = `usage: bat-android <command>

  start        boot the Android 14 phone and show its screen on the desktop
  open <url>   open a page in the phone's browser (Android WebView) and forward
               its DevTools to http://127.0.0.1:9223; localhost URLs reach this sandbox
  screen       show the phone's screen on the desktop again
  status       say whether the phone is running
  stop         shut the phone down (its data is kept)

The phone is adb device ` + AndroidSerial + `. Drive it with agent-device or adb.`

var devToolsSocket = regexp.MustCompile(`webview_devtools_remote_[0-9]+`)

func Android(args []string) error {
	if len(args) == 0 {
		fmt.Println(androidUsage)
		return nil
	}
	switch args[0] {
	case "start":
		return startAndroid()
	case "open":
		if len(args) != 2 {
			return errors.New("usage: bat-android open <url>")
		}
		return openOnAndroid(args[1])
	case "screen":
		return showAndroidScreen()
	case "status":
		return androidStatus()
	case "stop":
		return stopAndroid()
	case "help", "-h", "--help":
		fmt.Println(androidUsage)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], androidUsage)
	}
}

func startAndroid() error {
	if androidBooted() {
		showAndroidScreen()
		fmt.Printf("Android is running as adb device %s.\n", AndroidSerial)
		return nil
	}
	steps := []func() error{ensureBinder, ensureADB, ensureAndroidImage, ensureAndroidContainer, waitForAndroid}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	showAndroidScreen()
	fmt.Printf("Android 14 is running as adb device %s.\n", AndroidSerial)
	return nil
}

func ensureBinder() error {
	if _, err := os.Stat("/sys/module/binder_linux"); err == nil {
		return nil
	}
	load := func() error {
		return asRoot("modprobe", "binder_linux", "devices=binder,hwbinder,vndbinder").Run()
	}
	if load() == nil {
		return nil
	}
	progress("Installing the kernel module Android needs (one time)")
	release, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return err
	}
	pkg := "linux-modules-extra-" + strings.TrimSpace(string(release))
	if out, err := quietApt("update").CombinedOutput(); err != nil {
		return fmt.Errorf("apt-get update: %s", strings.TrimSpace(string(out)))
	}
	if out, err := quietApt("install", "-y", "--allow-change-held-packages", pkg).CombinedOutput(); err != nil {
		return fmt.Errorf("install %s: %s", pkg, strings.TrimSpace(string(out)))
	}
	if err := load(); err != nil {
		return fmt.Errorf("load binder_linux: %w", err)
	}
	return nil
}

func ensureADB() error {
	if _, err := exec.LookPath("adb"); err == nil {
		return nil
	}
	progress("Installing adb (one time)")
	script := fmt.Sprintf("set -e; tmp=$(mktemp -d); curl -fsSL %s -o $tmp/pt.zip; rm -rf %s; unzip -q $tmp/pt.zip -d /opt; ln -sf %s/adb /usr/local/bin/adb; rm -rf $tmp", platformToolsURL, platformToolsDir, platformToolsDir)
	return streamed(asRoot("sh", "-c", script)).Run()
}

func ensureAndroidImage() error {
	if exec.Command("docker", "image", "inspect", AndroidImage).Run() == nil {
		return nil
	}
	progress("Downloading Android (one time, about 1 GB)")
	return streamed(exec.Command("docker", "pull", AndroidImage)).Run()
}

func ensureAndroidContainer() error {
	state, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", AndroidContainer).Output()
	if err == nil {
		if strings.TrimSpace(string(state)) == "true" {
			return nil
		}
		return exec.Command("docker", "start", AndroidContainer).Run()
	}
	progress("Booting Android")
	run := exec.Command("docker", "run", "-d", "--name", AndroidContainer, "--privileged",
		"-p", "127.0.0.1:5555:5555", AndroidImage, "androidboot.redroid_gpu_mode=guest")
	if out, err := run.CombinedOutput(); err != nil {
		return fmt.Errorf("start Android: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func waitForAndroid() error {
	deadline := time.Now().Add(androidBootTimeout)
	for time.Now().Before(deadline) {
		exec.Command("adb", "connect", AndroidSerial).Run()
		if androidBooted() {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("Android did not finish booting within %s; see docker logs %s", androidBootTimeout, AndroidContainer)
}

func androidBooted() bool {
	out, err := adb("shell", "getprop", "sys.boot_completed").Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

func showAndroidScreen() error {
	if _, err := exec.LookPath("scrcpy"); err != nil {
		return nil
	}
	if exec.Command("pgrep", "-f", "scrcpy --serial "+AndroidSerial).Run() == nil {
		return nil
	}
	mirror := exec.Command("scrcpy", "--serial", AndroidSerial, "--window-title", "Android", "--max-size", "1000", "--stay-awake")
	mirror.Env = append(os.Environ(), "DISPLAY="+displayOrDefault())
	mirror.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := mirror.Start(); err != nil {
		return err
	}
	return mirror.Process.Release()
}

func openOnAndroid(raw string) error {
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" {
		return fmt.Errorf("%q is not a full URL like http://localhost:3000", raw)
	}
	if err := startAndroid(); err != nil {
		return err
	}
	if isLoopback(target.Hostname()) {
		port := target.Port()
		if port == "" {
			port = map[string]string{"https": "443"}[target.Scheme]
		}
		if port == "" {
			port = "80"
		}
		if out, err := adb("reverse", "tcp:"+port, "tcp:"+port).CombinedOutput(); err != nil {
			return fmt.Errorf("forward port %s to the phone: %s", port, strings.TrimSpace(string(out)))
		}
	}
	if out, err := adb("shell", "am", "start", "-a", "android.intent.action.VIEW", "-n", webViewActivity, "-d", target.String()).CombinedOutput(); err != nil {
		return fmt.Errorf("open %s: %s", target, strings.TrimSpace(string(out)))
	}
	socket, err := waitForDevToolsSocket()
	if err != nil {
		return err
	}
	adb("forward", "--remove", fmt.Sprintf("tcp:%d", AndroidDevToolsPort)).Run()
	if out, err := adb("forward", fmt.Sprintf("tcp:%d", AndroidDevToolsPort), "localabstract:"+socket).CombinedOutput(); err != nil {
		return fmt.Errorf("forward DevTools: %s", strings.TrimSpace(string(out)))
	}
	fmt.Printf("Opened %s on Android.\nIts DevTools are at http://127.0.0.1:%d, for example: agent-browser connect %d\n", target, AndroidDevToolsPort, AndroidDevToolsPort)
	return nil
}

func waitForDevToolsSocket() (string, error) {
	deadline := time.Now().Add(androidDevToolsTimeout)
	for time.Now().Before(deadline) {
		pid, _ := adb("shell", "pidof", webViewBrowser).Output()
		sockets, _ := adb("shell", "cat", "/proc/net/unix").Output()
		want := "webview_devtools_remote_" + strings.TrimSpace(string(pid))
		for _, name := range devToolsSocket.FindAllString(string(sockets), -1) {
			if name == want {
				return name, nil
			}
		}
		time.Sleep(time.Second)
	}
	return "", errors.New("the phone's browser did not open its DevTools socket")
}

func androidStatus() error {
	if androidBooted() {
		fmt.Printf("Android is running as adb device %s.\n", AndroidSerial)
		return nil
	}
	fmt.Println("Android is not running. Start it with: bat-android start")
	return nil
}

func stopAndroid() error {
	exec.Command("pkill", "-f", "scrcpy --serial "+AndroidSerial).Run()
	exec.Command("adb", "disconnect", AndroidSerial).Run()
	if out, err := exec.Command("docker", "stop", AndroidContainer).CombinedOutput(); err != nil {
		return fmt.Errorf("stop Android: %s", strings.TrimSpace(string(out)))
	}
	fmt.Println("Android stopped.")
	return nil
}

func adb(args ...string) *exec.Cmd {
	return exec.Command("adb", append([]string{"-s", AndroidSerial}, args...)...)
}

func asRoot(name string, args ...string) *exec.Cmd {
	if os.Geteuid() == 0 {
		return exec.Command(name, args...)
	}
	return exec.Command("sudo", append([]string{"-n", name}, args...)...)
}

func quietApt(args ...string) *exec.Cmd {
	return asRoot("env", append([]string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "apt-get", "-qq"}, args...)...)
}

func streamed(cmd *exec.Cmd) *exec.Cmd {
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd
}

func progress(msg string) {
	fmt.Fprintln(os.Stderr, "==> "+msg)
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func displayOrDefault() string {
	if d := os.Getenv("DISPLAY"); d != "" {
		return d
	}
	return ":1"
}
