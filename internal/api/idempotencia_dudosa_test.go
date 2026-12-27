package api

// El envío que falla por nuestra parte después de haber hecho lo suyo: repetir su clave no lo hace otra vez. Estas pruebas
// necesitan JIGHUB_TEST_DATABASE_URL (sin él se saltan).

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/idempotencia"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// idemTry manda un POST con la clave key por la puerta y lo que haría la ruta, do, después de leer el cuerpo.
func idemTry(a *API, c caller, org, key, body string, do func(w http.ResponseWriter)) (w *bufWriter) {
	r := httptest.NewRequest("POST", "/api/v1/prueba", strings.NewReader(body))
	r.Header.Set("Idempotency-Key", key)
	if org != "" {
		r.SetPathValue("org", org)
	}
	w = &bufWriter{w: httptest.NewRecorder(), h: http.Header{}}
	defer func() { _ = recover() }() // lo que en el servidor hace averia.Wrap
	a.idempotent(func(w http.ResponseWriter, r *http.Request, _ caller) {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r.Body)
		do(w)
	})(w, r, c)
	return w
}

func idemCaller() caller {
	return caller{actor: authz.Actor{ID: uuid.New()}, token: &tokens.Principal{Token: store.ApiToken{ID: uuid.New()}}, payer: uuid.New()}
}

func TestIdempotencyKeyTrasUnFallo(t *testing.T) {
	a := &API{idem: idempotencia.Store{DB: dbtest.Pool(t), Master: bytes.Repeat([]byte{7}, 32)}}
	c := idemCaller()
	fails := func(status int, code string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { fail(w, status, code, "fallo de prueba") }
	}
	for name, first := range map[string]func(http.ResponseWriter){
		"500":                 fails(500, "server_error"),
		"502 sin saberse":     fails(502, "unknown_outcome"),
		"503 sin explicar":    fails(503, "unavailable"),
		"pánico tras hacerlo": func(http.ResponseWriter) { panic("de prueba") },
	} {
		done := 0
		apply := func(then func(http.ResponseWriter)) func(http.ResponseWriter) {
			return func(w http.ResponseWriter) { done++; then(w) }
		}
		idemTry(a, c, "", name, `{"a":1}`, apply(first))
		ok := apply(func(w http.ResponseWriter) { w.WriteHeader(http.StatusCreated) })
		again := idemTry(a, c, "", name, `{"a":1}`, ok)
		if done != 1 || again.status != http.StatusConflict || !strings.Contains(again.body.String(), "idempotency_outcome_unknown") {
			t.Errorf("%s: hecho %d veces, repetido %d %s", name, done, again.status, &again.body)
		}
		if other := idemTry(a, c, "", name, `{"a":2}`, ok); done != 1 || other.status != http.StatusUnprocessableEntity {
			t.Errorf("%s con otro cuerpo: hecho %d, %d %s", name, done, other.status, &other.body)
		}
	}
	// Lo que consta que no se hizo suelta la clave: el reintento se atiende.
	for name, first := range map[string]func(http.ResponseWriter){
		"ocupado":     fails(503, "server_busy"),
		"disco lleno": fails(503, "disk_full"),
		"4xx":         fails(422, "invalid"),
	} {
		done := 0
		idemTry(a, c, "", name, `{}`, first)
		again := idemTry(a, c, "", name, `{}`, func(w http.ResponseWriter) { done++; w.WriteHeader(http.StatusCreated) })
		if done != 1 || again.status != http.StatusCreated {
			t.Errorf("%s: el reintento no se atendió: %d %s", name, again.status, &again.body)
		}
	}
}

// caida es una base que no contesta.
type caida struct{}

func (caida) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("sin base")
}
func (caida) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("sin base")
}
func (caida) QueryRow(context.Context, string, ...any) pgx.Row { return caida{} }
func (caida) Scan(...any) error                                { return errors.New("sin base") }

// Sin poder consultar de quién es la clave no se hace nada.
func TestIdempotencyKeySinPoderConsultar(t *testing.T) {
	a := &API{d: Deps{Q: store.New(caida{})}}
	done := 0
	w := idemTry(a, idemCaller(), "acme", "k", `{}`, func(w http.ResponseWriter) { done++; w.WriteHeader(http.StatusCreated) })
	if done != 0 || w.status != http.StatusServiceUnavailable || !strings.Contains(w.body.String(), "server_busy") || w.h.Get("Retry-After") == "" {
		t.Fatalf("se atendió sin protección: hecho %d, %d %s", done, w.status, &w.body)
	}
}
