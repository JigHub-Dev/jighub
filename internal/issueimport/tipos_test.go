package issueimport_test

// El tipo de issue de un origen externo: se pone el de la organización que corresponda, no se crea ninguno y lo que no
// corresponde se dice. docs/diseno/TIPOS-DE-ISSUE.md.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"jighub/internal/issueimport"
)

func typeNames(t *testing.T, e env, numbers ...int) []string {
	t.Helper()
	var out []string
	for _, n := range numbers {
		i, err := e.svc.Load(context.Background(), e.cp, n)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, i.Type)
	}
	return out
}

func checkTypes(t *testing.T, e env, r issueimport.Run) {
	t.Helper()
	if got := strings.Join(typeNames(t, e, 1, 2, 3, 4), "|"); got != "Error|Tarea||" {
		t.Errorf("tipos = %q", got)
	}
	said := strings.Join(r.Omitted, "\n")
	if !strings.Contains(said, "sin tipo") || !strings.Contains(said, "«Epic»") || strings.ContainsRune(said, '\u202e') {
		t.Errorf("resumen = %q", said)
	}
	have, err := e.svc.Types(context.Background(), e.cp.OrgID)
	if err != nil || len(have) != 3 {
		t.Errorf("no se crean tipos: %v %v", have, err)
	}
}

func TestGitHubTraeElTipo(t *testing.T) {
	e := setup(t)
	at := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	for n, kind := range []string{"Bug", "tarea", "Ep\u202eic", ""} {
		i := ghIssue(n+1, "open", "", "x", 0, at.Add(time.Duration(n)*time.Hour), at.Add(time.Duration(n)*time.Hour))
		if kind != "" {
			i["type"] = map[string]any{"name": kind}
		}
		e.fake.issues = append(e.fake.issues, i)
	}
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 4 {
		t.Fatalf("resumen = %+v", r)
	}
	checkTypes(t, e, r)
	// El tipo no mueve las fechas del origen.
	i1, err := e.svc.Load(context.Background(), e.cp, 1)
	if err != nil || !i1.UpdatedAt.Equal(at) {
		t.Errorf("fecha: %v %v", i1.UpdatedAt, err)
	}
}

func TestGitLabTraeElTipo(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	at := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	for n, kind := range []string{"incident", "task", "issue", "test_case"} {
		i := glIssue(n+1, "opened", "x", 0, at.Add(time.Duration(n)*time.Hour), at.Add(time.Duration(n)*time.Hour))
		i["issue_type"] = kind
		f.issues = append(f.issues, i)
	}
	r := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 4 {
		t.Fatalf("resumen = %+v", r)
	}
	if got := strings.Join(typeNames(t, e, 1, 2, 3, 4), "|"); got != "|Tarea||" {
		t.Errorf("tipos = %q", got)
	}
	if said := strings.Join(r.Omitted, "\n"); !strings.Contains(said, "«Incident»") || !strings.Contains(said, "«Test case»") {
		t.Errorf("resumen = %q", said)
	}
}

func TestCSVTraeElTipo(t *testing.T) {
	e := setup(t)
	f, err := issueimport.ReadCSV("jira.csv", []byte("Summary,Issue Type\nuno,Bug\ndos,Task\ntres,Ep\u202eic\ncuatro,\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := f.Propose()
	if m.Type != 1 {
		t.Fatalf("columna propuesta = %d", m.Type)
	}
	p, err := f.Preview(m, time.Now())
	if err != nil || len(p.Types) != 3 || p.Types[2] != (issueimport.CSVType{Name: "Epic", Rows: 1}) {
		t.Fatalf("vista previa = %+v %v", p.Types, err)
	}
	src, err := f.Source(m, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.mgr.ImportIssues(context.Background(), src, e.cp, true, "ana", uuid.Nil, nil, nil)
	if err != nil || r.Created != 4 {
		t.Fatalf("resumen = %+v %v", r, err)
	}
	checkTypes(t, e, r)
}
