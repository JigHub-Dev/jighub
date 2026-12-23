package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Con --json, bajar archivos dice cuáles en un solo JSON.
func TestVersionBajarConJSON(t *testing.T) {
	suma := sha256.Sum256([]byte("abc"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/descargar/") {
			_, _ = io.WriteString(w, "abc")
			return
		}
		_, _ = io.WriteString(w, `{"tag":"v1","assets":[{"name":"a.zip","state":"ready","size":3,"sha256":"`+hex.EncodeToString(suma[:])+`"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "version", "bajar", "o/p", "v1", "--en", t.TempDir(), "--json")
	var x struct {
		Files []archivoGuardado `json:"files"`
	}
	if code != salidaBien || json.Unmarshal([]byte(out), &x) != nil || len(x.Files) != 1 || x.Files[0].Name != "a.zip" || x.Files[0].Path == "" {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

func TestJSONNoVaConCSVNiMD(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("no tenía que pedir nada: %s", r.URL.Path)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{
		{"enjambre", "parte", "--md", "--json"},
		{"despliegue", "aprobaciones", "o/p", "--csv", "--campos", "tx"},
	} {
		if code, out, _ := correr(dir, args...); code != salidaUso || out != "" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
}
