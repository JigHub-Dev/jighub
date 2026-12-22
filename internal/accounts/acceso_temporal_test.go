package accounts_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/fecha"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// rolVivo es el rol directo que vale ahora mismo; vacío si ninguno.
func (e *env) rolVivo(t *testing.T, u store.User, p store.Project) string {
	t.Helper()
	role, err := e.q.DirectProjectRole(context.Background(), store.DirectProjectRoleParams{Project: p.ID, Member: u.ID})
	if err != nil {
		return ""
	}
	return role
}

func (e *env) puede(u store.User, act authz.Action, p store.Project) bool {
	return authz.New(e.q).Can(context.Background(), authz.ActorOf(u), act, authz.ProjectRes(p))
}

// Quien tenía un rol sin fecha y recibe uno mayor con fecha lo recupera al vencer: en el acto, y sin que se corte nada de lo que
// ese rol sigue permitiendo.
func TestAlVencerSeRecuperaElRolQueYaTenia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	a := e.apoyado(t, e.outsider) // contribuidor con fecha, encima del lector sin fecha
	if got := e.rolVivo(t, e.outsider, e.proj); got != "contributor" {
		t.Fatalf("antes de la fecha: %q", got)
	}
	e.vence(t, e.outsider, e.proj)
	check := func(cuando string) {
		t.Helper()
		if got := e.rolVivo(t, e.outsider, e.proj); got != "reader" {
			t.Errorf("%s: rol %q, quería reader", cuando, got)
		}
		if !e.reads(e.outsider, e.proj) || !e.reads(a.bot, e.proj) {
			t.Errorf("%s: perdió la lectura que ya tenía", cuando)
		}
		if e.puede(e.outsider, authz.ProjectLand, e.proj) || e.puede(a.bot, authz.ProjectLand, e.proj) {
			t.Errorf("%s: conserva lo del rol vencido", cuando)
		}
		for _, raw := range []string{a.solo, a.delBot} {
			if _, err := e.q.GetTokenByHash(ctx, secret.Hash(raw)); err != nil {
				t.Errorf("%s: se revocó el token %s: %v", cuando, raw, err)
			}
		}
		for _, id := range []store.User{e.outsider, a.bot} {
			if e.rolVivo(t, id, e.proj) == "" {
				t.Errorf("%s: @%s se quedó sin rol", cuando, id.Handle)
			}
		}
		if g, err := e.q.GetOAuthGrant(ctx, a.sesion); err != nil || g.RevokedAt.Valid {
			t.Errorf("%s: se cortó la sesión de máquina (%v)", cuando, err)
		}
		if list, err := e.q.ListRunnerProjects(ctx, a.runner); err != nil || len(list) != 1 {
			t.Errorf("%s: el runner salió del proyecto: %v %+v", cuando, err, list)
		}
	}
	check("antes del trabajo")
	e.retirar(t, 1)
	check("después del trabajo")
	if at, by := e.fechaDe(t, e.outsider, e.proj); at.Valid || by != nil {
		t.Errorf("el rol recuperado quedó con fecha: %+v %v", at, by)
	}
	if !contains(e.auditActions(t), audit.ProjectRoleExpired+":ok") {
		t.Errorf("sin auditoría: %v", e.auditActions(t))
	}
	e.retirar(t, 0)
}

// Vencido el acceso de la persona, su agente deja de llegar en el acto aunque su rol no tenga fecha.
func TestElAgenteSeCortaEnElActoConSuResponsable(t *testing.T) {
	e := newEnv(t)
	a := e.apoyado(t, e.outsider)
	if !e.reads(a.bot, e.proj) {
		t.Fatal("antes de la fecha el agente lee")
	}
	e.vence(t, e.outsider, e.proj)
	if e.reads(a.bot, e.proj) || e.puede(a.bot, authz.ProjectLand, e.proj) {
		t.Error("el agente sigue llegando al proyecto")
	}
}

func TestAceptarUnEnlaceTemporalNoQuitaElRolQueYaTenia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ana := e.nueva(t, "ana")
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, ana.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	token, _, err := e.svc.CreateProjectInvitationUntil(ctx, e.caller(e.owner), e.proj, authz.RoleContributor, "", enUnMes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(ana), token); err != nil {
		t.Fatal(err)
	}
	if got := e.rolVivo(t, ana, e.proj); got != "contributor" {
		t.Fatalf("antes de la fecha: %q", got)
	}
	e.vence(t, ana, e.proj)
	if got := e.rolVivo(t, ana, e.proj); got != "reader" {
		t.Fatalf("al vencer: %q, quería reader", got)
	}
}

func TestDesdeAjustesYTraspasoSeConservaAQueVolver(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	dest := e.otraOrgConRol(t, authz.RoleOwner)
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRoleUntil(ctx, owner, e.proj, "fuera", authz.RoleContributor, enUnMes()); err != nil {
		t.Fatal(err)
	}
	// Subir sin tocar la fecha la conserva, y lo de debajo sigue.
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if at, _ := e.fechaDe(t, e.outsider, e.proj); !at.Valid || !at.Time.Equal(*enUnMes()) {
		t.Fatalf("la fecha cambió: %+v", at)
	}
	moved, err := e.svc.TransferProject(ctx, owner, e.proj, dest, "web")
	if err != nil {
		t.Fatal(err)
	}
	e.vence(t, e.outsider, moved)
	if got := e.rolVivo(t, e.outsider, moved); got != "reader" {
		t.Fatalf("tras traspasar y vencer: %q, quería reader", got)
	}
}

func TestElDiaElegidoCuentaEntero(t *testing.T) {
	until, err := accounts.ParseAccessDate("2030-03-10")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2030, 3, 11, 0, 0, 0, 0, time.UTC); !until.Equal(want) {
		t.Fatalf("termina %v, quería %v", until, want)
	}
	if got := fecha.Limite(*until); got != "10 mar 2030 a las 24:00 UTC" {
		t.Errorf("se escribe %q", got)
	}
	e := newEnv(t)
	ctx := context.Background()
	hoy, err := accounts.ParseAccessDate(time.Now().UTC().Format(accounts.AccessDateLayout))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleReader, hoy); err != nil {
		t.Fatalf("hoy se puede elegir: %v", err)
	}
	if !e.reads(e.outsider, e.proj) {
		t.Error("el día elegido todavía no ha acabado")
	}
	ayer, err := accounts.ParseAccessDate(time.Now().UTC().AddDate(0, 0, -1).Format(accounts.AccessDateLayout))
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleReader, ayer), accounts.KindInvalid, "ayer")
}
