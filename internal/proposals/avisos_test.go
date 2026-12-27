package proposals_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

type avisosEnv struct {
	ctx             context.Context
	pool            *pgxpool.Pool
	q               store.Querier
	svc             *proposals.Service
	cs              *conv.Service
	p               store.Project
	owner, ana, bea store.User
	fj              *fakeJig
}

func newAvisosEnv(t *testing.T) *avisosEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(h, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role})
		}
		return u
	}
	e := &avisosEnv{ctx: ctx, pool: pool, q: q, p: p, owner: mk("carmen", "owner"), ana: mk("ana", ""), bea: mk("bea", "")}
	fj := newFake(t)
	fj.seed("app", map[string]string{"README.md": "# app\n"})
	e.fj = fj
	e.cs = conv.New(pool, q)
	e.svc = proposals.New(pool, q, fj, e.cs, trunks.New(q, noTrunks{}))
	e.cs.Register(e.svc.Kind())
	e.svc.SetHub(notify.New(q, nil, nil))
	e.svc.SetAccess(authz.New(q))
	return e
}

func (e *avisosEnv) inbox(t *testing.T, u store.User) []store.ListInboxRow {
	t.Helper()
	rows, err := e.q.ListInbox(e.ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func (e *avisosEnv) comment(t *testing.T, pr proposals.Proposal, by store.User, body string) {
	t.Helper()
	c, err := e.cs.AddComment(e.ctx, proposals.Subject(e.svc.Project(e.ctx, e.p), pr.Number), conv.User(by.ID, by.Handle), conv.CommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.NotifyComment(e.ctx, e.p, pr, by, c)
}

func TestProposalNoticesLinkAndComments(t *testing.T) {
	e := newAvisosEnv(t)
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Cambia el README", Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# app\n\nhola\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	// Abrirla avisa a quien aprueba, con el enlace completo y un cuerpo útil.
	in := e.inbox(t, e.owner)
	if len(in) != 1 || in[0].Href != "/equipo/app/propuestas/1" || !strings.Contains(in[0].Body, "1 archivo, +2 −0") {
		t.Fatalf("aviso de propuesta abierta: %+v", in)
	}
	if len(e.inbox(t, e.ana)) != 0 {
		t.Fatal("la autora no recibe aviso de su propia propuesta")
	}

	// Un comentario de quien aprueba avisa a la autora, no a quien comenta.
	e.comment(t, pr, e.owner, "¿Puedes explicar el saludo?")
	in = e.inbox(t, e.ana)
	if len(in) != 1 || in[0].Kind != "propuesta" || !strings.Contains(in[0].Title, "@carmen comentó en tu propuesta #1") || !strings.HasPrefix(in[0].Href, "/equipo/app/propuestas/1#c-") {
		t.Fatalf("aviso de comentario a la autora: %+v", in)
	}
	// Quien comenta no recibe nada de lo suyo y, como ya contestó, el aviso de propuesta abierta deja de estar pendiente.
	if n, _ := e.q.CountOpenNotifications(e.ctx, e.owner.ID); n != 0 {
		t.Fatalf("quien contesta no la tiene pendiente: %d", n)
	}
	for _, r := range e.inbox(t, e.owner) {
		if strings.Contains(r.Title, "comentó") || strings.Contains(r.Title, "@carmen") {
			t.Fatalf("quien comenta no recibe el suyo: %+v", r)
		}
	}

	// Otro comentario seguido suma al mismo aviso.
	e.comment(t, pr, e.bea, "A mí también me gustaría saberlo")
	if in = e.inbox(t, e.ana); len(in) != 1 || in[0].Count != 2 {
		t.Fatalf("un aviso por hilo: %+v", in)
	}

	// Si comenta la autora, avisa a quienes aprueban y no a ella.
	e.comment(t, pr, e.ana, "Es por consistencia")
	if in = e.inbox(t, e.owner); len(in) != 1 || in[0].Count != 1 || !strings.Contains(in[0].Title, "@ana respondió en #1") { // uno nuevo: el de abierta ya se cerró
		t.Fatalf("aviso a quien aprueba: %+v", in)
	}
	if in = e.inbox(t, e.ana); len(in) != 1 || in[0].Count != 2 {
		t.Fatalf("la autora no se avisa a sí misma: %+v", in)
	}

	// Una propuesta cerrada no avisa de comentarios.
	if err := e.svc.Close(e.ctx, e.p, e.owner, 1, "manual", ""); err != nil {
		t.Fatal(err)
	}
	closed, _ := e.svc.Get(e.ctx, e.p, 1)
	e.comment(t, closed, e.owner, "ya cerrada")
	if in = e.inbox(t, e.ana); strings.Contains(in[0].Title, "ya cerrada") || !strings.Contains(in[0].Title, "cerró tu propuesta") {
		t.Fatalf("tras cerrar, el último aviso es el cierre: %+v", in)
	}
}

// ago retrocede la actividad de una propuesta: su fecha de edición, sus comentarios y el aviso de falta de movimiento.
func (e *avisosEnv) ago(t *testing.T, number int, days int) {
	t.Helper()
	d := fmt.Sprintf("%d days", days)
	for _, sql := range []string{
		"UPDATE proposals SET updated_at = now() - $2::interval, created_at = now() - $2::interval WHERE project_id = $1 AND number = " + fmt.Sprint(number),
		"UPDATE conv_comments SET created_at = now() - $2::interval WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '" + fmt.Sprint(number) + "'",
	} {
		if _, err := e.pool.Exec(e.ctx, sql, e.p.ID, d); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *avisosEnv) notice(t *testing.T, number int, days int) {
	t.Helper()
	if _, err := e.pool.Exec(e.ctx, "UPDATE proposals SET stale_noticed_at = now() - $3::interval WHERE project_id = $1 AND number = $2", e.p.ID, number, fmt.Sprintf("%d days", days)); err != nil {
		t.Fatal(err)
	}
}

// Un proyecto archivado es de solo lectura: el repaso ni avisa ni cierra, tampoco a la que ya estaba avisada.
func TestCloseStaleLeavesArchivedProjectAlone(t *testing.T) {
	e := newAvisosEnv(t)
	mkp := func(title string) proposals.Proposal {
		pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: title, Files: []proposals.FileInput{{Path: "docs/" + title + ".md", Content: []byte("x\n")}}})
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	quiet, warned := mkp("quieta"), mkp("avisada")
	e.ago(t, quiet.Number, 31)
	e.ago(t, warned.Number, 60)
	e.notice(t, warned.Number, 20)
	archived, err := e.q.ArchiveProject(e.ctx, store.ArchiveProjectParams{ID: e.p.ID, ArchivedBy: &e.owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	if w, c, err := e.svc.CloseStale(e.ctx, archived); err != nil || w != 0 || c != 0 {
		t.Fatalf("archivado: avisadas=%d cerradas=%d %v", w, c, err)
	}
	if got, err := e.svc.Get(e.ctx, archived, warned.Number); err != nil || got.State != proposals.StateOpen {
		t.Fatalf("la avisada sigue abierta: %+v %v", got, err)
	}
}

func TestCloseStaleWarnsThenCloses(t *testing.T) {
	e := newAvisosEnv(t)
	mkp := func(title string) proposals.Proposal {
		pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: title, Files: []proposals.FileInput{{Path: "docs/" + title + ".md", Content: []byte("x\n")}}})
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	quiet, active, fresh := mkp("quieta"), mkp("activa"), mkp("reciente")
	e.ago(t, quiet.Number, 31)
	e.ago(t, active.Number, 40)
	e.comment(t, active, e.owner, "sigo mirándola") // comentario de hoy: cuenta como actividad

	// A los 30 días sin actividad se avisa a la autora (solo a la quieta); no se cierra.
	warned, closed, err := e.svc.CloseStale(e.ctx, e.p)
	if err != nil || warned != 1 || closed != 0 {
		t.Fatalf("primer repaso: avisadas=%d cerradas=%d %v", warned, closed, err)
	}
	var titles []string
	for _, n := range e.inbox(t, e.ana) {
		titles = append(titles, n.Title)
	}
	if got := strings.Join(titles, "|"); !strings.Contains(got, "Sin movimiento hace 31 días: #1 quieta") || strings.Contains(got, "#3") {
		t.Fatalf("avisos de la autora: %s", got)
	}
	if w, c, _ := e.svc.CloseStale(e.ctx, e.p); w != 0 || c != 0 {
		t.Fatalf("repasar otra vez no repite el aviso ni cierra antes de plazo: %d %d", w, c)
	}

	// 14 días después sin nada nuevo, se cierra con reason stale y avisa a la autora; la conversación lleva el evento.
	e.notice(t, quiet.Number, 14)
	warned, closed, err = e.svc.CloseStale(e.ctx, e.p)
	if err != nil || closed != 1 {
		t.Fatalf("segundo repaso: avisadas=%d cerradas=%d %v", warned, closed, err)
	}
	got, _ := e.svc.Get(e.ctx, e.p, quiet.Number)
	if got.State != proposals.StateClosed || got.CloseReason != "stale" || got.ClosedBy != "jighub" {
		t.Fatalf("propuesta cerrada: %+v", got)
	}
	if st, _ := e.svc.Get(e.ctx, e.p, active.Number); st.State != proposals.StateOpen {
		t.Fatal("la que tuvo un comentario reciente sigue abierta")
	}
	if st, _ := e.svc.Get(e.ctx, e.p, fresh.Number); st.State != proposals.StateOpen {
		t.Fatal("la reciente sigue abierta")
	}
	cv, err := e.cs.Load(e.ctx, proposals.Subject(e.svc.Project(e.ctx, e.p), quiet.Number), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, en := range cv.Entries {
		if en.Event != nil {
			kinds = append(kinds, en.Event.Kind+":"+fmt.Sprint(en.Event.Data["reason"]))
		}
	}
	if !strings.Contains(strings.Join(kinds, " "), "proposal_closed:stale") || !strings.Contains(strings.Join(kinds, " "), "proposal_stale:") {
		t.Fatalf("eventos de la conversación: %v", kinds)
	}
	if in := e.inbox(t, e.ana); !strings.Contains(in[0].Title, "Se cerró por falta de movimiento: #1 quieta") || in[0].Href != "/equipo/app/propuestas/1" {
		t.Fatalf("aviso del cierre: %+v", in[0])
	}

	// Actividad tras el aviso cancela el cierre: la «activa» fue avisada hace 20 días, pero tuvo un comentario después.
	e.ago(t, active.Number, 50)
	e.notice(t, active.Number, 20)
	e.comment(t, active, e.owner, "¿alguna novedad?")
	if _, c, _ := e.svc.CloseStale(e.ctx, e.p); c != 0 {
		t.Fatal("con actividad posterior al aviso no se cierra")
	}

	// Reabrir borra el aviso y reinicia el plazo; con el cierre desactivado no pasa nada.
	if err := e.svc.Reopen(e.ctx, e.p, authz.ActorOf(e.owner), quiet.Number); err != nil {
		t.Fatal(err)
	}
	if w, c, _ := e.svc.CloseStale(e.ctx, e.p); w != 0 || c != 0 {
		t.Fatalf("reabierta hoy: sin avisos ni cierres: %d %d", w, c)
	}
	e.ago(t, fresh.Number, 90)
	if err := e.svc.SaveStaleSettings(e.ctx, e.p, proposals.StaleSettings{Enabled: false, Days: 30, CloseDays: 14}); err != nil {
		t.Fatal(err)
	}
	if w, c, _ := e.svc.CloseStale(e.ctx, e.p); w != 0 || c != 0 {
		t.Fatalf("desactivado: %d %d", w, c)
	}
	// Con 60 días de plazo la de 90 días se avisa; con 100 no.
	if err := e.svc.SaveStaleSettings(e.ctx, e.p, proposals.StaleSettings{Enabled: true, Days: 100, CloseDays: 3}); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := e.svc.CloseStale(e.ctx, e.p); w != 0 {
		t.Fatalf("plazo de 100 días: no se avisa a una de 90: %d", w)
	}
	if err := e.svc.SaveStaleSettings(e.ctx, e.p, proposals.StaleSettings{Enabled: true, Days: 60, CloseDays: 3}); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := e.svc.CloseStale(e.ctx, e.p); w != 1 {
		t.Fatalf("plazo de 60 días: se avisa a la de 90: %d", w)
	}
	if err := e.svc.SaveStaleSettings(e.ctx, e.p, proposals.StaleSettings{Enabled: true, Days: 3, CloseDays: 3}); !proposals.IsUserError(err) {
		t.Fatalf("un plazo menor de 7 días se rechaza: %v", err)
	}
}
