package averia_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/averia"
	"jighub/internal/obs"
)

type fallo struct {
	Code      string        `json:"code"`
	Message   string        `json:"message"`
	RequestID string        `json:"request_id"`
	Applied   string        `json:"applied"`
	Retry     *averia.Retry `json:"retry"`
}

func pedir(t *testing.T, method, path, key string, h http.HandlerFunc) (*httptest.ResponseRecorder, fallo) {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set(obs.RequestIDHeader, "prueba-averia-1")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	obs.WithRequestIDMiddleware(averia.Wrap(h)).ServeHTTP(w, r)
	var env struct {
		Error fallo `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env.Error
}

func contesta(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestUnFalloDiceSiSeAplicoYSiSeRepite(t *testing.T) {
	roto := contesta(http.StatusInternalServerError, `{"error":{"code":"server_error","message":"No."}}`)

	w, e := pedir(t, http.MethodPost, "/api/v1/x", "clave-1", roto)
	if w.Code != http.StatusInternalServerError || e.RequestID != "prueba-averia-1" || e.Message != "No." || e.Applied != averia.Quiza || e.Retry == nil || e.Retry.Safe || e.Retry.IdempotencyKey != "" {
		t.Errorf("POST: %d %+v %+v", w.Code, e, e.Retry)
	}
	if _, e = pedir(t, http.MethodGet, "/api/v1/x", "", roto); e.Applied != averia.No || e.Retry == nil || !e.Retry.Safe || e.Retry.AfterSeconds != 30 {
		t.Errorf("GET: %+v %+v", e, e.Retry)
	}
	w, e = pedir(t, http.MethodPost, "/api/v1/x", "", contesta(http.StatusServiceUnavailable, `{"error":{"code":"server_busy","message":"No."}}`))
	if e.Applied != averia.No || e.Retry == nil || !e.Retry.Safe || e.Retry.AfterSeconds != 5 || w.Header().Get("Retry-After") != "5" {
		t.Errorf("sin turno: %+v %+v %q", e, e.Retry, w.Header().Get("Retry-After"))
	}
}

func TestLaClaveProtegeSoloDondeVaAJig(t *testing.T) {
	w, e := pedir(t, http.MethodPost, "/api/v1/x", "clave-1", func(w http.ResponseWriter, _ *http.Request) {
		averia.KeyProtects(w)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"code":"unknown_outcome","message":"No."}}`)
	})
	if e.Applied != averia.Quiza || e.Retry == nil || !e.Retry.Safe || e.Retry.IdempotencyKey != "clave-1" {
		t.Errorf("con clave: %+v %+v", e, e.Retry)
	}
	for k := range w.Header() {
		if strings.HasPrefix(k, "X-Jighub-Clave") {
			t.Errorf("la marca interna salió: %s", k)
		}
	}
}

func TestUnPanicoOUnaPaginaNoSalenTalCual(t *testing.T) {
	for nombre, h := range map[string]http.HandlerFunc{
		"pánico": func(http.ResponseWriter, *http.Request) { panic("pq: secreto en /var/lib/jig") },
		"página": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "<h1>pq: secreto en /var/lib/jig</h1>")
		},
	} {
		w, e := pedir(t, http.MethodPost, "/api/v1/x", "", h)
		if w.Code != http.StatusInternalServerError || e.Code != "server_error" || e.RequestID != "prueba-averia-1" || e.Applied != averia.Quiza || strings.Contains(w.Body.String(), "secreto") {
			t.Errorf("%s: %d %s", nombre, w.Code, w.Body.String())
		}
	}
}

func TestLoQueNoEsUnFalloNuestroNoSeToca(t *testing.T) {
	const cuerpo = `{"error":{"code":"not_found","message":"No."}}`
	if w, _ := pedir(t, http.MethodPost, "/api/v1/x", "", contesta(http.StatusNotFound, cuerpo)); w.Body.String() != cuerpo {
		t.Errorf("un 404 cambió: %s", w.Body.String())
	}
	if w, _ := pedir(t, http.MethodGet, "/acme/web", "", contesta(http.StatusInternalServerError, cuerpo)); w.Body.String() != cuerpo {
		t.Errorf("la web cambió: %s", w.Body.String())
	}
}
