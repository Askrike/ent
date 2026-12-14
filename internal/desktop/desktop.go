package desktop

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Runner func(ctx context.Context, command string) (string, error)

type Desktop struct {
	Run Runner
}

type Window struct {
	ID     string `json:"id"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Title  string `json:"title"`
}

const displayPrefix = "export DISPLAY=\"${DISPLAY:-:1}\"; "

var buttons = map[string]int{"left": 1, "middle": 2, "right": 3}

var scrollButtons = map[string]int{"up": 4, "down": 5, "left": 6, "right": 7}

func ShellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func (d Desktop) run(ctx context.Context, command string) (string, error) {
	return d.Run(ctx, displayPrefix+command)
}

func (d Desktop) Screenshot(ctx context.Context) ([]byte, error) {
	out, err := d.run(ctx, "import -window root png:- | base64 -w0")
	if err != nil {
		return nil, err
	}
	png, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil || len(png) == 0 {
		return nil, fmt.Errorf("screenshot returned no image")
	}
	return png, nil
}

func (d Desktop) Size(ctx context.Context) (int, int, error) {
	out, err := d.run(ctx, "xdotool getdisplaygeometry")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unexpected display geometry %q", strings.TrimSpace(out))
	}
	w, errW := strconv.Atoi(fields[0])
	h, errH := strconv.Atoi(fields[1])
	if errW != nil || errH != nil {
		return 0, 0, fmt.Errorf("unexpected display geometry %q", strings.TrimSpace(out))
	}
	return w, h, nil
}

func (d Desktop) Move(ctx context.Context, x, y int) error {
	if err := validPoint(x, y); err != nil {
		return err
	}
	_, err := d.run(ctx, fmt.Sprintf("xdotool mousemove %d %d", x, y))
	return err
}

func (d Desktop) Click(ctx context.Context, x, y int, button string, count int) error {
	if err := validPoint(x, y); err != nil {
		return err
	}
	if button == "" {
		button = "left"
	}
	code, ok := buttons[button]
	if !ok {
		return fmt.Errorf("button must be left, middle or right")
	}
	if count == 0 {
		count = 1
	}
	if count < 1 || count > 3 {
		return fmt.Errorf("count must be between 1 and 3")
	}
	_, err := d.run(ctx, fmt.Sprintf("xdotool mousemove %d %d click --repeat %d --delay 80 %d", x, y, count, code))
	return err
}

func (d Desktop) Drag(ctx context.Context, fromX, fromY, toX, toY int) error {
	if err := validPoint(fromX, fromY); err != nil {
		return err
	}
	if err := validPoint(toX, toY); err != nil {
		return err
	}
	_, err := d.run(ctx, fmt.Sprintf("xdotool mousemove %d %d mousedown 1 sleep 0.15 mousemove_relative 1 1 sleep 0.15 mousemove %d %d sleep 0.15 mouseup 1", fromX, fromY, toX, toY))
	return err
}

func (d Desktop) Scroll(ctx context.Context, x, y int, direction string, amount int) error {
	if err := validPoint(x, y); err != nil {
		return err
	}
	code, ok := scrollButtons[direction]
	if !ok {
		return fmt.Errorf("direction must be up, down, left or right")
	}
	if amount == 0 {
		amount = 3
	}
	if amount < 1 || amount > 50 {
		return fmt.Errorf("amount must be between 1 and 50")
	}
	_, err := d.run(ctx, fmt.Sprintf("xdotool mousemove %d %d click --repeat %d --delay 30 %d", x, y, amount, code))
	return err
}

func (d Desktop) Type(ctx context.Context, text string) error {
	if text == "" {
		return fmt.Errorf("text is empty")
	}
	_, err := d.run(ctx, "xdotool type --delay 12 --clearmodifiers -- "+ShellQuote(text))
	return err
}

func (d Desktop) Key(ctx context.Context, combos []string) error {
	if len(combos) == 0 {
		return fmt.Errorf("no keys given")
	}
	quoted := make([]string, len(combos))
	for i, c := range combos {
		quoted[i] = ShellQuote(c)
	}
	out, err := d.run(ctx, "xdotool key --clearmodifiers -- "+strings.Join(quoted, " ")+" 2>&1")
	if err != nil {
		return err
	}
	return unknownKeys(out)
}

func unknownKeys(xdotoolOutput string) error {
	var names []string
	for _, line := range strings.Split(xdotoolOutput, "\n") {
		if _, rest, found := strings.Cut(line, "No such key name '"); found {
			if name, _, _ := strings.Cut(rest, "'"); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("unknown key %s; use xdotool key names such as Return, Escape, Tab, BackSpace, Up, F5, ctrl+s", strings.Join(names, ", "))
}

func (d Desktop) Launch(ctx context.Context, command string) error {
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("command is empty")
	}
	_, err := d.run(ctx, "nohup setsid sh -c "+ShellQuote(command)+" >/tmp/ent-desktop-launch.log 2>&1 </dev/null & sleep 0.3")
	return err
}

func (d Desktop) Windows(ctx context.Context) ([]Window, error) {
	out, err := d.run(ctx, "wmctrl -lG")
	if err != nil {
		return nil, err
	}
	return ParseWindows(out), nil
}

func (d Desktop) Focus(ctx context.Context, window string) error {
	if strings.TrimSpace(window) == "" {
		return fmt.Errorf("window is empty")
	}
	flag := "-a"
	if strings.HasPrefix(window, "0x") {
		flag = "-i -a"
	}
	_, err := d.run(ctx, "wmctrl "+flag+" "+ShellQuote(window))
	return err
}

func ParseWindows(out string) []Window {
	var windows []Window
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		x, errX := strconv.Atoi(fields[2])
		y, errY := strconv.Atoi(fields[3])
		w, errW := strconv.Atoi(fields[4])
		h, errH := strconv.Atoi(fields[5])
		if errX != nil || errY != nil || errW != nil || errH != nil {
			continue
		}
		windows = append(windows, Window{ID: fields[0], X: x, Y: y, Width: w, Height: h, Title: strings.Join(fields[7:], " ")})
	}
	return windows
}

func validPoint(x, y int) error {
	if x < 0 || y < 0 {
		return fmt.Errorf("coordinates must not be negative")
	}
	return nil
}
