package review_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

type jigNotes struct {
	down  bool
	calls [][]string
}

func (j *jigNotes) Note(_ context.Context, project string, _ uint64, kind, text, by string) (string, error) {
	if j.down {
		return "", errors.New("jigd no responde")
	}
	j.calls = append(j.calls, []string{"note", project, kind, text, by})
	return "N1", nil
}

func (j *jigNotes) ResolveNote(_ context.Context, project, id, by string) error {
	j.calls = append(j.calls, []string{"resolve", project, id, by})
	return nil
}

// La revisión deja en jig una nota a nombre de quien la escribe y resolver el reparo la cierra; si jig no está, queda solo aquí.
func TestCopiaEnJig(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 3, Parent: 2, Kind: "land", Agent: "robot", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	svc := review.New(q, conv.New(pool, q))
	jig := &jigNotes{}
	svc.Jig, svc.BaseURL = jig, "https://hub.test/"
	actor := conv.User(ana.ID, "ana")

	ok, err := svc.Add(ctx, proj, "jighub", 3, actor, "ok", "bien, con un secreto que luego borraré")
	if err != nil {
		t.Fatal(err)
	}
	r, err := svc.Add(ctx, proj, "jighub", 3, actor, "concern", "Falta la prueba")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Resolve(ctx, proj, "jighub", r.ID, actor, "arreglado"); err != nil {
		t.Fatal(err)
	}
	// Van quién, el resultado y el enlace; el texto, nunca.
	link := ": https://hub.test/equipo/jighub/cambio/3/revision#rev-"
	want := [][]string{
		{"note", "jighub", "review-ok", "Visto bueno" + link + ok.ID.String(), "ana"},
		{"note", "jighub", "review-concern", "Con reparos" + link + r.ID.String(), "ana"},
		{"resolve", "jighub", "N1", "ana"},
	}
	if len(jig.calls) != len(want) {
		t.Fatalf("llamadas a jig: %q", jig.calls)
	}
	for i := range want {
		for k := range want[i] {
			if jig.calls[i][k] != want[i][k] {
				t.Fatalf("llamada %d: %q, quiero %q", i, jig.calls[i], want[i])
			}
		}
	}

	jig.down = true
	if _, err := svc.Add(ctx, proj, "jighub", 3, actor, "concern", "Otra cosa"); err != nil {
		t.Fatalf("la revisión no depende de jig: %v", err)
	}
	items, err := svc.List(ctx, proj, 3)
	if err != nil || len(items) != 3 {
		t.Fatalf("revisiones: %d %v", len(items), err)
	}
	if items[0].JigNoteID != "N1" || items[2].JigNoteID != "" {
		t.Errorf("copias: %q %q", items[0].JigNoteID, items[2].JigNoteID)
	}
}
