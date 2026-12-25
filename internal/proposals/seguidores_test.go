package proposals_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// kinds son los tipos de aviso de conversación que tiene u, ordenados.
func (e *avisosEnv) kinds(t *testing.T, u store.User) []string {
	t.Helper()
	rows, err := e.q.ListNoticesForUser(e.ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Kind)
	}
	slices.Sort(out)
	return out
}

func (e *avisosEnv) wantKinds(t *testing.T, u store.User, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := e.kinds(t, u); !slices.Equal(got, want) {
		t.Fatalf("avisos de @%s: %v, se esperaban %v", u.Handle, got, want)
	}
}

func (e *avisosEnv) proposeFile(t *testing.T, by store.User, path string) proposals.Proposal {
	t.Helper()
	pr, err := e.svc.Create(e.ctx, e.p, by, proposals.Input{Title: "Cambia " + path, Files: []proposals.FileInput{{Path: path, Content: []byte("hola\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func (e *avisosEnv) version(t *testing.T, pr proposals.Proposal, by store.User, content string) {
	t.Helper()
	if _, err := e.svc.AddRevision(e.ctx, e.p, by, pr.Number, proposals.Input{BaseTx: pr.BaseTx, Files: []proposals.FileInput{{Path: "nota.md", Content: []byte(content)}}}); err != nil {
		t.Fatal(err)
	}
}

func (e *avisosEnv) setFollow(t *testing.T, pr proposals.Proposal, u store.User, state string) {
	t.Helper()
	if err := e.svc.SetFollow(e.ctx, e.p, pr.Number, u.ID, state); err != nil {
		t.Fatal(err)
	}
}

func (e *avisosEnv) wantFollow(t *testing.T, pr proposals.Proposal, u store.User, state string) {
	t.Helper()
	f, err := e.svc.FollowState(e.ctx, e.p, pr.Number, u.ID)
	if err != nil || f.State != state {
		t.Fatalf("seguimiento de @%s: %q (%v), se esperaba %q", u.Handle, f.State, err, state)
	}
}

func TestSeguirPropuestaAvisaSinDuplicar(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.wantFollow(t, pr, e.ana, conv.SubSubscribed)
	e.wantFollow(t, pr, e.bea, "")

	e.comment(t, pr, e.bea, "Me interesa")
	e.wantFollow(t, pr, e.bea, conv.SubSubscribed)
	e.wantKinds(t, e.bea)
	e.wantKinds(t, e.ana) // como autora ya recibe el aviso de su propuesta: no otro por seguirla

	e.version(t, pr, e.ana, "dos\n")
	e.wantKinds(t, e.bea, conv.NoticeFollowVersion)
	e.wantKinds(t, e.ana)

	// Sin leer, varios comentarios son un solo aviso.
	e.comment(t, pr, e.owner, "Uno")
	e.comment(t, pr, e.owner, "Otro")
	e.wantKinds(t, e.bea, conv.NoticeFollowVersion, conv.NoticeFollowComment)

	if err := e.svc.Close(e.ctx, e.p, e.ana, pr.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	e.wantKinds(t, e.bea, conv.NoticeFollowVersion, conv.NoticeFollowComment, conv.NoticeFollowClosed)
	e.wantKinds(t, e.ana)
}

func TestSeguirPropuestaUnidaYMencion(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")

	// La mención ya avisa de ese comentario.
	e.comment(t, pr, e.owner, "@bea mira esto")
	e.wantKinds(t, e.bea, "mention")

	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.owner, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number)); err != nil {
		t.Fatal(err)
	}
	e.wantKinds(t, e.bea, "mention", conv.NoticeFollowMerged)
	if slices.Contains(e.kinds(t, e.ana), conv.NoticeFollowMerged) {
		t.Fatal("la autora ya tiene su aviso de propuesta unida")
	}
}

func TestSeguirPropuestaSinPermisoNoAvisa(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")
	e.cs.CanUserRead = func(_ context.Context, userID, _ uuid.UUID) bool { return userID != e.bea.ID }

	e.version(t, pr, e.ana, "dos\n")
	e.comment(t, pr, e.owner, "Sigue")
	if err := e.svc.Close(e.ctx, e.p, e.ana, pr.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	e.wantKinds(t, e.bea)
}

func TestSeguirPropuestaConBloqueoNoAvisa(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")
	if err := e.q.BlockUser(e.ctx, store.BlockUserParams{BlockerID: e.bea.ID, BlockedID: e.owner.ID}); err != nil {
		t.Fatal(err)
	}
	e.comment(t, pr, e.owner, "Hola")
	e.wantKinds(t, e.bea)
}

func TestSilenciarPropuesta(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.setFollow(t, pr, e.bea, conv.SubMuted)

	// Comentar no quita el silencio y lo suyo no llega.
	e.comment(t, pr, e.bea, "Una vez")
	e.wantFollow(t, pr, e.bea, conv.SubMuted)
	e.version(t, pr, e.ana, "dos\n")
	e.comment(t, pr, e.owner, "Otra")
	e.wantKinds(t, e.bea)

	// Lo dirigido a la persona llega, salvo que elija callarlo también.
	e.comment(t, pr, e.owner, "@bea mira")
	e.wantKinds(t, e.bea, "mention")
	e.setFollow(t, pr, e.bea, conv.SubMutedAll)
	e.comment(t, pr, e.owner, "@bea otra vez")
	e.wantKinds(t, e.bea, "mention")
}

func TestPedirRevisionSigueYRespetaElSilencio(t *testing.T) {
	e := newAvisosEnv(t)
	ask := func(pr proposals.Proposal) {
		if _, err := e.svc.AskReview(e.ctx, e.p, pr, e.ana, e.owner); err != nil {
			t.Fatal(err)
		}
	}
	first := e.proposeFile(t, e.ana, "a.md")
	ask(first)
	e.wantFollow(t, first, e.owner, conv.SubSubscribed)
	e.wantKinds(t, e.owner, "review_request")

	second := e.proposeFile(t, e.ana, "b.md")
	e.setFollow(t, second, e.owner, conv.SubMuted)
	ask(second)
	e.wantKinds(t, e.owner, "review_request", "review_request")

	third := e.proposeFile(t, e.ana, "c.md")
	e.setFollow(t, third, e.owner, conv.SubMutedAll)
	ask(third)
	e.wantKinds(t, e.owner, "review_request", "review_request")
}

func TestSilenciarPropuestaPropia(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.setFollow(t, pr, e.ana, conv.SubMuted)
	e.comment(t, pr, e.owner, "¿Seguro?")
	if in := e.inbox(t, e.ana); len(in) != 0 {
		t.Fatalf("silenciada, ni su propia propuesta le avisa: %+v", in)
	}
}

// Lo pendiente de una revisión por lotes no avisa hasta publicarse.
func TestComentarioPendienteNoAvisa(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")
	before := len(e.inbox(t, e.ana))
	e.svc.NotifyComment(e.ctx, e.p, pr, e.owner, store.ConvComment{ID: uuid.New(), Body: "borrador", PendingBy: &e.owner.ID})
	e.wantKinds(t, e.bea)
	if len(e.inbox(t, e.ana)) != before {
		t.Fatal("un comentario pendiente no avisa a la autora")
	}
}

// La función que usan otras partes (el visto bueno): respeta a quien actúa y a los excluidos.
func TestNotifyFollowersExcluye(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")
	actor := conv.User(e.owner.ID, e.owner.Handle)
	if err := e.svc.NotifyFollowers(e.ctx, e.p, pr.Number, actor, proposals.FollowApproved, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.NotifyFollowers(e.ctx, e.p, pr.Number, actor, proposals.FollowApproved); err != nil {
		t.Fatal(err)
	}
	e.wantKinds(t, e.bea, conv.NoticeFollowApproved) // sin leer no se apila
	e.wantKinds(t, e.ana, conv.NoticeFollowApproved) // excluida la primera vez, no la segunda
}

// Con el proyecto en silencio, lo que se sigue a mano llega a la bandeja pero no sale por correo.
func TestNotifyFollowersProyectoEnSilencio(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.proposeFile(t, e.ana, "nota.md")
	e.comment(t, pr, e.bea, "Me interesa")
	for _, q := range []string{
		`UPDATE users SET email = 'bea@example.com' WHERE id = $1`,
		`INSERT INTO project_subscriptions (user_id, project_id, level) SELECT $1, id, 'silencio' FROM projects`,
	} {
		if _, err := e.pool.Exec(e.ctx, q, e.bea.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.NotifyFollowers(e.ctx, e.p, pr.Number, conv.User(e.owner.ID, e.owner.Handle), proposals.FollowApproved); err != nil {
		t.Fatal(err)
	}
	e.wantKinds(t, e.bea, conv.NoticeFollowApproved)
	rows, err := e.q.ListPendingNoticeMail(e.ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.UserID == e.bea.ID {
			t.Fatalf("salió por correo: %s", r.Kind)
		}
	}
}
