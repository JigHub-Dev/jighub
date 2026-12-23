package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestArchivoVerVariosYConTramo(t *testing.T) {
	var refs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		refs = append(refs, r.URL.Query().Get("ref"))
		if r.URL.Query().Get("path") == "no.go" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe eso en el tronco."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"tx":7,"kind":"file","encoding":"utf-8","content":"uno\ndos\ntres\ncuatro\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "archivo", "ver", "o/p", "a.txt:2-3", "no.go", "b.txt:4", "--numeros")
	if code != salidaNoExiste || !strings.Contains(out, "== a.txt  líneas 2-3 de 4\n2\tdos\n3\ttres\n== b.txt  líneas 4-4 de 4\n4\tcuatro\n") {
		t.Fatalf("varios: %d %q %s", code, out, errs)
	}
	if !strings.Contains(errs, "buscar-archivos o/p no.go") || !slices.Equal(refs, []string{"", "7", "7"}) {
		t.Errorf("pista y mismo @N: %q %v", errs, refs)
	}

	code, out, errs = correr(dir, "archivo", "ver", "o/p", "a.txt:2-9", "--json")
	var x struct {
		Content string `json:"content"`
		Desde   int    `json:"from_line"`
		Hasta   int    `json:"to_line"`
		Total   int    `json:"total_lines"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &x) != nil || x.Content != "dos\ntres\ncuatro\n" || x.Desde != 2 || x.Hasta != 4 || x.Total != 4 {
		t.Errorf("json: %d %q %s", code, out, errs)
	}
	if code, _, _ := correr(dir, "archivo", "ver", "o/p", "a.txt:9"); code != salidaNoExiste {
		t.Errorf("línea que no hay: %d", code)
	}
	if code, _, _ := correr(dir, "archivo", "ver", "o/p", "a.txt", "b.txt", "--lineas", "1"); code != salidaUso {
		t.Errorf("--lineas con varios: %d", code)
	}
}

func TestAutoriaBreveYDeUnTramo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"lines":30,"authors":[{"agent":"a","lines":20},{"agent":"b","lines":10}],"ranges":[`+
			`{"from":1,"to":10,"tx":3,"agent":"a","motive":"Portada"},{"from":11,"to":20,"tx":5,"agent":"b","motive":"Tope"},`+
			`{"from":21,"to":30,"tx":3,"agent":"a","motive":"Portada"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "autoria", "o/p", "a.go", "--breve")
	if code != 0 || out != "1-10  @3\n11-20  @5\n21-30  @3\nCambios:\n@3  a  Portada\n@5  b  Tope\n" {
		t.Errorf("breve: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "autoria", "o/p", "a.go", "--lineas", "15-25", "--json")
	if code != 0 || strings.Contains(out, `"authors"`) || !strings.Contains(out, `"from": 15`) || !strings.Contains(out, `"to": 25`) || strings.Contains(out, `"to": 10`) {
		t.Errorf("tramo: %d %q %s", code, out, errs)
	}
	if code, _, _ := correr(dir, "autoria", "o/p", "a.go", "--lineas", "31"); code != salidaNoExiste {
		t.Errorf("fuera del archivo: %d", code)
	}
}

func TestBuscarConContextoYTope(t *testing.T) {
	var q string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q = r.URL.Query().Get("q")
		_, _ = io.WriteString(w, `{"matches":3,"next":"o/q","projects":[{"org":"o","project":"p","tx":2,"trunk":"principal","files":[{"path":"a.go","matches":3,"lines":[`+
			`{"line":1,"text":"antes"},{"line":2,"text":"x uno","match":true},{"line":3,"text":"\tdespués"},{"line":4,"text":"lejos"},`+
			`{"line":8,"text":"x dos","match":true},{"line":20,"text":"x tres","match":true}]}]}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "buscar", "x", "--proyecto", "o/p", "--ruta", "src", "--contexto", "1", "--limite", "2")
	want := "  a.go-1- antes\n  a.go:2: x uno\n  a.go-3- \tdespués\n  --\n  a.go:8: x dos\n"
	if code != 0 || !strings.Contains(out, want) || strings.Contains(out, "lejos") || strings.Contains(out, "x tres") {
		t.Fatalf("contexto y tope: %d %q %s", code, out, errs)
	}
	if q != "x proyecto:o/p ruta:src" || !strings.Contains(out, "Cortado por --limite") || strings.Contains(out, "--despues") {
		t.Errorf("filtros y corte: %q %q", q, out)
	}
	code, out, _ = correr(dir, "buscar", "x", "--contexto", "0", "--json")
	if code != 0 || strings.Contains(out, "antes") || !strings.Contains(out, "x tres") || !strings.Contains(out, `"next": "o/q"`) {
		t.Errorf("json sin contexto: %d %q", code, out)
	}
	if code, _, _ := correr(dir, "buscar", "x", "--contexto", "5"); code != salidaUso {
		t.Errorf("contexto de más: %d", code)
	}
}

func TestPorHacerDeOtroTronco(t *testing.T) {
	var trunk string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		trunk = r.URL.Query().Get("trunk")
		_, _ = io.WriteString(w, `{"tx":3,"total":0,"page":1,"pages":1,"items":[]}`)
	}))
	defer srv.Close()

	code, out, errs := correr(conSesion(t, srv.URL), "por-hacer", "o/p", "--tronco", "v1")
	if code != 0 || trunk != "v1" || !strings.Contains(out, "en v1@3") {
		t.Errorf("%d %q %q %s", code, trunk, out, errs)
	}
}
