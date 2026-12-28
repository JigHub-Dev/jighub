package proposals_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Aprueba quien sugirió si no hay ninguna otra persona que pueda» (excepcion.go). Cada prueba es una condición: sin ella, cae.
// ana propone, carmen (mantenedora) sugiere y diego solo lee: nadie más puede.

type sugEnv struct{ *autoEnv }

const porSugerencia = "que sugirió parte del cambio"

func newSugEnv(t *testing.T, dismissOnPush bool) sugEnv {
	t.Helper()
	e := sugEnv{newAutoEnv(t)}
	setRole(t, e.queries(), e.p, e.diego, "reader")
	e.require(dismissOnPush)                                                                  // visto bueno exigido para unir
	e.sql("INSERT INTO project_rules (project_id, require_review) VALUES ($1, true)", e.p.ID) // y revisión exigida
	return e
}

// suggest aplica sobre la primera versión una sugerencia de la primera de by, que las demás editaron, como la aplica quien propuso.
func (e sugEnv) suggest(by ...string) {
	e.t.Helper()
	sg := proposals.Suggestion{Path: "main.go", At: 1, Line: 1, Original: "package main // hola", Lines: []string{"package main // mejor"}, By: by[0], Editors: by[1:]}
	if _, err := e.svc.ApplySuggestion(e.ctx, e.p, e.ana, e.pr.Number, 1, sg); err != nil {
		e.t.Fatal(err)
	}
}

func (e sugEnv) person(handle, orgRole string) store.User {
	e.t.Helper()
	u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.p.OrgID, UserID: u.ID, Role: orgRole}); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e sugEnv) approve(u store.User) (proposals.Verdict, error) {
	return e.review(u, e.now().Rev, proposals.VerdictApprove, "")
}

func (e sugEnv) may(u store.User) {
	e.t.Helper()
	v, err := e.approve(u)
	if err != nil || !v.Counts || !v.BySuggestion {
		e.t.Fatalf("%s aprueba por la excepción y cuenta: %+v %v", u.Handle, v, err)
	}
}

func (e sugEnv) mayNot(u store.User, say string) {
	e.t.Helper()
	_, err := e.approve(u)
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), say) {
		e.t.Fatalf("%s no aprueba (%q): %v", u.Handle, say, err)
	}
}

func (e sugEnv) rows() (n, bySuggestion int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*), count(*) FILTER (WHERE by_suggestion) FROM proposal_verdicts").Scan(&n, &bySuggestion); err != nil {
		e.t.Fatal(err)
	}
	return n, bySuggestion
}

func TestExcepcionSinNadieMasApruebaQuienSugirio(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	e.may(e.carmen)
	st := e.state()
	if st.Approvals != 1 || st.Missing(false) != "" || !st.Standing[0].BySuggestion {
		t.Fatalf("el visto bueno vale y queda dicho: %+v", st)
	}
	var audited int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action = 'proposal.verdict' AND detail->>'por_sugerencia' = 'true'").Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("la auditoría dice que fue por la excepción: %d %v", audited, err)
	}
}

// Otra persona que puede, aunque no haya opinado, impide la excepción. Su nombre solo se dice si es de la organización.
func TestExcepcionConOtraPersonaQuePuedeNoLaHay(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	setRole(t, e.queries(), e.p, e.diego, "maintainer") // de fuera de la organización
	e.mayNot(e.carmen, "en el proyecto la hay")
	e.person("eva", "maintainer")
	e.mayNot(e.carmen, "la hay: @eva.")
	if n, _ := e.rows(); n != 0 {
		t.Fatalf("no se guardó nada: %d", n)
	}
}

func TestExcepcionNoCuentanAgentes(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	// De la organización, para que no lo recorte el rol de ninguna persona.
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "bot-del-equipo", DisplayName: "bot", ResponsibleOrgID: &e.p.OrgID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.p.OrgID, UserID: bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e.may(e.carmen)
}

func TestExcepcionNoCuentanCuentasSuspendidas(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	eva := e.person("eva", "maintainer")
	e.sql("UPDATE users SET disabled_at = now() WHERE id = $1", eva.ID)
	e.may(e.carmen)
}

// ana puede entrar cambios, pero es la autora; diego está, pero solo lee. Ninguno impide nada.
func TestExcepcionNoCuentanLaAutoraNiQuienNoTienePermiso(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	x, err := e.svc.SuggesterException(e.ctx, e.p, authz.ActorOf(e.carmen), e.now())
	if err != nil || !x.Allowed || len(x.Others) != 0 {
		t.Fatalf("no hay nadie más: %+v %v", x, err)
	}
}

// Dos que sugirieron no se impiden entre sí; con dos vistos buenos exigidos, el de cada una vale por uno.
func TestExcepcionDosQueSugirieronNoSeImpiden(t *testing.T) {
	e := newSugEnv(t, false)
	eva := e.person("eva", "maintainer")
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{Required: true, MinApprovals: 2}); err != nil {
		t.Fatal(err)
	}
	e.suggest("carmen", "eva")
	e.may(e.carmen)
	if st := e.state(); st.Approvals != 1 || st.Missing(false) == "" {
		t.Fatalf("la suya vale por una y falta la otra: %+v", st)
	}
	e.may(eva)
	if st := e.state(); st.Missing(false) != "" {
		t.Fatalf("con las dos basta: %+v", st)
	}
}

func TestExcepcionNoLevantaHaberSubidoUnaVersion(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	e.push(e.carmen, "package main // otra cosa de carmen\n")
	e.mayNot(e.carmen, "No puedes dar el visto bueno")
}

// Quien ya constaba por otra cosa (lo que se trae de otro proyecto) no pasa a «solo sugirió» por sugerir además.
func TestExcepcionSugerirDespuesDeAportarNoBlanquea(t *testing.T) {
	e := newSugEnv(t, false)
	if err := e.q.AddProposalContributors(e.ctx, store.AddProposalContributorsParams{ID: e.pr.ID, Names: []string{"carmen"}}); err != nil {
		t.Fatal(err)
	}
	e.suggest("carmen")
	e.mayNot(e.carmen, "No puedes dar el visto bueno")
}

func TestExcepcionAportarDespuesDeSugerirLaQuita(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	if err := e.q.AddProposalContributors(e.ctx, store.AddProposalContributorsParams{ID: e.pr.ID, Names: []string{"carmen"}}); err != nil {
		t.Fatal(err)
	}
	e.mayNot(e.carmen, "No puedes dar el visto bueno")
}

func TestExcepcionSinPermisoNoApruebaQuienSugirio(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("diego")
	e.sql("UPDATE org_members SET role = 'reader' WHERE user_id = $1", e.carmen.ID)
	e.mayNot(e.diego, "No puedes dar el visto bueno")
}

func TestExcepcionNoEsParaLoQueSugirioSuAgente(t *testing.T) {
	e := newSugEnv(t, false)
	bot := e.agent("bot-de-carmen", e.carmen)
	e.suggest(bot.Handle)
	e.mayNot(e.carmen, "No puedes dar el visto bueno")
	if _, err := e.approve(bot); !proposals.IsUserError(err) {
		t.Fatalf("el agente que sugirió tampoco: %v", err)
	}
}

// Es de la persona actuando ella: ni su token (jh, MCP, la API) ni un agente suyo.
func TestExcepcionNoConTokenNiConAgente(t *testing.T) {
	e := newSugEnv(t, false)
	bot := e.agent("bot-de-carmen", e.carmen)
	e.suggest("carmen")
	actor := authz.ActorOf(e.carmen).WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectComment: true, authz.ProjectLand: true, authz.ProjectRead: true}})
	_, err := e.svc.SubmitVerdict(e.ctx, e.p, e.carmen, e.pr.Number, proposals.VerdictInput{Version: e.now().Rev, Verdict: proposals.VerdictApprove, Actor: actor})
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "en la web, con tu sesión") {
		t.Fatalf("con token no, y se dice dónde: %v", err)
	}
	if _, err := e.approve(bot); !proposals.IsUserError(err) {
		t.Fatalf("su agente tampoco: %v", err)
	}
	if n, _ := e.rows(); n != 0 {
		t.Fatalf("no se guardó nada: %d", n)
	}
}

func TestExcepcionNoEsDeQuienPropuso(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("ana")
	e.mayNot(e.ana, "Es tu propuesta")
	x, err := e.svc.SuggesterException(e.ctx, e.p, authz.ActorOf(e.ana), e.now())
	if err != nil || x.Allowed || x.Suggested {
		t.Fatalf("la autora nunca: %+v %v", x, err)
	}
	// Aunque no constara de ella ninguna versión: ser la autora basta.
	e.sql("UPDATE proposals SET contributors = '{ana}', suggest_only = '{ana}'")
	e.sql("UPDATE proposal_revisions SET by_name = 'otra', note = ''")
	x, err = e.svc.SuggesterException(e.ctx, e.p, authz.ActorOf(e.ana), e.now())
	if err != nil || x.Allowed || x.Suggested {
		t.Fatalf("la autora nunca, tampoco así: %+v %v", x, err)
	}
}

func TestExcepcionNoEsDeQuienRespondePorElAgenteAutor(t *testing.T) {
	e := newSugEnv(t, false)
	bot := e.agent("bot-de-carmen", e.carmen)
	e.sql("UPDATE proposals SET author_id = $1, author_name = $2, contributors = '{carmen}', suggest_only = '{carmen}'", bot.ID, bot.Handle)
	e.sql("UPDATE proposal_revisions SET by_name = 'otra', note = ''")
	x, err := e.svc.SuggesterException(e.ctx, e.p, authz.ActorOf(e.carmen), e.now())
	if err != nil || x.Allowed || x.Suggested {
		t.Fatalf("responde por quien la propuso: %+v %v", x, err)
	}
}

// Ya dada, vale aunque luego llegue otra persona que habría podido; si la versión nueva hace caer los vistos buenos, cae.
func TestExcepcionYaDadaValeAunqueEntreAlguien(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	e.may(e.carmen)
	e.person("eva", "maintainer")
	if st := e.state(); st.Approvals != 1 {
		t.Fatalf("sigue valiendo: %+v", st)
	}
	e.push(e.ana, "package main // algo más de ana\n")
	if st := e.state(); st.Approvals != 1 || st.Standing[0].Why != "" {
		t.Fatalf("sin caducar por versión, tampoco cae por la nueva: %+v", st)
	}
	var related bool
	if err := e.pool.QueryRow(e.ctx, "SELECT related FROM proposal_verdicts").Scan(&related); err != nil || related {
		t.Fatalf("no queda apuntado como de quien puso algo: %v %v", related, err)
	}
	e.push(e.carmen, "package main // ahora sí de carmen\n")
	if st := e.state(); st.Approvals != 0 {
		t.Fatalf("si luego sube una versión, deja de valer: %+v", st)
	}
}

func TestExcepcionCaducaConLaVersionNueva(t *testing.T) {
	e := newSugEnv(t, true)
	e.suggest("carmen")
	e.may(e.carmen)
	e.push(e.ana, "package main // algo más de ana\n")
	if st := e.state(); st.Approvals != 0 || st.Missing(false) == "" {
		t.Fatalf("caduca como cualquiera: %+v", st)
	}
}

// Con revisión exigida, el visto bueno por la excepción cubre también unir, en persona; y la historia lo dice.
func TestExcepcionCubreUnirYQuedaEnLaHistoria(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	rev := e.now().Rev
	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, e.pr.Number, rev); err == nil || !strings.Contains(err.Error(), "apruébala primero") {
		t.Fatalf("sin aprobar no une, y se dice qué hacer: %v", err)
	}
	e.may(e.carmen)
	token := authz.ActorOf(e.carmen).WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectLand: true, authz.ProjectRead: true}})
	byToken := authz.WithActor(e.ctx, func() authz.Actor { return token })
	if _, err := e.svc.Merge(byToken, e.p, "/equipo/app", e.carmen, e.pr.Number, rev); err == nil || len(e.tj.grafts) != 0 {
		t.Fatalf("con un token suyo no se une: %v", err)
	}
	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, e.pr.Number, rev); err != nil {
		t.Fatal(err)
	}
	pr := e.now()
	if pr.State != proposals.StateMerged {
		t.Fatalf("queda unida: %+v", pr)
	}
	signed, err := autoria.Firmas(e.ctx, e.q, e.p.ID, []uint64{pr.MergedTx})
	if f := signed[pr.MergedTx]; err != nil || !slices.Equal(f.AprobadaPorSugerencia, []string{"carmen"}) || !strings.Contains(f.Aparte(), porSugerencia) {
		t.Fatalf("la historia del cambio lo dice: %+v %v", f, err)
	}
}

// La zona que retiene la unión usa la misma regla: quien unió no puede por haber unido, así que decide quien solo sugirió si
// nadie más tiene permiso de aprobar.
func TestExcepcionEnLaZonaQueRetiene(t *testing.T) {
	e := newSugEnv(t, false)
	e.suggest("carmen")
	beto := e.person("beto", "contributor") // une, pero no aprueba zonas
	held := jigd.Approval{ID: "A7", State: "pending", Agent: beto.Handle, Author: "ana", Motive: "Unir [jh-0123456789ab] (propuesta #1 de @ana, unida por @beto)"}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q)}
	try := func(u store.User) approvals.SuggesterException {
		x, err := rule.ZoneException(e.ctx, e.p, authz.ActorOf(u), held)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if x := try(e.carmen); !x.Allowed {
		t.Fatalf("nadie más puede con la zona: %+v", x)
	}
	eva := e.person("eva", "maintainer")
	if x := try(e.carmen); x.Allowed || len(x.Others) != 1 || x.Others[0].ID != eva.ID {
		t.Fatalf("con eva ya hay quien puede: %+v", x)
	}
	// El visto bueno de eva no decide la zona: si ella unió, a la zona le sigue faltando quien la decida.
	e.plain(eva)
	held.Agent = "eva"
	if x := try(e.carmen); !x.Allowed || x.Covered {
		t.Fatalf("un visto bueno de otra persona no cubre la zona: %+v", x)
	}
	held.Agent = "carmen"
	if x := try(e.carmen); x.Allowed || x.Suggested {
		t.Fatalf("quien unió no decide, con sugerencia o sin ella: %+v", x)
	}
}

// Dos veces a la vez la misma persona deja un solo veredicto; dos que sugirieron a la vez, uno cada una.
func TestExcepcionALaVez(t *testing.T) {
	e := newSugEnv(t, false)
	eva := e.twoRequired(false, "eva")
	rev := e.now().Rev
	together := func(who ...store.User) []error {
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, len(who))
		for i, u := range who {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = e.svc.SubmitVerdict(context.WithoutCancel(e.ctx), e.p, u, e.pr.Number,
					proposals.VerdictInput{Version: rev, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(u)})
			}()
		}
		close(start)
		wg.Wait()
		return errs
	}
	for _, err := range together(e.carmen, e.carmen, e.carmen, e.carmen, eva, eva, eva, eva) {
		if err != nil {
			var busy *proposals.Error
			if !errors.As(err, &busy) || !busy.Busy {
				t.Fatal(err)
			}
		}
	}
	if n, by := e.rows(); n != 2 || by != 2 {
		t.Fatalf("un veredicto por persona: %d, %d por la excepción", n, by)
	}
}

// twoRequired deja dos vistos buenos exigidos, con eva (de la organización) como la otra persona que puede.
func (e sugEnv) twoRequired(dismissOnPush bool, also ...string) store.User {
	e.t.Helper()
	eva := e.person("eva", "maintainer")
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{Required: true, MinApprovals: 2, DismissOnPush: dismissOnPush}); err != nil {
		e.t.Fatal(err)
	}
	e.suggest(append([]string{"carmen"}, also...)...)
	return eva
}

func (e sugEnv) plain(u store.User) {
	e.t.Helper()
	v, err := e.approve(u)
	if err != nil || !v.Counts || v.BySuggestion {
		e.t.Fatalf("%s aprueba sin excepción y cuenta: %+v %v", u.Handle, v, err)
	}
}

func (e sugEnv) merge(u store.User) error {
	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", u, e.pr.Number, e.now().Rev)
	return err
}

// Quien ya dio el suyo no puede dar otro: con dos exigidos, cuando eva aprueba, quien sugirió pone el segundo y une.
func TestExcepcionQuienYaAproboNoCuenta(t *testing.T) {
	e := newSugEnv(t, false)
	eva := e.twoRequired(false)
	e.mayNot(e.carmen, "la hay: @eva.")
	if err := e.merge(e.carmen); err == nil || strings.Contains(err.Error(), "apruébala primero") {
		t.Fatalf("mientras eva pueda, carmen ni aprueba ni une: %v", err)
	}
	e.plain(eva)
	if err := e.merge(e.carmen); err == nil || !strings.Contains(err.Error(), "apruébala primero") {
		t.Fatalf("revisión exigida: primero su visto bueno: %v", err)
	}
	e.may(e.carmen)
	if st := e.state(); st.Approvals != 2 || st.Missing(false) != "" {
		t.Fatalf("queda con los dos: %+v", st)
	}
	if err := e.merge(e.carmen); err != nil {
		t.Fatal(err)
	}
	pr := e.now()
	signed, err := autoria.Firmas(e.ctx, e.q, e.p.ID, []uint64{pr.MergedTx})
	if f := signed[pr.MergedTx]; err != nil || pr.State != proposals.StateMerged || !slices.Equal(f.AprobadaPorSugerencia, []string{"carmen"}) {
		t.Fatalf("unida, y solo carmen figura como quien sugirió: %+v %v", f, err)
	}
	var audited string
	if err := e.pool.QueryRow(e.ctx, "SELECT coalesce(detail->>'aprobado_por_sugerencia', '') FROM audit_events WHERE action = 'proposal.merged'").Scan(&audited); err != nil || audited != `["carmen"]` {
		t.Fatalf("la línea de la unión lo dice: %q %v", audited, err)
	}
	for _, v := range e.state().Standing {
		if v.BySuggestion != (v.Handle == "carmen") {
			t.Fatalf("en lo unido sigue marcado el suyo: %+v", v)
		}
	}
}

// Si el de eva caduca con una versión nueva o lo retira, eva vuelve a ser alguien que puede.
func TestExcepcionSiElOtroCaducaOSeRetiraVuelveAContar(t *testing.T) {
	e := newSugEnv(t, false)
	eva := e.twoRequired(true)
	e.plain(eva)
	if err := e.svc.WithdrawVerdict(e.ctx, e.p, eva, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	e.mayNot(e.carmen, "la hay: @eva.")
	e.plain(eva)
	e.push(e.ana, "package main // algo más de ana\n")
	e.mayNot(e.carmen, "la hay: @eva.")
	e.plain(eva)
	e.may(e.carmen)
}

// A la vez eva y quien sugirió: el de eva entra siempre y el de carmen solo detrás del de eva, nunca en su lugar.
func TestExcepcionALaVezConQuienFalta(t *testing.T) {
	e := newSugEnv(t, false)
	eva := e.twoRequired(false)
	rev := e.now().Rev
	for range 6 {
		e.sql("DELETE FROM proposal_verdicts")
		var wg sync.WaitGroup
		start := make(chan struct{})
		var errs [2]error
		for i, u := range []store.User{e.carmen, eva} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = e.svc.SubmitVerdict(context.WithoutCancel(e.ctx), e.p, u, e.pr.Number,
					proposals.VerdictInput{Version: rev, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(u)})
			}()
		}
		close(start)
		wg.Wait()
		n, by := e.rows()
		switch {
		case errs[1] != nil:
			t.Fatalf("eva siempre puede: %v", errs[1])
		case errs[0] == nil && (n != 2 || by != 1):
			t.Fatalf("carmen detrás de eva: %d, %d", n, by)
		case errs[0] != nil && (n != 1 || by != 0 || !strings.Contains(errs[0].Error(), "@eva")):
			t.Fatalf("carmen antes que eva no, y se dice quién puede: %d, %d, %v", n, by, errs[0])
		}
		if errs[0] != nil {
			e.may(e.carmen)
		}
		if st := e.state(); st.Approvals != 2 {
			t.Fatalf("al final los dos: %+v", st)
		}
	}
}

// Lo que caducó porque la organización descarta los vistos buenos al subir versión no figura como válido en ningún sitio:
// ni abierta, ni en la historia de lo unido, ni en la línea de auditoría de la unión, ni si la regla se quita después.
func TestExcepcionCaducadaPorLaOrganizacionNoFigura(t *testing.T) {
	e := newSugEnv(t, false) // el proyecto no los descarta
	e.sql("INSERT INTO org_rules (org_id, dismiss_on_push) VALUES ($1, true)", e.p.OrgID)
	e.suggest("carmen")
	e.may(e.carmen)
	e.push(e.ana, "package main // algo más de ana\n")
	stale := func(when string) {
		t.Helper()
		for _, v := range e.state().Standing {
			if v.Handle == "carmen" && (v.BySuggestion || v.Counts) {
				t.Fatalf("%s, el de carmen ya no vale: %+v", when, v)
			}
		}
	}
	stale("abierta")
	if err := e.merge(e.carmen); err == nil {
		t.Fatal("con el caducado no se une")
	}
	eva := e.person("eva", "maintainer")
	e.plain(eva)
	if err := e.merge(eva); err != nil {
		t.Fatal(err)
	}
	e.sql("UPDATE org_rules SET dismiss_on_push = false")
	stale("unida")
	pr := e.now()
	signed, err := autoria.Firmas(e.ctx, e.q, e.p.ID, []uint64{pr.MergedTx})
	if f := signed[pr.MergedTx]; err != nil || len(f.AprobadaPorSugerencia) != 0 || strings.Contains(f.Aparte(), porSugerencia) {
		t.Fatalf("la historia no lo presenta: %+v %v", f, err)
	}
	var audited int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action = 'proposal.merged' AND detail ? 'aprobado_por_sugerencia'").Scan(&audited); err != nil || audited != 0 {
		t.Fatalf("la línea de la unión tampoco: %d %v", audited, err)
	}
}

// No falta ninguno y otra persona ya lo dio: quien sugirió no está solo, así que ni aprueba ni une por esa vía; une la otra.
func TestExcepcionSiNoFaltaNingunaNoSeAbre(t *testing.T) {
	for name, required := range map[string]bool{"con uno exigido": true, "sin ninguno exigido": false} {
		t.Run(name, func(t *testing.T) {
			e := newSugEnv(t, false) // con revisión exigida para unir
			if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{Required: required, MinApprovals: 1}); err != nil {
				t.Fatal(err)
			}
			e.suggest("carmen")
			eva := e.person("eva", "maintainer")
			e.plain(eva)
			e.mayNot(e.carmen, "la tuya no hace falta")
			if err := e.merge(e.carmen); err == nil || strings.Contains(err.Error(), "apruébala primero") || len(e.tj.grafts) != 0 {
				t.Fatalf("tampoco une: %v", err)
			}
			if err := e.merge(eva); err != nil || e.now().State != proposals.StateMerged {
				t.Fatalf("no queda atascada: la une eva: %v", err)
			}
		})
	}
}

// Sin nada exigido y sin nadie más, quien sugirió aprueba (también otra vez: el suyo no le cierra la puerta) y une.
func TestExcepcionSinNadaExigidoNiNadieMasSigue(t *testing.T) {
	e := newSugEnv(t, false)
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{}); err != nil {
		t.Fatal(err)
	}
	e.suggest("carmen")
	e.may(e.carmen)
	e.may(e.carmen)
	if err := e.merge(e.carmen); err != nil || e.now().State != proposals.StateMerged {
		t.Fatalf("queda unida: %v", err)
	}
}
