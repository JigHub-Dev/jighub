package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/store"
)

// invitacionDe crea una invitación a «equipo» hecha por una dueña de la organización; admin: que además administra la instalación.
func invitacionDe(t *testing.T, p *puerta, handle string, admin bool) string {
	t.Helper()
	ctx := context.Background()
	q := p.q.(*store.Queries)
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if admin {
		if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
			t.Fatal(err)
		}
		u.IsInstanceAdmin = true
	}
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := accounts.New(p.pl, authz.New(q)).CreateInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(u)}, org, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// sinAlta comprueba que con esa invitación no se empieza ninguna passkey ni se crea ninguna cuenta.
func sinAlta(t *testing.T, p *puerta, token string) {
	t.Helper()
	antes := p.cuenta(t, `SELECT count(*) FROM users`)
	if w := p.sendJSON(t, "/invitacion/"+token+"/inicio", []byte(`{"handle":"intrusa"}`)); w.Code != http.StatusForbidden {
		t.Fatalf("la passkey no debe empezar: %d %s", w.Code, w.Body.String())
	}
	if p.cuenta(t, `SELECT count(*) FROM users`) != antes {
		t.Fatal("se creó una cuenta")
	}
}

func TestInvitacionCorrientePideElCorreo(t *testing.T) {
	for _, policy := range []string{auth.SignupInvite, auth.SignupOpen} {
		t.Run(policy, func(t *testing.T) {
			p := newPuerta(t, policy, true, true)
			token := invitacionDe(t, p, "duena", false)
			path := "/invitacion/" + token
			if page := expect(t, p.visit(t, path), 200, "Mandarme el código"); strings.Contains(page, "Crear cuenta con passkey") {
				t.Fatal("sin correo demostrado no se ofrece la passkey")
			}
			sinAlta(t, p, token)
			goesTo(t, p.send(t, path+"/correo", url.Values{"email": {"eva@prueba.test"}}), path)
			code := p.code(t)
			expect(t, p.visit(t, path), 200, "eva@prueba.test", `name="codigo"`)
			sinAlta(t, p, token) // pedido el código, pero sin escribirlo
			goesTo(t, p.send(t, path+"/codigo", url.Values{"codigo": {code}}), path)
			expect(t, p.visit(t, path), 200, "Correo confirmado", "Crear cuenta con passkey")
			if w := register(t, p, path+"/inicio", path+"/fin", map[string]string{"handle": "eva"}); w.Code != 200 || p.jar[auth.CookieName] == nil {
				t.Fatalf("alta con invitación: %d %s", w.Code, w.Body.String())
			}
			const miembro = `SELECT count(*) FROM users u JOIN org_members m ON m.user_id = u.id WHERE u.handle = 'eva' AND u.email = 'eva@prueba.test' AND m.role = 'reader'`
			if n := p.cuenta(t, miembro); n != 0 {
				t.Fatalf("crear la cuenta no acepta nada: %d", n)
			}
			// Vuelve a la invitación y la acepta a mano; el GET no basta.
			expect(t, p.visit(t, path), 200, "Aceptar como @eva")
			if n := p.cuenta(t, miembro); n != 0 {
				t.Fatalf("abrir la página no acepta nada: %d", n)
			}
			goesTo(t, p.send(t, path+"/aceptar", url.Values{}), "/proyectos")
			if n := p.cuenta(t, miembro); n != 1 {
				t.Fatalf("aceptada, entra en la organización: %d", n)
			}
		})
	}
}

func TestInvitacionCorrienteSinComoCrearLaCuenta(t *testing.T) {
	for name, c := range map[string]struct {
		policy, dice string
		mail         bool
		opt          func(*config.Config)
	}{
		"registro cerrado": {auth.SignupClosed, "solo sirve para una cuenta que ya exista", true, func(*config.Config) {}},
		"tope de cuentas":  {auth.SignupOpen, "no se pueden crear cuentas nuevas", true, func(c *config.Config) { c.MaxAccounts = 1 }},
		"sin correo":       {auth.SignupInvite, "no tiene cómo comprobar tu correo", false, func(*config.Config) {}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPuerta(t, c.policy, c.mail, true, c.opt)
			token := invitacionDe(t, p, "duena", false)
			path := "/invitacion/" + token
			if page := expect(t, p.visit(t, path), 200, c.dice, "Entra"); strings.Contains(page, "Mandarme el código") || strings.Contains(page, "Crear cuenta con passkey") {
				t.Fatal("no se ofrece crear la cuenta")
			}
			goesTo(t, p.send(t, path+"/correo", url.Values{"email": {"eva@prueba.test"}}), path)
			if c.mail {
				if mails := p.inbox(); len(mails) != 0 {
					t.Fatalf("no sale ningún correo: %+v", mails)
				}
			}
			sinAlta(t, p, token)

			// Quien ya tiene cuenta la acepta como siempre.
			ctx := context.Background()
			u, err := p.q.(*store.Queries).CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
			if err != nil {
				t.Fatal(err)
			}
			session, err := p.service.NewSession(ctx, u.ID, auth.Client{})
			if err != nil {
				t.Fatal(err)
			}
			p.jar[auth.CookieName] = &http.Cookie{Name: auth.CookieName, Value: session}
			goesTo(t, p.send(t, path+"/aceptar", url.Values{}), "/proyectos")
			if n := p.cuenta(t, `SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE u.handle = 'beto'`); n != 1 {
				t.Fatalf("la cuenta que ya existía entra en la organización: %d", n)
			}
		})
	}
}

// Sin correo ni proveedores, a quien no administra la instalación se le dice que su enlace no crea cuentas.
func TestEnlaceSinComoCrearLaCuentaSeAvisaAQuienInvita(t *testing.T) {
	p := newPuerta(t, auth.SignupInvite, false, true)
	invitacionDe(t, p, "duena", false)
	ctx := context.Background()
	u, err := p.q.(*store.Queries).GetUserByHandle(ctx, "duena")
	if err != nil {
		t.Fatal(err)
	}
	session, err := p.service.NewSession(ctx, u.ID, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	p.jar[auth.CookieName] = &http.Cookie{Name: auth.CookieName, Value: session}
	if page := expect(t, p.visit(t, "/orgs/equipo/miembros"), 200, "este enlace no crea cuentas"); strings.Contains(page, "la crea desde el mismo enlace") {
		t.Fatal("se promete un alta que no se puede hacer")
	}
}

// La administración de la instalación invita como siempre: sin correo, con el registro cerrado y por encima del tope.
func TestInvitacionDeLaAdministracionNoCambia(t *testing.T) {
	p := newPuerta(t, auth.SignupClosed, false, true, func(c *config.Config) { c.MaxAccounts = 1 })
	token := invitacionDe(t, p, "jefa", true)
	path := "/invitacion/" + token
	expect(t, p.visit(t, path), 200, "Crear cuenta con passkey")
	if w := register(t, p, path+"/inicio", path+"/fin", map[string]string{"handle": "eva"}); w.Code != 200 || p.jar[auth.CookieName] == nil {
		t.Fatalf("alta con invitación de la administración: %d %s", w.Code, w.Body.String())
	}
}
