package brand

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

func TestAvatarMatchesTheDashboardsCopy(t *testing.T) {
	served, err := os.ReadFile("../../web/public" + AvatarPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(served, Avatar) {
		t.Fatal("internal/brand/avatar.png differs from web/public/icons/avatar.png")
	}
}

func TestAvatarFitsSlacksIconLimits(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(Avatar))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != cfg.Height || cfg.Width < 512 || cfg.Width > 2000 {
		t.Fatalf("avatar is %dx%d, Slack wants a square between 512 and 2000 pixels", cfg.Width, cfg.Height)
	}
}
