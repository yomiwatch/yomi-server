package apierr

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	w := httptest.NewRecorder()
	Write(w, 404, CodeNotFound, "not found")
	if w.Code != 404 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status %d, content-type %q", w.Code, w.Header().Get("Content-Type"))
	}
	var b map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || len(b) != 2 || b["error"] != "not found" || b["code"] != "not_found" {
		t.Fatalf("body = %s (%v)", w.Body, err)
	}
}

// codes returns all Code* constants from codes.go.
func codes(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "codes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range vs.Names {
			lit, ok := vs.Values[i].(*ast.BasicLit)
			if !ok {
				t.Fatalf("%s is not a string literal", name.Name)
			}
			v, _ := strconv.Unquote(lit.Value)
			out[name.Name] = v
		}
		return false
	})
	return out
}

var snake = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Every code is unique, snake_case and listed in the README's code table.
func TestCodesUniqueAndDocumented(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	all := codes(t)
	if len(all) < 10 {
		t.Fatalf("only %d codes parsed", len(all))
	}
	for name, v := range all {
		if !strings.HasPrefix(name, "Code") || !snake.MatchString(v) {
			t.Errorf("%s = %q: want a Code* name and a snake_case value", name, v)
		}
		if other, dup := seen[v]; dup {
			t.Errorf("%s and %s share %q", name, other, v)
		}
		seen[v] = name
		if !strings.Contains(string(readme), "| `"+v+"` |") {
			t.Errorf("%s (%q) is missing from the README error code table", name, v)
		}
	}
}
