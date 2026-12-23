package terminal

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func correrConEntorno(entorno map[string]string, args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &out, Errores: &errb,
		Var: func(k string) string { return entorno[k] }, Maquina: "prueba", Sistema: "prueba"})
	return code, out.String() + errb.String()
}

// Con JH_TOKEN y JH_SERVIDOR no hace falta «entrar»: nada en disco, el token no sale y solo va a ese servidor.
func TestElTokenDelEntornoValeSinEntrar(t *testing.T) {
	var mu sync.Mutex
	var accesos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		accesos = append(accesos, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"handle":"bot-ci","kind":"agent"}`))
	}))
	defer srv.Close()
	vistos := func() []string {
		mu.Lock()
		defer mu.Unlock()
		v := accesos
		accesos = nil
		return v
	}
	cfg := filepath.Join(t.TempDir(), "cfg")
	entorno := map[string]string{variableConfig: cfg, variableToken: tokenAgente, variableServidor: srv.URL}

	code, todo := correrConEntorno(entorno, "quien")
	if code != salidaBien || !strings.Contains(todo, "@bot-ci") || strings.Contains(todo, tokenAgente) {
		t.Fatalf("quien: %d %s", code, todo)
	}
	if v := vistos(); !slices.Equal(v, []string{"Bearer " + tokenAgente}) {
		t.Errorf("acceso: %d peticiones", len(v))
	}
	if _, err := os.Stat(cfg); err == nil {
		t.Error("con el token del entorno no se guarda nada")
	}

	for _, c := range []struct {
		que     string
		entorno map[string]string
		args    []string
		dice    string
	}{
		{"sin servidor", map[string]string{variableConfig: cfg, variableToken: tokenAgente}, []string{"quien"}, variableServidor},
		{"otro servidor", entorno, []string{"quien", "--servidor", "https://otro.test"}, "no se manda"},
		{"rotar", entorno, []string{"token", "rotar"}, variableToken},
		{"no es un token", map[string]string{variableConfig: cfg, variableToken: "otra-cosa", variableServidor: srv.URL}, []string{"quien"}, "no es un token"},
	} {
		code, todo := correrConEntorno(c.entorno, c.args...)
		if code == salidaBien || !strings.Contains(todo, c.dice) || strings.Contains(todo, tokenAgente) {
			t.Errorf("%s: %d %s", c.que, code, todo)
		}
		if v := vistos(); len(v) != 0 {
			t.Errorf("%s: salieron %d peticiones", c.que, len(v))
		}
	}
}
