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

func TestPorTraerConChoqueNoDiceQueEstasAlDia(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"origin":"equipo/demo","from":2,"to":5,"tip":5,"files":[],"clashes":["x.go"],"resolve":"PASOS"}`)
	}))
	t.Cleanup(srv.Close)
	cfg := conSesion(t, srv.URL)
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"proyecto", "por-traer", "ana/demo"}, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba"})
	said := out.String() + errb.String()
	if code != salidaBien || !strings.Contains(said, "3 cambio(s) por delante") || !strings.Contains(said, "x.go") || !strings.Contains(said, "PASOS") || strings.Contains(said, "estás al día") {
		t.Fatalf("%d %s", code, said)
	}
}
