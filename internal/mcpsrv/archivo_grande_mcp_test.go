package mcpsrv

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// De un archivo de más de 2 MiB, read_file pide el tramo por líneas y dice por dónde seguir.
func TestReadFileGrandePorTramos(t *testing.T) {
	var asked string
	ctx, s := apiSession(func(w http.ResponseWriter, r *http.Request) {
		if asked = r.URL.Query().Get("lines"); asked == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"too_large","message":"El archivo pasa de 2 MiB."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"path":"log.txt","tx":7,"kind":"file","size":3000000,"encoding":"utf-8","content":"once\ndoce\n","from_line":11,"to_line":12,"total_lines":900}`)
	})
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "log.txt", Offset: 11, Limit: 2})
	if err != nil || asked != "11-12" || !strings.Contains(got, "doce") || !strings.Contains(got, "Líneas 11 a 12 de 900.") || !strings.Contains(got, "offset=13") {
		t.Fatalf("tramo de un grande (lines=%q): %v %s", asked, err, got)
	}
}
