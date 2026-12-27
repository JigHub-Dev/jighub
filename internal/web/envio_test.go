package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func envia(t *testing.T, hx bool, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/discusiones", nil)
	if hx {
		r.Header.Set("HX-Request", "true")
	}
	w := httptest.NewRecorder()
	keepTyped(h).ServeHTTP(w, r)
	return w
}

func TestUnEnvioRechazadoNoRedirigeAHtmx(t *testing.T) {
	s := &Server{}
	falla := func(w http.ResponseWriter, r *http.Request) {
		s.finish(w, r, "/equipo/jig/discusiones/nueva", errString("Escribe un <título>."), "")
	}
	w := envia(t, true, falla)
	msg, err := url.PathUnescape(w.Header().Get(noticeHeader))
	if w.Code != http.StatusBadRequest || err != nil || msg != "Escribe un <título>." || w.Body.Len() != 0 {
		t.Fatalf("htmx: %d %q %q", w.Code, msg, w.Body.String())
	}
	if w.Header().Get("Location") != "" || w.Header().Get(destHeader) != "/equipo/jig/discusiones/nueva" {
		t.Fatalf("destino: %v", w.Header())
	}
	if strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), " "), flashCookie) {
		t.Fatalf("el aviso saldría dos veces: %v", w.Header())
	}
	if w := envia(t, false, falla); w.Code != http.StatusSeeOther || w.Header().Get(noticeHeader) != "" {
		t.Fatalf("sin htmx: %d %v", w.Code, w.Header())
	}
}

// htmx no pinta un 400: un formulario devuelto con su motivo tiene que salir como 422 para que se vea.
func TestElFormularioRechazadoSeVeConHtmx(t *testing.T) {
	for _, c := range []struct {
		name, method, header string
		notice               string
		status, want         int
	}{
		{"envío", http.MethodPost, "HX-Request", "", 400, 422},
		{"conflicto", http.MethodPost, "HX-Request", "", 409, 422},
		{"formulario de consulta", http.MethodGet, "HX-Boosted", "", 400, 422},
		{"sin htmx", http.MethodPost, "", "", 400, 400},
		{"página de error", http.MethodPost, "HX-Request", "motivo", 400, 400},
		{"sin permiso", http.MethodPost, "HX-Request", "", 403, 403},
	} {
		r := httptest.NewRequest(c.method, "http://localhost:8080/x", nil)
		if c.header != "" {
			r.Header.Set(c.header, "true")
		}
		h := http.Header{}
		if c.notice != "" {
			h.Set(noticeHeader, c.notice)
		}
		if got := seMuestra(h, r, c.status); got != c.want {
			t.Errorf("%s: %d, quería %d", c.name, got, c.want)
		}
	}
}

func TestSoloLosRechazosSeRetienen(t *testing.T) {
	s := &Server{}
	for code, want := range map[string]int{"vacio": 400, "nopuedes": 400, "no-guardado": 400, "guardado": 303, "prop-pendiente": 303} {
		w := envia(t, true, func(w http.ResponseWriter, r *http.Request) {
			s.setFlash(w, code)
			http.Redirect(w, r, "/equipo/jig/cambio/2", http.StatusSeeOther)
		})
		if w.Code != want {
			t.Errorf("%s: %d, quería %d", code, w.Code, want)
		}
	}
}

func TestElEnvioDelNavegadorDiceSiEntro(t *testing.T) {
	s := &Server{}
	for code, want := range map[string]string{"guardado": "jighub_entro=si", "nopuedes": "jighub_entro=no"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/editar", nil)
		r.AddCookie(&http.Cookie{Name: keptCookie, Value: "1"})
		w := httptest.NewRecorder()
		keepTyped(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.setFlash(w, code)
			http.Redirect(w, r, "/equipo/jig/cambio/2", http.StatusSeeOther)
		})).ServeHTTP(w, r)
		if got := strings.Join(w.Header().Values("Set-Cookie"), "\n"); w.Code != http.StatusSeeOther || !strings.Contains(got, want) {
			t.Errorf("%s: %d %q", code, w.Code, got)
		}
	}
}
