package api

import "time"

const (
	SecretRequestAsking   = "asking"
	SecretRequestSaved    = "saved"
	SecretRequestDeclined = "declined"
	SecretRequestEnded    = "ended"

	EventSecretRequest = "secret_request"
)

type SecretRequest struct {
	ID          string    `json:"id"`
	SandboxID   string    `json:"sandboxId"`
	SandboxName string    `json:"sandboxName"`
	ClaudeID    string    `json:"claudeId,omitempty"`
	ToolUseID   string    `json:"toolUseId,omitempty"`
	Name        string    `json:"name"`
	Reason      string    `json:"reason,omitempty"`
	State       string    `json:"state"`
	SavedName   string    `json:"savedName,omitempty"`
	Shadowed    bool      `json:"shadowed,omitempty"`
	Detail      string    `json:"detail,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (r SecretRequest) Settled() bool {
	return r.State != SecretRequestAsking
}

type SecretRequestCreate struct {
	Name      string `json:"name"`
	Reason    string `json:"reason,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
	ClaudeID  string `json:"claudeId,omitempty"`
}

type SecretAnswer struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
