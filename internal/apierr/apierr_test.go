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

var (
	snake     = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	docStatus = regexp.MustCompile(`(?m)^\s*// (Code\w+) \((\d{3})\)`)
	readmeRow = regexp.MustCompile("(?m)^\\| `([a-z0-9_]+)` \\| (\\d{3}) \\|")
)

// statuses returns the HTTP status from each constant's "// CodeX (NNN)" comment.
func statuses(t *testing.T) map[string]string {
	t.Helper()
	src, err := os.ReadFile("codes.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range docStatus.FindAllStringSubmatch(string(src), -1) {
		out[m[1]] = m[2]
	}
	return out
}

// The docs/api.md error code table and codes.go agree in both directions: every
// constant is unique, snake_case, documented with a status and listed in
// docs/api.md with that status, and every row there is a constant.
func TestCodesMatchAPIDoc(t *testing.T) {
	readme, err := os.ReadFile("../../docs/api.md")
	if err != nil {
		t.Fatal(err)
	}
	all := codes(t)
	if len(all) < 10 {
		t.Fatalf("only %d codes parsed", len(all))
	}
	status := statuses(t)
	byValue := map[string]string{}
	for name, v := range all {
		if !strings.HasPrefix(name, "Code") || !snake.MatchString(v) {
			t.Errorf("%s = %q: want a Code* name and a snake_case value", name, v)
		}
		if other, dup := byValue[v]; dup {
			t.Errorf("%s and %s share %q", name, other, v)
		}
		byValue[v] = name
		if status[name] == "" {
			t.Errorf("%s has no \"// %s (NNN)\" comment", name, name)
		}
	}
	rows := readmeRow.FindAllStringSubmatch(string(readme), -1)
	listed := map[string]bool{}
	for _, r := range rows {
		code, st := r[1], r[2]
		listed[code] = true
		name, ok := byValue[code]
		if !ok {
			t.Errorf("docs/api.md lists %q, which is not a constant in codes.go", code)
			continue
		}
		if status[name] != st {
			t.Errorf("docs/api.md gives %q status %s, codes.go says %s", code, st, status[name])
		}
	}
	for v, name := range byValue {
		if !listed[v] {
			t.Errorf("%s (%q) is missing from the docs/api.md error code table", name, v)
		}
	}
}
