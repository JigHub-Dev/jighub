package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	scimBajas   = "/orgs/equipo/seguridad/scim/bajas"
	sinMarca    = "No había ninguna marca de baja vigente"
	sigueDeBaja = "sigue teniendo desactivado ese correo"
)

// scimMarcar deja la marca de baja de un correo en una organización, como la deja el proveedor.
func scimMarcar(t *testing.T, e *env, org, email string) {
	t.Helper()
	e.sql(t, `INSERT INTO scim_bajas (org_id, email_hash) SELECT id, sha256(convert_to(lower($2::text), 'UTF8')) FROM organizations WHERE slug = $1`, org, email)
}

// scimVigentes cuenta las marcas sin levantar de una organización.
func scimVigentes(t *testing.T, e *env, org string) int {
	t.Helper()
	return e.cuenta(t, `SELECT count(*) FROM scim_bajas h JOIN organizations o ON o.id = h.org_id WHERE o.slug = $1 AND h.lifted_at IS NULL`, org)
}

// scimLevantar envía el formulario y devuelve la página a la que vuelve, con su aviso.
func scimLevantar(t *testing.T, e *env, email string) string {
	t.Helper()
	w := e.cpost(t, scimBajas, url.Values{"correo": {email}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != scimBajas {
		t.Fatalf("levantar %s: %d %s", email, w.Code, w.Header().Get("Location"))
	}
	r := httptest.NewRequest(http.MethodGet, origin+scimBajas, nil)
	r.AddCookie(e.cookie)
	if c := cookieOf(w, "jighub_aviso"); c != nil {
		r.AddCookie(c)
	}
	page := httptest.NewRecorder()
	e.h.ServeHTTP(page, r)
	return expect(t, page, 200)
}

func TestScimLevantarBajaAvisaYAudita(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	bruno := e.addUser(t, "bruno", "owner", false)
	e.addUser(t, "marta", "maintainer", false)
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajena := e.addUser(t, "carla", "", false)
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: ajena.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const correo = "vieja@equipo.test"
	scimMarcar(t, e, "equipo", correo)
	scimMarcar(t, e, "otra", correo)
	// Quien vuelve con ese correo, en una cuenta nueva.
	nueva := e.addUser(t, "nueva", "", false)
	email := correo
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: nueva.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	cerrada := func() bool {
		t.Helper()
		off, err := e.q.ScimDeactivatedForJoin(ctx, store.ScimDeactivatedForJoinParams{UserID: nueva.ID, OrgID: org.ID})
		if err != nil {
			t.Fatal(err)
		}
		return off
	}
	if !cerrada() {
		t.Fatal("con la marca no puede volver")
	}

	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "Levantar una baja", scimBajas)
	expect(t, e.get(t, scimBajas), 200, "Levantar una baja SCIM", "Levantar la marca")

	// Se escribe con otras mayúsculas y espacios: es la misma huella.
	if b := scimLevantar(t, e, "  Vieja@Equipo.TEST "); !strings.Contains(b, "Marca de baja levantada") {
		t.Fatalf("no dice que se levantó: %.600s", b)
	}
	if cerrada() || scimVigentes(t, e, "equipo") != 0 {
		t.Error("la marca sigue cerrando el paso")
	}
	if scimVigentes(t, e, "otra") != 1 {
		t.Error("la marca de otra organización no se toca")
	}

	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'scim.mark.lifted' AND org_id = $1`, org.ID); n != 1 {
		t.Errorf("entradas en la auditoría: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action IN ('scim.mark.lifted', 'account.scim.lifted')
		AND (resource_id ILIKE '%vieja@%' OR detail::text ILIKE '%vieja@%')`); n != 0 {
		t.Error("la auditoría no guarda el correo entero")
	}
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Levantó una marca de baja SCIM")
	// El aviso es para el otro dueño: ni quien la levantó, ni quien no es dueño, ni los de otra organización.
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'account.scim.lifted'`); n != 1 {
		t.Errorf("avisos anotados: %d", n)
	}
	if _, err := notify.New(e.q, nil, nil).PublishSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	inbox, err := e.q.ListInbox(ctx, store.ListInboxParams{UserID: bruno.ID, MaxFilas: 10})
	if err != nil {
		t.Fatal(err)
	}
	avisado := false
	for _, n := range inbox {
		avisado = avisado || strings.Contains(n.Title, "Se levantó una baja SCIM")
	}
	if !avisado {
		t.Errorf("el otro dueño no recibe el aviso: %+v", inbox)
	}

	// Repetirlo no anota ni avisa otra vez.
	if b := scimLevantar(t, e, correo); !strings.Contains(b, sinMarca) {
		t.Errorf("sin marca vigente: %.600s", b)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action IN ('scim.mark.lifted', 'account.scim.lifted')`); n != 2 {
		t.Errorf("la repetición dejó rastro: %d líneas", n)
	}
}

// La respuesta sobre un correo sin marca es la misma exista o no una cuenta con él.
func TestScimLevantarBajaNoRevelaCuentas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ajena := e.addUser(t, "carla", "", false)
	email := "carla@fuera.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ajena.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	for _, correo := range []string{email, "nadie@fuera.test"} {
		if b := scimLevantar(t, e, correo); !strings.Contains(b, sinMarca) {
			t.Errorf("%s: %.600s", correo, b)
		}
	}
	if b := scimLevantar(t, e, "sin-arroba"); !strings.Contains(b, "Escribe el correo completo") {
		t.Errorf("correo mal escrito: %.600s", b)
	}
}

func TestScimLevantarBajaConElProveedorTodaviaDandolaDeBaja(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	lola := e.addUser(t, "lola", "", false)
	email := "lola@equipo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: lola.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	scimRawToken(t, e, "equipo", 0, time.Hour, false) // el proveedor sigue conectado
	const enDirectorio = "L.Perez@corp.test"
	e.sql(t, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active) SELECT id, 'user', $1, $2, false FROM organizations WHERE slug = 'equipo'`,
		lola.ID, enDirectorio)
	scimMarcar(t, e, "equipo", email)
	scimMarcar(t, e, "equipo", enDirectorio)

	// Ni por el correo de la cuenta ni por el userName del directorio.
	for _, correo := range []string{email, strings.ToLower(enDirectorio)} {
		if b := scimLevantar(t, e, correo); !strings.Contains(b, sigueDeBaja) {
			t.Errorf("%s: no dice por qué no se levanta: %.600s", correo, b)
		}
	}
	if n := scimVigentes(t, e, "equipo"); n != 2 {
		t.Errorf("marcas vigentes: %d, se esperaban las 2", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action IN ('scim.mark.lifted', 'account.scim.lifted')`); n != 0 {
		t.Errorf("lo rechazado no se anota como levantado: %d", n)
	}

	// Lo que tenga desactivado otra organización no cuenta aquí.
	if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE scim_resources SET org_id = (SELECT id FROM organizations WHERE slug = 'otra') WHERE user_id = $1`, lola.ID)
	if b := scimLevantar(t, e, email); !strings.Contains(b, "Marca de baja levantada") {
		t.Errorf("la baja de otra organización no la retiene: %.600s", b)
	}
}

func TestScimLevantarBajaCuandoLaOrganizacionDejoScim(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	lola := e.addUser(t, "lola", "", false)
	email := "lola@equipo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: lola.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO scim_resources (org_id, kind, user_id, user_name, active) SELECT id, 'user', $1, $2, false FROM organizations WHERE slug IN ('equipo', 'otra')`,
		lola.ID, email)
	scimMarcar(t, e, "equipo", email)
	scimMarcar(t, e, "otra", email)
	scimRawToken(t, e, "equipo", 0, time.Hour, false)
	scimRawToken(t, e, "otra", 0, time.Hour, false) // el token de otra organización no cuenta aquí
	cerrada := func(slug string) (dentro, alSumarse bool) {
		t.Helper()
		org, err := e.q.GetOrgBySlug(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		if dentro, err = e.q.ScimDeactivatedInOrg(ctx, store.ScimDeactivatedInOrgParams{OrgID: org.ID, UserID: lola.ID}); err != nil {
			t.Fatal(err)
		}
		if alSumarse, err = e.q.ScimDeactivatedForJoin(ctx, store.ScimDeactivatedForJoinParams{UserID: lola.ID, OrgID: org.ID}); err != nil {
			t.Fatal(err)
		}
		return dentro, alSumarse
	}
	activos := func(slug string) int {
		t.Helper()
		return e.cuenta(t, `SELECT count(*) FROM scim_resources r JOIN organizations o ON o.id = r.org_id WHERE o.slug = $1 AND r.user_id = $2 AND r.active`, slug, lola.ID)
	}

	// Con un token vigente, nada cambia.
	if b := scimLevantar(t, e, email); !strings.Contains(b, sigueDeBaja) {
		t.Fatalf("con token vigente no se levanta: %.600s", b)
	}
	if activos("equipo") != 0 || scimVigentes(t, e, "equipo") != 1 {
		t.Fatal("lo rechazado no toca ni el registro ni la marca")
	}

	// Sin ninguno vigente (revocado o vencido), se levanta y puede volver.
	e.sql(t, `UPDATE scim_tokens SET revoked_at = now() WHERE org_id = (SELECT id FROM organizations WHERE slug = 'equipo')`)
	scimRawToken(t, e, "equipo", 48*time.Hour, time.Hour, false)
	if b := scimLevantar(t, e, email); !strings.Contains(b, "Marca de baja levantada") {
		t.Fatalf("sin token vigente se levanta: %.600s", b)
	}
	if dentro, alSumarse := cerrada("equipo"); dentro || alSumarse {
		t.Errorf("sigue sin poder volver: %v %v", dentro, alSumarse)
	}
	if activos("equipo") != 1 || scimVigentes(t, e, "equipo") != 0 {
		t.Error("el registro queda sin efecto y la marca levantada")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'scim.mark.lifted' AND detail->>'registros_scim_sin_efecto' = '1'`); n != 1 {
		t.Errorf("la auditoría dice que el registro quedó sin efecto: %d", n)
	}
	// La cuenta sigue, y la otra organización está como estaba.
	mustUser(t, e, "lola")
	if dentro, alSumarse := cerrada("otra"); !dentro || !alSumarse {
		t.Errorf("la otra organización no se toca: %v %v", dentro, alSumarse)
	}
	if activos("otra") != 0 || scimVigentes(t, e, "otra") != 1 {
		t.Error("la otra organización conserva su registro y su marca")
	}
}

func TestScimLevantarBajaSoloDuenosConIdentidadConfirmada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	const correo = "vieja@equipo.test"
	scimMarcar(t, e, "equipo", correo)
	if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	scimMarcar(t, e, "otra", correo)
	form := url.Values{"correo": {correo}}

	// El dueño de una organización no llega a la de otra.
	if w := e.get(t, "/orgs/otra/seguridad/scim/bajas"); w.Code != http.StatusNotFound {
		t.Errorf("otra organización, pantalla: %d", w.Code)
	}
	if w := e.cpost(t, "/orgs/otra/seguridad/scim/bajas", form); w.Code != http.StatusNotFound {
		t.Errorf("otra organización, envío: %d", w.Code)
	}

	// Sin confirmar la identidad se pide antes, y no se pierde lo escrito.
	e.activarTOTP(t) // sin ningún factor no hay con qué confirmar y no se pide
	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, scimBajas, form), 200, pideConfirmar, `value="`+correo+`"`)

	for handle, role := range map[string]string{"marta": "maintainer", "lucas": "reader"} {
		e.sessionFor(t, e.addUser(t, handle, role, false).ID)
		if w := e.get(t, scimBajas); w.Code != http.StatusNotFound {
			t.Errorf("%s, pantalla: %d", handle, w.Code)
		}
		if w := e.cpost(t, scimBajas, form); w.Code != http.StatusNotFound {
			t.Errorf("%s, envío: %d", handle, w.Code)
		}
	}
	// La administración de la instalación, sin ser dueña de la organización, tampoco.
	e.sessionFor(t, e.addUser(t, "root", "", true).ID)
	expect(t, e.get(t, scimBajas), http.StatusForbidden, "Solo un dueño de la organización")
	expect(t, e.cpost(t, scimBajas, form), http.StatusForbidden, "Solo un dueño de la organización")

	if scimVigentes(t, e, "equipo") != 1 || scimVigentes(t, e, "otra") != 1 {
		t.Error("nadie sin permiso levanta una marca")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action IN ('scim.mark.lifted', 'account.scim.lifted')`); n != 0 {
		t.Errorf("sin permiso no queda como levantada: %d", n)
	}
}
