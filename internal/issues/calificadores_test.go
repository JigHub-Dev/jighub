package issues_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

func TestCalificadoresSeLeenYVuelvenIgual(t *testing.T) {
	q := issues.ParseQuery(`is:open etiqueta:"buen primer cambio",bug -etiqueta:wontfix,dup autor:@ana,luis asignado:yo,robot -autor:bot -asignado:yo -hito:"v1, final" creado:>2026-12-01 updated:<=2026-12-10 cerrado:2026-12-01..2026-12-05 comentó:ana involucra:luis sin:responsable`)
	if !reflect.DeepEqual(q.AnyLabels, []string{"buen primer cambio,bug"}) || !reflect.DeepEqual(q.NotLabels, []string{"wontfix", "dup"}) {
		t.Fatalf("etiquetas: %+v", q)
	}
	// `sin:responsable` va después y manda sobre `asignado:`.
	if !reflect.DeepEqual(q.Authors, []string{"ana", "luis"}) || q.Author != "" || q.Assignee != "ninguno" || q.Assignees != nil {
		t.Fatalf("personas: %+v", q)
	}
	if !reflect.DeepEqual(q.NotMilestones, []string{"v1, final"}) || q.Commenter != "ana" || q.Involves != "luis" || q.Text != "" || q.TooBig {
		t.Fatalf("lo demás: %+v", q)
	}
	d := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	if q.Created != (issues.DateRange{From: d(2)}) || q.Updated != (issues.DateRange{To: d(11)}) || q.Closed != (issues.DateRange{From: d(1), To: d(6)}) {
		t.Fatalf("fechas: %+v %+v %+v", q.Created, q.Updated, q.Closed)
	}
	if again := issues.ParseQuery(q.String()); !reflect.DeepEqual(q, again) {
		t.Fatalf("no es estable:\n%+v\n%+v\n%s", q, again, q.String())
	}
}

func TestCalificadoresQueNoCambianLoDeAntes(t *testing.T) {
	// Un nombre entre comillas con coma es uno solo, el último `asignado:` manda y un hito no se parte.
	q := issues.ParseQuery(`autor:"Pérez, Ana" asignado:ana asignado:luis hito:a,b`)
	if q.Author != "Pérez, Ana" || q.Authors != nil || q.Assignee != "luis" || q.Milestone != "a,b" {
		t.Fatalf("%+v", q)
	}
	if again := issues.ParseQuery(q.String()); !reflect.DeepEqual(q, again) {
		t.Fatalf("no es estable: %+v / %+v", q, again)
	}
	// Lo que no es una fecha sigue siendo texto.
	for _, s := range []string{"creado:ayer", "creado:>", "cerrado:*..*", "actualizado:2026-13-01", "-autor:,"} {
		if got := issues.ParseQuery(s); got.Text != s || !got.Created.IsZero() || !got.Updated.IsZero() || !got.Closed.IsZero() {
			t.Errorf("%q: %+v", s, got)
		}
	}
	for s, want := range map[string]string{"orden:creado": "", "orden:actualizado": "actualizados", "sort:comentarios": "comentados"} {
		if got := issues.ParseQuery(s); got.Sort != want || got.Text != "" {
			t.Errorf("%q: %+v", s, got)
		}
	}
}

func TestYoEnListasNoTocaElOriginal(t *testing.T) {
	q := issues.ParseQuery("autor:yo,luis -asignado:me")
	if !q.UsesMe() {
		t.Fatal("no vio `yo`")
	}
	r := q.Resolve("ana")
	if !reflect.DeepEqual(r.Authors, []string{"ana", "luis"}) || !reflect.DeepEqual(r.NotAssignees, []string{"ana"}) {
		t.Fatalf("%+v", r)
	}
	if q.Authors[0] != "yo" || q.NotAssignees[0] != "me" {
		t.Fatalf("cambió el original: %+v", q)
	}
}

func TestCalificadoresTope(t *testing.T) {
	many := strings.Repeat("a,", issues.MaxValues) + "a"
	for _, s := range []string{"etiqueta:" + many, "-etiqueta:" + many, "autor:" + many, "asignado:" + many, strings.Repeat("-hito:a ", issues.MaxValues+1)} {
		if !issues.ParseQuery(s).TooBig {
			t.Errorf("%.30q: no se marcó", s)
		}
	}
	if issues.ParseQuery("autor:" + strings.Repeat("a,", issues.MaxValues)).TooBig {
		t.Error("veinte justos valen")
	}
}

func TestCalificadoresEnLaLista(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	label := func(name string) uuid.UUID {
		l, err := e.svc.Labels().Create(ctx, e.cp, false, labels.Input{Name: name, Color: "dc2626"})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	bug, ui := label("bug"), label("ui")
	m, err := e.svc.CreateMilestone(ctx, e.cp, ana, issues.MilestoneInput{Title: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []issues.CreateInput{
		{Title: "uno", LabelIDs: []uuid.UUID{bug}, MilestoneID: &m.ID, Assignees: []string{"robot"}},
		{Title: "dos", LabelIDs: []uuid.UUID{ui}, Assignees: []string{"ana"}},
		{Title: "tres"},
	} {
		if _, err := e.svc.Create(ctx, e.cp, ana, in); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Close(ctx, e.cp, 3, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	// Fechas fijas para que las pruebas no dependan del día en que corren.
	for n, month := range map[int]time.Month{1: time.January, 2: time.February, 3: time.March} {
		at := time.Date(2026, month, 10, 12, 0, 0, 0, time.UTC)
		if _, err := e.pool.Exec(ctx, `UPDATE issues SET created_at = $3::timestamptz, updated_at = $3::timestamptz + interval '1 day',
			closed_at = CASE WHEN state = 'closed' THEN $3::timestamptz + interval '2 days' END WHERE project_id = $1 AND number = $2`, e.proj.ID, n, at); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string][]int{
		"etiqueta:bug,ui":                        {2, 1},
		"etiqueta:bug etiqueta:ui":               nil,
		"-etiqueta:bug,ui":                       {3},
		"asignado:ana,robot":                     {2, 1},
		"-asignado:robot":                        {3, 2},
		"sin:responsable":                        {3},
		"autor:ana,nadie":                        {3, 2, 1},
		"-autor:ana":                             nil,
		"-hito:v1":                               {3, 2},
		"sin:hito":                               {3, 2},
		"creado:>2026-01-10":                     {3, 2},
		"creado:>=2026-01-10 creado:<2026-02-10": {1},
		"creado:2026-02-10":                      {2},
		"creado:2026-01-01..2026-02-10":          {2, 1},
		"actualizado:<=2026-01-11":               {1},
		"cerrado:2026-03-12":                     {3},
		"cerrado:*..2026-03-11":                  nil,
		"is:open cerrado:>2026-01-01":            nil,
		"autor:" + strings.Repeat("ana,", issues.MaxValues+1): nil,
	}
	for q, want := range cases {
		res, err := e.svc.List(ctx, e.cp, issues.ParseQuery(q))
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var got []int
		for _, i := range res.Items {
			got = append(got, i.Number)
		}
		if !reflect.DeepEqual(got, want) || res.Total != len(want) {
			t.Errorf("%q = %v (total %d), quiero %v", q, got, res.Total, want)
		}
	}
	// Sin proyectos legibles no sale nada, tampoco excluyendo.
	if res, err := e.svc.Search(ctx, nil, issues.ParseQuery("-autor:nadie")); err != nil || res.Total != 0 {
		t.Fatalf("sin proyectos: %+v %v", res, err)
	}
}
