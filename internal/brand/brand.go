package brand

import (
	_ "embed"
	"encoding/base64"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed avatar.png
var Avatar []byte

//go:embed icon-96.png
var smallIcon []byte

const (
	AvatarPath = "/icons/avatar.png"
	Background = "#1f3d2b"
)

var IconDataURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(smallIcon)

func MCPIcons() []mcp.Icon {
	return []mcp.Icon{{Source: IconDataURI, MIMEType: "image/png", Sizes: []string{"96x96"}}}
}
