package web_test

import (
	"net/http"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jigd"
)

// motorJig contesta `search` como jig: con o sin modelo y, a una consulta no vacía, siempre con un parecido, exista o no.
func motorJig(semantic bool) fakejigd.Repo {
	repo := busqRepo(0)
	repo.Answer = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op != "search" {
			return nil, nil, false
		}
		code := []any{}
		if args["query"] != "" {
			code = []any{map[string]any{"path": "main.go", "start": 1, "end": 1, "score": 0.1, "snippet": []string{"zzparecido"}}}
		}
		return map[string]any{"query": args["query"], "mode": args["mode"], "code": code, "changes": []any{},
			"engine": map[string]any{"id": "x", "semantic": semantic, "note": ""}, "index": map[string]any{"state": "fresh"}}, nil, true
	}
	return repo
}

const sinSignificado = "La búsqueda por significado no está disponible en este servidor"

func TestSinModeloNoSeOfreceSignificado(t *testing.T) {
	e := newBusqEnv(t, motorJig(false))

	w := e.get(t, "/equipo/jig/buscar?q=qqxwkvj")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/buscar?modo=texto&q=qqxwkvj" {
		t.Errorf("palabras: %d %q", w.Code, w.Header().Get("Location"))
	}
	b := body(e.get(t, B+"&q=qqxwkvj"))
	notContain(t, "texto sin coincidencias", b, "Por significado", "modo=significado", "zzparecido", sinSignificado)

	// pedida a propósito: se dice, en texto y en la combinada
	w = e.get(t, "/equipo/jig/buscar?modo=significado&q=hola")
	const to = "/equipo/jig/buscar?modo=texto&q=hola&sin_significado=1"
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		t.Fatalf("explícita: %d %q", w.Code, w.Header().Get("Location"))
	}
	mustContain(t, "aviso en texto", body(e.get(t, to)), sinSignificado, "<mark>hola</mark>")
	if w := e.getHX(t, "/equipo/jig/buscar?modo=significado&q=hola"); w.Header().Get("HX-Redirect") != to {
		t.Errorf("con htmx: %q", w.Header().Get("HX-Redirect"))
	}
	b = body(e.get(t, "/equipo/jig/buscar?modo=significado&q=etiqueta:no-existe"))
	mustContain(t, "aviso en la combinada", b, sinSignificado, "No existe la etiqueta")
	notContain(t, "combinada", b, "Por significado", `value="significado"`)

	b = body(e.get(t, "/equipo/jig/buscar?modo=cambios&q=qqxwkvj"))
	mustContain(t, "cambios", b, "No encontramos nada", "Buscar texto")
	notContain(t, "cambios", b, "zzparecido")
}

func TestConModeloLasPalabrasVanASignificado(t *testing.T) {
	e := newBusqEnv(t, motorJig(true))
	mustContain(t, "palabras", body(e.get(t, "/equipo/jig/buscar?q=qqxwkvj")), "Por significado", `name="modo" value="significado"`, "zzparecido")
	mustContain(t, "pestaña", body(e.get(t, B)), "Por significado")
}
