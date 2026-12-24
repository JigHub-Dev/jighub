package proposals_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Veredictos de una propuesta (veredictos.go). Lo que más importa: quién cuenta, y que la unión no pase por al lado.

// review deja el veredicto de u sobre la versión v, con su sesión.
func (e *autoEnv) review(u store.User, v int, verdict, body string) (proposals.Verdict, error) {
	return e.svc.SubmitVerdict(e.ctx, e.p, u, e.pr.Number, proposals.VerdictInput{Version: v, Verdict: verdict, Body: body, Actor: authz.ActorOf(u)})
}

func (e *autoEnv) mustReview(u store.User, v int, verdict, body string) proposals.Verdict {
	e.t.Helper()
	got, err := e.review(u, v, verdict, body)
	if err != nil {
		e.t.Fatalf("%s %s: %v", u.Handle, verdict, err)
	}
	return got
}

func (e *autoEnv) state() proposals.ReviewState {
	e.t.Helper()
	st, err := e.svc.ReviewState(e.ctx, e.p, e.now())
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *autoEnv) require(dismissOnPush bool) {
	e.t.Helper()
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{Required: true, DismissOnPush: dismissOnPush}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *autoEnv) merge(v int) error {
	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.diego, e.pr.Number, v)
	return err
}

func (e *autoEnv) push(u store.User, content string) {
	e.t.Helper()
	if _, err := e.svc.AddRevision(e.ctx, e.p, u, e.pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "main.go", Content: []byte(content)}}}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *autoEnv) agent(handle string, of store.User) store.User {
	e.t.Helper()
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: &of.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	setRole(e.t, e.queries(), e.p, bot, "contributor")
	return bot
}

func TestRevisarNadieSeAprueba(t *testing.T) {
	e := newAutoEnv(t)
	bot := e.agent("claude-ana", e.ana)
	for name, u := range map[string]store.User{"quien propuso": e.ana, "su agente": bot} {
		if _, err := e.review(u, 1, proposals.VerdictApprove, ""); !proposals.IsUserError(err) {
			t.Fatalf("%s no da el visto bueno: %v", name, err)
		}
	}
	if _, err := e.review(e.ana, 1, proposals.VerdictChanges, "no"); !proposals.IsUserError(err) {
		t.Fatalf("en lo propio solo se comenta: %v", err)
	}
	e.mustReview(e.ana, 1, proposals.VerdictComment, "queda una duda")
	if st := e.state(); len(st.Standing) != 0 {
		t.Fatalf("un comentario no es un veredicto vigente: %+v", st.Standing)
	}
}

func TestRevisarQuienPusoAlgoNoApruebaPeroPideCambios(t *testing.T) {
	e := newAutoEnv(t)
	bot := e.agent("claude-carmen", e.carmen)
	e.push(e.carmen, "package main // de carmen\n")
	for name, u := range map[string]store.User{"quien subió una versión": e.carmen, "su agente": bot} {
		if _, err := e.review(u, 2, proposals.VerdictApprove, ""); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "--retirar") {
			t.Fatalf("%s no da el visto bueno y se entera de cómo quitar lo que pidió: %v", name, err)
		}
	}
	e.mustReview(e.carmen, 2, proposals.VerdictChanges, "falta una prueba")
	if st := e.state(); !slices.Equal(st.Blocking, []string{"carmen"}) {
		t.Fatalf("pedir cambios sí: %+v", st)
	}
}

func TestRevisarPideLaVersionQueSeVio(t *testing.T) {
	e := newAutoEnv(t)
	e.push(e.ana, "package main // otra\n")
	_, err := e.review(e.diego, 1, proposals.VerdictApprove, "")
	var moved *proposals.ErrVersionChanged
	if !errors.As(err, &moved) || moved.Current != 2 {
		t.Fatalf("con otra versión no se guarda: %v", err)
	}
	if st := e.state(); len(st.Standing) != 0 {
		t.Fatalf("no se guardó nada: %+v", st.Standing)
	}
}

func TestRevisarSoloCuentaQuienPuedeUnir(t *testing.T) {
	e := newAutoEnv(t)
	fuera, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	e.require(false)
	if v := e.mustReview(fuera, 1, proposals.VerdictApprove, ""); v.Counts {
		t.Fatalf("sin permiso de unir no cuenta: %+v", v)
	}
	if err := e.merge(1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "visto bueno") {
		t.Fatalf("falta el visto bueno: %v", err)
	}
	if v := e.mustReview(e.diego, 1, proposals.VerdictApprove, ""); !v.Counts {
		t.Fatalf("quien mantiene cuenta: %+v", v)
	}
	// Se mira con los permisos de ahora: si pierde el rol, deja de contar.
	setRole(t, e.queries(), e.p, e.diego, "reader")
	if st := e.state(); st.Approvals != 0 {
		t.Fatalf("sin el rol ya no cuenta: %+v", st)
	}
	setRole(t, e.queries(), e.p, e.diego, "maintainer")
	if err := e.merge(1); err != nil {
		t.Fatalf("con visto bueno se une: %v", err)
	}
}

func TestRevisarCambiosPedidosFrenanLaUnion(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if err := e.merge(1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "@carmen") {
		t.Fatalf("con cambios pedidos no se une: %v", err)
	}
	// Comentar después no levanta lo pedido; retirarlo sí.
	e.mustReview(e.carmen, 1, proposals.VerdictComment, "sigo mirando")
	if st := e.state(); len(st.Blocking) != 1 {
		t.Fatalf("un comentario no quita los cambios pedidos: %+v", st)
	}
	if err := e.svc.WithdrawVerdict(e.ctx, e.p, e.carmen, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.WithdrawVerdict(e.ctx, e.p, e.carmen, e.pr.Number); !proposals.IsUserError(err) {
		t.Fatalf("ya no tiene veredicto: %v", err)
	}
	if err := e.merge(1); err != nil {
		t.Fatalf("retirado, se une: %v", err)
	}
}

func TestRevisarSinElAjusteSoloFrenaLaUnionSola(t *testing.T) {
	e := newAutoEnv(t)
	e.mustAsk()
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if e.asked() {
		t.Fatal("pedir cambios quita «Unir cuando pase»")
	}
	if err := e.ask(e.diego, 1, authz.ActorOf(e.diego)); !proposals.IsUserError(err) || e.asked() {
		t.Fatalf("ni se vuelve a pedir: %v", err)
	}
	if err := e.mergeAs(e.diego, "urge"); err != nil {
		t.Fatalf("a mano sí se une, diciendo por qué: %v", err)
	}
}

func TestRevisarElAjusteValeParaLaUnionSola(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	e.mustAsk()
	// Se descarta entre que se pide y pasa la verificación: no se une.
	if err := e.svc.DismissVerdict(e.ctx, e.p, e.diego, e.pr.Number, e.state().Standing[0].ID, "era otra cosa"); err != nil {
		t.Fatal(err)
	}
	e.green(2)
	e.mustRun()
	if e.now().State != proposals.StateOpen || len(e.tj.grafts) != 0 || !e.asked() {
		t.Fatalf("sin visto bueno no se une sola, y la petición lo espera: %s, %d injertos", e.now().State, len(e.tj.grafts))
	}
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	e.mustRun()
	if e.now().State != proposals.StateMerged || len(e.tj.grafts) != 1 {
		t.Fatalf("con el visto bueno de vuelta se une: %s, %d injertos", e.now().State, len(e.tj.grafts))
	}
}

func TestRevisarDescartar(t *testing.T) {
	e := newAutoEnv(t)
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	id := e.state().Standing[0].ID
	fuera, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	bot := e.agent("claude-diego", e.diego)
	for name, tc := range map[string]struct {
		u      store.User
		reason string
	}{
		"quien no mantiene": {fuera, "porque sí"},
		"quien propuso":     {e.ana, "porque sí"},
		"un agente":         {bot, "porque sí"},
		"sin motivo":        {e.diego, "  "},
		"motivo largo":      {e.diego, strings.Repeat("a", proposals.MaxDismissReason+1)},
		"el propio":         {e.carmen, "porque sí"},
	} {
		if err := e.svc.DismissVerdict(e.ctx, e.p, tc.u, e.pr.Number, id, tc.reason); err == nil {
			t.Fatalf("%s no lo descarta", name)
		}
	}
	if err := e.svc.DismissVerdict(e.ctx, e.p, e.diego, e.pr.Number, uuid.New(), "porque sí"); !errors.Is(err, proposals.ErrNotFound) {
		t.Fatalf("uno que no existe: %v", err)
	}
	if err := e.svc.DismissVerdict(e.ctx, e.p, e.diego, e.pr.Number, id, "ya está resuelto"); err != nil {
		t.Fatal(err)
	}
	if st := e.state(); len(st.Standing) != 0 || len(st.Blocking) != 0 {
		t.Fatalf("descartado: %+v", st)
	}
}

func TestRevisarElVistoBuenoCaeConOtraVersion(t *testing.T) {
	for name, drop := range map[string]bool{"cae": true, "sigue": false} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			e.require(drop)
			e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
			e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
			e.push(e.ana, "package main // otra\n")
			st := e.state()
			want := 1
			if drop {
				want = 0
			}
			if st.Approvals != want || len(st.Blocking) != 1 {
				t.Fatalf("con %v: %d vistos buenos, bloquean %v", drop, st.Approvals, st.Blocking)
			}
		})
	}
}

func TestRevisarConToken(t *testing.T) {
	e := newAutoEnv(t)
	token := func(name string, perms ...string) (store.ApiToken, authz.Actor) {
		t.Helper()
		row, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: e.diego.ID, Name: name, Prefix: "jh_prueba", TokenHash: []byte("hash-" + name),
			Permissions: perms, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		return row, authz.ActorOf(e.diego).WithToken(tokens.ScopeOf(row))
	}
	submit := func(actor authz.Actor, body string) proposals.Verdict {
		t.Helper()
		v, err := e.svc.SubmitVerdict(e.ctx, e.p, e.diego, e.pr.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove, Body: body, Actor: actor})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	_, sinUnir := token("comenta", "project.read", "project.comment")
	if v := submit(sinUnir, "bien"); v.Counts {
		t.Fatalf("un token que no puede unir no da un visto bueno que cuente: %+v", v)
	}
	row, conUnir := token("une", "project.read", "project.comment", "project.land")
	if v := submit(conUnir, "bien otra vez"); !v.Counts {
		t.Fatalf("con project.land cuenta: %+v", v)
	}
	if _, err := e.q.RevokeToken(e.ctx, store.RevokeTokenParams{ID: row.ID, UserID: e.diego.ID, RevokedBy: &e.diego.ID}); err != nil {
		t.Fatal(err)
	}
	if st := e.state(); st.Approvals != 0 {
		t.Fatalf("revocado el token, deja de contar: %+v", st)
	}
}

func TestRevisarRepetirConMejorCredencialSustituye(t *testing.T) {
	e := newAutoEnv(t)
	token := func(name string, perms ...string) (store.ApiToken, authz.Actor) {
		t.Helper()
		row, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: e.diego.ID, Name: name, Prefix: "jh_prueba", TokenHash: []byte("hash-" + name),
			Permissions: perms, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		return row, authz.ActorOf(e.diego).WithToken(tokens.ScopeOf(row))
	}
	approve := func(actor authz.Actor) proposals.Verdict {
		t.Helper()
		v, err := e.svc.SubmitVerdict(e.ctx, e.p, e.diego, e.pr.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove, Actor: actor})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	_, sinUnir := token("comenta", "project.read", "project.comment")
	first := approve(sinUnir)
	if again := approve(sinUnir); again.ID != first.ID || again.Counts {
		t.Fatalf("con la misma credencial no añade otro: %+v", again)
	}
	row, conUnir := token("une", "project.read", "project.comment", "project.land")
	second := approve(conUnir)
	if second.ID == first.ID || !second.Counts {
		t.Fatalf("el dado con permiso de unir sustituye al que no contaba: %+v", second)
	}
	if again := approve(sinUnir); again.ID != second.ID || !again.Counts {
		t.Fatalf("uno peor no sustituye al que cuenta: %+v", again)
	}
	if _, err := e.q.RevokeToken(e.ctx, store.RevokeTokenParams{ID: row.ID, UserID: e.diego.ID, RevokedBy: &e.diego.ID}); err != nil {
		t.Fatal(err)
	}
	third := approve(authz.ActorOf(e.diego))
	if third.ID == second.ID || !third.Counts {
		t.Fatalf("revocado el token, repetirlo desde la sesión vuelve a contar: %+v", third)
	}
	if st := e.state(); st.Approvals != 1 {
		t.Fatalf("un visto bueno: %+v", st)
	}
}

func TestRevisarCuentaComoRevisada(t *testing.T) {
	e := newAutoEnv(t)
	e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
	e.push(e.ana, "package main // otra\n")
	got, err := e.svc.LastReviewed(e.ctx, e.p, e.diego, e.pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if k, sight := got[e.pr.Number].Since(0); k != 1 || sight {
		t.Fatalf("cambió desde la versión que revisó: %+v", got[e.pr.Number])
	}
}

func TestRevisarLaListaNoMarcaLoQueNoContara(t *testing.T) {
	e := newAutoEnv(t)
	marks := func() string {
		t.Helper()
		got, err := e.svc.ReviewMarks(e.ctx, e.p, []proposals.Proposal{e.now()})
		if err != nil {
			t.Fatal(err)
		}
		return got[e.pr.ID]
	}
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	e.push(e.ana, "package main // otra\n")
	if got := marks(); got != proposals.MarkApprovedOld {
		t.Fatalf("otra versión de quien propuso no quita el visto bueno, pero se avisa: %q", got)
	}
	e.push(e.carmen, "package main // de carmen\n")
	if got, st := marks(), e.state(); got != "" || st.Approvals != 0 {
		t.Fatalf("quien pone algo después ya no marca ni cuenta: %q %+v", got, st)
	}
}

func TestRevisarEnviaLosComentariosPendientes(t *testing.T) {
	e := newAutoEnv(t)
	sub := proposals.Subject(conv.Project{ID: e.p.ID, OrgID: e.p.OrgID, Slug: e.p.Slug, OrgSlug: "equipo"}, e.pr.Number)
	if _, err := e.cs.AddComment(e.ctx, sub, conv.User(e.diego.ID, "diego"), conv.CommentInput{Body: "aquí falta algo", Pending: true,
		Anchor: &conv.Anchor{Tx: 1, Path: "main.go", Side: "new", Line: 1, Ctx: []conv.CtxLine{{Op: "+", New: 1, Text: "package main // hola", Sel: true}}}}); err != nil {
		t.Fatal(err)
	}
	// Con algo pendiente no hace falta resumen, tampoco para pedir cambios.
	e.mustReview(e.diego, 1, proposals.VerdictChanges, "")
	if n, err := e.cs.PendingCount(e.ctx, sub, e.diego.ID); err != nil || n != 0 {
		t.Fatalf("salen con el veredicto: %d %v", n, err)
	}
	if _, err := e.review(e.carmen, 1, proposals.VerdictChanges, ""); !proposals.IsUserError(err) {
		t.Fatalf("sin nada pendiente sí hace falta: %v", err)
	}
}

func TestRevisarMarcasDeLaLista(t *testing.T) {
	e := newAutoEnv(t)
	marks := func() string {
		t.Helper()
		got, err := e.svc.ReviewMarks(e.ctx, e.p, []proposals.Proposal{e.now()})
		if err != nil {
			t.Fatal(err)
		}
		return got[e.pr.ID]
	}
	fuera, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	e.mustReview(fuera, 1, proposals.VerdictChanges, "no")
	if got := marks(); got != "" {
		t.Fatalf("quien no puede unir no marca la lista: %q", got)
	}
	e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
	if got := marks(); got != proposals.VerdictApprove {
		t.Fatalf("marca: %q", got)
	}
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "no")
	if got := marks(); got != proposals.VerdictChanges {
		t.Fatalf("los cambios pedidos mandan: %q", got)
	}
}

func TestRevisarElVistoBuenoDeUnAgenteNoCuenta(t *testing.T) {
	e := newAutoEnv(t)
	bot := e.agent("claude-diego", e.diego)
	setRole(t, e.queries(), e.p, bot, "maintainer") // con permiso de unir: lo que no cuenta es que sea un agente
	e.require(false)
	if v := e.mustReview(bot, 1, proposals.VerdictApprove, ""); v.Counts || !strings.Contains(v.Why, "agente") {
		t.Fatalf("el de un agente no cuenta: %+v", v)
	}
	if st := e.state(); st.Approvals != 0 || !st.AgentOnly() {
		t.Fatalf("solo la revisó un agente: %+v", st)
	}
	if got, err := e.svc.ReviewMarks(e.ctx, e.p, []proposals.Proposal{e.now()}); err != nil || got[e.pr.ID] != proposals.MarkAgentOnly {
		t.Fatalf("la lista lo dice: %v %v", got, err)
	}
	if err := e.merge(1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "visto bueno") {
		t.Fatalf("no se une: %v", err)
	}
	// Se puede dejar pedida, pero en verde y con solo el visto bueno del agente no entra.
	e.mustAsk()
	e.green(2)
	e.mustRun()
	if e.now().State != proposals.StateOpen || len(e.tj.grafts) != 0 || !e.asked() {
		t.Fatalf("ni sola: %s, %d injertos", e.now().State, len(e.tj.grafts))
	}
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	if st := e.state(); st.Approvals != 1 || st.AgentOnly() {
		t.Fatalf("con el de una persona: %+v", st)
	}
}

func TestRevisarLoDeUnAgenteNoLoApruebaSuResponsable(t *testing.T) {
	e := newAutoEnv(t)
	bot, hermano := e.agent("claude-ana", e.ana), e.agent("codex-ana", e.ana)
	setRole(t, e.queries(), e.p, hermano, "maintainer")
	pr, err := e.svc.Create(e.ctx, e.p, bot, proposals.Input{Title: "Del agente", Files: []proposals.FileInput{{Path: "otro.go", Content: []byte("package main\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	e.pr = pr
	for name, u := range map[string]store.User{"su responsable": e.ana, "el propio agente": bot, "otro agente del mismo responsable": hermano} {
		if _, err := e.review(u, 1, proposals.VerdictApprove, ""); !proposals.IsUserError(err) {
			t.Fatalf("%s no da el visto bueno: %v", name, err)
		}
	}
	if _, err := e.review(e.ana, 1, proposals.VerdictChanges, "no"); !proposals.IsUserError(err) {
		t.Fatalf("lo de su agente es suyo, solo comenta: %v", err)
	}
}

func TestRevisarUnVistoBuenoPosteriorLevantaLoPedido(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.mustReview(e.carmen, 1, proposals.VerdictChanges, "así no")
	if err := e.merge(1); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "@carmen") {
		t.Fatalf("con cambios pedidos no se une: %v", err)
	}
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	if st := e.state(); len(st.Blocking) != 0 || st.Approvals != 1 {
		t.Fatalf("su visto bueno levanta lo pedido: %+v", st)
	}
	if err := e.merge(1); err != nil {
		t.Fatalf("se une: %v", err)
	}
}

func TestRevisarAvisaSiCambioTrasElVistoBueno(t *testing.T) {
	e := newAutoEnv(t)
	e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
	if e.state().Outdated(1) {
		t.Fatal("aún no cambió")
	}
	e.push(e.ana, "package main // otra\n")
	if !e.state().Outdated(2) {
		t.Fatalf("cambió tras el visto bueno: %+v", e.state())
	}
	e.mustReview(e.diego, 2, proposals.VerdictApprove, "")
	if e.state().Outdated(2) {
		t.Fatal("con el visto bueno de la versión nueva ya no se avisa")
	}
}

// Un veredicto puede traer sus comentarios por línea: salen publicados con él, y si no se guarda no queda ninguno.
func TestVeredictoConComentariosPorLinea(t *testing.T) {
	e := newAutoEnv(t)
	note := func(line int) conv.CommentInput {
		return conv.CommentInput{Body: "saluda en inglés", Anchor: &conv.Anchor{Tx: 1, Path: "main.go", Side: "new", Line: line}}
	}
	count := func() (published, pending int) {
		if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FILTER (WHERE pending_by IS NULL), count(*) FILTER (WHERE pending_by IS NOT NULL)
			FROM conv_comments WHERE anchor_path = 'main.go'`).Scan(&published, &pending); err != nil {
			t.Fatal(err)
		}
		return published, pending
	}
	send := func(u store.User, comments ...conv.CommentInput) error {
		_, err := e.svc.SubmitVerdict(e.ctx, e.p, u, e.pr.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictChanges,
			Actor: authz.ActorOf(u), Comments: comments})
		return err
	}
	if err := send(e.ana, note(1)); err == nil {
		t.Fatal("la autora no pide cambios a la suya")
	}
	if err := send(e.diego, note(1), note(-1)); err == nil {
		t.Fatal("con un comentario mal puesto no se guarda nada")
	}
	if pub, pend := count(); pub != 0 || pend != 0 {
		t.Fatalf("no debía quedar nada: %d %d", pub, pend)
	}
	if err := send(e.diego, note(1), note(1)); err != nil {
		t.Fatal(err)
	}
	if pub, pend := count(); pub != 2 || pend != 0 {
		t.Fatalf("publicados con el veredicto: %d %d", pub, pend)
	}
}

// `is:cambios-pedidos` e `is:aprobada` miran el veredicto vigente de cada quien.
func TestBuscarPorVeredicto(t *testing.T) {
	e := newAutoEnv(t)
	found := func(q string) bool {
		t.Helper()
		res, err := e.svc.Search(e.ctx, e.p, proposals.ParseQuery(q))
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(res.Items, func(x proposals.Proposal) bool { return x.Number == e.pr.Number })
	}
	if found("is:cambios-pedidos") || found("is:aprobada") {
		t.Fatal("sin veredictos no sale en ninguna")
	}
	e.mustReview(e.diego, 1, proposals.VerdictChanges, "falta el saludo")
	if !found("is:cambios-pedidos") || found("is:aprobada") {
		t.Fatal("con cambios pedidos")
	}
	e.mustReview(e.diego, 1, proposals.VerdictApprove, "")
	if found("is:cambios-pedidos") || !found("is:approved") {
		t.Fatal("su último veredicto manda")
	}
	e.push(e.ana, "package main // otra\n")
	if found("is:aprobada") {
		t.Fatal("el visto bueno era de la versión anterior")
	}
}
