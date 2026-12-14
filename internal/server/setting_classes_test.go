package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/store"
)

var settingKeyArgument = map[string]int{
	"Setting":        1,
	"SetSetting":     1,
	"SettingJSON":    1,
	"SetSettingJSON": 1,
	"DeleteSetting":  1,
	"UserSettingKey": 1,
	"userSetting":    2,
	"setUserSetting": 2,
}

func TestEverySettingKeyIsClassifiedAsSecretOrPlain(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	paths, _ := filepath.Glob("*.go")
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	consts := map[string]string{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, name := range spec.Names {
				if i < len(spec.Values) {
					if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						consts[name.Name], _ = strconv.Unquote(lit.Value)
					}
				}
			}
			return true
		})
	}
	found := 0
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var name string
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			case *ast.Ident:
				name = fn.Name
			}
			arg, ok := settingKeyArgument[name]
			if !ok || arg >= len(call.Args) {
				return true
			}
			var key string
			switch a := call.Args[arg].(type) {
			case *ast.BasicLit:
				key, _ = strconv.Unquote(a.Value)
			case *ast.Ident:
				key = consts[a.Name]
			}
			if key == "" {
				return true
			}
			found++
			if store.SettingClassOf(key) == store.SettingUnclassified {
				t.Errorf("%s: setting %q is not classified: add it to settingClasses in internal/store/setting_classes.go as SettingSecret (encrypted at rest) or SettingPlain", fset.Position(call.Pos()), key)
			}
			return true
		})
	}
	if found < 10 {
		t.Fatalf("found only %d setting keys; the scan no longer matches how settings are read and written", found)
	}
}

func TestSecretSettingsCoverEveryCredentialTheServerStores(t *testing.T) {
	for _, key := range []string{"secret", "github", "password", vapidSetting, claudeAccountsSetting, legacyClaudeSetting, githubPATSetting, "github_user", loginsSetting} {
		if store.SettingClassOf(store.UserSettingKey("u1", key)) != store.SettingSecret {
			t.Errorf("%q must be stored encrypted", key)
		}
	}
}
