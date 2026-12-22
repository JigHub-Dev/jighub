package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Convertir un issue en discusión y cambiar la categoría: solo quien mantiene, con confirmación, sin copiar lo oculto y sin
// dejar una discusión en un estado imposible.
func TestConvertirIssueEnDiscusion(t *testing.T) {
	m := newModEnv(t)
	e, beto := m.owner, m.other
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"¿Cómo se instala?"}, "body": {"texto de la pregunta"}}), 303)
	const convertir = "/equipo/jig/issues/1/convertir"
	ok := url.Values{"categoria": {"preguntas"}, "confirmar": {"si"}}

	if b := body(beto.get(t, "/equipo/jig/issues/1")); strings.Contains(b, "Convertir en discusión") {
		t.Error("convertir es de quien mantiene el proyecto")
	}
	beto.cpost(t, convertir, ok)
	expect(t, e.cpost(t, convertir, url.Values{"categoria": {"preguntas"}}), 303)                     // sin confirmar
	expect(t, e.cpost(t, convertir, url.Values{"categoria": {"anuncios"}, "confirmar": {"si"}}), 303) // nunca a anuncios
	if b := body(e.get(t, "/equipo/jig/discusiones")); strings.Contains(b, "¿Cómo se instala?") {
		t.Fatal("no tenía que haberse convertido todavía")
	}

	expect(t, e.cpost(t, convertir, ok), 303)
	d := mustDisc(t, e, 1)
	if d.FromIssue == nil || *d.FromIssue != 1 {
		t.Fatalf("la discusión no recuerda su issue: %v", d.FromIssue)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "texto de la pregunta", "/equipo/jig/issues/1")
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, "/equipo/jig/discusiones/1", "texto de la pregunta")

	// Ni dos veces, ni de vuelta, ni reabrir.
	expect(t, e.cpost(t, convertir, ok), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/2"), 404)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	if mustDisc(t, e, 1).ConvertedIssue != nil {
		t.Error("una discusión salida de un issue no se convierte de vuelta")
	}
	e.cpost(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"reabrir"}})
	i, err := e.q.GetIssue(context.Background(), store.GetIssueParams{ProjectID: d.ProjectID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if i.State != "closed" {
		t.Error("un issue convertido no se reabre")
	}
}

func TestCambiarDeCategoria(t *testing.T) {
	m := newModEnv(t)
	e, beto := m.owner, m.other
	expect(t, beto.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una idea"}, "texto": {"cuerpo"}}), 303)
	const mover = "/equipo/jig/discusiones/1/categoria"
	before := mustDisc(t, e, 1).CategoryID

	beto.cpost(t, mover, url.Values{"categoria": {"ideas"}, "confirmar": {"si"}})
	// Sin confirmar, a anuncios siendo de otra persona y a encuestas sin opciones.
	for _, form := range []url.Values{
		{"categoria": {"ideas"}},
		{"categoria": {"anuncios"}, "confirmar": {"si"}},
		{"categoria": {"encuestas"}, "confirmar": {"si"}},
	} {
		expect(t, e.cpost(t, mover, form), 303)
		if mustDisc(t, e, 1).CategoryID != before {
			t.Fatalf("no tenía que cambiar con %v", form)
		}
	}
	expect(t, e.cpost(t, mover, url.Values{"categoria": {"ideas"}, "confirmar": {"si"}}), 303)
	if mustDisc(t, e, 1).CategoryID == before {
		t.Error("quien mantiene cambia la categoría")
	}
}

// Las etiquetas pasan con la conversión, en los dos sentidos, y el origen las conserva.
func TestConvertirLlevaLasEtiquetas(t *testing.T) {
	m := newModEnv(t)
	e := m.owner
	ctx := context.Background()
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Con etiqueta"}, "body": {"texto"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Otra con etiqueta"}, "texto": {"cuerpo"}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200) // siembra las etiquetas de la organización
	all, err := e.q.ListOrgLabels(ctx, m.proj.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for _, l := range all {
		ids[l.Name] = l.ID
	}
	put := func(kind, key string) {
		t.Helper()
		if _, err := e.q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: ids["bug"], ProjectID: m.proj.ID, SubjectKind: kind, SubjectKey: key, AppliedBy: "ana"}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(kind, key string) {
		t.Helper()
		rows, err := e.q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: m.proj.ID, SubjectKind: kind, Column3: []string{key}})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Name != "bug" {
			t.Errorf("%s %s: etiquetas %v", kind, key, rows)
		}
	}
	put("issue", "1")
	put("discussion", "1")

	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303) // la discusión 1 pasa al issue 2
	has("issue", "2")
	has("discussion", "1")

	expect(t, e.cpost(t, "/equipo/jig/issues/1/convertir", url.Values{"categoria": {"general"}, "confirmar": {"si"}}), 303) // el issue 1 pasa a la discusión 2
	has("discussion", "2")
	has("issue", "1")
}
