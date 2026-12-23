package mcpsrv

import (
	"strings"
	"testing"
)

// read_file con unchanged_since no repite un archivo que es el mismo.
func TestReadFileNoRepiteLoQueNoCambio(t *testing.T) {
	var seen string
	ctx, s := codeSession(200, `{"path":"a.go","tx":9,"kind":"file","size":5,"hash":"abc","encoding":"utf-8","content":"hola\n"}`, &seen)
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.go", Since: "@7"})
	if err != nil || !strings.Contains(got, "sin cambios desde @7") || strings.Contains(got, "hola") || !strings.Contains(got, "base=9") {
		t.Fatalf("%v %q", err, got)
	}
	if !strings.Contains(seen, "ref=7") {
		t.Errorf("no preguntó por @7: %q", seen)
	}
	got, err = s.readFile(ctx, readFileInput{Project: "a/b", Paths: []string{"a.go"}, Since: 7})
	if err != nil || !strings.Contains(got, "sin cambios desde @7") || strings.Contains(got, "hola") {
		t.Fatalf("varios: %v %q", err, got)
	}
	if _, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.go", Since: 7, Proposal: 2}); err == nil {
		t.Error("unchanged_since no va con proposal")
	}
}
