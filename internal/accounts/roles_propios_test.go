package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Roles propios (docs/diseno/roles-propios.md): dan lo que dicen y por ningún camino se sube con ellos.

func (e *env) customRole(t *testing.T, name string, base authz.Role, perms ...authz.Action) store.OrgCustomRole {
	t.Helper()
	r, err := e.svc.CreateCustomRole(context.Background(), e.caller(e.owner), e.org, accounts.CustomRoleInput{Name: name, Base: base, Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// canOn son las acciones de un rol propio que la cuenta tiene hoy en el proyecto.
func (e *env) canOn(t *testing.T, u store.User, p store.Project) map[authz.Action]bool {
	t.Helper()
	az, out := authz.New(e.q), map[authz.Action]bool{}
	for _, a := range []authz.Action{authz.ProjectLand, authz.ProjectApprove, authz.ProjectDeploy, authz.ProjectChecks, authz.ProjectSettings, authz.ProjectAccess} {
		if az.Can(context.Background(), authz.ActorOf(u), a, authz.ProjectRes(p)) {
			out[a] = true
		}
	}
	return out
}

func only(got map[authz.Action]bool, want ...authz.Action) bool {
	if len(got) != len(want) {
		return false
	}
	for _, a := range want {
		if !got[a] {
			return false
		}
	}
	return true
}

func TestRolPropioNoLlevaLoDeDuenoNiLoDePersonas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, bad := range []authz.Action{authz.ProjectAccess, authz.ProjectDelete, authz.ProjectVisibility, authz.ProjectCredentials,
		authz.ProjectSecurityReports, authz.IssuesExport, authz.ProjectTasksRun, authz.ProjectSettings, authz.ProjectSite, authz.OrgSettings, "nada"} {
		_, err := e.svc.CreateCustomRole(ctx, e.caller(e.owner), e.org, accounts.CustomRoleInput{Name: "x", Base: authz.RoleReader, Permissions: []authz.Action{authz.ProjectLand, bad}})
		wantKind(t, err, accounts.KindInvalid, string(bad))
		// Tampoco escribiendo la fila a mano.
		if _, err := e.pool.Exec(ctx, `INSERT INTO org_custom_roles (org_id, name, base_role, permissions) VALUES ($1, 'y', 'reader', ARRAY[$2::text])`, e.org.ID, string(bad)); err == nil {
			t.Errorf("la tabla admitió %s", bad)
		}
	}
	for what, in := range map[string]accounts.CustomRoleInput{
		"base dueño":           {Name: "a", Base: authz.RoleOwner, Permissions: []authz.Action{authz.ProjectLand}},
		"mantenedor sin extra": {Name: "b", Base: authz.RoleMaintainer, Permissions: []authz.Action{authz.ProjectApprove}},
		"nada que sumar":       {Name: "c", Base: authz.RoleContributor, Permissions: []authz.Action{authz.ProjectLand}},
		"nombre de serie":      {Name: "Dueño", Base: authz.RoleReader, Permissions: []authz.Action{authz.ProjectLand}},
		"sin nombre":           {Base: authz.RoleReader, Permissions: []authz.Action{authz.ProjectLand}},
	} {
		_, err := e.svc.CreateCustomRole(ctx, e.caller(e.owner), e.org, in)
		wantKind(t, err, accounts.KindInvalid, what)
	}
}

func TestRolPropioSoloLoDefineUnDuenoConSesion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	r := e.customRole(t, "Revisor", authz.RoleReader, authz.ProjectApprove)
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-dueno"})
	if err != nil {
		t.Fatal(err)
	}
	in := accounts.CustomRoleInput{Name: "Otro", Base: authz.RoleReader, Permissions: []authz.Action{authz.ProjectLand}}
	// El token de la dueña con los permisos que un token sí puede llevar.
	conToken := e.caller(e.owner)
	perms := map[authz.Action]bool{}
	for _, a := range append(append([]authz.Action{}, authz.TokenGrantable...), authz.TerminalOnly...) {
		perms[a] = true
	}
	conToken.Actor = conToken.Actor.WithToken(authz.TokenScope{ID: uuid.New(), Permissions: perms})
	for what, c := range map[string]accounts.Caller{"mantenedor": e.caller(e.maint), "lector": e.caller(e.reader), "de fuera": e.caller(e.outsider), "agente": e.caller(bot), "token de la dueña": conToken} {
		_, err := e.svc.CreateCustomRole(ctx, c, e.org, in)
		wantKind(t, err, accounts.KindForbidden, "crear: "+what)
		_, err = e.svc.UpdateCustomRole(ctx, c, e.org, r.ID, in)
		wantKind(t, err, accounts.KindForbidden, "editar: "+what)
		wantKind(t, e.svc.DeleteCustomRole(ctx, c, e.org, r.ID), accounts.KindForbidden, "borrar: "+what)
	}
	if authz.IsTokenGrantable(authz.OrgRoles) || authz.IsTokenMarked(authz.OrgRoles) || authz.IsTerminalOnly(authz.OrgRoles) || authz.IsPersonalOnly(authz.OrgRoles) {
		t.Fatal("definir roles propios no va en ningún token")
	}
}

func TestRolPropioDaLoQueDiceYNadaMas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	r := e.customRole(t, "Revisor", authz.RoleReader, authz.ProjectApprove)
	if err := e.svc.AssignCustomRoleToUser(ctx, e.caller(e.owner), p, e.reader.Handle, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, e.reader, p); !only(got, authz.ProjectApprove) {
		t.Fatalf("aprueba y nada más: %v", got)
	}
	if got := e.roleOn(t, e.reader, p); got != authz.RoleReader {
		t.Fatalf("el rol sigue siendo la base: %q", got)
	}
	// Con un token, solo si el token además lo lleva.
	az := authz.New(e.q)
	with := func(a ...authz.Action) authz.Actor {
		perms := map[authz.Action]bool{}
		for _, x := range a {
			perms[x] = true
		}
		return authz.ActorOf(e.reader).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: perms})
	}
	if az.Can(ctx, with(authz.ProjectRead), authz.ProjectApprove, authz.ProjectRes(p)) {
		t.Fatal("el rol propio no amplía el token")
	}
	if !az.Can(ctx, with(authz.ProjectApprove), authz.ProjectApprove, authz.ProjectRes(p)) {
		t.Fatal("el token que lo lleva sí")
	}
	// Editar vale en el acto; borrar deja en la base.
	if _, err := e.svc.UpdateCustomRole(ctx, e.caller(e.owner), e.org, r.ID, accounts.CustomRoleInput{Name: "Revisor", Permissions: []authz.Action{authz.ProjectApprove, authz.ProjectDeploy}}); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, e.reader, p); !only(got, authz.ProjectApprove, authz.ProjectDeploy) {
		t.Fatalf("tras editar: %v", got)
	}
	if err := e.svc.DeleteCustomRole(ctx, e.caller(e.owner), e.org, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, e.reader, p); len(got) != 0 || e.roleOn(t, e.reader, p) != authz.RoleReader {
		t.Fatalf("tras borrar queda en la base: %v %q", got, e.roleOn(t, e.reader, p))
	}
	for _, a := range []string{"org.role.created:ok", "org.role.updated:ok", "org.role.deleted:ok"} {
		if !contains(e.auditActions(t), a) {
			t.Errorf("falta en la auditoría %s", a)
		}
	}
}

func TestRolPropioSeQuitaAlCambiarElAcceso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	r := e.customRole(t, "Entra", authz.RoleReader, authz.ProjectLand)
	give := func() {
		t.Helper()
		if err := e.svc.AssignCustomRoleToUser(ctx, e.caller(e.owner), p, e.reader.Handle, r.ID, nil); err != nil {
			t.Fatal(err)
		}
		if !e.canOn(t, e.reader, p)[authz.ProjectLand] {
			t.Fatal("con el rol propio entra cambios")
		}
	}
	// Darle el rol de serie, aunque sea el de la base.
	give()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.reader.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, e.reader, p); len(got) != 0 {
		t.Fatalf("lector de serie: %v", got)
	}
	// Cambiar el rol por cualquier otro camino, y volver: no resucita.
	give()
	for _, role := range []string{"contributor", "reader"} {
		if _, err := e.pool.Exec(ctx, `UPDATE project_roles SET role = $3 WHERE project_id = $1 AND user_id = $2`, p.ID, e.reader.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.canOn(t, e.reader, p); len(got) != 0 {
		t.Fatalf("no vuelve solo: %v", got)
	}
	// Vencido el acceso, no queda nada.
	give()
	if _, err := e.pool.Exec(ctx, `UPDATE project_roles SET expires_at = now() - interval '1 minute' WHERE project_id = $1 AND user_id = $2`, p.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, e.reader, p); len(got) != 0 {
		t.Fatalf("vencido: %v", got)
	}
}

func TestRolPropioSoloLoPoneQuienDecideElAcceso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	r := e.customRole(t, "Revisor", authz.RoleReader, authz.ProjectApprove)
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.maint.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	team := e.team(t, e.org, "nucleo")
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-mante"})
	if err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]store.User{"mantenedor": e.maint, "lector": e.reader, "de fuera": e.outsider} {
		wantKind(t, e.svc.AssignCustomRoleToUser(ctx, e.caller(c), p, c.Handle, r.ID, nil), accounts.KindForbidden, what)
		wantKind(t, e.svc.AssignCustomRoleToTeam(ctx, e.caller(c), p, team.ID, r.ID), accounts.KindForbidden, what+" a un equipo")
	}
	// Ni el responsable a su agente, aunque él tenga el permiso.
	wantKind(t, e.svc.AssignCustomRoleToUser(ctx, e.caller(e.maint), p, bot.Handle, r.ID, nil), accounts.KindForbidden, "a su agente")
}

func TestRolPropioDeUnAgenteNoPasaDeSuResponsable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	r := e.customRole(t, "Entra", authz.RoleReader, authz.ProjectLand)
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "bot-lector"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.reader.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AssignCustomRoleToUser(ctx, e.caller(e.owner), p, bot.Handle, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, bot, p); len(got) != 0 {
		t.Fatalf("su responsable no entra cambios, él tampoco: %v", got)
	}
	if err := e.svc.AssignCustomRoleToUser(ctx, e.caller(e.owner), p, e.reader.Handle, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.canOn(t, bot, p); !only(got, authz.ProjectLand) {
		t.Fatalf("con los dos: %v", got)
	}
}

func TestRolPropioPorEquipoNoSeReparteSinTenerlo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	r := e.customRole(t, "Revisor", authz.RoleReader, authz.ProjectApprove)
	team, mios := e.team(t, e.org, "nucleo"), e.team(t, e.org, "mios")
	if err := e.svc.AssignCustomRoleToTeam(ctx, e.caller(e.owner), p, team.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	// Tiene el rango que da el equipo (lector), pero no lo que suma.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.maint.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, mios.ID, e.maint.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, e.maint.Handle), accounts.KindForbidden, "sumarse")
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, e.reader.Handle), accounts.KindForbidden, "sumar a otro")
	wantKind(t, e.under(t, e.maint, mios, team), accounts.KindForbidden, "colgar su equipo")
	if got := e.canOn(t, e.maint, p); len(got) != 0 {
		t.Fatalf("no ganó nada: %v", got)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.maint.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatalf("quien lo tiene puede: %v", err)
	}
	if got := e.canOn(t, e.reader, p); !only(got, authz.ProjectApprove) {
		t.Fatalf("quien entra lo recibe: %v", got)
	}
	// Emitir tokens de un agente que lo tiene pide lo mismo (tokens.stillAllowed usa CoversCustom).
	az := authz.New(e.q)
	for u, want := range map[store.User]bool{e.outsider: false, e.maint: true} {
		ok, err := az.CoversCustom(ctx, authz.ActorOf(u), e.reader.ID, authz.ProjectRes(p))
		if err != nil || ok != want {
			t.Errorf("%s cubre lo del otro: %v %v", u.Handle, ok, err)
		}
	}
}

func TestRolPropioDeOtraOrganizacionNiSeVeNiSeUsa(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), other, true); err != nil {
		t.Fatal(err)
	}
	r := e.customRole(t, "Revisor", authz.RoleReader, authz.ProjectApprove)
	theirs, err := e.svc.CreateProject(ctx, e.alta(e.outsider), other, "suyo", "Suyo", "", "suyo", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ListCustomRoles(ctx, e.caller(e.outsider), e.org)
	wantKind(t, err, accounts.KindForbidden, "no ve los ajenos")
	if list, err := e.svc.ListCustomRoles(ctx, e.caller(e.outsider), other); err != nil || len(list) != 0 {
		t.Fatalf("los suyos están vacíos: %v %v", list, err)
	}
	wantKind(t, e.svc.AssignCustomRoleToUser(ctx, e.caller(e.outsider), theirs, e.outsider.Handle, r.ID, nil), accounts.KindNotFound, "usar el ajeno")
	// Ni por su organización con el identificador del otro, ni apuntando la columna a mano.
	_, err = e.svc.UpdateCustomRole(ctx, e.caller(e.outsider), other, r.ID, accounts.CustomRoleInput{Name: "mio", Permissions: []authz.Action{authz.ProjectLand}})
	wantKind(t, err, accounts.KindNotFound, "editar el ajeno")
	wantKind(t, e.svc.DeleteCustomRole(ctx, e.caller(e.outsider), other, r.ID), accounts.KindNotFound, "borrar el ajeno")
	if _, err := e.pool.Exec(ctx, `UPDATE project_roles SET custom_role_id = $2 WHERE project_id = $1`, theirs.ID, r.ID); err == nil {
		t.Error("la base admitió un rol propio de otra organización")
	}

	// Con la RLS puesta, desde la otra organización la tabla no tiene esa fila.
	role := dbtest.AppRole(t, e.pool)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.rls', 'on', true), set_config('jighub.org_id', $1, true)", other.ID.String()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM org_custom_roles").Scan(&n); err != nil || n != 0 {
		t.Fatalf("se ven %d roles de otra organización: %v", n, err)
	}
}
