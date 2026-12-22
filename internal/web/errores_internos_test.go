package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/issues"
	"jighub/internal/obs"
	"jighub/internal/web/ui"
)

// Ningún detalle interno (SQL, direcciones, rutas) puede salir en una respuesta: va al registro y la persona cita el identificador.
const internalDetail = `ERROR: relation "conv_comments" does not exist; dial unix /var/lib/jighub/jigd.sock`

func noInternals(t *testing.T, text string) {
	t.Helper()
	for _, bad := range []string{"conv_comments", "jigd.sock", "dial unix"} {
		if strings.Contains(text, bad) {
			t.Errorf("se ve un detalle interno (%s): %s", bad, text)
		}
	}
}

// cuerpoCon comprueba el código y lo que dice la respuesta (expect vive en el paquete web_test).
func cuerpoCon(t *testing.T, w *httptest.ResponseRecorder, code int, contains string) string {
	t.Helper()
	b := w.Body.String()
	if w.Code != code || !strings.Contains(b, contains) {
		t.Fatalf("código %d (se esperaba %d) y %q: %.300s", w.Code, code, contains, b)
	}
	return b
}

func TestFalloPropioSoloEnsenaElIdentificador(t *testing.T) {
	ctx := obs.WithRequestID(context.Background(), "peticion-de-prueba")
	got := ownFault(ctx, "No pudimos leer los comentarios.", errors.New(internalDetail))
	noInternals(t, got)
	if !strings.Contains(got, "peticion-de-prueba") {
		t.Errorf("falta el identificador: %s", got)
	}
	noInternals(t, messageFor(ctx, errors.New(internalDetail), formNotSaved))
	if got := messageFor(ctx, errString("Ese enlace no vale."), formNotSaved); got != "Ese enlace no vale." {
		t.Errorf("un motivo escrito para la persona se dice tal cual: %s", got)
	}
}

func TestHiloIlegibleNoSaleComoHecho(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).writeThread(w, http.StatusCreated, unreadThread(context.Background(), errors.New(internalDetail)))
	b := cuerpoCon(t, w, http.StatusInternalServerError, "Se guardó")
	noInternals(t, b)
}

func TestCeremoniaSinDetallesInternos(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/entrar/inicio", nil)
	w := httptest.NewRecorder()
	(&Server{}).ceremonyFail(w, r, http.StatusBadRequest, errors.New(internalDetail), ceremonyNotStarted)
	noInternals(t, cuerpoCon(t, w, http.StatusInternalServerError, "fallo nuestro"))

	w = httptest.NewRecorder()
	(&Server{}).ceremonyFail(w, r, http.StatusUnauthorized, fmt.Errorf("%w: %w", auth.ErrPasskey, errors.New(internalDetail)), ceremonyNotDone)
	noInternals(t, cuerpoCon(t, w, http.StatusUnauthorized, "la passkey no se pudo verificar"))
}

func TestTableroDistingueElRechazoDelFallo(t *testing.T) {
	if isMoveRefusal(errors.New(internalDetail)) {
		t.Error("un fallo de la base no es un rechazo que se pueda leer")
	}
	for _, err := range []error{issues.ErrStatus, issues.ErrState, issues.ErrLocked} {
		if !isMoveRefusal(err) {
			t.Errorf("%v es un rechazo y se dice tal cual", err)
		}
	}
}

func TestAvisoLargoSeRecortaYSale(t *testing.T) {
	for _, msg := range []string{strings.Repeat("á", 600), strings.Repeat("a", 600) + ui.FlashLinkSep + "/orgs/equipo/facturacion"} {
		s, w := &Server{}, httptest.NewRecorder()
		s.avisoSet(w, "peligro", msg)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range w.Result().Cookies() {
			r.AddCookie(c)
		}
		_, got := s.avisoTake(httptest.NewRecorder(), r)
		if got == "" || len(got) > 400 {
			t.Fatalf("el aviso largo se pierde: %d bytes", len(got))
		}
		if _, link, ok := strings.Cut(msg, ui.FlashLinkSep); ok && !strings.HasSuffix(got, ui.FlashLinkSep+link) {
			t.Errorf("el enlace no se recorta: %q", got)
		}
	}
}

func TestRechazoTempranoDiceQueHacer(t *testing.T) {
	s := &Server{}
	h := s.guardWith(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), newWindowLimiter(1, time.Minute))
	send := func(hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/equipo/jig", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	send(nil)
	cuerpoCon(t, send(map[string]string{"Accept": "text/html"}), http.StatusTooManyRequests, "<h1>Demasiadas peticiones seguidas</h1>")
	w := send(map[string]string{"HX-Request": "true"})
	if got, _ := url.PathUnescape(w.Header().Get(noticeHeader)); !strings.HasPrefix(got, "Demasiadas peticiones seguidas. ") {
		t.Errorf("a htmx el porqué le llega en la cabecera: %q", got)
	}
	cuerpoCon(t, send(nil), http.StatusTooManyRequests, "Demasiadas peticiones desde tu dirección")
}
