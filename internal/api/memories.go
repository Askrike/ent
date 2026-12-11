package api

import "time"

type MemoryScope string

const (
	MemoryPolicy  MemoryScope = "policy"
	MemoryUser    MemoryScope = "user"
	MemoryProject MemoryScope = "project"
	MemoryLocal   MemoryScope = "local"
	MemoryParent  MemoryScope = "parent"
	MemoryAuto    MemoryScope = "auto"
)

type ClaudeMemory struct {
	Path        string      `json:"path"`
	Scope       MemoryScope `json:"scope"`
	Name        string      `json:"name,omitempty"`
	Description string      `json:"description,omitempty"`
	Type        string      `json:"type,omitempty"`
	Content     string      `json:"content"`
	Size        int64       `json:"size"`
	Truncated   bool        `json:"truncated,omitempty"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

type ClaudeMemoryProject struct {
	Key      string         `json:"key"`
	Dir      string         `json:"dir,omitempty"`
	ActiveAt time.Time      `json:"activeAt,omitzero"`
	Memories []ClaudeMemory `json:"memories"`
}

type ClaudeMemories struct {
	Global   []ClaudeMemory        `json:"global"`
	Projects []ClaudeMemoryProject `json:"projects"`
}
