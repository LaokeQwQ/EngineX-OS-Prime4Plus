package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

func TestAllSuiteLazyRegexpsCompile(t *testing.T) {
	n, errs := lazyre.CheckAll()
	if n < 100 {
		t.Errorf("checked only %d registered patterns", n)
	}
	for _, err := range errs {
		t.Error(err)
	}
	t.Logf("checked %d registered patterns", n)
}

// Even the small applets link the suite's services. Keep regex compilation off
// their startup path, including in files only built on another architecture.
func TestNoPackageLevelMustCompileInSuite(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}} {{.Dir}}", "-deps", "./cmd/enginex-suite")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		name, dir, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(name, "github.com/Cd1s/EngineX-OS/") {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			name := file.Name()
			if file.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			n++
			path := filepath.Join(dir, name)
			rel, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			checkEagerRegexps(t, path, rel)
		}
	}
	if n == 0 {
		t.Fatal("no suite source files inspected")
	}
}

func checkEagerRegexps(t *testing.T, path, rel string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	alias := ""
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == "regexp" {
			alias = "regexp"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			break
		}
	}
	if alias == "" || alias == "_" {
		return
	}
	inspect := func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		match := false
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			id, ok := fun.X.(*ast.Ident)
			match = ok && id.Name == alias && id.Obj == nil && fun.Sel.Name == "MustCompile"
		case *ast.Ident:
			match = alias == "." && fun.Obj == nil && fun.Name == "MustCompile"
		}
		if match {
			pos := fset.Position(call.Pos())
			t.Errorf("%s:%d: eager regexp.MustCompile; use lazyre.New", rel, pos.Line)
		}
		return true
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.VAR {
				for _, spec := range d.Specs {
					for _, value := range spec.(*ast.ValueSpec).Values {
						ast.Inspect(value, inspect)
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name == "init" && d.Body != nil {
				ast.Inspect(d.Body, inspect)
			}
		}
	}
}
