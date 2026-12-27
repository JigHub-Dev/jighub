package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLeerCodigoDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese proyecto o no tienes acceso."}}`)
		case strings.HasSuffix(r.URL.Path, "/tree") && r.URL.Query().Get("limit") != "":
			_, _ = io.WriteString(w, `{"tx":9,"total":900,"next":"b.go","entries":[{"name":"b.go","kind":"file","size":12,"last_tx":7}]}`)
		case strings.HasSuffix(r.URL.Path, "/tree"):
			_, _ = io.WriteString(w, `{"tx":9,"entries":[{"name":"src","kind":"dir","files":3,"last_tx":8},{"name":"a.go","kind":"file","size":12,"last_tx":7}]}`)
		case strings.HasSuffix(r.URL.Path, "/deleted-files"):
			_, _ = io.WriteString(w, `{"data":[{"path":"viejo.go","tx":8,"last_ref":7,"agent":"robot","motive":"Sobraba","moved_to":"nuevo.go"}],"next_cursor":null}`)
		case strings.HasSuffix(r.URL.Path, "/changes"):
			_, _ = io.WriteString(w, `{"data":[{"tx":9,"agent":"robot","motive":"Portada","paths":[{"path":"src/a.go","op":"modify"}],"paths_total":3}],"next_cursor":null}`)
		case strings.HasSuffix(r.URL.Path, "/most-changed"):
			_, _ = io.WriteString(w, `{"tx":9,"days":7,"files":[{"path":"src/a.go","changes":5,"agents":2,"reverts":1,"last_tx":9}]}`)
		case strings.HasSuffix(r.URL.Path, "/size"):
			_, _ = io.WriteString(w, `{"tx":9,"files":4,"bytes":900,"entries":[{"path":"src","kind":"dir","files":3,"bytes":800}],"largest":[{"path":"src/gordo.bin","bytes":700}]}`)
		case strings.HasSuffix(r.URL.Path, "/files"):
			_, _ = io.WriteString(w, `{"tx":9,"total":3,"files":[{"path":"cmd/main.go"}]}`)
		case r.URL.Query().Get("format") == "raw":
			_, _ = w.Write([]byte{0, 1, 2})
		case strings.HasSuffix(r.URL.Path, "/file"):
			_, _ = io.WriteString(w, "{\"tx\":9,\"kind\":\"file\",\"encoding\":\"utf-8\",\"content\":\"uno\\n\\u001b[2Jdos\\n\"}")
		case strings.HasSuffix(r.URL.Path, "/blame") && r.URL.Query().Get("path") == "de-git.go":
			_, _ = io.WriteString(w, `{"ranges":[{"from":1,"to":2,"tx":3,"agent":"quien-subio","git_author":"Ana Pérez","motive":"Portada"}]}`)
		case strings.HasSuffix(r.URL.Path, "/blame"):
			_, _ = io.WriteString(w, `{"ranges":[{"from":1,"to":4,"tx":7,"agent":"robot","human":"ana","motive":"Portada"}]}`)
		default:
			_, _ = io.WriteString(w, `{"added":2,"removed":1,"files":[{"path":"b.go","old_path":"a.go","op":"rename","added":2,"removed":1}]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args   []string
		pide   string
		quiero string
	}{
		{[]string{"archivos", "o/p", "--ruta", "src/", "--cambio", "@9"}, "GET /api/v1/projects/o/p/tree?path=src&ref=9", "src/  3 archivos  @8"},
		{[]string{"borrados", "o/p", "--ruta", "src/"}, "GET /api/v1/projects/o/p/deleted-files?path=src", "viejo.go  borrado en @8  movido a nuevo.go  estaba en @7  robot  Sobraba"},
		{[]string{"peso", "o/p", "--limite", "1"}, "GET /api/v1/projects/o/p/size?limit=1", "src/  800 B  3 archivos\nArchivos más grandes:\nsrc/gordo.bin  700 B"},
		{[]string{"cambios", "o/p", "--ruta", "src", "--archivos"}, "GET /api/v1/projects/o/p/changes?path=src&paths=true", "modify  src/a.go\n  y 2 archivo(s) más"},
		{[]string{"mas-cambiados", "o/p", "--dias", "7"}, "GET /api/v1/projects/o/p/most-changed?days=7", "src/a.go  5 cambios  2 agentes  1 reversiones"},
		{[]string{"archivos", "o/p", "--motivos"}, "GET /api/v1/projects/o/p/tree?changes=true", "a.go  12 B  @7"},
		{[]string{"archivos", "o/p", "--limite", "1", "--despues", "a.go"}, "GET /api/v1/projects/o/p/tree?after=a.go&limit=1", `Son 900 en total. Sigue con --despues "b.go" --cambio @9.`},
		{[]string{"buscar-archivos", "o/p", "main", "--cambio", "@9", "--limite", "1"}, "GET /api/v1/projects/o/p/files?limit=1&q=main&ref=9", "cmd/main.go\nCumplen 3"},
		{[]string{"archivo", "ver", "o/p", "a.go"}, "GET /api/v1/projects/o/p/file?path=a.go", "uno\n"},
		{[]string{"autoria", "o/p", "a.go", "--sin-formato"}, "GET /api/v1/projects/o/p/blame?path=a.go&skip_formatting=true", "1-4  @7  robot  ana  Portada"},
		{[]string{"autoria", "o/p", "de-git.go"}, "GET /api/v1/projects/o/p/blame?path=de-git.go", "1-2  @3  autor en git: Ana Pérez  Portada"},
		{[]string{"comparar", "o/p", "@3", "@9"}, "GET /api/v1/projects/o/p/compare?from=3&stat=true&to=9", "b.go (antes a.go)"},
		{[]string{"comparar", "o/p", "v1@12", "v2@3"}, "GET /api/v1/projects/o/p/compare?from=12&from_trunk=v1&stat=true&to=3&to_trunk=v2", "b.go (antes a.go)"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.pide {
			t.Errorf("%v pidió %s", c.args, ultimo)
		}
		if !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %q", c.args, out)
		}
		sinOrdenes(t, strings.Join(c.args, " "), out)
	}

	// El @N leído va por la salida de errores: es el --base de «escribir».
	if _, out, errs := correr(dir, "archivo", "ver", "o/p", "a.go"); !strings.Contains(errs, "Leído en @9 (es el --base de «escribir»).") || strings.Contains(out, "@9") {
		t.Errorf("sin el @N leído: %q %q", out, errs)
	}

	destino := filepath.Join(t.TempDir(), "bin")
	if code, _, errs := correr(dir, "archivo", "ver", "o/p", "bin", "--a", destino); code != 0 {
		t.Fatal(code, errs)
	}
	if raw, err := os.ReadFile(destino); err != nil || string(raw) != "\x00\x01\x02" {
		t.Errorf("guardado: %q %v", raw, err)
	}
	if code, _, _ := correr(dir, "archivo", "ver", "o/p", "bin", "--a", destino); code == 0 {
		t.Error("pisó un archivo que ya existía")
	}
	antes := len(pedido)
	if code, _, _ := correr(dir, "comparar", "o/p", "@9", "@3"); code != salidaUso || len(pedido) != antes {
		t.Errorf("al revés: %d", code)
	}
	if code, _, _ := correr(dir, "archivos", "ajeno/p"); code != salidaNoExiste {
		t.Errorf("ajeno: %d", code)
	}
}
