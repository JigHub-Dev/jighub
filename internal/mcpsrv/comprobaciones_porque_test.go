package mcpsrv

import (
	"strings"
	"testing"
)

// get_review dice por qué una propuesta de fuera está sin probar, no solo «pendiente».
func TestGetReviewDiceElPorqueDeLaComprobacion(t *testing.T) {
	ctx, s := partialSession(map[string]string{
		"GET /api/v1/projects/a/b/proposals/2": `{"number":2,"state":"open","version":1,"author":"ana","checks":[
			{"name":"verde","state":"info","detail":"Hasta que quien mantiene apruebe correr las pruebas, no se prueba."},
			{"name":"zonas","state":"info","detail":"texto de siempre"}]}`,
		"GET /api/v1/projects/a/b/proposals/2/verdicts": `{}`,
		"GET /api/v1/projects/a/b/proposals/2/comments": `{"data":[]}`,
	})
	out, err := s.getReview(ctx, reviewInput{Project: "a/b", Proposal: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "apruebe correr las pruebas") || strings.Contains(out, "texto de siempre") {
		t.Error(out)
	}
}

// get_issue y get_review dicen con quién se habla.
func TestLeerDiceQuienEscribe(t *testing.T) {
	ctx, s := partialSession(map[string]string{
		"GET /api/v1/projects/a/b/relations":            `{"data":[{"user":"ana","relation":"first_time","label":"Primera vez"}]}`,
		"GET /api/v1/projects/a/b/issues/1":             `{"number":1,"state":"open","author":{"handle":"ana"}}`,
		"GET /api/v1/projects/a/b/proposals/2":          `{"number":2,"state":"open","version":1,"author":"ana"}`,
		"GET /api/v1/projects/a/b/proposals/2/verdicts": `{}`,
		"GET /api/v1/projects/a/b/proposals/2/comments": `{"data":[]}`,
	})
	out, err := s.getIssue(ctx, getIssueInput{issueRef: issueRef{Project: "a/b", Number: 1}})
	if err != nil || !strings.Contains(out, "en este proyecto: Primera vez") {
		t.Errorf("issue: %v %s", err, out)
	}
	out, err = s.getReview(ctx, reviewInput{Project: "a/b", Proposal: 2})
	if err != nil || !strings.Contains(out, "en este proyecto: Primera vez") || !strings.Contains(out, "author=ana") {
		t.Errorf("propuesta: %v %s", err, out)
	}
}
