package issueimport_test

// Del CSV, lo que va con cada issue: fecha de cierre, comentarios y asignados (docs/diseno/importar-issues-csv.md).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const csvConHilo = "Summary,Status,Assignee,Created,Resolved,Comment,Comment\n" +
	"uno,Done,carla,2024-03-05,2024-04-01,05/Mar/24 3:04 PM;jsmith;hola @ana y #1,06/Mar/24 10:00 AM;bob;segundo\n" +
	"dos,Open,dani,2024-03-05,,sin fecha,\n" +
	"tres,Open,\"Pérez, Juan\",2024-03-05,,,\n" +
	"cuatro,Open,carla@example.com,2024-03-05,,,\n"

func TestCSVCierreComentariosYAsignados(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	users := map[string]uuid.UUID{}
	for _, h := range []string{"carla", "dani"} {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		users[h] = u.ID
	}
	// Solo carla es miembro: dani tiene cuenta y no puede quedar asignado, ni emparejándolo a mano.
	e.conv.Member = func(_ context.Context, user, _ uuid.UUID) bool { return user == users["carla"] }

	run := func(people map[string]string) issueimport.Run {
		t.Helper()
		f, err := issueimport.ReadCSV("jira.csv", []byte(csvConHilo))
		if err != nil {
			t.Fatal(err)
		}
		m := f.Propose()
		if len(m.Closed) != 1 || len(m.Assignees) != 1 || len(m.Comments) != 2 {
			t.Fatalf("columnas = %+v", m)
		}
		m.People = people
		p, err := f.Preview(m, time.Now())
		if err != nil || p.Ready != 4 || p.Comments != 3 || len(p.People) != 4 {
			t.Fatalf("vista previa = %+v %v", p, err)
		}
		src, err := f.Source(m, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.mgr.ImportIssues(ctx, src, e.cp, true, "ana", uuid.Nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := run(map[string]string{"Pérez, Juan": "dani"})
	if r.Created != 4 || r.Comments != 3 || r.Failed != 0 {
		t.Fatalf("resumen = %+v", r)
	}
	said := strings.Join(r.Omitted, "\n")
	for _, want := range []string{"de 3 issues", "«dani»", "«Pérez, Juan»", "«carla@example.com»"} {
		if !strings.Contains(said, want) {
			t.Errorf("el resumen no dice %q: %s", want, said)
		}
	}

	one, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if one.ClosedAt == nil || one.ClosedAt.UTC().Format("2006-01-02") != "2024-04-01" || one.CloseReason != issues.Resolved {
		t.Errorf("cierre = %v %q", one.ClosedAt, one.CloseReason)
	}
	if len(one.Assignees) != 1 || one.Assignees[0].Name != "carla" {
		t.Errorf("asignados = %+v", one.Assignees)
	}
	for n := 2; n <= 4; n++ {
		i, err := e.svc.Load(ctx, e.cp, n)
		if err != nil || len(i.Assignees) != 0 {
			t.Errorf("issue %d: %v %+v", n, err, i.Assignees)
		}
	}
	sub := issues.Subject(e.cp, 1)
	rows, err := e.q.ListComments(ctx, store.ListCommentsParams{ProjectID: e.cp.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		t.Fatal(err)
	}
	var got []store.ConvComment
	for _, c := range rows {
		if c.Role == "comment" {
			got = append(got, c)
		}
	}
	if len(got) != 2 || got[0].AuthorName != "ana" || got[0].CreatedAt.Time.Format("2006-01-02") != "2024-03-05" {
		t.Fatalf("comentarios = %+v", got)
	}
	for _, want := range []string{"Autor en el origen: `jsmith`", "Escrito allí el 2024-03-05", `\@ana`, `\#1`} {
		if !strings.Contains(got[0].Body, want) {
			t.Errorf("falta %q en %q", want, got[0].Body)
		}
	}
	// Ni siquiera a quien quedó asignado se le avisa.
	for h, id := range users {
		if n, err := e.q.CountUnreadNotices(ctx, &id); err != nil || n != 0 {
			t.Errorf("avisos de %s: %d %v", h, n, err)
		}
	}
	if again := run(nil); again.Created != 0 || again.Unchanged != 4 || again.Comments != 0 {
		t.Errorf("repetir = %+v", again)
	}
}
