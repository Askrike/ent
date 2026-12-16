package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Resolver func(ctx context.Context, sandbox string) (Desktop, error)

type pointInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	X       int    `json:"x" jsonschema:"x coordinate in screenshot pixels"`
	Y       int    `json:"y" jsonschema:"y coordinate in screenshot pixels"`
}

type sandboxInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
}

type clickInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	X       int    `json:"x" jsonschema:"x coordinate in screenshot pixels"`
	Y       int    `json:"y" jsonschema:"y coordinate in screenshot pixels"`
	Button  string `json:"button,omitempty" jsonschema:"left (default), middle or right"`
	Count   int    `json:"count,omitempty" jsonschema:"1 for a click (default), 2 for a double click, 3 for a triple click"`
}

type dragInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	FromX   int    `json:"fromX" jsonschema:"start x coordinate"`
	FromY   int    `json:"fromY" jsonschema:"start y coordinate"`
	ToX     int    `json:"toX" jsonschema:"end x coordinate"`
	ToY     int    `json:"toY" jsonschema:"end y coordinate"`
}

type scrollInput struct {
	Sandbox   string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	X         int    `json:"x" jsonschema:"x coordinate to scroll at"`
	Y         int    `json:"y" jsonschema:"y coordinate to scroll at"`
	Direction string `json:"direction" jsonschema:"up, down, left or right"`
	Amount    int    `json:"amount,omitempty" jsonschema:"wheel notches, default 3, max 50"`
}

type typeInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	Text    string `json:"text" jsonschema:"text to type into the focused window; newlines press Enter"`
}

type keyInput struct {
	Sandbox string   `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	Keys    []string `json:"keys" jsonschema:"key combos pressed in order, in xdotool syntax, e.g. Return, ctrl+s, alt+Tab, super+d, ctrl+shift+p"`
}

type launchInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	Command string `json:"command" jsonschema:"shell command that starts a GUI application, e.g. 'zed' or 'xfce4-terminal'; it keeps running in the background"`
}

type focusInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"sandbox name or id"`
	Window  string `json:"window" jsonschema:"window id (0x...) from desktop_windows, or part of its title"`
}

func Register(s *sdk.Server, resolve Resolver, remote bool) {
	add(s, remote, resolve, "desktop_screenshot", "Take a screenshot of the whole desktop (display :1). Coordinates for every other desktop_* tool are pixels in this image. Call it after each action to see the result.",
		func(ctx context.Context, d Desktop, _ sandboxInput) (*sdk.CallToolResult, error) {
			png, err := d.Screenshot(ctx)
			if err != nil {
				return nil, err
			}
			w, h, _ := d.Size(ctx)
			return &sdk.CallToolResult{Content: []sdk.Content{
				&sdk.TextContent{Text: fmt.Sprintf("screen %dx%d", w, h)},
				&sdk.ImageContent{Data: png, MIMEType: "image/png"},
			}}, nil
		})
	add(s, remote, resolve, "desktop_click", "Move the mouse and click (or double or triple click) at a point on the desktop.",
		func(ctx context.Context, d Desktop, in clickInput) (*sdk.CallToolResult, error) {
			return done(d.Click(ctx, in.X, in.Y, in.Button, in.Count), "clicked")
		})
	add(s, remote, resolve, "desktop_move", "Move the mouse pointer to a point, for example to open a hover menu.",
		func(ctx context.Context, d Desktop, in pointInput) (*sdk.CallToolResult, error) {
			return done(d.Move(ctx, in.X, in.Y), "moved")
		})
	add(s, remote, resolve, "desktop_drag", "Press the left button at one point, drag to another and release. Use it for selections, sliders, resizing and drag and drop.",
		func(ctx context.Context, d Desktop, in dragInput) (*sdk.CallToolResult, error) {
			return done(d.Drag(ctx, in.FromX, in.FromY, in.ToX, in.ToY), "dragged")
		})
	add(s, remote, resolve, "desktop_scroll", "Scroll the mouse wheel at a point.",
		func(ctx context.Context, d Desktop, in scrollInput) (*sdk.CallToolResult, error) {
			return done(d.Scroll(ctx, in.X, in.Y, in.Direction, in.Amount), "scrolled")
		})
	add(s, remote, resolve, "desktop_type", "Type text into the window that has keyboard focus. Click the field first.",
		func(ctx context.Context, d Desktop, in typeInput) (*sdk.CallToolResult, error) {
			return done(d.Type(ctx, in.Text), fmt.Sprintf("typed %d characters", len([]rune(in.Text))))
		})
	add(s, remote, resolve, "desktop_key", "Press keys or shortcuts in the focused window, in order.",
		func(ctx context.Context, d Desktop, in keyInput) (*sdk.CallToolResult, error) {
			return done(d.Key(ctx, in.Keys), "pressed "+fmt.Sprint(in.Keys))
		})
	add(s, remote, resolve, "desktop_launch", "Start a GUI application on the desktop. Returns immediately; take a screenshot to see when the window appears.",
		func(ctx context.Context, d Desktop, in launchInput) (*sdk.CallToolResult, error) {
			return done(d.Launch(ctx, in.Command), "launched "+in.Command)
		})
	add(s, remote, resolve, "desktop_windows", "List the open windows with id, position, size and title.",
		func(ctx context.Context, d Desktop, _ sandboxInput) (*sdk.CallToolResult, error) {
			windows, err := d.Windows(ctx)
			if err != nil {
				return nil, err
			}
			b, _ := json.MarshalIndent(windows, "", "  ")
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(b)}}}, nil
		})
	add(s, remote, resolve, "desktop_focus", "Raise a window and give it keyboard focus.",
		func(ctx context.Context, d Desktop, in focusInput) (*sdk.CallToolResult, error) {
			return done(d.Focus(ctx, in.Window), "focused "+in.Window)
		})
}

func done(err error, message string) (*sdk.CallToolResult, error) {
	if err != nil {
		return nil, err
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: message}}}, nil
}

func add[In any](s *sdk.Server, remote bool, resolve Resolver, name, description string, run func(context.Context, Desktop, In) (*sdk.CallToolResult, error)) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	if remote {
		schema.Required = append([]string{"sandbox"}, schema.Required...)
	} else {
		delete(schema.Properties, "sandbox")
		schema.Required = slices.DeleteFunc(schema.Required, func(r string) bool { return r == "sandbox" })
	}
	sdk.AddTool(s, &sdk.Tool{Name: name, Description: description, InputSchema: schema, Annotations: annotationsFor(name)},
		func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
			d, err := resolve(ctx, sandboxOf(in))
			if err != nil {
				return nil, nil, err
			}
			res, err := run(ctx, d, in)
			return res, nil, err
		})
}

func sandboxOf(in any) string {
	b, _ := json.Marshal(in)
	var v struct {
		Sandbox string `json:"sandbox"`
	}
	json.Unmarshal(b, &v)
	return v.Sandbox
}

var interactionTitles = map[string]string{
	"desktop_click":  "Click on the desktop",
	"desktop_move":   "Move the mouse on the desktop",
	"desktop_drag":   "Drag on the desktop",
	"desktop_scroll": "Scroll on the desktop",
	"desktop_type":   "Type on the desktop",
	"desktop_key":    "Press keys on the desktop",
	"desktop_launch": "Launch a desktop app",
	"desktop_focus":  "Focus a desktop window",
}

func annotationsFor(name string) *sdk.ToolAnnotations {
	switch name {
	case "desktop_screenshot":
		return &sdk.ToolAnnotations{Title: "Screenshot the desktop", ReadOnlyHint: true}
	case "desktop_windows":
		return &sdk.ToolAnnotations{Title: "List desktop windows", ReadOnlyHint: true}
	}
	if title, ok := interactionTitles[name]; ok {
		return &sdk.ToolAnnotations{Title: title}
	}
	return nil
}
