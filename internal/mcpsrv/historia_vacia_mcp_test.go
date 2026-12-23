package mcpsrv

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// La historia vacía de una ruta dice cómo comprobar que la ruta es esa.
func TestListChangesDeRutaSinHistoria(t *testing.T) {
	ctx, s := apiSession(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":null}`)
	})
	got, err := s.listChanges(ctx, listChangesInput{Project: "a/b", Path: "nada.go"})
	if err != nil || !strings.Contains(got, "find_files") {
		t.Fatalf("historia vacía: %v %s", err, got)
	}
}
