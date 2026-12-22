package web_test

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestRespuestaYEdicionGuardanBorrador(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"
	e.post(t, base+"/comentarios", url.Values{"body": {"Una duda"}}, nil)
	b := body(e.get(t, base))
	for _, id := range []string{"hilo-resp-", "editar-texto-"} {
		if !regexp.MustCompile(`<textarea[^>]*id="` + id + `[0-9a-f-]{36}"[^>]*data-enviar-con-cmd`).MatchString(b) {
			t.Errorf("falta el borrador de %s", id)
		}
	}
}

func TestResolverDosVecesUnReparo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"
	e.post(t, base+"/revision", url.Values{"estado": {"concern"}, "body": {"Falta la prueba"}}, nil)
	m := regexp.MustCompile(`action="(/equipo/jig/revision/[0-9a-f-]{36}/resolver)"`).FindStringSubmatch(body(e.get(t, base+"/revision")))
	if m == nil {
		t.Fatal("sin formulario para resolver")
	}
	e.post(t, m[1], nil, nil)
	w := e.post(t, m[1], nil, nil)
	if got := strings.Join(w.Header().Values("Set-Cookie"), ";"); !strings.Contains(got, "jighub_flash=sin-reparo") {
		t.Fatalf("aviso: %q", got)
	}
}
