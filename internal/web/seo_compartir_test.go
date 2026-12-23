package web_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestCompartirIssueYVersion(t *testing.T) {
	e, jig, _ := seoEnv(t)
	setVis(t, e, jig, "public", true)
	e.login(t)
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {`Falla "al" <arrancar>`}, "body": {"<!-- borra esto -->\nNo arranca en frío."}}, nil); w.Code != 303 {
		t.Fatalf("abrir issue: %d", w.Code)
	}
	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}, "notas": {"Primera versión."}}); w.Code != 303 {
		t.Fatalf("publicar: %d", w.Code)
	}
	anon := &env{h: e.h, q: e.q}
	b := expect(t, anon.get(t, "/equipo/jig/issues/1"), 200, `og:title" content="#1 Falla &#34;al&#34; &lt;arrancar&gt; · equipo/jig"`,
		`name="description" content="No arranca en frío."`, `og:image" content="http://localhost:8080/equipo/jig/tarjeta.png"`, `content="noindex"`)
	if strings.Contains(b, `content="borra esto`) {
		t.Error("un comentario de plantilla no sale en la tarjeta")
	}
	expect(t, anon.get(t, "/equipo/jig/versiones/v1"), 200, `og:url" content="http://localhost:8080/equipo/jig/versiones/v1"`, `name="description" content="Primera versión."`)
	for _, p := range []string{"/equipo/jig/issues/1", "/equipo/jig/versiones/v1"} {
		if b := body(e.get(t, p)); strings.Contains(b, "og:title") {
			t.Errorf("con sesión no hay metadatos: %s", p)
		}
	}
}
