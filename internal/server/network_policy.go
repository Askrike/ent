package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func parseNetworkPolicy(blockPorts string) (api.NetworkPolicy, error) {
	var policy api.NetworkPolicy
	for _, field := range strings.FieldsFunc(blockPorts, func(r rune) bool { return r == ',' || r == ' ' }) {
		port, err := strconv.Atoi(field)
		if err != nil {
			return api.NetworkPolicy{}, fmt.Errorf("%q is not a port number", field)
		}
		policy.BlockedTCPPorts = append(policy.BlockedTCPPorts, port)
	}
	return policy.Normalized()
}

func (s *Server) sendNetworkPolicy(nodeID string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := s.hub.Request(ctx, nodeID, api.MsgNetworkPolicy, s.networkPolicy); err != nil && len(s.networkPolicy.BlockedTCPPorts) > 0 {
		s.log.Error("worker did not apply the sandbox network policy; its sandboxes can reach blocked ports", "node", nodeID, "err", err)
	}
}
