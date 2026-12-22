package auditstream_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/auditstream"
)

// Los rechazos corrientes de un almacén S3 dicen qué hay que mirar, además de su código.
func TestLosErroresDeS3SeEntienden(t *testing.T) {
	code := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<Error><Code>"+code+"</Code><Message>detalle del almacén</Message></Error>")
	}))
	t.Cleanup(srv.Close)
	e := setup(t, nil)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _, err := e.s.Create(e.ctx, sc, e.ana, "", auditstream.Input{Kind: auditstream.KindS3, Name: "cubo", URL: srv.URL, Bucket: "auditoria",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretKey: "clave-de-prueba"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ code, hint string }{
		{"RequestTimeTooSkewed", "reloj"},
		{"InvalidAccessKeyId", "clave de acceso"},
		{"SignatureDoesNotMatch", "clave secreta"},
		{"NoSuchBucket", "cubo no existe"},
	} {
		code = c.code
		e.send(t, st.ID, &e.a)
		got := e.get(t, sc, st.ID)
		if !strings.Contains(got.LastError, c.code) || !strings.Contains(got.LastError, c.hint) || strings.Contains(got.LastError, "detalle del almacén") {
			t.Fatalf("%s: %q", c.code, got.LastError)
		}
		if got.PausedAt != nil || got.NextAttemptAt == nil {
			t.Fatalf("%s: %+v", c.code, got)
		}
		e.now = got.NextAttemptAt.Add(time.Second)
	}
}
