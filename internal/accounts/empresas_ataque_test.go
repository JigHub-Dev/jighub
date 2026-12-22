package accounts_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func empresaCerrada(t *testing.T, err error, what string) {
	t.Helper()
	var ae *accounts.Error
	if !errors.As(err, &ae) || ae.Reason != accounts.ReasonEnterpriseClosed {
		t.Errorf("%s: %v, se esperaba «todavía no está abierto»", what, err)
	}
}

func TestEmpresasEnLaNubeSoloLaAdministracion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old, _, err := e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "De antes", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	e.svc.EnterpriseAdminOnly, e.svc.Contact = true, "ayuda@ejemplo.test"

	_, err = e.svc.ScimAuthenticate(ctx, e.org.Slug, old, "198.51.100.9")
	empresaCerrada(t, err, "token SCIM de antes")
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Otro", 0, "")
	empresaCerrada(t, err, "crear un token")
	_, err = e.svc.ScimTokens(ctx, e.caller(e.owner), e.org)
	empresaCerrada(t, err, "ver los tokens")
	_, err = e.svc.SSOState(ctx, e.caller(e.owner), e.org)
	empresaCerrada(t, err, "ver la conexión")
	_, err = e.svc.AddOrgDomain(ctx, e.caller(e.owner), e.org, "acme.test")
	empresaCerrada(t, err, "reclamar un dominio")
	_, err = e.svc.SaveSSOConnection(ctx, e.caller(e.owner), e.org, accounts.SSOInput{})
	empresaCerrada(t, err, "guardar OIDC")
	_, err = e.svc.SaveSAMLConnection(ctx, e.caller(e.owner), e.org, accounts.SAMLInput{})
	empresaCerrada(t, err, "guardar SAML")
	empresaCerrada(t, e.svc.SetRequireSSO(ctx, e.caller(e.owner), e.org, false), "exigir SSO")
	_, err = e.svc.ScimEvents(ctx, e.caller(e.owner), e.org)
	empresaCerrada(t, err, "registro de SCIM")

	raw, _, err := e.svc.CreateScimToken(ctx, e.caller(e.admin), e.org, "De la casa", 0, "")
	if err != nil {
		t.Fatalf("la administración sí puede: %v", err)
	}
	if p, err := e.svc.ScimAuthenticate(ctx, e.org.Slug, raw, "198.51.100.9"); err != nil || !p.Admin {
		t.Fatalf("su token sirve: %+v %v", p, err)
	}
}

func TestSumarPorNombreNoDaNadaSobreLaPersona(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.EnterpriseAdminOnly = true
	victima := e.newUser(t, "victima")
	// En la nube sumar por nombre ya solo invita (invitaciones_nombre_test.go); quienes quedaron dentro sin aceptar, antes de
	// eso, siguen marcados.
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: victima.ID, Role: string(authz.RoleReader)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE org_members SET unaccepted = true WHERE user_id = $1", victima.ID); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.StrongAuthReport(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, m := range rep.Members {
		if m.User.ID == victima.ID {
			seen = true
			if !m.Unknown || m.HasPasskey || m.HasTOTP {
				t.Errorf("la dueña no ve cómo protege su cuenta: %+v", m)
			}
		}
	}
	if !seen {
		t.Fatal("aparece como miembro")
	}
	// Ni la política de la organización le impide quitar sus propios factores.
	if _, err := e.pool.Exec(ctx, "UPDATE organizations SET require_strong_auth = true WHERE id = $1", e.org.ID); err != nil {
		t.Fatal(err)
	}
	if orgs, err := e.q.StrongAuthOrgsOf(ctx, victima.ID); err != nil || len(orgs) != 0 {
		t.Errorf("no la ata: %v %v", orgs, err)
	}
}

func TestScimAtaqueSobreQuienYaSalio(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	// Una cuenta que creó el directorio y ya salió: el token no le cambia nombre ni correo (le desviaría los avisos).
	creada, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("uno@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	uno, err := e.q.GetUser(ctx, creada.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(uno), e.org, uno.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, uno.ID, accounts.ScimUserInput{DisplayName: ptr("Otro"), Email: ptr("desvio@acme.test")}); err != nil {
		t.Fatal(err)
	}
	after, err := e.q.GetUser(ctx, uno.ID)
	if err != nil || after.DisplayName != uno.DisplayName || *after.Email != *uno.Email {
		t.Errorf("ya no es suya: %+v %v", after, err)
	}

	// Una cuenta que no creó el directorio y salió por su cuenta: no vuelve a sumarla.
	dos := e.newUser(t, "dos")
	email := "dos@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: dos.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(dos), e.org, dos.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ScimUpdateUser(ctx, p, dos.ID, accounts.ScimUserInput{Active: ptr(true)})
	wantKind(t, err, accounts.KindForbidden, "volver a sumar a quien salió")
	if e.memberRole(t, e.org, dos.ID) != "" {
		t.Error("sigue fuera")
	}
}

func TestScimAtaqueSalidaSinEnlaceYBearerBasura(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	tres := e.newUser(t, "tres")
	email := "tres@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: tres.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, tres.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(tres), e.org, tres.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email})
	wantKind(t, err, accounts.KindForbidden, "volver a sumar a quien salió sin haber estado enlazada")
	if e.memberRole(t, e.org, tres.ID) != "" {
		t.Error("sigue fuera")
	}

	before := len(e.auditRows(t, e.org))
	for _, raw := range []string{"", "basura", accounts.ScimPrefix + "x", "jh_pat_otro"} {
		if _, err := e.svc.ScimAuthenticate(ctx, e.org.Slug, raw, "198.51.100.66"); !errors.Is(err, accounts.ErrScimUnauthorized) {
			t.Errorf("%q: %v", raw, err)
		}
	}
	if after := len(e.auditRows(t, e.org)); after != before {
		t.Errorf("un desconocido escribió en la auditoría: %d → %d", before, after)
	}
}
