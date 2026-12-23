package codesearch

import (
	"reflect"
	"testing"
)

func TestParseDiscussionQueryFiltros(t *testing.T) {
	f, err := ParseDiscussionQuery(`despliegue is:sin-responder categoria:preguntas,ideas etiqueta:"mala hierba" -autor:beto respuesta:agente orden:votos org:acme`)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Qualified || f.Text != "despliegue" || f.Answered != "no" || f.AnsweredBy != "agent" || f.Sort != "votos" || f.Org != "acme" {
		t.Fatalf("filtro: %+v", f)
	}
	if !reflect.DeepEqual(f.Categories, []string{"preguntas", "ideas"}) || !reflect.DeepEqual(f.LabelGroups, []string{"mala hierba"}) ||
		!reflect.DeepEqual(f.NotAuthors, []string{"beto"}) {
		t.Fatalf("listas: %+v", f)
	}
}

// Sin filtros, lo escrito se busca tal cual, también con dos puntos.
func TestParseDiscussionQuerySoloTexto(t *testing.T) {
	for _, raw := range []string{"error: no arranca", `"frase  exacta"`, "http://ejemplo"} {
		f, err := ParseDiscussionQuery(raw)
		if err != nil || f.Qualified || f.Text != raw {
			t.Fatalf("%q: %+v %v", raw, f, err)
		}
	}
}

// Un filtro de issues que aquí no existe se rechaza: pasarlo por alto ensancharía el resultado.
func TestParseDiscussionQueryRechazaLoDeIssues(t *testing.T) {
	for _, raw := range []string{"asignado:ana", "hito:v1", "is:fijado", "cerrado:>2026-01-01", "tipo:error"} {
		if _, err := ParseDiscussionQuery(raw); err == nil {
			t.Fatalf("%q debía rechazarse", raw)
		}
	}
}
