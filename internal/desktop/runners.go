package desktop

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/version"
)

const commandTimeout = 60

func RemoteRunner(c *client.Client, sandbox string) Runner {
	return func(ctx context.Context, command string) (string, error) {
		res, err := c.Exec(ctx, sandbox, api.ExecRequest{Command: command, Timeout: commandTimeout})
		if err != nil {
			return "", err
		}
		if res.ExitCode != 0 {
			return "", fmt.Errorf("%s", strings.TrimSpace(res.Stderr+res.Stdout))
		}
		return res.Stdout, nil
	}
}

func LocalRunner(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s", strings.TrimSpace(stderr.String()+" "+err.Error()))
	}
	return string(out), nil
}

const localInstructions = `You can see and control this machine's desktop (display :1, 1920x1080) like a person with a mouse and keyboard, in any GUI application, not only a browser. Take a screenshot, act on what you see, then take another screenshot to confirm. Coordinates are pixels in the screenshot. For websites, prefer the browser tools; use these for native apps such as editors, terminals and file managers.`

func ServeLocal(ctx context.Context) error {
	s := sdk.NewServer(&sdk.Implementation{Name: "desktop", Title: "ent desktop", Version: version.Version, Icons: brand.MCPIcons()}, &sdk.ServerOptions{Instructions: localInstructions})
	Register(s, func(context.Context, string) (Desktop, error) {
		return Desktop{Run: LocalRunner}, nil
	}, false)
	return s.Run(ctx, &sdk.StdioTransport{})
}
