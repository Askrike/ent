package worker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const (
	DefaultDataDir      = "/var/lib/ent"
	CloudHypervisorVer  = "v55.0"
	FirmwareTag         = "ch-97eeb7b09"
	DefaultSubnet       = "10.77.0.0/16"
	BridgeName          = "ent0"
	ImageBaseSizeGB     = 20
	systemdUnitPath     = "/etc/systemd/system/ent-worker.service"
	defaultBinaryTarget = "/usr/local/bin/ent"
)

var cloudHypervisorSHA256 = map[string]map[string]string{
	"v55.0": {
		"amd64": "ce7133bf535ed5a4e2a63ea1f26025445a5b1241f73ddfb81ff2fbcb2e803a59",
		"arm64": "446de7552dacc83bc86d1137e7ffa7c2d204cdda4850eac4f2d2666d63c0f697",
	},
}

var firmwareSHA256 = map[string]map[string]string{
	"ch-97eeb7b09": {
		"amd64": "dc2fc8f0e43b96712d9fccc52a3a590769606412b3e1bc911d217addd3bef624",
		"arm64": "13cf4eddc44f3fac4e223b54bcf958de99539297fee8b61cca2605ab5b5009fb",
	},
}

type Config struct {
	URL          string `json:"url"`
	NodeID       string `json:"nodeId"`
	NodeToken    string `json:"nodeToken"`
	Name         string `json:"name"`
	Subnet       string `json:"subnet,omitempty"`
	InsecureHTTP bool   `json:"insecureHTTP,omitempty"`
}

type Paths struct {
	Root string
}

func (p Paths) Config() string        { return filepath.Join(p.Root, "worker.json") }
func (p Paths) Bin() string           { return filepath.Join(p.Root, "bin") }
func (p Paths) Hypervisor() string    { return filepath.Join(p.Root, "bin", "cloud-hypervisor") }
func (p Paths) Firmware() string      { return filepath.Join(p.Root, "firmware", "CLOUDHV.fd") }
func (p Paths) Images() string        { return filepath.Join(p.Root, "images") }
func (p Paths) BaseImage() string     { return filepath.Join(p.Root, "images", "base.raw") }
func (p Paths) BaseImageMeta() string { return filepath.Join(p.Root, "images", "base.json") }
func (p Paths) VMs() string           { return filepath.Join(p.Root, "vms") }
func (p Paths) VM(id string) string   { return filepath.Join(p.Root, "vms", id) }
func (p Paths) Agent() string         { return filepath.Join(p.Root, "bin", "ent-agent") }
func (p Paths) NetworkPolicy() string { return filepath.Join(p.Root, "network-policy.json") }

func LoadConfig(p Paths) (Config, error) {
	var cfg Config
	b, err := os.ReadFile(p.Config())
	if errors.Is(err, os.ErrNotExist) {
		return cfg, errors.New("this server is not registered yet: run 'ent worker join --url <url> --token <token>'")
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Subnet == "" {
		cfg.Subnet = DefaultSubnet
	}
	return cfg, nil
}

func SaveConfig(p Paths, cfg Config) error {
	if err := os.MkdirAll(p.Root, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(p.Config(), b, 0o600)
}
