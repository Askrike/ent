package desktop

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func recorder(out string) (Desktop, *[]string) {
	var commands []string
	return Desktop{Run: func(_ context.Context, command string) (string, error) {
		commands = append(commands, command)
		return out, nil
	}}, &commands
}

func TestClickBuildsCommand(t *testing.T) {
	d, got := recorder("")
	if err := d.Click(context.Background(), 10, 20, "right", 2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*got)[0], "xdotool mousemove 10 20 click --repeat 2 --delay 80 3") {
		t.Fatalf("unexpected command %q", (*got)[0])
	}
}

func TestInputValidation(t *testing.T) {
	d, got := recorder("")
	ctx := context.Background()
	for name, err := range map[string]error{
		"negative": d.Click(ctx, -1, 0, "", 1),
		"button":   d.Click(ctx, 1, 1, "back", 1),
		"count":    d.Click(ctx, 1, 1, "left", 9),
		"scroll":   d.Scroll(ctx, 1, 1, "sideways", 1),
		"empty":    d.Type(ctx, ""),
		"keys":     d.Key(ctx, nil),
	} {
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if len(*got) != 0 {
		t.Fatalf("invalid input must not run commands, ran %v", *got)
	}
}

func TestTypeQuotesText(t *testing.T) {
	d, got := recorder("")
	if err := d.Type(context.Background(), "it's $HOME; rm -rf /"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*got)[0], `-- 'it'\''s $HOME; rm -rf /'`) {
		t.Fatalf("text was not quoted: %q", (*got)[0])
	}
}

func TestScreenshotDecodesBase64(t *testing.T) {
	d, _ := recorder(base64.StdEncoding.EncodeToString([]byte("pngdata")) + "\n")
	png, err := d.Screenshot(context.Background())
	if err != nil || string(png) != "pngdata" {
		t.Fatalf("got %q, %v", png, err)
	}
}

func TestParseWindows(t *testing.T) {
	out := "0x03000003  0 0    0    1920 1080 ent Desktop\n0x04200007  0 100  50   800  600  ent Welcome to Zed — project\nbroken\n"
	windows := ParseWindows(out)
	if len(windows) != 2 {
		t.Fatalf("got %d windows", len(windows))
	}
	if w := windows[1]; w.ID != "0x04200007" || w.X != 100 || w.Width != 800 || w.Title != "Welcome to Zed — project" {
		t.Fatalf("unexpected window %+v", w)
	}
}

func TestUnknownKeysAreReported(t *testing.T) {
	if err := unknownKeys(""); err != nil {
		t.Fatalf("clean run reported %v", err)
	}
	err := unknownKeys("(symbol) No such key name 'notakey'. Ignoring it.\n(symbol) No such key name 'notakey'. Ignoring it.\n(symbol) No such key name 'zz'. Ignoring it.\n")
	if err == nil || !strings.Contains(err.Error(), "notakey, zz") {
		t.Fatalf("got %v", err)
	}
}

func TestEveryToolHasATitle(t *testing.T) {
	for _, name := range []string{"desktop_screenshot", "desktop_click", "desktop_move", "desktop_drag", "desktop_scroll", "desktop_type", "desktop_key", "desktop_launch", "desktop_windows", "desktop_focus"} {
		if a := annotationsFor(name); a == nil || a.Title == "" {
			t.Errorf("%s has no title for the Claude apps to show", name)
		}
	}
}
