package tasks

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
)

func TestRutaDeUnArchivoDeEjecucion(t *testing.T) {
	for _, ok := range []string{"informe.txt", "dist/app.tar.gz", "a/.oculto"} {
		if got, err := cleanPath(ok); err != nil || got != ok {
			t.Errorf("%q: %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "../x", "a/../../x", "/etc/passwd", `a\b`, "a//b", "a/", "a\nb", strings.Repeat("a", maxFilePath+1)} {
		if _, err := cleanPath(bad); err == nil {
			t.Errorf("se admitió %q", bad)
		}
	}
}

func TestTokenDelBuzon(t *testing.T) {
	runs := &Runs{RunsConfig: RunsConfig{Secrets: &Secrets{master: []byte("clave de prueba de la instalación")}}}
	run, other := uuid.New(), uuid.New()
	token := runs.outboxToken(run)
	if token != runs.outboxToken(run) || !runs.CheckToken(run, token) {
		t.Fatal("el token de una ejecución tiene que salir igual cada vez")
	}
	if runs.CheckToken(other, token) || runs.CheckToken(run, "") || runs.CheckToken(run, token+"x") {
		t.Fatal("se admitió un token que no es de esa ejecución")
	}
}

func TestEnvioQueNoSeRepite(t *testing.T) {
	for code, final := range map[string]bool{jigd.CodeOutdated: true, "NotFound": true, "InvalidArgument": true, "Forbidden": true, "Busy": false, "Internal": false, "QuotaExceeded": false} {
		if _, got := refused(&jigd.Error{Code: code}); got != final {
			t.Errorf("%s: final = %v", code, got)
		}
	}
	if _, final := refused(jigd.ErrUnavailable); final {
		t.Error("sin respuesta de jig se vuelve a intentar")
	}
}

func TestMaquinaQueNombraJig(t *testing.T) {
	id := uuid.New()
	if got, ok := runnerID("runner:" + id.String()); !ok || got != id {
		t.Fatalf("%v %v", got, ok)
	}
	if _, ok := runnerID(""); ok {
		t.Fatal("un trabajo sin máquina no nombra ninguna")
	}
}
