package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func paletaArchivos(t *testing.T, e *env, q, en string) paletaResp {
	t.Helper()
	w := e.get(t, "/paleta?"+url.Values{"solo": {"archivos"}, "q": {q}, "en": {en}}.Encode())
	var out paletaResp
	if err := json.Unmarshal([]byte(body(w)), &out); err != nil || w.Code != 200 {
		t.Fatalf("paleta solo archivos %q: %d %v", q, w.Code, err)
	}
	return out
}

// «Ir a un archivo» (tecla t) solo devuelve archivos del proyecto en el que se está, y nada de uno que no se puede leer.
func TestPaletaIrAUnArchivo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	seedPaleta(t, e)
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	stranger := &env{h: e.h, q: e.q, pl: e.pl}
	stranger.sessionFor(t, outsider.ID)

	got := paletaArchivos(t, e, "zafiro", "equipo/qx-vitrina")
	if len(got.G) != 1 || got.G[0].K != "archivos" {
		t.Fatalf("solo archivos, sin issues, cambios ni proyectos: %+v", got.G)
	}
	if h := strings.Join(got.hrefs(), " "); h != "/equipo/qx-vitrina/archivo/src/zafiro_qx-vitrina.go" {
		t.Errorf("solo los del proyecto en el que se está: %q", h)
	}
	// letras sueltas, como en la búsqueda de código
	mustContain(t, "letras sueltas", strings.Join(paletaArchivos(t, e, "zfr", "equipo/qx-vitrina").hrefs(), " "), "zafiro_qx-vitrina.go")

	for name, who := range map[string]*env{"sin sesión": anon, "sin permiso": stranger} {
		r := paletaArchivos(t, who, "zafiro", "qx-oculta/qx-secreto")
		if h := r.hrefs(); len(h) != 0 {
			t.Errorf("%s: archivos de un proyecto privado: %v", name, h)
		}
	}
	for _, c := range []struct{ q, en, note string }{
		{"", "equipo/qx-vitrina", "Escribe parte del nombre"},
		{"zafiro", "", "Abre un proyecto"},
	} {
		r := paletaArchivos(t, e, c.q, c.en)
		if len(r.hrefs()) != 0 || !strings.Contains(r.Nota, c.note) {
			t.Errorf("q=%q en=%q: %v %q", c.q, c.en, r.hrefs(), r.Nota)
		}
	}
}

// Los botones que acompañan a las teclas t, l y e, y «Copiar contenido».
func TestCodigoBotonesDeTeclado(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		b := body(e.get(t, "/equipo/jig/archivo/a.go"))
		mustContain(t, "archivo", b, `data-copiar-contenido="/equipo/jig/crudo/`, `data-ir-linea-abrir`, `data-ir-linea-form`, `data-atajo="e"`, `data-plegar-todo`)
		// un Markdown que se ve como documento se puede copiar, pero no tiene líneas a las que ir
		md := body(e.get(t, "/equipo/jig/archivo/README.md"))
		mustContain(t, "markdown", md, `data-copiar-contenido=`)
		if strings.Contains(md, `data-ir-linea-abrir`) {
			t.Error("un documento no ofrece «Ir a línea»")
		}
		mustContain(t, "carpeta", body(e.get(t, "/equipo/jig/arbol/")), `data-ir-archivo`)
	})
}
