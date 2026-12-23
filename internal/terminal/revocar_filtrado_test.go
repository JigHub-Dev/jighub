package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sin sesión: el secreto viaja en el cuerpo, sin cabecera de autorización, y no se enseña. Tecleado, no se acepta.
func TestAnularUnSecretoHalladoNoPideSesionNiLoEnsena(t *testing.T) {
	secreto := "jh_pat_" + strings.Repeat("C", 40)
	var pedidos int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/credentials/revoke" {
			http.NotFound(w, r)
			return
		}
		pedidos++
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "" || !strings.Contains(string(body), secreto) {
			t.Errorf("petición: auth=%q cuerpo=%d bytes", r.Header.Get("Authorization"), len(body))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"message":"Hecho."}`)
	}))
	t.Cleanup(srv.Close)
	correr := func(tecleado bool) (int, string) {
		var out, errb bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: []string{"token", "revocar-filtrado", "--servidor", srv.URL},
			Entrada: strings.NewReader(secreto + "\n"), EntradaEsTerminal: tecleado, Salida: &out, Errores: &errb, Maquina: "prueba", Sistema: "prueba"})
		return code, out.String() + errb.String()
	}
	if code, said := correr(true); code == salidaBien || pedidos != 0 {
		t.Fatalf("tecleado: %d %s", code, said)
	}
	code, said := correr(false)
	if code != salidaBien || pedidos != 1 || !strings.Contains(said, "Hecho.") || strings.Contains(said, secreto) {
		t.Fatalf("%d pedidos=%d %s", code, pedidos, said)
	}
}
