package accounts_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// joinTeam deja un equipo que da role en un proyecto privado nuevo.
func joinTeam(t *testing.T, e *env, slug string, role authz.Role) (store.Team, store.Project) {
	t.Helper()
	ctx := context.Background()
	p, err := e.svc.CreateProject(ctx, e.alta(e.owner), e.org, slug, slug, "", slug, authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, slug, slug, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), p, team.ID, role); err != nil {
		t.Fatal(err)
	}
	return team, p
}

func pendingID(t *testing.T, e *env, team uuid.UUID) uuid.UUID {
	t.Helper()
	rows, err := e.q.ListPendingTeamJoinRequests(context.Background(), team)
	if err != nil || len(rows) != 1 {
		t.Fatalf("peticiones pendientes: %d, %v", len(rows), err)
	}
	return rows[0].ID
}

func TestPedirEntrarAUnEquipo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleContributor)
	az := authz.New(e.q)

	wantKind(t, e.svc.RequestTeamJoin(ctx, e.caller(e.outsider), e.org, team.ID), accounts.KindForbidden, "quien no es de la organización no pide")
	if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID), accounts.KindConflict, "una pendiente por equipo")
	id := pendingID(t, e, team.ID)

	_, err := e.svc.DecideTeamJoin(ctx, e.caller(e.reader), e.org, team.ID, id, true)
	wantKind(t, err, accounts.KindForbidden, "no se la acepta uno mismo")
	// La mantenedora de la organización administra equipos, pero no tiene el proyecto: no acepta.
	_, err = e.svc.DecideTeamJoin(ctx, e.caller(e.maint), e.org, team.ID, id, true)
	wantKind(t, err, accounts.KindForbidden, "equipo por encima")
	if az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectRead, authz.ProjectRes(p)) {
		t.Fatal("pedir no da acceso")
	}
	if _, err := e.svc.DecideTeamJoin(ctx, e.caller(e.owner), e.org, team.ID, id, true); err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(p)) {
		t.Fatal("aceptada, tiene lo que el equipo da")
	}
	_, err = e.svc.DecideTeamJoin(ctx, e.caller(e.owner), e.org, team.ID, id, false)
	wantKind(t, err, accounts.KindConflict, "ya contestada")
	wantKind(t, e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID), accounts.KindConflict, "ya está dentro")

	// En su registro de seguridad queda la entrada, con quién la aprobó.
	var line string
	for _, r := range e.securityLog(t, e.reader) {
		if r.Action == audit.TeamJoined {
			line = string(r.Detail)
		}
	}
	for _, want := range []string{e.owner.Handle, "nucleo", e.org.Slug} {
		if !strings.Contains(line, want) {
			t.Errorf("registro de seguridad sin %q: %s", want, line)
		}
	}
}

func TestRechazarSiempreQuienAdministraEquipos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleOwner)
	if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideTeamJoin(ctx, e.caller(e.maint), e.org, team.ID, pendingID(t, e, team.ID), false); err != nil {
		t.Fatalf("rechazar no pide llegar a los proyectos: %v", err)
	}
	for _, u := range []store.User{e.maint, e.reader} {
		if authz.New(e.q).Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p)) {
			t.Fatalf("rechazar no da acceso: %s", u.Handle)
		}
	}
}

func TestAnularYRechazarPeticiones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, _ := joinTeam(t, e, "nucleo", authz.RoleReader)
	wantKind(t, e.svc.CancelTeamJoin(ctx, e.caller(e.reader), e.org, team.ID), accounts.KindConflict, "nada que anular")
	for range 2 {
		if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CancelTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideTeamJoin(ctx, e.caller(e.owner), e.org, team.ID, pendingID(t, e, team.ID), false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"team.join.requested:ok", "team.join.cancelled:ok", "team.join.rejected:ok"} {
		if !contains(e.auditActions(t), want) {
			t.Errorf("falta %s en la auditoría", want)
		}
	}
	// El tope del día cuenta también las anuladas y las rechazadas.
	for range accounts.MaxTeamRequestsPerDay - 3 {
		if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CancelTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
			t.Fatal(err)
		}
	}
	err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID)
	wantKind(t, err, accounts.KindRate, "tope del día")
	if d := tope.RetryIn(err); d <= 0 || d > 24*time.Hour {
		t.Errorf("tope del día: falta la espera (%v)", d)
	}
}

func TestSalirDeLaOrganizacionBorraLaPeticion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, _ := joinTeam(t, e, "nucleo", authz.RoleReader)
	if err := e.svc.RequestTeamJoin(ctx, e.caller(e.reader), e.org, team.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := e.q.ListPendingTeamJoinRequests(ctx, team.ID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("quedaron %d peticiones, %v", len(rows), err)
	}
}

func TestMantenedorDeEquipo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleContributor)
	other, _ := joinTeam(t, e, "otro", authz.RoleReader)

	wantKind(t, e.svc.SetTeamMaintainer(ctx, e.caller(e.owner), e.org, team.ID, e.reader.ID, true), accounts.KindNotFound, "no es del equipo")
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.maint.Handle), accounts.KindForbidden, "miembro sin más no suma")
	wantKind(t, e.svc.SetTeamMaintainer(ctx, e.caller(e.maint), e.org, team.ID, e.reader.ID, true), accounts.KindForbidden,
		"no delega un equipo que da más de lo que tiene")
	if err := e.svc.SetTeamMaintainer(ctx, e.caller(e.owner), e.org, team.ID, e.reader.ID, true); err != nil {
		t.Fatal(err)
	}

	// No mete a quien no es de la organización ni cambia los accesos del equipo.
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.outsider.Handle), accounts.KindInvalid, "alguien de fuera")
	wantKind(t, e.svc.SetProjectTeamRole(ctx, e.caller(e.reader), p, team.ID, authz.RoleOwner), accounts.KindForbidden, "no cambia el acceso del equipo")

	// Suma a su equipo lo que él ya tiene, y contesta peticiones; fuera de su equipo, nada.
	if err := e.svc.RequestTeamJoin(ctx, e.caller(e.maint), e.org, team.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideTeamJoin(ctx, e.caller(e.reader), e.org, team.ID, pendingID(t, e, team.ID), true); err != nil {
		t.Fatal(err)
	}
	if !authz.New(e.q).Can(ctx, authz.ActorOf(e.maint), authz.ProjectLand, authz.ProjectRes(p)) {
		t.Fatal("debía entrar")
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.reader), e.org, other.ID, e.maint.Handle), accounts.KindForbidden, "otro equipo")
	wantKind(t, e.svc.SetTeamMaintainer(ctx, e.caller(e.reader), e.org, team.ID, e.maint.ID, true), accounts.KindForbidden, "no nombra")
	wantKind(t, e.svc.DeleteTeam(ctx, e.caller(e.reader), e.org, team.ID), accounts.KindForbidden, "no borra")
	wantKind(t, e.svc.SetTeamParent(ctx, e.caller(e.reader), e.org, team.ID, &other.ID), accounts.KindForbidden, "no pone padre")
	if err := e.svc.RemoveTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.maint.ID); err != nil {
		t.Fatal(err)
	}

	// Al salir del equipo deja de mantenerlo, y volver a entrar no le devuelve la marca.
	if err := e.svc.RemoveTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.maint.Handle), accounts.KindForbidden, "fuera del equipo ya no lo mantiene")
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.maint.Handle), accounts.KindForbidden, "la marca no vuelve sola")
}
