package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Quien el directorio dio de baja no vuelve con un enlace de invitación: ni con su cuenta ni con otra nueva del mismo correo,
// aunque el enlace se cree después. El rechazo no gasta la invitación.
func TestScimBajaNoVuelvePorInvitacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	email := "baja@acme.test"
	created, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, p, created.ID); err != nil {
		t.Fatal(err)
	}
	link, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}

	fired, err := e.q.GetUser(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(fired), link)
	wantKind(t, err, accounts.KindForbidden, "la cuenta dada de baja")
	other := e.newUser(t, "otra-cuenta")
	upper := "Baja@ACME.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: other.ID, Email: &upper}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(other), link)
	wantKind(t, err, accounts.KindForbidden, "una cuenta nueva con el mismo correo")
	if e.memberRole(t, e.org, fired.ID) != "" || e.memberRole(t, e.org, other.ID) != "" {
		t.Error("ninguna de las dos debe quedar dentro")
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), link); err != nil {
		t.Fatalf("la invitación sigue valiendo para quien no tiene baja: %v", err)
	}
}

// La baja anula en el acto los enlaces sin usar, también si la persona ya no era miembro, y queda guardada: un enlace así no lo
// usa ni una cuenta sin correo.
func TestScimBajaDeQuienYaNoEsMiembroAnulaEnlaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	email := "salio@acme.test"
	created, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email})
	if err != nil {
		t.Fatal(err)
	}
	// Desde la web no se quita a quien puso el directorio: sale por otro camino.
	if _, err := e.pool.Exec(ctx, "DELETE FROM org_members WHERE org_id = $1 AND user_id = $2", e.org.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	link, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, p, created.ID); err != nil {
		t.Fatal(err)
	}
	var active bool
	if err := e.pool.QueryRow(ctx, "SELECT active FROM scim_resources WHERE org_id = $1 AND user_id = $2", e.org.ID, created.ID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active {
		t.Error("la baja se guarda aunque ya no fuera miembro")
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.newUser(t, "sin-correo")), link); err == nil {
		t.Error("el enlace pendiente debe quedar anulado")
	}
	events, err := e.svc.ScimEvents(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, ev := range events {
		seen += ev.Invitations
	}
	if seen != 1 {
		t.Errorf("el dueño debe ver cuántos enlaces se anularon: %d", seen)
	}
	// Repetir la baja no anula los enlaces creados después.
	later, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, p, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), later); err != nil {
		t.Errorf("repetir la baja anuló un enlace nuevo: %v", err)
	}
}

// Borrar la cuenta borra su enlace SCIM, pero no la marca: otra cuenta con el mismo correo sigue sin entrar. Reactivarla la
// levanta.
func TestScimBajaSobreviveAlBorrarLaCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	email := "borrada@acme.test"
	created, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, p, created.ID); err != nil {
		t.Fatal(err)
	}
	// Lo que hace con ello el borrado de la cuenta (baja.sql).
	for _, sql := range []string{"DELETE FROM scim_resources WHERE user_id = $1", "UPDATE users SET email = NULL WHERE id = $1"} {
		if _, err := e.pool.Exec(ctx, sql, created.ID); err != nil {
			t.Fatal(err)
		}
	}
	link, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	again := e.newUser(t, "vuelve")
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: again.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(again), link)
	wantKind(t, err, accounts.KindForbidden, "otra cuenta con el correo de la borrada")
	if err := e.q.ScimLevantarBaja(ctx, store.ScimLevantarBajaParams{OrgID: e.org.ID, UserID: again.ID, UserName: email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(again), link); err != nil {
		t.Fatalf("levantada la marca, la invitación vale: %v", err)
	}
}

// Un alta desactivada que se rechaza también es una baja: marca, anula los enlaces sin usar y los reintentos no tocan los nuevos.
func TestScimAltaDesactivadaRechazadaTambienEsBaja(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	p.Admin = false // el token de un dueño corriente: no crea cuentas desactivadas
	email, off := "nunca@acme.test", false
	before, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	in := accounts.ScimUserInput{UserName: &email, Active: &off}
	_, err = e.svc.ScimCreateUser(ctx, p, in)
	wantKind(t, err, accounts.KindForbidden, "SCIM no crea cuentas desactivadas")
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), before); err == nil {
		t.Error("el enlace pendiente debe quedar anulado")
	}
	link, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ScimCreateUser(ctx, p, in)
	wantKind(t, err, accounts.KindForbidden, "el reintento se rechaza igual")
	blocked := e.newUser(t, "llega")
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: blocked.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(blocked), link)
	wantKind(t, err, accounts.KindForbidden, "una cuenta con ese correo")
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), link); err != nil {
		t.Errorf("el reintento anuló un enlace nuevo: %v", err)
	}
}
