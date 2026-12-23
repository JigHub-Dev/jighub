package web_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// cuerpoTardio hace antes de entregar el primer byte: el permiso ya se miró y el cuerpo todavía está llegando.
type cuerpoTardio struct {
	io.Reader
	antes func()
}

func (c *cuerpoTardio) Read(p []byte) (int, error) {
	if c.antes != nil {
		c.antes()
		c.antes = nil
	}
	return c.Reader.Read(p)
}

// Quien queda suspendida mientras su formulario llega ya no propone ni usa el editor.
func TestSuspendidaMientrasLlegaElFormulario(t *testing.T) {
	for path, form := range map[string]url.Values{
		"/equipo/jig/propuestas":           {"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}},
		"/equipo/jig/vista-previa-archivo": {"ruta": {"README.md"}, "contenido": {"# Hola\n"}},
	} {
		e := newEnv(t)
		e.login(t)
		u, err := e.service.UserFor(context.Background(), e.cookie.Value)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, &cuerpoTardio{strings.NewReader(form.Encode()), func() {
			if err := e.q.SetUserDisabled(context.Background(), store.SetUserDisabledParams{ID: u.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				t.Error(err)
			}
		}})
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		r.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		// Aquí no se subía ningún archivo: el texto no habla de subir.
		if body := w.Body.String(); w.Code != http.StatusUnauthorized || !strings.Contains(body, "Tu sesión se cerró") ||
			strings.Contains(body, "mientras subías") || strings.Contains(body, "No se subió") {
			t.Errorf("%s: %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}
}
