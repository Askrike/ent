package worker

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"

	"github.com/Askrike/ent/internal/api"
)

func loadNetworkPolicy(p Paths, log *slog.Logger) api.NetworkPolicy {
	b, err := os.ReadFile(p.NetworkPolicy())
	if errors.Is(err, os.ErrNotExist) {
		return api.NetworkPolicy{}
	}
	var policy api.NetworkPolicy
	if err == nil {
		err = json.Unmarshal(b, &policy)
	}
	if err == nil {
		policy, err = policy.Normalized()
	}
	if err != nil {
		log.Warn("ignoring the saved network policy until the control plane sends it again", "err", err)
		return api.NetworkPolicy{}
	}
	return policy
}

func saveNetworkPolicy(p Paths, policy api.NetworkPolicy) error {
	b, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	tmp := p.NetworkPolicy() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.NetworkPolicy())
}

func (w *Worker) applyNetworkPolicy(policy api.NetworkPolicy) error {
	w.policy.Lock()
	defer w.policy.Unlock()
	if err := setBlockedPorts(policy.BlockedTCPPorts); err != nil {
		return err
	}
	if len(policy.BlockedTCPPorts) > 0 {
		w.log.Info("blocking outbound TCP ports from sandboxes", "ports", policy.BlockedTCPPorts)
	}
	return saveNetworkPolicy(w.paths, policy)
}
