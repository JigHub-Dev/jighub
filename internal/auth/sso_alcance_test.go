package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// La sesión que nace del SSO de una organización solo se da a quien pregunta desde ella, y quien tiene passkey no entra
// solo con la palabra del proveedor.
func TestSSOSesionDeSuOrganizacion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	// Con otra organización en la instalación, la conexión ya no abre la cuenta entera.
	if _, err := a.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}

	out, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil || out.Token == "" {
		t.Fatalf("entrada: %+v %v", out, err)
	}
	if _, err := a.s.UserFor(ctx, out.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("sin decir desde qué organización, la sesión de SSO no vale: %v", err)
	}
	from := func(org uuid.UUID) context.Context {
		return authz.WithSSOSession(ctx, authz.SSOSession{UserID: out.User.ID, OrgID: org, Open: true, Narrow: true})
	}
	if u, err := a.s.UserFor(from(conn.OrgID), out.Token); err != nil || u.ID != out.User.ID {
		t.Fatalf("desde su organización: %v", err)
	}
	if _, err := a.s.UserFor(from(uuid.New()), out.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("desde otra organización: %v", err)
	}
	// Recortada, sigue pudiendo preguntar si su cuenta está activa (cerrar su propuesta), y nada más de la cuenta.
	az, me, account := authz.New(a.q), authz.ActorOf(out.User), authz.UserRes(out.User.ID)
	if !az.Can(from(conn.OrgID), me, authz.UserRead, account) {
		t.Fatal("el perfil propio no se recorta")
	}
	for _, act := range []authz.Action{authz.TokenManage, authz.AgentCreate, authz.UserReplies, authz.UserCommunity} {
		if az.Can(from(conn.OrgID), me, act, account) {
			t.Errorf("%s sobre la cuenta con una sesión de una organización", act)
		}
	}
	// Una sesión que no es de SSO no cambia.
	plain, err := a.s.NewSession(ctx, out.User.ID, auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.UserFor(ctx, plain); err != nil {
		t.Fatalf("la sesión normal: %v", err)
	}

	// El alta de TOTP que dejó a medias una sesión anterior no la hereda la siguiente.
	if _, err := a.pool.Exec(ctx, `INSERT INTO user_totp (user_id, secret_sealed) VALUES ($1, '\x01')`, out.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test")); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM user_totp WHERE user_id = $1`, out.User.ID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("alta pendiente tras entrar por SSO: %d %v", pending, err)
	}

	if _, err := a.pool.Exec(ctx, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x01', $1, 'llave', '{}')`, out.User.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test")); !errors.Is(err, auth.ErrSSOOwnPasskey) || again.Token != "" {
		t.Fatalf("con passkey el SSO solo no abre sesión: %+v %v", again, err)
	}
}

// Tampoco en la instalación de una sola empresa entra quien tiene passkey solo con el SSO, salvo que el proveedor dé fe.
func TestSSOUnaEmpresaNoSaltaLaPasskey(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true, AMR: []string{"mfa"}})
	admin, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "admin", DisplayName: "Admin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE sso_connections SET created_by = $1 WHERE id = $2`, admin.ID, conn.ID); err != nil {
		t.Fatal(err)
	}
	out, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil || out.Token == "" {
		t.Fatalf("entrada: %+v %v", out, err)
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x01', $1, 'llave', '{}')`, out.User.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test")); !errors.Is(err, auth.ErrSSOOwnPasskey) || again.Token != "" {
		t.Fatalf("con passkey y sin amr: %+v %v", again, err)
	}
	cl := claims("sub-1", "ana@empresa.test")
	cl.AMR = []string{"mfa"}
	if again, err := a.loginSSO(conn, cl); err != nil || again.Token == "" {
		t.Fatalf("con el amr aceptado: %+v %v", again, err)
	}
}
