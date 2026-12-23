package proposals_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// «Unir cuando pase» (automerge.go). Lo que más importa: que la unión sola nunca haga lo que «Unir» no haría ahora mismo.

// autoEnv es trunkEnv con diego, que mantiene el proyecto por un rol del propio proyecto (así se le puede quitar), y una
// propuesta de ana con su versión 1 en `propuesta/1@2`, sin verde todavía.
type autoEnv struct {
	*trunkEnv
	diego store.User
	pr    proposals.Proposal
}

func newAutoEnv(t *testing.T) *autoEnv {
	t.Helper()
	e := &autoEnv{trunkEnv: newTrunkEnv(t)}
	diego, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "diego", DisplayName: "Diego"})
	if err != nil {
		t.Fatal(err)
	}
	e.diego = diego
	setRole(t, e.queries(), e.p, diego, "maintainer")
	e.pr = e.propose("Saludo", proposals.FileInput{Path: "main.go", Content: []byte("package main // hola\n")})
	return e
}

func (e *autoEnv) queries() *store.Queries { return store.New(e.pool) }

// ask deja pedida la unión de la versión v con la cuenta u.
func (e *autoEnv) ask(u store.User, v int, actor authz.Actor) error {
	_, err := e.svc.RequestAutoMerge(e.ctx, e.p, u, e.pr.Number, proposals.AutoMergeRequest{Version: v, Title: e.pr.Title, Actor: actor})
	return err
}

func (e *autoEnv) mustAsk() {
	e.t.Helper()
	if err := e.ask(e.diego, 1, authz.ActorOf(e.diego)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *autoEnv) run(last bool) error {
	return e.svc.RunAutoMerge(context.Background(), e.p, "/equipo/app", e.pr.ID, last)
}

func (e *autoEnv) mustRun() {
	e.t.Helper()
	if err := e.run(false); err != nil {
		e.t.Fatal(err)
	}
}

func (e *autoEnv) green(tip uint64) {
	g := tip
	e.tj.trunks["propuesta/1"].green = &g
}

func (e *autoEnv) asked() bool {
	e.t.Helper()
	got, err := e.svc.AutoMergeOf(e.ctx, e.now())
	if err != nil {
		e.t.Fatal(err)
	}
	return got != nil
}

func (e *autoEnv) now() proposals.Proposal {
	e.t.Helper()
	pr, err := e.svc.Get(e.ctx, e.p, e.pr.Number)
	if err != nil {
		e.t.Fatal(err)
	}
	return pr
}

// unmerged comprueba que no se unió y que ya no queda pedida.
func (e *autoEnv) unmerged(why string) {
	e.t.Helper()
	if e.asked() {
		e.t.Fatalf("%s: la unión sigue pedida", why)
	}
	if st := e.now().State; st != proposals.StateOpen || len(e.tj.grafts) != 0 {
		e.t.Fatalf("%s: estado %s, %d injertos", why, st, len(e.tj.grafts))
	}
}

func TestUnirCuandoPaseEsperaElVerdeYUneUnaVez(t *testing.T) {
	e := newAutoEnv(t)
	e.mustAsk()
	e.mustRun()
	if !e.asked() || len(e.tj.grafts) != 0 {
		t.Fatalf("sin verde no se une ni se quita: %d injertos", len(e.tj.grafts))
	}
	e.green(2)
	e.mustRun()
	if pr := e.now(); pr.State != proposals.StateMerged || len(e.tj.grafts) != 1 {
		t.Fatalf("con verde se une: %s, %d injertos", pr.State, len(e.tj.grafts))
	}
	if e.asked() {
		t.Fatal("unida, ya no queda pedida")
	}
	e.mustRun()
	if len(e.tj.grafts) != 1 {
		t.Fatalf("repetir la evaluación no vuelve a unir: %d injertos", len(e.tj.grafts))
	}
}

func TestUnirCuandoPaseSoloQuienPuedeUnir(t *testing.T) {
	e := newAutoEnv(t)
	fuera, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err := e.ask(fuera, 1, authz.ActorOf(fuera)); err == nil || e.asked() {
		t.Fatalf("sin permiso de unir no se puede pedir: %v", err)
	}
	if err := e.ask(e.diego, 2, authz.ActorOf(e.diego)); err == nil || e.asked() {
		t.Fatalf("una versión que no es la de ahora no se puede pedir: %v", err)
	}
	if err := e.ask(e.diego, 1, authz.ActorOf(e.diego)); err != nil || !e.asked() {
		t.Fatalf("quien mantiene sí: %v", err)
	}
}

func TestUnirCuandoPaseVuelveAComprobarElPermiso(t *testing.T) {
	for name, lose := range map[string]func(*autoEnv){
		"le quitan el rol": func(e *autoEnv) { setRole(e.t, e.queries(), e.p, e.diego, "reader") },
		"le desactivan la cuenta": func(e *autoEnv) {
			if err := e.q.SetUserDisabled(e.ctx, store.SetUserDisabledParams{ID: e.diego.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				e.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			e.mustAsk()
			lose(e)
			e.green(2)
			e.mustRun()
			e.unmerged(name)
		})
	}
}

func TestUnirCuandoPaseConToken(t *testing.T) {
	e := newAutoEnv(t)
	token := func(name string, perms ...string) (store.ApiToken, authz.Actor) {
		t.Helper()
		row, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: e.diego.ID, Name: name, Prefix: "jh_prueba", TokenHash: []byte("hash-" + name),
			Permissions: perms, // sin lista de proyectos es NULL: una vacía la rechaza la base
			ExpiresAt:   pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		return row, authz.ActorOf(e.diego).WithToken(tokens.ScopeOf(row))
	}
	_, soloLeer := token("leer", "project.read")
	if err := e.ask(e.diego, 1, soloLeer); err == nil || e.asked() {
		t.Fatalf("un token sin project.land no la deja pedida: %v", err)
	}
	// Lo que no es un token ni sale de la autorización de una aplicación (una credencial de CI) no deja qué volver a comprobar.
	ajeno := authz.ActorOf(e.diego).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}})
	if err := e.ask(e.diego, 1, ajeno); err == nil || e.asked() {
		t.Fatalf("un token que no es personal ni de agente no la deja pedida: %v", err)
	}
	row, actor := token("unir", "project.read", "project.land")
	if err := e.ask(e.diego, 1, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RevokeToken(e.ctx, store.RevokeTokenParams{ID: row.ID, UserID: e.diego.ID, RevokedBy: &e.diego.ID}); err != nil {
		t.Fatal(err)
	}
	e.green(2)
	e.mustRun()
	e.unmerged("token revocado")
}

func TestUnirCuandoPaseNoUneOtraVersion(t *testing.T) {
	e := newAutoEnv(t)
	e.mustAsk()
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, e.pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "main.go", Content: []byte("package main // otra\n")}}}); err != nil {
		t.Fatal(err)
	}
	e.green(3)
	e.mustRun()
	e.unmerged("versión nueva")

	// Aunque la petición de la versión 1 siguiera viva (la versión llegó por otro camino), tampoco.
	if err := e.q.UpsertProposalAutoMerge(e.ctx, store.UpsertProposalAutoMergeParams{ProposalID: e.pr.ID, ProjectID: e.p.ID, Rev: 1, TitleHash: "da igual",
		RequestedBy: e.diego.ID, CloseProjects: []uuid.UUID{}, CloseNumbers: []int32{}}); err != nil {
		t.Fatal(err)
	}
	e.mustRun()
	e.unmerged("petición de una versión vieja")
}

func TestUnirCuandoPaseSeDesactivaSola(t *testing.T) {
	for name, happen := range map[string]func(*autoEnv){
		"la verificación falla": func(e *autoEnv) { e.tj.trunks["propuesta/1"].incident = true },
		"pasa a borrador": func(e *autoEnv) {
			if err := e.svc.MarkDraft(e.ctx, e.p, e.ana, e.pr.Number); err != nil {
				e.t.Fatal(err)
			}
		},
		"se cierra y se reabre": func(e *autoEnv) {
			if err := e.svc.Close(e.ctx, e.p, e.diego, e.pr.Number, proposals.ReasonManual, ""); err != nil {
				e.t.Fatal(err)
			}
			if err := e.svc.Reopen(e.ctx, e.p, authz.ActorOf(e.diego), e.pr.Number); err != nil {
				e.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			e.mustAsk()
			happen(e)
			e.mustRun()
			if e.asked() || len(e.tj.grafts) != 0 {
				t.Fatalf("%s: pedida=%v, %d injertos", name, e.asked(), len(e.tj.grafts))
			}
		})
	}
}

func TestUnirCuandoPaseSeCancela(t *testing.T) {
	e := newAutoEnv(t)
	fuera, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	e.mustAsk()
	if err := e.svc.CancelAutoMerge(e.ctx, e.p, fuera, e.pr.Number); err == nil || !e.asked() {
		t.Fatalf("quien no puede unir ni la propuso no la cancela: %v", err)
	}
	if err := e.svc.CancelAutoMerge(e.ctx, e.p, e.ana, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	e.green(2)
	e.mustRun()
	e.unmerged("cancelada")
}

func TestUnirCuandoPaseReintentaLoPasajeroConTope(t *testing.T) {
	e := newAutoEnv(t)
	e.mustAsk()
	e.green(2)
	e.tj.graftErr = &jigd.Error{Op: "graft", Code: "Busy", Message: "ocupado"}
	if err := e.run(false); err == nil || !e.asked() {
		t.Fatalf("jig ocupado se reintenta y la petición sigue: %v", err)
	}
	if err := e.run(true); err != nil || e.asked() || e.now().State != proposals.StateOpen {
		t.Fatalf("en el último intento se quita: %v, pedida=%v", err, e.asked())
	}
}

func TestUnirCuandoPaseSeEncolaAlQuedarEnVerde(t *testing.T) {
	e := newAutoEnv(t)
	var queued []uuid.UUID
	e.svc.SetAutoMergeQueue(func(_ context.Context, _, proposal uuid.UUID) error {
		queued = append(queued, proposal)
		return nil
	})
	e.mustAsk()
	queued = nil // pedirla ya la encola una vez, por si estaba en verde
	kick := func() {
		t.Helper()
		if _, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.KickAutoMerges(e.ctx, e.p); err != nil {
			t.Fatal(err)
		}
	}
	kick()
	if len(queued) != 0 {
		t.Fatalf("sin nada decidido no se encola: %v", queued)
	}
	e.green(2)
	kick()
	if len(queued) != 1 || queued[0] != e.pr.ID {
		t.Fatalf("en verde se encola: %v", queued)
	}
}

// titles son los avisos abiertos de u.
func (e *autoEnv) titles(u store.User) string {
	e.t.Helper()
	rows, err := e.q.ListInbox(e.ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, n := range rows {
		out = append(out, n.Title)
	}
	return strings.Join(out, "|")
}

func TestUnirCuandoPaseEnLaListaSoloLasAbiertasPedidas(t *testing.T) {
	e := newAutoEnv(t)
	other := e.propose("Otra", proposals.FileInput{Path: "lib/util.go", Content: []byte("package lib // otra\n")})
	e.mustAsk()
	got, err := e.svc.AutoMergesOf(e.ctx, e.p, []proposals.Proposal{e.now(), other})
	if err != nil || len(got) != 1 || !got[e.pr.ID] {
		t.Fatalf("solo la pedida: %v %v", got, err)
	}
	if got, err = e.svc.AutoMergesOf(e.ctx, e.p, nil); err != nil || len(got) != 0 {
		t.Fatalf("sin propuestas: %v %v", got, err)
	}
}

func TestUnirCuandoPaseAlDesactivarseAvisaAQuienLaPidioYPropuso(t *testing.T) {
	e := newAutoEnv(t)
	e.svc.SetHub(notify.New(e.queries(), nil, nil))
	e.mustAsk()
	e.tj.trunks["propuesta/1"].incident = true
	e.mustRun()
	for _, u := range []store.User{e.diego, e.ana} {
		if got := e.titles(u); !strings.Contains(got, "#1 no se unió sola") {
			t.Fatalf("aviso a %s: %q", u.Handle, got)
		}
	}
}

func TestUnirCuandoPaseNoCuentaAQuienPropusoLoQueHizo(t *testing.T) {
	e := newAutoEnv(t)
	e.svc.SetHub(notify.New(e.queries(), nil, nil))
	e.mustAsk()
	if err := e.svc.MarkDraft(e.ctx, e.p, e.ana, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	if got := e.titles(e.ana); strings.Contains(got, "no se unió sola") {
		t.Fatalf("lo pasó a borrador ella: %q", got)
	}
	if got := e.titles(e.diego); !strings.Contains(got, "pasó a borrador") {
		t.Fatalf("a quien la pidió sí: %q", got)
	}
}

func TestUnirCuandoPaseCanceladaPorOtroNoDiceQuienAQuienPropuso(t *testing.T) {
	e := newAutoEnv(t)
	e.svc.SetHub(notify.New(e.queries(), nil, nil))
	otra, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, e.queries(), e.p, otra, "maintainer")
	e.mustAsk()
	if err := e.svc.CancelAutoMerge(e.ctx, e.p, otra, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	if got := e.titles(e.diego); !strings.Contains(got, "@eva canceló") {
		t.Fatalf("a quien la pidió: %q", got)
	}
	if got := e.titles(e.ana); !strings.Contains(got, "Se canceló la unión automática de #1") || strings.Contains(got, "eva") {
		t.Fatalf("a quien propuso, sin nombre: %q", got)
	}
}

func TestUnirCuandoPaseSeBusca(t *testing.T) {
	e := newAutoEnv(t)
	e.propose("Otra", proposals.FileInput{Path: "lib/util.go", Content: []byte("package lib // otra\n")})
	search := func() []proposals.Proposal {
		res, err := e.svc.Search(e.ctx, e.p, proposals.ParseQuery("is:esperando"))
		if err != nil {
			t.Fatal(err)
		}
		return res.Items
	}
	if got := search(); len(got) != 0 {
		t.Fatalf("nadie lo ha pedido: %v", got)
	}
	e.mustAsk()
	if got := search(); len(got) != 1 || got[0].ID != e.pr.ID {
		t.Fatalf("solo la pedida: %v", got)
	}
	for _, in := range []string{"is:esperando", "is:waiting"} {
		if got := proposals.ParseQuery(in).String(); got != "is:abierta is:esperando" {
			t.Errorf("%q se escribe %q", in, got)
		}
	}
}
