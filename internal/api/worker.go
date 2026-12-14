package api

import (
	"encoding/json"
	"time"
)

const (
	MsgHello         = "hello"
	MsgStats         = "stats"
	MsgSandbox       = "sandbox"
	MsgImage         = "image"
	MsgResult        = "result"
	MsgCreateSandbox = "sandbox.create"
	MsgStartSandbox  = "sandbox.start"
	MsgStopSandbox   = "sandbox.stop"
	MsgDeleteSandbox = "sandbox.delete"
	MsgBuildImage    = "image.build"
)

type WorkerMessage struct {
	ID      uint64          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

type RegisterRequest struct {
	Token string   `json:"token"`
	Name  string   `json:"name"`
	Group string   `json:"group,omitempty"`
	Info  NodeInfo `json:"info"`
}

type RegisterResponse struct {
	NodeID    string `json:"nodeId"`
	NodeToken string `json:"nodeToken"`
	Name      string `json:"name"`
}

type WorkerSandbox struct {
	ID    string       `json:"id"`
	State SandboxState `json:"state"`
	IP    string       `json:"ip,omitempty"`
	Error string       `json:"error,omitempty"`
}

type WorkerHello struct {
	Info      NodeInfo        `json:"info"`
	Stats     NodeStats       `json:"stats"`
	Image     ImageStatus     `json:"image"`
	Sandboxes []WorkerSandbox `json:"sandboxes"`
}

type SandboxSpec struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memoryMB"`
	DiskGB   int    `json:"diskGB"`
	From     string `json:"from,omitempty"`
	NoBoot   bool   `json:"noBoot,omitempty"`
}

type SandboxRef struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Force bool   `json:"force,omitempty"`
}

type StreamHeader struct {
	Sandbox string       `json:"sandbox,omitempty"`
	Export  string       `json:"export,omitempty"`
	Import  *SandboxSpec `json:"import,omitempty"`
}

const (
	HeaderSandbox = "X-Bat-Sandbox"
	MetadataPort  = 7777

	GitHubUserTokenRotationLead = 5 * time.Minute
)
