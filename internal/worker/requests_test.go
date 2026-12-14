package worker

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

var requestsWithoutSandbox = map[string]bool{
	api.MsgBuildImage: true,
}

var hostileIDs = []string{"", "..", "../../../..", "../../../../etc/cron.d", "/etc", "sb1/../..", "sb 1", "SB1", "sb1\n"}

func TestEveryRequestRejectsHostileSandboxIDs(t *testing.T) {
	for msgType, decode := range requestDecoders {
		if requestsWithoutSandbox[msgType] {
			continue
		}
		for _, id := range hostileIDs {
			for _, field := range []string{"id", "from"} {
				payload := map[string]string{"id": "sbvalid1", field: id}
				raw, _ := json.Marshal(payload)
				if field == "from" && id == "" {
					continue
				}
				if field == "from" && msgType != api.MsgCreateSandbox {
					continue
				}
				if _, err := decode(raw); err == nil {
					t.Errorf("%s accepted %s=%q", msgType, field, id)
				}
			}
		}
		raw, _ := json.Marshal(map[string]string{"id": "sbvalid1"})
		if _, err := decode(raw); err != nil {
			t.Errorf("%s refused a valid id: %v", msgType, err)
		}
	}
}

func TestStreamHeadersRejectHostileSandboxIDs(t *testing.T) {
	for _, id := range hostileIDs {
		for _, hdr := range []api.StreamHeader{
			{Sandbox: id},
			{Export: id},
			{Import: &api.SandboxSpec{ID: id}},
			{Import: &api.SandboxSpec{ID: "sbvalid1", From: id + "x/.."}},
		} {
			if hdr.Export == "" && hdr.Import == nil && hdr.Sandbox == "" && id == "" {
				if checkStreamHeader(hdr) == nil {
					t.Error("empty stream header accepted")
				}
				continue
			}
			if checkStreamHeader(hdr) == nil {
				t.Errorf("stream header %+v accepted", hdr)
			}
		}
	}
}

func TestWorkerDecodesEveryRequestTheServerSends(t *testing.T) {
	sent := map[string]bool{}
	files, _ := filepath.Glob("../server/*.go")
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fun, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (fun.Sel.Name != "Request" && fun.Sel.Name != "workerCall") {
				return true
			}
			for _, arg := range call.Args {
				if sel, ok := arg.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "Msg") {
					sent[sel.Sel.Name] = true
				}
			}
			return true
		})
	}
	if len(sent) == 0 {
		t.Fatal("found no worker requests in internal/server; update this test to match how the server sends them")
	}
	names := map[string]string{
		"MsgCreateSandbox": api.MsgCreateSandbox,
		"MsgStartSandbox":  api.MsgStartSandbox,
		"MsgStopSandbox":   api.MsgStopSandbox,
		"MsgDeleteSandbox": api.MsgDeleteSandbox,
		"MsgBuildImage":    api.MsgBuildImage,
	}
	for name := range sent {
		value, known := names[name]
		if !known {
			t.Errorf("the server sends api.%s, which this test does not know: add it to requestDecoders with validation, and to this map", name)
			continue
		}
		if _, ok := requestDecoders[value]; !ok {
			t.Errorf("the server sends api.%s but the worker has no decoder for it", name)
		}
	}
}
