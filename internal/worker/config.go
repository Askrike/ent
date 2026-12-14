package worker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const (
	DefaultDataDir      = "/var/lib/bat"
	CloudHypervisorVer  = "v55.0"
	FirmwareTag         = "ch-97eeb7b09"
	DefaultSubnet       = "10.77.0.0/16"
	BridgeName          = "bat0"
	ImageBaseSizeGB     = 20
	systemdUnitPath     = "/etc/systemd/system/bat-worker.service"
	defaultBinaryTarget = "/usr/local/bin/bat"
)

type Config struct {
	URL       string `json:"url"`
	NodeID    string `json:"nodeId"`
	NodeToken string `json:"nodeToken"`
	Name      string `json:"name"`
	Subnet    string `json:"subnet,omitempty"`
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
func (p Paths) Agent() string         { return filepath.Join(p.Root, "bin", "bat-agent") }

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
