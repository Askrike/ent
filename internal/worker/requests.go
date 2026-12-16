package worker

import (
	"encoding/json"
	"fmt"

	"github.com/Askrike/ent/internal/api"
)

type buildImageRequest struct{}

type updateWorkerRequest struct{}

var requestDecoders = map[string]func(json.RawMessage) (any, error){
	api.MsgCreateSandbox: decodeSpec,
	api.MsgStartSandbox:  decodeRef,
	api.MsgStopSandbox:   decodeRef,
	api.MsgDeleteSandbox: decodeRef,
	api.MsgBuildImage:    func(json.RawMessage) (any, error) { return buildImageRequest{}, nil },
	api.MsgNetworkPolicy: decodeNetworkPolicy,
	api.MsgUpdateWorker:  func(json.RawMessage) (any, error) { return updateWorkerRequest{}, nil },
}

func decodeRequest(m api.WorkerMessage) (any, error) {
	decode, ok := requestDecoders[m.Type]
	if !ok {
		return nil, fmt.Errorf("unknown request %q", m.Type)
	}
	return decode(m.Payload)
}

func decodeSpec(payload json.RawMessage) (any, error) {
	var spec api.SandboxSpec
	if err := json.Unmarshal(payload, &spec); err != nil {
		return nil, err
	}
	return spec, checkSpec(spec)
}

func decodeNetworkPolicy(payload json.RawMessage) (any, error) {
	var policy api.NetworkPolicy
	if err := json.Unmarshal(payload, &policy); err != nil {
		return nil, err
	}
	return policy.Normalized()
}

func decodeRef(payload json.RawMessage) (any, error) {
	var ref api.SandboxRef
	if err := json.Unmarshal(payload, &ref); err != nil {
		return nil, err
	}
	if err := checkSandboxID(ref.ID); err != nil {
		return nil, err
	}
	if ref.Name != "" {
		if err := checkSandboxName(ref.Name); err != nil {
			ref.Name = ""
		}
	}
	return ref, nil
}

func checkSpec(spec api.SandboxSpec) error {
	if err := checkSandboxID(spec.ID); err != nil {
		return err
	}
	if spec.From != "" {
		if err := checkSandboxID(spec.From); err != nil {
			return fmt.Errorf("source: %w", err)
		}
	}
	return nil
}

func checkStreamHeader(hdr api.StreamHeader) error {
	if hdr.Export != "" {
		return checkSandboxID(hdr.Export)
	}
	if hdr.Import != nil {
		return checkSpec(*hdr.Import)
	}
	return checkSandboxID(hdr.Sandbox)
}
