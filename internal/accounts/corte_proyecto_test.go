package accounts_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo ya firmado hacia jigd se corta proyecto a proyecto, y solo donde la cuenta deja de poder algo.
func TestCorteEnJigdPorProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nuevo := func(slug, vis string) store.Project {
		p, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, vis)
		must(err)
		return p
	}
	otro, dentro, libre := nuevo("otro", authz.VisPrivate), nuevo("dentro", authz.VisInternal), nuevo("libre", authz.VisPublic)
	paco, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "paco", DisplayName: "paco"})
	must(err)
	must(e.svc.AddMember(ctx, e.caller(e.admin), e.org, "paco", authz.RoleContributor))
	_, err = e.svc.CreateAgent(ctx, e.caller(paco), accounts.AgentInput{Handle: "paco-bot"})
	must(err)
	dueno := e.caller(e.owner)
	rol := func(p store.Project, handle string, r authz.Role) {
		t.Helper()
		must(e.svc.SetProjectUserRole(ctx, dueno, p, handle, r))
	}
	quita := func(p store.Project, u uuid.UUID) {
		t.Helper()
		var id uuid.UUID
		must(e.pool.QueryRow(ctx, `SELECT id FROM project_roles WHERE project_id = $1 AND user_id = $2`, p.ID, u).Scan(&id))
		must(e.svc.RemoveProjectRole(ctx, dueno, p, id))
	}
	// Cada paso empieza con algo firmado y vigente para todas las cuentas, en todos los proyectos, y sin apuntes.
	firma := func() {
		t.Helper()
		e.exec(t, `DELETE FROM jigd_cortes`)
		e.exec(t, `DELETE FROM jigd_emitidos`)
		e.exec(t, `INSERT INTO jigd_emitidos (sub, jti, proyectos, todos, vence)
			SELECT handle, gen_random_uuid()::text, ARRAY['web','otro','dentro','libre'], false, now() + interval '5 minutes' FROM users`)
	}
	// cortes son los proyectos en que se corta a la cuenta; «*», entera.
	cortes := func(sub string) []string {
		t.Helper()
		var out []string
		rows, err := e.pool.Query(ctx, `SELECT DISTINCT coalesce(jigd, '*') FROM jigd_cortes WHERE sub = $1 ORDER BY 1`, sub)
		must(err)
		for rows.Next() {
			var s string
			must(rows.Scan(&s))
			out = append(out, s)
		}
		must(rows.Err())
		return out
	}
	espera := func(paso, sub string, want ...string) {
		t.Helper()
		if got := cortes(sub); !slices.Equal(got, want) {
			t.Errorf("%s: cortes de %s %v, se esperaban %v", paso, sub, got, want)
		}
	}

	rol(e.proj, "paco", authz.RoleContributor)
	rol(otro, "paco", authz.RoleContributor)
	rol(e.proj, "paco-bot", authz.RoleContributor)

	firma()
	rol(e.proj, "paco", authz.RoleContributor)
	espera("el mismo rol", "paco")
	rol(e.proj, "paco", authz.RoleMaintainer)
	espera("subir de rol", "paco")

	firma()
	rol(e.proj, "paco", authz.RoleReader)
	espera("de escribir a leer", "paco", "web")

	rol(e.proj, "paco", authz.RoleContributor)
	firma()
	quita(e.proj, paco.ID)
	espera("quitar del proyecto", "paco", "web")
	// Su agente conserva su rol, pero no vale más que quien responde por él.
	if got := cortes("paco-bot"); !slices.Contains(got, "web") && !slices.Contains(got, "*") {
		t.Errorf("el agente de paco no queda cortado: %v", got)
	}
	if got := cortes("paco-bot"); slices.Contains(got, "otro") {
		t.Errorf("el agente de paco, cortado donde no cambia nada: %v", got)
	}

	// Equipos: lo que llega solo por el equipo se corta al salir de él; lo que además es directo, no.
	team, err := e.svc.CreateTeam(ctx, dueno, e.org, "nucleo", "Núcleo", "")
	must(err)
	must(e.svc.AddTeamMember(ctx, dueno, e.org, team.ID, "paco"))
	must(e.svc.SetProjectTeamRole(ctx, dueno, e.proj, team.ID, authz.RoleContributor))
	must(e.svc.SetProjectTeamRole(ctx, dueno, otro, team.ID, authz.RoleContributor))
	firma()
	must(e.svc.RemoveTeamMember(ctx, dueno, e.org, team.ID, paco.ID))
	espera("salir del equipo", "paco", "web")
	must(e.svc.AddTeamMember(ctx, dueno, e.org, team.ID, "paco"))
	rol(e.proj, "paco", authz.RoleContributor)
	firma()
	quita(e.proj, paco.ID)
	espera("quitar el rol directo y seguir por el equipo", "paco")
	firma()
	must(e.svc.SetProjectTeamRole(ctx, dueno, e.proj, team.ID, authz.RoleReader))
	espera("el equipo baja a leer", "paco", "web")

	// Por el rol en la organización.
	rol(e.proj, e.owner.Handle, authz.RoleContributor)
	firma()
	quita(e.proj, e.owner.ID)
	espera("quien sigue por la organización", e.owner.Handle)

	// Interno y público: leer sigue sin rol.
	rol(dentro, "paco", authz.RoleReader)
	rol(libre, "paco", authz.RoleReader)
	firma()
	quita(dentro, paco.ID)
	quita(libre, paco.ID)
	espera("leer en interno y público sin rol", "paco")
	// Quien es de fuera conserva la lectura de lo público y pierde la escritura.
	rol(libre, e.outsider.Handle, authz.RoleContributor)
	firma()
	quita(libre, e.outsider.ID)
	espera("perder la escritura en uno público", e.outsider.Handle, "libre")
}
