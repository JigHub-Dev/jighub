package accounts_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// nueva crea una cuenta suelta, sin organización.
func (e *env) nueva(t *testing.T, handle string) store.User {
	t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// enlaceGone comprueba que el secreto responde como si nunca hubiera existido.
func enlaceGone(t *testing.T, e *env, token string, viewer uuid.UUID, what string) {
	t.Helper()
	_, err := e.svc.LookupInvitation(context.Background(), token, viewer)
	_, never := e.svc.LookupInvitation(context.Background(), "jh_inv_0000000000000000000000000000000000", viewer)
	if accounts.KindOf(err) != accounts.KindNotFound || never == nil || err.Error() != never.Error() {
		t.Fatalf("%s: %v (uno inventado responde %v)", what, err, never)
	}
}

func TestEnlaceDeProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Solo quien puede dar acceso al proyecto, y nunca como dueño.
	_, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.reader), e.proj, authz.RoleReader, "")
	wantKind(t, err, accounts.KindForbidden, "un lector no invita")
	_, _, err = e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleOwner, "")
	wantKind(t, err, accounts.KindInvalid, "no se invita como dueño")
	token, inv, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleContributor, "para Ana")
	if err != nil {
		t.Fatal(err)
	}
	// Solo el resumen, y no el que encontraría quien no sabe de proyectos.
	if inv.ProjectID == nil || *inv.ProjectID != e.proj.ID || bytes.Equal(inv.TokenHash, secret.Hash(token)) || strings.Contains(string(inv.TokenHash), token) {
		t.Fatalf("guardado: %+v", inv)
	}
	ana := e.nueva(t, "ana")
	link, err := e.svc.LookupInvitation(ctx, token, uuid.Nil)
	if err != nil || link.Project == nil || link.Project.ID != e.proj.ID || link.Inviter.ID != e.owner.ID || link.Inv.Role != "contributor" {
		t.Fatalf("mirar: %+v %v", link, err)
	}
	// Mirar no da nada; aceptar da el rol en el proyecto y no suma a la organización.
	if _, err := e.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: e.proj.ID, Member: ana.ID}); err == nil {
		t.Fatal("mirar no acepta")
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(ana), token); err != nil {
		t.Fatal(err)
	}
	if role, err := e.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: e.proj.ID, Member: ana.ID}); err != nil || role != "contributor" {
		t.Fatalf("rol: %q %v", role, err)
	}
	if _, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: e.org.ID, UserID: ana.ID}); err == nil {
		t.Fatal("un enlace de proyecto no suma a la organización")
	}
	enlaceGone(t, e, token, ana.ID, "un solo uso")

	// Quien ya tiene un rol igual o mayor no lo pierde ni gasta el enlace.
	menor, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(ana), menor)
	wantKind(t, err, accounts.KindConflict, "no baja de rol")
	if _, err := e.svc.LookupInvitation(ctx, menor, uuid.Nil); err != nil {
		t.Fatalf("no se gasta: %v", err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('org.invitation.created', 'org.invitation.used') AND org_id = $1`, e.org.ID).Scan(&n); err != nil || n != 3 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
}

func TestEnlaceQueNoVale(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	nuevo := func() (string, store.OrgInvitation) {
		t.Helper()
		token, inv, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "")
		if err != nil {
			t.Fatal(err)
		}
		return token, inv
	}
	token, inv := nuevo()
	if err := e.svc.RevokeProjectLink(ctx, e.caller(e.reader), e.proj, inv.ID); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("un lector no anula: %v", err)
	}
	// Desde la organización no se anulan los de un proyecto, ni al revés: cada ámbito, los suyos.
	wantKind(t, e.svc.RevokeInvitation(ctx, e.caller(e.owner), e.org, inv.ID), accounts.KindNotFound, "no es de la organización")
	if err := e.svc.RevokeProjectLink(ctx, e.caller(e.owner), e.proj, inv.ID); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, token, uuid.Nil, "anulado")

	token, inv = nuevo()
	e.exec(t, `UPDATE org_invitations SET expires_at = now() - interval '1 minute' WHERE id = $1`, inv.ID)
	enlaceGone(t, e, token, uuid.Nil, "vencido")

	// Tomado por una cuenta recién creada: para las demás no existe.
	token, _ = nuevo()
	ana, eva := e.nueva(t, "ana"), e.nueva(t, "eva")
	link, err := e.svc.LookupInvitation(ctx, token, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.ClaimInvitation(ctx, e.q, nil, link, ana, ""); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, token, uuid.Nil, "tomado, sin sesión")
	enlaceGone(t, e, token, eva.ID, "tomado, otra cuenta")
	_, err = e.svc.AcceptInvitation(ctx, e.caller(eva), token)
	wantKind(t, err, accounts.KindNotFound, "otra cuenta no lo acepta")
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(ana), token); err != nil {
		t.Fatalf("la suya sí: %v", err)
	}

	// Una organización cerrada por suspensión no admite a nadie.
	token, _ = nuevo()
	bot := e.nueva(t, "suspendida")
	e.exec(t, `INSERT INTO account_suspensions (user_id, reason, hidden) VALUES ($1, 'prueba', jsonb_build_object('closed', jsonb_build_array($2::text)))`, bot.ID, e.org.ID.String())
	enlaceGone(t, e, token, uuid.Nil, "organización cerrada")
	e.exec(t, `DELETE FROM account_suspensions WHERE user_id = $1`, bot.ID)

	// Quien lo creó deja de poder dar ese acceso.
	e.exec(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, e.owner.ID)
	enlaceGone(t, e, token, uuid.Nil, "quien invitó está desactivada")
	e.exec(t, `UPDATE users SET disabled_at = NULL WHERE id = $1`, e.owner.ID)
	e.exec(t, `UPDATE org_members SET role = 'reader' WHERE org_id = $1 AND user_id = $2`, e.org.ID, e.owner.ID)
	enlaceGone(t, e, token, uuid.Nil, "quien invitó ya no es dueño")
	_, err = e.svc.AcceptInvitation(ctx, e.caller(e.nueva(t, "tarde")), token)
	wantKind(t, err, accounts.KindNotFound, "ni se acepta")
}

func TestEnlaceExigeLoQueExigeLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	token, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	ana := e.nueva(t, "ana")
	miembro := func() bool {
		_, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: e.org.ID, UserID: ana.ID})
		return err == nil
	}
	e.exec(t, `UPDATE organizations SET require_sso = true WHERE id = $1`, e.org.ID)
	_, err = e.svc.AcceptInvitation(ctx, e.caller(ana), token)
	wantKind(t, err, accounts.KindForbidden, "exige SSO")
	// Quien invita la cumple: si no, ya no podría dar el acceso y su enlace no valdría.
	e.exec(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x02', $1, 'llave', '{}')`, e.owner.ID)
	e.exec(t, `UPDATE organizations SET require_sso = false, require_strong_auth = true WHERE id = $1`, e.org.ID)
	_, err = e.svc.AcceptInvitation(ctx, e.caller(ana), token)
	wantKind(t, err, accounts.KindForbidden, "exige dos pasos o passkey")
	if miembro() {
		t.Fatal("no entró")
	}
	e.exec(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x01', $1, 'llave', '{}')`, ana.ID)
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(ana), token); err != nil || !miembro() {
		t.Fatalf("con passkey entra: %v", err)
	}
}

func TestEnlaceNoAnulaUnBloqueoNiDevuelveAQuienExpulsaron(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	proj, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	// Bloqueada por la organización: ni el de la organización ni el de un proyecto suyo.
	vetada := e.nueva(t, "vetada")
	e.exec(t, `INSERT INTO org_blocks (org_id, user_id, reason, created_by) VALUES ($1, $2, 'abuso', $3)`, e.org.ID, vetada.ID, e.owner.ID)
	for _, token := range []string{org, proj} {
		_, err = e.svc.AcceptInvitation(ctx, e.caller(vetada), token)
		wantKind(t, err, accounts.KindForbidden, "bloqueada")
	}
	if _, err := e.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: e.proj.ID, Member: vetada.ID}); err == nil {
		t.Fatal("el enlace anuló el bloqueo")
	}
	// Con un enlace tomado y después expulsada: se anula con lo demás.
	echada := e.nueva(t, "echada")
	link, err := e.svc.LookupInvitation(ctx, proj, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.ClaimInvitation(ctx, e.q, nil, link, echada, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, "echada", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, echada.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(echada), proj)
	wantKind(t, err, accounts.KindNotFound, "expulsada, el enlace que tenía tomado ya no vale")
}

func TestTopesDeEnlaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	rate := func(err error, what string) {
		t.Helper()
		var ae *accounts.Error
		if accounts.KindOf(err) != accounts.KindRate || !errors.As(err, &ae) || ae.Retry <= 0 || !strings.Contains(err.Error(), "UTC") {
			t.Fatalf("%s: un tope dice cuándo, %v", what, err)
		}
	}
	// Por persona: el mismo cupo que las invitaciones por nombre.
	for i := range accounts.MaxInvitesPerDay {
		if _, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, ""); err != nil {
			t.Fatalf("la %d: %v", i+1, err)
		}
	}
	_, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "")
	rate(err, "por persona")
	// Por organización: los pendientes, también para la administración.
	for i := accounts.MaxInvitesPerDay; i < accounts.MaxPendingLinks; i++ {
		if _, _, err := e.svc.CreateInvitation(ctx, e.caller(e.admin), e.org, authz.RoleReader, ""); err != nil {
			t.Fatalf("la %d: %v", i+1, err)
		}
	}
	_, _, err = e.svc.CreateInvitation(ctx, e.caller(e.admin), e.org, authz.RoleReader, "")
	rate(err, "por organización")
	// Cada ámbito lista los suyos.
	org, _ := e.q.ListInvitations(ctx, store.ListInvitationsParams{OrgID: e.org.ID})
	proj, _ := e.q.ListInvitations(ctx, store.ListInvitationsParams{OrgID: e.org.ID, ProjectID: &e.proj.ID})
	if len(org) != accounts.MaxPendingLinks-accounts.MaxInvitesPerDay || len(proj) != accounts.MaxInvitesPerDay || proj[0].CreatedHandle != e.owner.Handle {
		t.Fatalf("pendientes: %d de la organización, %d del proyecto", len(org), len(proj))
	}
}

// enlaceA crea un enlace de la organización (p nil) o de un proyecto.
func (e *env) enlaceA(t *testing.T, creator store.User, p *store.Project) string {
	t.Helper()
	var token string
	var err error
	if p == nil {
		token, _, err = e.svc.CreateInvitation(context.Background(), e.caller(creator), e.org, authz.RoleReader, "")
	} else {
		token, _, err = e.svc.CreateProjectInvitation(context.Background(), e.caller(creator), *p, authz.RoleReader, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (e *env) enlaceVale(t *testing.T, token string, viewer uuid.UUID, what string) {
	t.Helper()
	if _, err := e.svc.LookupInvitation(context.Background(), token, viewer); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func (e *env) toma(t *testing.T, token string, u store.User) {
	t.Helper()
	link, err := e.svc.LookupInvitation(context.Background(), token, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.ClaimInvitation(context.Background(), e.q, nil, link, u, ""); err != nil {
		t.Fatal(err)
	}
}

func (e *env) rolDirecto(t *testing.T, handle string) uuid.UUID {
	t.Helper()
	roles, err := e.q.ListProjectRoles(context.Background(), e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.UserHandle == handle {
			return r.ID
		}
	}
	t.Fatalf("@%s no tiene acceso directo", handle)
	return uuid.Nil
}

func TestEnlacesSinTomarCaenAlExpulsar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, proj := e.enlaceA(t, e.owner, nil), e.enlaceA(t, e.owner, &e.proj)
	// Irse por su cuenta no toca los de los demás.
	if err := e.svc.RemoveMember(ctx, e.caller(e.reader), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	e.enlaceVale(t, org, uuid.Nil, "tras salir por su cuenta")
	ajeno, ana := e.enlaceA(t, e.owner, nil), e.nueva(t, "ana")
	e.toma(t, ajeno, ana)
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.maint.ID); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, org, uuid.Nil, "expulsión: el de la organización")
	enlaceGone(t, e, proj, uuid.Nil, "expulsión: el del proyecto")
	e.enlaceVale(t, ajeno, ana.ID, "el que ya tomó otra cuenta")
}

func TestEnlacesAlQuitarElAccesoAUnProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, handle := range []string{e.outsider.Handle, e.reader.Handle} {
		if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, handle, authz.RoleContributor); err != nil {
			t.Fatal(err)
		}
	}
	// A un miembro: solo cae el que tenía tomado.
	tomado, suelto := e.enlaceA(t, e.owner, &e.proj), e.enlaceA(t, e.owner, &e.proj)
	e.toma(t, tomado, e.reader)
	if err := e.svc.RemoveProjectRole(ctx, e.caller(e.owner), e.proj, e.rolDirecto(t, e.reader.Handle)); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, tomado, e.reader.ID, "el que tenía tomado")
	e.enlaceVale(t, suelto, uuid.Nil, "quitar a un miembro no anula los sueltos")
	// A alguien de fuera: también los sueltos.
	tomado = e.enlaceA(t, e.owner, &e.proj)
	e.toma(t, tomado, e.outsider)
	if err := e.svc.RemoveProjectRole(ctx, e.caller(e.owner), e.proj, e.rolDirecto(t, e.outsider.Handle)); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, tomado, e.outsider.ID, "de fuera: el tomado")
	enlaceGone(t, e, suelto, uuid.Nil, "de fuera: el suelto")
}

func TestEnlacesAlCaducarElAccesoDeAlguienDeFuera(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, e.outsider.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	suelto := e.enlaceA(t, e.owner, &e.proj)
	e.exec(t, `UPDATE project_roles SET expires_at = now() - interval '1 second' WHERE project_id = $1 AND user_id = $2`, e.proj.ID, e.outsider.ID)
	e.retirar(t, 1)
	enlaceGone(t, e, suelto, uuid.Nil, "acceso caducado")
}

func TestEnlacesDeQuienDejaDeSerDuenoNoReviven(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	jefa := e.nueva(t, "jefa")
	rol := func(r authz.Role) {
		t.Helper()
		if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, jefa.Handle, r); err != nil {
			t.Fatal(err)
		}
	}
	rol(authz.RoleOwner)
	proj := e.enlaceA(t, jefa, &e.proj)
	rol(authz.RoleMaintainer)
	rol(authz.RoleOwner)
	enlaceGone(t, e, proj, uuid.Nil, "dueña del proyecto otra vez")

	// En la organización.
	otra := e.nueva(t, "otra")
	duena := func() {
		t.Helper()
		if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, otra.Handle, authz.RoleOwner); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.AnswerOwnership(ctx, e.caller(otra), e.org, true); err != nil {
			t.Fatal(err)
		}
	}
	duena()
	org := e.enlaceA(t, otra, nil)
	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, otra.ID, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, otra.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(otra), e.org, true); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, org, uuid.Nil, "dueña de la organización otra vez")
}

func TestArchivarAnulaLosEnlaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	proj, org := e.enlaceA(t, e.owner, &e.proj), e.enlaceA(t, e.owner, nil)
	by := e.owner.ID
	if _, err := e.q.ArchiveProject(ctx, store.ArchiveProjectParams{ID: e.proj.ID, ArchivedBy: &by}); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, proj, uuid.Nil, "archivado")
	e.enlaceVale(t, org, uuid.Nil, "el de la organización sigue")
	_, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "")
	wantKind(t, err, accounts.KindConflict, "archivado no se invita")
	if _, err := e.q.UnarchiveProject(ctx, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, proj, uuid.Nil, "reabrir no lo devuelve")
}

func TestDesactivarAnulaLosEnlacesSinTomar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, proj := e.enlaceA(t, e.owner, nil), e.enlaceA(t, e.owner, &e.proj)
	if _, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), e.reader.Handle, true); err != nil {
		t.Fatal(err)
	}
	enlaceGone(t, e, org, uuid.Nil, "cuenta desactivada: el de su organización")
	enlaceGone(t, e, proj, uuid.Nil, "cuenta desactivada: el de un proyecto de su organización")
}
