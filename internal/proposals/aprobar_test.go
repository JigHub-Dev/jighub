package proposals_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Lo retenido por una zona se vuelve a mirar al aprobarlo (aprobar.go). Lo que más importa: que aprobar no meta nada que
// «Unir» no metería ahora mismo.

// retain pulsa «Unir» como diego y deja la unión esperando a una zona protegida. ctx lleva el motivo o la credencial.
func (e *autoEnv) retain(ctx context.Context) {
	e.t.Helper()
	e.tj.holdBy = "A7"
	res, err := e.svc.Merge(ctx, e.p, "/equipo/app", e.diego, e.pr.Number, 1)
	if err != nil || !res.Pending {
		e.t.Fatalf("debía quedar retenida: %+v %v", res, err)
	}
}

// approving pregunta lo que pregunta aprobar A7 y hace con la respuesta lo que haría approvals.Decide; devuelve el porqué.
func (e *autoEnv) approving() string {
	e.t.Helper()
	g, err := e.svc.BeforeApproval(e.ctx, e.p, jigd.Approval{ID: "A7", State: "pending"})
	if err != nil {
		e.t.Fatal(err)
	}
	if g.Why != "" && g.Refused != nil {
		g.Refused(e.ctx)
	}
	if g.Release != nil {
		g.Release()
	}
	return g.Why
}

// refused comprueba que no puede entrar por want y que la propuesta quedó lista para volver a unir, diciendo por qué.
func (e *autoEnv) refused(want string) {
	e.t.Helper()
	if why := e.approving(); !strings.Contains(why, want) {
		e.t.Fatalf("no debía poder entrar (%q): %q", want, why)
	}
	if pr := e.now(); pr.State != proposals.StateOpen || pr.PendingApproval != "" {
		e.t.Fatalf("queda abierta y sin esperar: %+v", pr)
	}
	var said string
	if err := e.pool.QueryRow(e.ctx, "select data->>'message' from conv_events where kind = 'proposal_merge_blocked'").Scan(&said); err != nil || !strings.Contains(said, want) {
		e.t.Fatalf("la conversación dice por qué: %q %v", said, err)
	}
}

func TestAprobarZonaSinCambiosEntra(t *testing.T) {
	e := newAutoEnv(t)
	e.retain(e.ctx)
	for range 2 { // suelta los cerrojos: se puede volver a preguntar
		if why := e.approving(); why != "" {
			t.Fatalf("nada cambió: %q", why)
		}
	}
	if pr := e.now(); pr.PendingApproval != "A7" {
		t.Fatalf("sigue esperando hasta que jig decida: %+v", pr)
	}
}

func TestAprobarZonaConCambiosPedidosDespuesNoEntra(t *testing.T) {
	e := newAutoEnv(t)
	e.svc.SetHub(notify.New(e.queries(), nil, nil))
	e.retain(e.ctx)
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "espera, falta una prueba")
	e.refused("@carmen")
	for _, u := range []store.User{e.diego, e.ana} {
		if got := e.titles(u); !strings.Contains(got, "no entró al aprobarse") {
			t.Fatalf("aviso a %s: %q", u.Handle, got)
		}
	}
	// Se puede volver a unir, con las reglas de siempre: ahora hay cambios pedidos y hace falta el motivo.
	if err := e.merge(1); err == nil || !strings.Contains(err.Error(), "Hay cambios pedidos") {
		t.Fatalf("volver a unir: %v", err)
	}
	e.retain(proposals.WithOverride(e.ctx, "urge"))
}

func TestAprobarZonaElMotivoSoloCubreLoQueHabia(t *testing.T) {
	e := newAutoEnv(t)
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, e.queries(), e.p, eva, "maintainer")
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	e.retain(proposals.WithOverride(e.ctx, "el arreglo urge"))
	if why := e.approving(); why != "" {
		t.Fatalf("lo que había lo cubre el motivo: %q", why)
	}
	e.mustReview(eva, 1, proposals.VerdictChanges, "yo tampoco lo veo")
	e.refused("solo cubre los que había entonces")
}

func TestAprobarZonaVuelveAMirarLasReglas(t *testing.T) {
	for name, c := range map[string]struct {
		happen func(*autoEnv)
		want   string
	}{
		"visto bueno exigido": {func(e *autoEnv) { e.require(false) }, "visto bueno"},
		"hilo sin resolver": {func(e *autoEnv) {
			if err := e.svc.SetRequireResolved(e.ctx, e.p, true); err != nil {
				e.t.Fatal(err)
			}
			sub := proposals.Subject(conv.Project{ID: e.p.ID, OrgID: e.p.OrgID, Slug: e.p.Slug, OrgSlug: "equipo"}, e.pr.Number)
			if _, err := e.cs.AddComment(e.ctx, sub, conv.User(e.carmen.ID, "carmen"), conv.CommentInput{Body: "¿y esto?",
				Anchor: &conv.Anchor{Tx: 1, Path: "main.go", Side: "new", Line: 1, Ctx: []conv.CtxLine{{Op: "+", New: 1, Text: "package main // hola", Sel: true}}}}); err != nil {
				e.t.Fatal(err)
			}
		}, "sin resolver"},
		"la verificación previa la revirtió": {func(e *autoEnv) {
			e.tj.trees[tproj("propuesta/1")][e.tj.tips[tproj("propuesta/1")]]["main.go"] = "package main\n"
		}, "ya no tiene la versión"},
		"quien unió perdió el rol": {func(e *autoEnv) { setRole(e.t, e.queries(), e.p, e.diego, "reader") }, "ya no puede unir"},
		"su cuenta está desactivada": {func(e *autoEnv) {
			if err := e.q.SetUserDisabled(e.ctx, store.SetUserDisabledParams{ID: e.diego.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				e.t.Fatal(err)
			}
		}, "desactivada"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			e.retain(e.ctx)
			c.happen(e)
			e.refused(c.want)
		})
	}
}

func TestAprobarZonaVuelveAMirarElToken(t *testing.T) {
	e := newAutoEnv(t)
	row, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: e.diego.ID, Name: "unir", Prefix: "jh_prueba", TokenHash: []byte("hash-unir"),
		Permissions: []string{"project.read", "project.comment", "project.propose", "project.land"}, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	actor := authz.ActorOf(e.diego).WithToken(tokens.ScopeOf(row))
	e.retain(authz.WithActor(e.ctx, func() authz.Actor { return actor }))
	if why := e.approving(); why != "" {
		t.Fatalf("el token sigue vivo: %q", why)
	}
	if _, err := e.q.RevokeToken(e.ctx, store.RevokeTokenParams{ID: row.ID, UserID: e.diego.ID, RevokedBy: &e.diego.ID}); err != nil {
		t.Fatal(err)
	}
	e.refused("revocado")
}

// Una aplicación conectada o una credencial de CI no están entre los tokens: se vuelve a mirar la cuenta con el alcance de entonces.
func TestAprobarZonaConCredencialDeAplicacion(t *testing.T) {
	e := newAutoEnv(t)
	app := authz.ActorOf(e.diego).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}})
	e.retain(authz.WithActor(e.ctx, func() authz.Actor { return app }))
	if why := e.approving(); why != "" {
		t.Fatalf("la cuenta aún puede: %q", why)
	}
	setRole(t, e.queries(), e.p, e.diego, "reader")
	e.refused("ya no puede unir")
}

func TestAprobarZonaDeUnirCuandoPase(t *testing.T) {
	for name, c := range map[string]struct {
		happen func(*autoEnv)
		want   string
	}{
		// Sin visto bueno exigido, a mano se podría con motivo; sola, nunca.
		"piden cambios":         {func(e *autoEnv) { e.mustReview(e.carmen, 1, proposals.VerdictChanges, "no") }, "Hay cambios pedidos"},
		"la verificación falla": {func(e *autoEnv) { e.tj.trunks["propuesta/1"].incident = true }, "la verificación previa falló"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			e.mustAsk()
			e.green(2)
			e.tj.holdBy = "A7"
			e.mustRun()
			if pr := e.now(); pr.PendingApproval != "A7" {
				t.Fatalf("retenida: %+v", pr)
			}
			c.happen(e)
			e.refused(c.want)
		})
	}
}

func TestAprobarZonaSinNadaAnotado(t *testing.T) {
	e := newAutoEnv(t)
	ask := func(motive string) string {
		t.Helper()
		g, err := e.svc.BeforeApproval(e.ctx, e.p, jigd.Approval{ID: "A9", State: "pending", Motive: motive})
		if err != nil {
			t.Fatal(err)
		}
		if g.Release != nil {
			g.Release()
		}
		return g.Why
	}
	if why := ask("un cambio cualquiera"); why != "" {
		t.Fatalf("lo que no es una unión pasa: %q", why)
	}
	if why := ask("Unir x (propuesta #1 de @ana, unida por @diego)"); !strings.Contains(why, "no tiene anotado") {
		t.Fatalf("una unión sin anotar no se aprueba a ciegas: %q", why)
	}
}

// Si jighub se corta entre rechazar en jig y anotarlo, el vigilante lo anota igual.
func TestAprobarZonaRechazadaSinAnotarLaAnotaElVigilante(t *testing.T) {
	e := newAutoEnv(t)
	e.retain(e.ctx)
	e.tj.approvals["A7"] = jigd.Approval{ID: "A7", State: "rejected", Decision: &jigd.ApprovalDecision{By: "carmen", Reason: "jighub no lo dejó entrar al aprobarlo: falta el visto bueno"}}
	if changed, err := e.svc.Reconcile(e.ctx, e.p); err != nil || len(changed) != 1 {
		t.Fatalf("Reconcile: %v %v", changed, err)
	}
	var said string
	if err := e.pool.QueryRow(e.ctx, "select data->>'message' from conv_events where kind = 'proposal_merge_blocked'").Scan(&said); err != nil || said != "falta el visto bueno" {
		t.Fatalf("la conversación: %q %v", said, err)
	}
}
