package webhooks

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// El error de una entrega es un texto fijo por tipo de fallo: sin direcciones internas ni el resolutor, y un nombre que no
// existe no se distingue de uno que apunta adentro.
func TestCleanErrSonTextosFijos(t *testing.T) {
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_ = c.(*net.TCPConn).SetLinger(0) // RST
		_ = c.Close()
	}))
	defer cut.Close()
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	get := func(allowPrivate bool, url string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
		resp, err := newClient(allowPrivate).http.Do(req)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("%s tenía que fallar", url)
		}
		return cleanErr(err)
	}
	for _, c := range []struct {
		private   bool
		url, want string
	}{
		{false, "http://127.0.0.1:9/", errAddress},
		{false, "http://localhost:9/", errAddress},
		{false, "http://no-existe.invalid/", errAddress},
		{true, cut.URL, errCut},
		{true, secure.URL, textos.WebhookCausaCertEmisor.En(idioma.ES)},
		{true, slow.URL, errTimeout},
		{true, closed.URL, errConnect},
	} {
		if got := get(c.private, c.url); got != c.want {
			t.Errorf("%s: %q, quería %q", c.url, got, c.want)
		}
	}
}
