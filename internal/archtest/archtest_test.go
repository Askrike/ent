package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var hostPackages = []string{
	"internal/server",
	"internal/worker",
	"internal/store",
	"internal/tunnel",
	"internal/metadata",
	"internal/selfupdate",
	"internal/api",
	"extend",
	"entmain",
}

type sourceFile struct {
	rel  string
	pkg  string
	fset *token.FileSet
	ast  *ast.File
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func hostSources(t *testing.T) []sourceFile {
	t.Helper()
	root := repoRoot(t)
	var files []sourceFile
	for _, pkg := range hostPackages {
		paths, err := filepath.Glob(filepath.Join(root, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == 0 {
			t.Fatalf("no Go files in %s: update hostPackages", pkg)
		}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			rel, _ := filepath.Rel(root, path)
			files = append(files, sourceFile{rel: filepath.ToSlash(rel), pkg: pkg, fset: fset, ast: f})
		}
	}
	return files
}

func (f sourceFile) pos(n ast.Node) string {
	p := f.fset.Position(n.Pos())
	return fmt.Sprintf("%s:%d", f.rel, p.Line)
}

func (f sourceFile) enclosingFunc(n ast.Node) string {
	for _, decl := range f.ast.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Pos() <= n.Pos() && n.End() <= fn.End() {
			return fn.Name.Name
		}
	}
	return ""
}

func selectorName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.SelectorExpr:
		if x, ok := v.X.(*ast.Ident); ok {
			return x.Name + "." + v.Sel.Name
		}
		return "." + v.Sel.Name
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		return selectorName(v.X)
	}
	return ""
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func keyed(lit *ast.CompositeLit) map[string]ast.Expr {
	fields := map[string]ast.Expr{}
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if k, ok := kv.Key.(*ast.Ident); ok {
				fields[k.Name] = kv.Value
			}
		}
	}
	return fields
}

func report(t *testing.T, problems []string, advice string) {
	t.Helper()
	if len(problems) == 0 {
		return
	}
	sort.Strings(problems)
	t.Errorf("%s\n  %s", advice, strings.Join(problems, "\n  "))
}

var insecureSkipVerifyAllowed = map[string]string{
	"internal/server/hub.go:handleWorkerConnect": "workers connect from anywhere with a node token, so there is no browser Origin to check",
	"internal/server/streams.go:handleConnect":   "authenticate() already rejected cookie requests whose Origin is not the dashboard",
}

func TestNoTLSOrOriginChecksTurnedOff(t *testing.T) {
	var problems []string
	used := map[string]bool{}
	for _, f := range hostSources(t) {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			if k, ok := kv.Key.(*ast.Ident); !ok || k.Name != "InsecureSkipVerify" {
				return true
			}
			where := f.rel + ":" + f.enclosingFunc(n)
			if _, ok := insecureSkipVerifyAllowed[where]; ok {
				used[where] = true
				return true
			}
			problems = append(problems, f.pos(n)+" in "+f.enclosingFunc(n))
			return true
		})
	}
	report(t, problems, "InsecureSkipVerify turns off certificate or Origin checks. Remove it, or if it is truly safe add the function to insecureSkipVerifyAllowed with the reason:")
	for where := range insecureSkipVerifyAllowed {
		if !used[where] {
			t.Errorf("insecureSkipVerifyAllowed lists %s, which no longer uses InsecureSkipVerify: remove the entry", where)
		}
	}
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "/bin/sh": true, "/bin/bash": true, "/usr/bin/sh": true, "/usr/bin/bash": true, "/usr/bin/env": true}

func TestHostCodeNeverRunsAShell(t *testing.T) {
	var problems []string
	for _, f := range hostSources(t) {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := selectorName(call.Fun)
			for i, arg := range call.Args {
				prog, ok := stringLit(arg)
				if !ok || !shells[prog] {
					continue
				}
				if name == "exec.Command" || name == "exec.CommandContext" {
					problems = append(problems, f.pos(n)+": runs "+prog)
					break
				}
				if i+1 < len(call.Args) {
					if flag, ok := stringLit(call.Args[i+1]); ok && strings.HasPrefix(flag, "-") && strings.Contains(flag, "c") {
						problems = append(problems, f.pos(n)+": runs "+prog+" "+flag)
						break
					}
				}
			}
			return true
		})
	}
	report(t, problems, "Control plane and worker code runs as root or holds everyone's credentials, so it must call programs directly with argument lists, never through a shell. Commands for a sandbox go through its agent:")
}

var queryCredentialAllowed = map[string]string{
	"internal/server/routines.go:runForCaller:token": "webhook callers poll their run with the trigger secret that is already in their webhook URL",
}

func TestCredentialsNeverComeFromQueryStrings(t *testing.T) {
	var problems []string
	used := map[string]bool{}
	for _, f := range hostSources(t) {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Get" && sel.Sel.Name != "FormValue") {
				return true
			}
			if sel.Sel.Name == "Get" {
				inner, ok := sel.X.(*ast.CallExpr)
				if !ok {
					return true
				}
				if s, ok := inner.Fun.(*ast.SelectorExpr); !ok || s.Sel.Name != "Query" {
					return true
				}
			}
			key, ok := stringLit(call.Args[0])
			if !ok {
				return true
			}
			lower := strings.ToLower(key)
			if !strings.Contains(lower, "token") && !strings.Contains(lower, "secret") && !strings.Contains(lower, "password") && !strings.Contains(lower, "key") {
				return true
			}
			where := f.rel + ":" + f.enclosingFunc(n) + ":" + key
			if _, ok := queryCredentialAllowed[where]; ok {
				used[where] = true
				return true
			}
			problems = append(problems, f.pos(n)+": reads "+strconv.Quote(key)+" from the query string")
			return true
		})
	}
	report(t, problems, "Credentials in URLs end up in proxy, CDN and browser history logs. Read them from a header or the request body instead:")
	for where := range queryCredentialAllowed {
		if !used[where] {
			t.Errorf("queryCredentialAllowed lists %s, which is gone: remove the entry", where)
		}
	}
}

func TestEveryHTTPServerHasTimeouts(t *testing.T) {
	var problems []string
	for _, f := range hostSources(t) {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || selectorName(lit.Type) != "http.Server" {
				return true
			}
			fields := keyed(lit)
			for _, want := range []string{"ReadHeaderTimeout", "IdleTimeout"} {
				if _, ok := fields[want]; !ok {
					problems = append(problems, f.pos(n)+": no "+want)
				}
			}
			return true
		})
	}
	report(t, problems, "An http.Server without ReadHeaderTimeout and IdleTimeout lets anyone hold connections open forever:")
}

func TestCookiesAreHTTPOnlyAndSecure(t *testing.T) {
	var problems []string
	for _, f := range hostSources(t) {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || selectorName(lit.Type) != "http.Cookie" {
				return true
			}
			fields := keyed(lit)
			if v, ok := fields["Value"]; ok {
				if s, ok := stringLit(v); ok && s == "" {
					return true
				}
			} else {
				return true
			}
			if m, ok := fields["MaxAge"]; ok {
				if u, ok := m.(*ast.UnaryExpr); ok && u.Op == token.SUB {
					return true
				}
			}
			if v, ok := fields["HttpOnly"]; !ok || selectorName(v) != "true" {
				problems = append(problems, f.pos(n)+": not HttpOnly")
			}
			if _, ok := fields["Secure"]; !ok {
				problems = append(problems, f.pos(n)+": Secure is not set")
			}
			return true
		})
	}
	report(t, problems, "Cookies that carry a value must be HttpOnly and set Secure (from the server's scheme):")
}

func TestHostCodeUsesCryptoRandom(t *testing.T) {
	var problems []string
	for _, f := range hostSources(t) {
		for _, imp := range f.ast.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "math/rand" || path == "math/rand/v2" {
				problems = append(problems, f.pos(imp)+": imports "+path)
			}
		}
	}
	report(t, problems, "Tokens, IDs and secrets in the control plane and worker must come from crypto/rand:")
}
