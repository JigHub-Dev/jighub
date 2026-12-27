package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Lo que el servidor dice que no pudo leer se ve en la pantalla: sin eso, lo que no sale se toma por «no hay».
func TestLoQueElServidorNoPudoLeerSeDice(t *testing.T) {
	answers := map[string]string{
		"/api/v1/projects/o/p/issues/1":          `{"number":1,"title":"x","state":"open","author":{"handle":"ana"},"incomplete":["lo entregado"]}`,
		"/api/v1/projects/o/p/proposals/1":       `{"number":1,"title":"x","state":"open","version":1,"incomplete":["los cambios"]}`,
		"/api/v1/projects/o/p/proposals":         `{"data":[{"number":1,"title":"x","state":"open","incomplete":["las comprobaciones"]}],"next_cursor":null}`,
		"/api/v1/projects/o/p/path-intents":      `{"intent":{"agent":"robot","path":"src","expires_at":"2026-12-23T10:00:00Z"},"others":[],"incomplete":["los avisos de otros"]}`,
		"/api/v1/user":                           `{"handle":"ana","kind":"person","incomplete":["tus organizaciones"]}`,
		"/api/v1/projects/o/p/proposals/1/diff":  `{}`,
		"/api/v1/projects/o/p/proposals/1/links": `{}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := answers[r.URL.Path]
		if body == "" {
			body = `{}`
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	for _, c := range []struct {
		args        []string
		want, never string
	}{
		{[]string{"issue", "ver", "o/p", "1"}, "No se pudo leer lo entregado", ""},
		{[]string{"propuesta", "ver", "o/p", "1", "--diff", "a.go"}, "No se pudo leer los cambios", "no está en la propuesta"},
		{[]string{"propuestas", "o/p"}, "No se pudo leer las comprobaciones", ""},
		{[]string{"voy-a-tocar", "o/p", "src"}, "No se pudo leer los avisos de otros", ""},
		{[]string{"quien"}, "No se pudo leer tus organizaciones", ""},
	} {
		_, out, errs := correr(conSesion(t, srv.URL), c.args...)
		if !strings.Contains(out, c.want) {
			t.Errorf("%v: falta «%s»:\n%s%s", c.args, c.want, out, errs)
		}
		if c.never != "" && strings.Contains(out, c.never) {
			t.Errorf("%v: dice «%s»:\n%s", c.args, c.never, out)
		}
	}
}
