package oauthsrv_test

import (
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

func (e *env) instanceAdmin() store.User {
	e.t.Helper()
	if err := e.q.SetInstanceAdmin(e.ctx, store.SetInstanceAdminParams{ID: e.ana.ID, IsInstanceAdmin: true}); err != nil {
		e.t.Fatal(err)
	}
	u := e.ana
	u.IsInstanceAdmin = true
	return u
}

// published deja una aplicación de beto en el directorio.
func (e *env) published(admin store.User, scopes ...string) store.OauthApp {
	e.t.Helper()
	app, _ := e.newApp(e.beto, false, scopes...)
	owner := e.caller(e.beto)
	app, err := e.svc.UpdateApp(e.ctx, owner, app.ID, oauthsrv.AppInput{Name: app.Name, HomepageURL: "https://panel.example.com",
		RedirectURIs: []string{redirect}, Scopes: scopes})
	if err != nil {
		e.t.Fatalf("UpdateApp: %v", err)
	}
	in := oauthsrv.ListingInput{Summary: "Ordena las propuestas que esperan revisión.", Details: "Explicación.", Category: "revision",
		HelpURL: "https://panel.example.com/ayuda", PrivacyURL: "https://panel.example.com/privacidad", Reasons: map[string]string{}}
	for _, sc := range scopes {
		in.Reasons[sc] = "Para enseñar la lista."
	}
	if err := e.svc.SaveListing(e.ctx, owner, app.ID, in); err != nil {
		e.t.Fatalf("SaveListing: %v", err)
	}
	if err := e.svc.SubmitListing(e.ctx, owner, app.ID); err != nil {
		e.t.Fatalf("SubmitListing: %v", err)
	}
	_, card, err := e.svc.Listing(e.ctx, owner, app.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.svc.ApproveListing(e.ctx, e.caller(admin), app.ID, card.Revision); err != nil {
		e.t.Fatalf("ApproveListing: %v", err)
	}
	return app
}

func TestDirectorioSoloEnsenaLoAprobado(t *testing.T) {
	e := newEnv(t)
	admin := e.instanceAdmin()
	app := e.published(admin, "project.read")
	if _, err := e.svc.Card(e.ctx, app.ClientID); err != nil {
		t.Fatalf("la ficha aprobada debe verse: %v", err)
	}

	// Cambiar la dirección de retorno vuelve a pedir visto bueno.
	if _, err := e.svc.UpdateApp(e.ctx, e.caller(e.beto), app.ID, oauthsrv.AppInput{Name: app.Name, HomepageURL: app.HomepageUrl,
		RedirectURIs: []string{"https://otra.example.com/cb"}, Scopes: app.Scopes}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Card(e.ctx, app.ClientID); err == nil {
		t.Error("con otra dirección no puede seguir publicada")
	}
	_, card, err := e.svc.Listing(e.ctx, e.caller(e.beto), app.ID)
	if err != nil || card.Status != oauthsrv.ListingPending {
		t.Fatalf("estado %q (%v), quería pendiente", card.Status, err)
	}
	if err := e.svc.ApproveListing(e.ctx, e.caller(admin), app.ID, card.Revision-1); err == nil {
		t.Error("no se aprueba una revisión que ya no es la de ahora")
	}
	if err := e.svc.ApproveListing(e.ctx, e.caller(e.beto), app.ID, card.Revision); err == nil {
		t.Error("quien no administra la instalación no aprueba")
	}
}

func TestInstalarEnLaCuentaLimitaLosProyectos(t *testing.T) {
	e := newEnv(t)
	app := e.published(e.instanceAdmin(), "project.read")
	access, _ := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	if !e.can(access, authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("antes de instalar, lee")
	}
	if err := e.svc.Install(e.ctx, e.caller(e.beto), oauthsrv.InstallInput{ClientID: app.ClientID, Revision: e.revision(app), Projects: nil}); err == nil {
		t.Error("sin proyectos ni «todos» no se instala")
	}
	if err := e.svc.Uninstall(e.ctx, e.caller(e.beto), app.ID); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if e.valid(access) {
		t.Error("quitar revoca los tokens")
	}
}

func TestQuitarDeLaOrganizacionYRetirar(t *testing.T) {
	e := newEnv(t)
	admin := e.instanceAdmin()
	app := e.published(admin, "project.read")
	access, _ := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})

	if err := e.svc.UninstallOrg(e.ctx, e.caller(e.beto), e.org.ID, app.ID); err == nil {
		t.Error("solo una dueña quita en la organización")
	}
	if err := e.svc.UninstallOrg(e.ctx, e.caller(e.ana), e.org.ID, app.ID); err != nil {
		t.Fatalf("UninstallOrg: %v", err)
	}
	if e.can(access, authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Error("quitada de la organización, no toca lo suyo")
	}
	if err := e.svc.Install(e.ctx, e.caller(e.ana), oauthsrv.InstallInput{ClientID: app.ClientID, Revision: e.revision(app), Org: e.org.ID, All: true}); err != nil {
		t.Fatalf("Install en la organización: %v", err)
	}
	if !e.can(access, authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Error("instalada otra vez, vuelve a leer")
	}

	if err := e.svc.Withdraw(e.ctx, e.caller(e.beto), app.ClientID, "no"); err == nil {
		t.Error("retirar es de la administración")
	}
	if err := e.svc.Withdraw(e.ctx, e.caller(admin), app.ClientID, "Pide de más."); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if e.valid(access) {
		t.Error("retirada, sus tokens no valen")
	}
	if _, err := e.svc.Card(e.ctx, app.ClientID); err == nil {
		t.Error("retirada, no se ve")
	}
}

func (e *env) revision(app store.OauthApp) int {
	e.t.Helper()
	c, err := e.svc.Card(e.ctx, app.ClientID)
	if err != nil {
		e.t.Fatal(err)
	}
	return c.Revision
}

// cruzadoConCanje corre cut mientras un canje de código de beto está a medias (tiene el código bloqueado y su autorización sin
// confirmar) y devuelve cuántas autorizaciones de la aplicación quedan vivas.
func (e *env) cruzadoConCanje(app store.OauthApp, cut func() error) int {
	e.t.Helper()
	e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer tx.Rollback(e.ctx)
	var code, grant string
	if err := tx.QueryRow(e.ctx, `SELECT id FROM oauth_codes WHERE app_id = $1 AND used_at IS NULL FOR UPDATE`, app.ID).Scan(&code); err != nil {
		e.t.Fatal(err)
	}
	if err := tx.QueryRow(e.ctx, `INSERT INTO oauth_grants (app_id, user_id, scopes) VALUES ($1, $2, '{project.read}') RETURNING id`, app.ID, e.beto.ID).Scan(&grant); err != nil {
		e.t.Fatal(err)
	}
	if _, err := tx.Exec(e.ctx, `UPDATE oauth_codes SET used_at = now(), grant_id = $2 WHERE id = $1`, code, grant); err != nil {
		e.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cut() }()
	// El corte tiene que quedarse esperando al canje.
	for waiting, tries := 0, 0; waiting == 0; tries++ {
		if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			e.t.Fatal(err)
		}
		if tries > 500 {
			e.t.Fatal("el corte no llegó a esperar al canje")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := tx.Commit(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	if err := <-done; err != nil {
		e.t.Fatal(err)
	}
	return e.vivas(app)
}

func (e *env) vivas(app store.OauthApp) (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM oauth_grants WHERE app_id = $1 AND revoked_at IS NULL`, app.ID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestRetirarNoDejaVivoUnCanjeSimultaneo(t *testing.T) {
	e := newEnv(t)
	admin := e.instanceAdmin()
	app := e.published(admin, "project.read")
	if n := e.cruzadoConCanje(app, func() error { return e.svc.Withdraw(e.ctx, e.caller(admin), app.ClientID, "Pide de más.") }); n != 0 {
		t.Errorf("quedan %d autorizaciones vivas tras retirar", n)
	}
	// Y lo que se colara después se barre al levantar la retirada.
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO oauth_grants (app_id, user_id, scopes) VALUES ($1, $2, '{project.read}')`, app.ID, e.beto.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Restore(e.ctx, e.caller(admin), app.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if n := e.vivas(app); n != 0 {
		t.Errorf("levantar la retirada revive %d autorizaciones", n)
	}
}

func TestQuitarNoDejaVivoUnCanjeSimultaneo(t *testing.T) {
	e := newEnv(t)
	app := e.published(e.instanceAdmin(), "project.read")
	in := oauthsrv.InstallInput{ClientID: app.ClientID, Revision: e.revision(app), All: true}
	if err := e.svc.Install(e.ctx, e.caller(e.beto), in); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if n := e.cruzadoConCanje(app, func() error { return e.svc.Uninstall(e.ctx, e.caller(e.beto), app.ID) }); n != 0 {
		t.Errorf("quedan %d autorizaciones vivas tras quitar", n)
	}
}

func TestInstalarPideLaRevisionLeida(t *testing.T) {
	e := newEnv(t)
	admin := e.instanceAdmin()
	app := e.published(admin, "project.read")
	leida := e.revision(app)

	// Cambian los permisos y se vuelven a aprobar entre que se abre la pantalla y se envía.
	scopes := []string{"project.read", "project.comment"}
	owner := e.caller(e.beto)
	if _, err := e.svc.UpdateApp(e.ctx, owner, app.ID, oauthsrv.AppInput{Name: app.Name, HomepageURL: "https://panel.example.com",
		RedirectURIs: []string{redirect}, Scopes: scopes}); err != nil {
		t.Fatal(err)
	}
	_, card, err := e.svc.Listing(e.ctx, owner, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	card.Reasons["project.comment"] = "Para contestar."
	if err := e.svc.SaveListing(e.ctx, owner, app.ID, card.ListingInput); err != nil {
		t.Fatal(err)
	}
	_, card, err = e.svc.Listing(e.ctx, owner, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ApproveListing(e.ctx, e.caller(admin), app.ID, card.Revision); err != nil {
		t.Fatalf("ApproveListing: %v", err)
	}
	for _, org := range []bool{false, true} {
		in, who := oauthsrv.InstallInput{ClientID: app.ClientID, Revision: leida, All: true}, e.beto
		if org {
			in.Org, who = e.org.ID, e.ana
		}
		if err := e.svc.Install(e.ctx, e.caller(who), in); err == nil {
			t.Errorf("con la revisión vieja no se instala (organización: %v)", org)
		}
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT (SELECT count(*) FROM app_installations) + (SELECT count(*) FROM oauth_org_apps)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("no debió quedar nada instalado ni aprobado: %d %v", n, err)
	}
}

func TestAprobarSinInstalarNoHeredaPermisosNuevos(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.cora, false, "project.read")
	if err := e.svc.ApproveForOrg(e.ctx, e.caller(e.ana), e.org.ID, app.ClientID); err != nil {
		t.Fatalf("ApproveForOrg: %v", err)
	}
	if _, err := e.svc.UpdateApp(e.ctx, e.caller(e.cora), app.ID, oauthsrv.AppInput{Name: app.Name, RedirectURIs: []string{redirect},
		Scopes: []string{"project.read", "project.comment"}}); err != nil {
		t.Fatal(err)
	}
	access, _ := e.pair(app, e.beto, "project.read project.comment", oauthsrv.Selection{All: true})
	if e.can(access, authz.ProjectComment, authz.ProjectRes(e.proj)) {
		t.Error("el permiso nuevo no vale sin aprobar otra vez")
	}
	if err := e.svc.ApproveForOrg(e.ctx, e.caller(e.ana), e.org.ID, app.ClientID); err != nil {
		t.Fatal(err)
	}
	if !e.can(access, authz.ProjectComment, authz.ProjectRes(e.proj)) {
		t.Error("aprobada otra vez, sí")
	}
}
