package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// cuentaCon crea la cuenta de ana@empresa.test como la deja SCIM: con correo, miembro de la organización y sin con qué entrar.
func (a *acct) cuentaCon(t *testing.T, rol string) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	mail := "ana@empresa.test"
	if err := a.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &mail}); err != nil {
		t.Fatal(err)
	}
	if rol != "" {
		if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: u.ID, Role: rol}); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

// Quien SCIM dio de alta no tiene passkey ni identidad: si el SSO no la reconociera, no podría entrar nunca.
func TestSSOCuentaSinEstrenarDeUnMiembro(t *testing.T) {
	ctx := context.Background()
	for _, jit := range []bool{true, false} {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: jit})
		u := a.cuentaCon(t, "contributor")
		out, err := a.loginSSO(conn, claims("s", "ANA@empresa.test"))
		if err != nil {
			t.Fatalf("alta automática %v: %v", jit, err)
		}
		if out.User.ID != u.ID || out.Created || out.Joined || out.Token == "" {
			t.Fatalf("debe entrar a la cuenta que ya había: %+v", out)
		}
		if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: u.ID}); role != "contributor" {
			t.Fatalf("conserva su rol: %q", role)
		}
		if acts := a.auditActions(t, u.ID); acts["sso.identity.linked"] != 1 || acts["sso.login"] != 1 {
			t.Fatalf("auditoría: %v", acts)
		}
		// La segunda entrada va ya por la identidad, y otro sub con el mismo correo no la toma.
		if again, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); err != nil || again.User.ID != u.ID {
			t.Fatalf("segunda entrada: %+v %v", again, err)
		}
		if _, err := a.loginSSO(conn, claims("otro", "ana@empresa.test")); !errors.Is(err, auth.ErrSSOEmailTaken) && !errors.Is(err, auth.ErrSSONotProvisioned) {
			t.Fatalf("otra identidad con su correo no entra: %v", err)
		}
	}
}

// La respuesta que el proveedor manda por su cuenta no estrena la cuenta: hay que empezar en jighub.
func TestSSOIniciadaPorElProveedorNoEstrenaCuentas(t *testing.T) {
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	u := a.cuentaCon(t, "contributor")
	_, err := a.s.LoginWithSSO(context.Background(), auth.SSOLogin{Connection: conn, Claims: claims("s", "ana@empresa.test"), IdPInitiated: true})
	if !errors.Is(err, auth.ErrSSOIdPStart) || a.auditActions(t, u.ID)["sso.identity.linked"] != 0 {
		t.Fatalf("iniciada por el proveedor: %v", err)
	}
}

// Cualquier cosa que haga de la cuenta algo de alguien la deja fuera: se vincula desde su sesión, no por el correo.
func TestSSONoTomaUnaCuentaPorElCorreo(t *testing.T) {
	ctx := context.Background()
	exec := func(t *testing.T, a *acct, sql string, args ...any) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for nombre, c := range map[string]struct {
		rol    string
		cambio func(t *testing.T, a *acct, u store.User)
	}{
		"no es miembro": {rol: ""},
		"es dueña":      {rol: "owner"},
		"tiene passkey": {rol: "reader", cambio: func(t *testing.T, a *acct, u store.User) {
			exec(t, a, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x01', $1, 'llave', '{}')`, u.ID)
		}},
		"tiene otra identidad": {rol: "reader", cambio: func(t *testing.T, a *acct, u store.User) {
			exec(t, a, `INSERT INTO identities (user_id, provider, subject, login, email_verified, display_name, avatar_url) VALUES ($1, 'github', '7', 'ana', true, 'Ana', '')`, u.ID)
		}},
		"es miembro de otra organización": {rol: "reader", cambio: func(t *testing.T, a *acct, u store.User) {
			otra, err := a.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
			if err != nil {
				t.Fatal(err)
			}
			if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: otra.ID, UserID: u.ID, Role: "reader"}); err != nil {
				t.Fatal(err)
			}
		}},
		"administra la instalación": {rol: "reader", cambio: func(t *testing.T, a *acct, u store.User) {
			exec(t, a, `UPDATE users SET is_instance_admin = true WHERE id = $1`, u.ID)
		}},
	} {
		// En la nube la entrada va fijada a su organización: la de fuera tiene que verse igual.
		for _, modo := range []string{"instalable", "nube"} {
			t.Run(nombre+", "+modo, func(t *testing.T) {
				a := newAcct(t)
				conn := a.sso(t, ssoSetup{Active: true, JIT: true})
				u := a.cuentaCon(t, c.rol)
				if c.cambio != nil {
					c.cambio(t, a, u)
				}
				s, lctx := a.s, ctx
				if modo == "nube" {
					app := dbtest.CloudPool(t, a.pool)
					var err error
					if s, err = auth.New(app, store.New(app), base, false); err != nil {
						t.Fatal(err)
					}
					lctx = rls.WithOrg(ctx, a.org.ID)
				}
				out, err := s.LoginWithSSO(lctx, auth.SSOLogin{Connection: conn, Claims: claims("s", "ana@empresa.test"), Client: auth.Client{IP: "203.0.113.7"}})
				if !errors.Is(err, auth.ErrSSOEmailTaken) {
					t.Fatalf("no se vincula por el correo: %+v %v", out, err)
				}
			})
		}
	}
}

// Quien el proveedor dio de baja por SCIM no vuelve a entrar en la organización por SSO, aunque el alta automática siga encendida.
func TestSSONoReactivaUnaBajaDeSCIM(t *testing.T) {
	ctx := context.Background()
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	u := a.cuentaCon(t, "contributor")
	antes := a.cuentaDeBaja(t, "beto")
	if _, err := a.loginSSO(conn, claims("b", antes)); !errors.Is(err, auth.ErrSSODeactivated) {
		t.Fatalf("de baja antes de estrenarla: %v", err)
	}
	if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active, stored_role, scim_created) VALUES ($1, 'user', $2, 'ana@empresa.test', false, 'contributor', true)`, a.org.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, a.org.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if out, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, auth.ErrSSODeactivated) {
		t.Fatalf("la baja manda: %+v %v", out, err)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: u.ID}); role != "" {
		t.Fatalf("no se vuelve a sumar: %q", role)
	}
}

// Borrar la cuenta que se dio de baja no abre la puerta: el alta automática mira la huella del correo y no crea otra.
func TestSSONoCreaOtraCuentaTrasBorrarLaDeBaja(t *testing.T) {
	ctx := context.Background()
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	mail := "vuelve@empresa.test"
	if _, err := a.q.ScimMarcarBaja(ctx, store.ScimMarcarBajaParams{OrgID: a.org.ID, UserID: uuid.New(), UserName: mail}); err != nil {
		t.Fatal(err)
	}
	if out, err := a.loginSSO(conn, claims("v", mail)); !errors.Is(err, auth.ErrSSODeactivated) {
		t.Fatalf("la baja manda también sobre una cuenta nueva: %+v %v", out, err)
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE lower(email) = $1`, mail).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("no debe quedar cuenta: %d", n)
	}
}

// cuentaDeBaja es la que SCIM creó y dio de baja sin que nadie llegara a entrar. Devuelve su correo.
func (a *acct) cuentaDeBaja(t *testing.T, handle string) string {
	t.Helper()
	ctx := context.Background()
	u, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	mail := handle + "@empresa.test"
	if err := a.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &mail}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active, scim_created) VALUES ($1, 'user', $2, $3, false, true)`, a.org.ID, u.ID, mail); err != nil {
		t.Fatal(err)
	}
	return mail
}

// Quien la organización vetó no vuelve a entrar en ella por SSO, aunque el alta automática siga encendida.
func TestSSORespetaElVetoDeLaOrganizacion(t *testing.T) {
	ctx := context.Background()
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	u := a.cuentaCon(t, "contributor")
	if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, a.org.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.q.BlockInOrg(ctx, store.BlockInOrgParams{OrgID: a.org.ID, UserID: u.ID, Reason: "salió"}); err != nil {
		t.Fatal(err)
	}
	if out, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, accounts.ErrOrgVetoed) {
		t.Fatalf("el veto manda: %+v %v", out, err)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: u.ID}); role != "" {
		t.Fatalf("no se vuelve a sumar: %q", role)
	}
}
