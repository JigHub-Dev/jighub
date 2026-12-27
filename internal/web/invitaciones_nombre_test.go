package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/sso/samltest"
	"jighub/internal/store"
)

// En la nube, sumar por nombre invita: la persona lo ve, acepta o rechaza con un POST de jighub, y hasta entonces no sale en
// la lista de miembros.
func TestInvitacionPorNombreEnLaNube(t *testing.T) {
	e := newCloudEnv(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil) // los avisos de acceso pasan por el hub
	e.login(t)                                         // ana: dueña de «equipo»
	ana := e.cookie
	beto := e.addUser(t, "beto", "", false)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	isMember := func() bool {
		_, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: beto.ID})
		return err == nil
	}
	invite := func() string {
		t.Helper()
		w := e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"@beto"}, "rol": {"contributor"}})
		expect(t, e.follow(t, w, "/orgs/equipo/miembros"), 200, "Invitaste a @beto", "Invitaciones sin contestar", "Invitar a alguien que ya tiene cuenta")
		rows, err := e.q.ListMyMemberInvites(ctx, beto.ID)
		if err != nil || len(rows) != 1 {
			t.Fatalf("la invitación: %+v %v", rows, err)
		}
		return rows[0].ID.String()
	}

	ana1, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	notice := func(id string) {
		t.Helper()
		to, dest, ev, ok := e.srv.PendingNoticeForTest(ctx, ana1, org, "beto")
		if !ok || to != "beto" || dest != "invitacion:"+id || ev.Href != "/orgs#invitaciones" || !strings.Contains(ev.Title, "@equipo") {
			t.Fatalf("aviso de la invitación: %v %q %q %+v", ok, to, dest, ev)
		}
	}

	id := invite()
	notice(id)
	if isMember() {
		t.Fatal("no es miembro sin aceptar")
	}
	// Quien invita la retira.
	expect(t, e.cpost(t, "/orgs/equipo/invitados/"+id+"/retirar", nil), http.StatusSeeOther)
	if rows, _ := e.q.ListMyMemberInvites(ctx, beto.ID); len(rows) != 0 {
		t.Fatalf("retirada: %+v", rows)
	}
	again := invite()
	if again == id {
		t.Fatal("otra invitación lleva otro aviso")
	}
	id = again
	notice(id)

	e.sessionFor(t, beto.ID)
	expect(t, e.get(t, "/"), 200, "Espera por ti", "/orgs#invitaciones")
	// El aviso de acceso es la invitación: a quien solo está invitado no se le dice que lo añadieron.
	if b := expect(t, e.get(t, "/avisos"), 200); strings.Contains(b, "Te añadieron") || strings.Contains(b, "Te invitaron a la organización @equipo") {
		t.Error("la invitación pendiente sale en Inicio, no en Avisos")
	}
	b := expect(t, e.get(t, "/orgs"), 200, "Invitaciones por contestar", "Equipo", "@ana", "Aceptar", "Rechazar", "/orgs/equipo/responder-invitacion")
	if strings.Contains(b, "Quitar de mi perfil") || strings.Contains(b, "Mostrar en mi perfil") {
		t.Error("todavía no es una de sus organizaciones")
	}
	// Sin el origen de jighub no se acepta nada.
	r := httptest.NewRequest(http.MethodPost, origin+"/orgs/equipo/responder-invitacion", strings.NewReader(url.Values{"id": {id}, "rol": {"contributor"}, "respuesta": {"aceptar"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://otro.ejemplo")
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden || isMember() {
		t.Fatalf("POST de otro origen: %d", rec.Code)
	}
	// Otra persona no la contesta.
	caro := e.addUser(t, "caro", "", false)
	betoCookie := e.cookie
	e.sessionFor(t, caro.ID)
	caroCookie := e.cookie
	w := e.cpost(t, "/orgs/equipo/responder-invitacion", url.Values{"id": {id}, "rol": {"contributor"}, "respuesta": {"aceptar"}})
	expect(t, e.follow(t, w, "/orgs"), 200, "ya no está pendiente")
	if isMember() {
		t.Fatal("la aceptó otra persona")
	}

	// Contestar en una organización que no existe responde igual que en una que no te invitó.
	nowhere := e.cpost(t, "/orgs/no-existe/responder-invitacion", url.Values{"id": {id}, "rol": {"contributor"}, "respuesta": {"aceptar"}})
	if nowhere.Code != w.Code || nowhere.Header().Get("Location") != w.Header().Get("Location") {
		t.Errorf("delata si la organización existe: %d %q / %d %q", nowhere.Code, nowhere.Header().Get("Location"), w.Code, w.Header().Get("Location"))
	}
	expect(t, e.follow(t, nowhere, "/orgs"), 200, "ya no está pendiente")

	e.cookie = betoCookie
	// El rol que se acepta es el que se vio.
	w = e.cpost(t, "/orgs/equipo/responder-invitacion", url.Values{"id": {id}, "rol": {"reader"}, "respuesta": {"aceptar"}})
	expect(t, e.follow(t, w, "/orgs"), 200, "El rol que se ofrece cambió", `name="rol" value="contributor"`)
	if isMember() {
		t.Fatal("aceptó un rol que no vio")
	}
	w = e.cpost(t, "/orgs/equipo/responder-invitacion", url.Values{"id": {id}, "rol": {"contributor"}, "respuesta": {"aceptar"}})
	expect(t, e.follow(t, w, "/proyectos"), 200, "Ya eres de Equipo", "Todavía no ves ningún proyecto de Equipo")
	if !isMember() {
		t.Fatal("aceptada")
	}
	if b := expect(t, e.get(t, "/avisos"), 200); strings.Contains(b, "Te invitaron a la organización @equipo") {
		t.Error("contestada, la invitación ya no espera nada")
	}

	// Un acceso de proyecto a alguien de fuera: también se acepta.
	e.cookie = ana
	proj, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/equipo/" + proj.Slug + "/ajustes/acceso"
	w = e.cpost(t, base+"/usuario", url.Values{"usuario": {"caro"}, "rol": {"reader"}})
	expect(t, e.follow(t, w, base), 200, "Invitaste a @caro", "Invitaciones sin contestar")
	rows, err := e.q.ListMyMemberInvites(ctx, caro.ID)
	if err != nil || len(rows) != 1 || rows[0].ProjectSlug != proj.Slug {
		t.Fatalf("al proyecto: %+v %v", rows, err)
	}
	e.cookie = caroCookie // sessionFor deja una sesión fija por cuenta: no se puede abrir dos veces
	if b := expect(t, e.get(t, "/avisos"), 200); strings.Contains(b, "Te dieron acceso") || strings.Contains(b, "Te invitaron al proyecto equipo/otro") {
		t.Error("la invitación pendiente sale en Inicio, no en Avisos")
	}
	e.cookie = ana
	expect(t, e.cpost(t, base+"/invitacion/"+rows[0].ID.String()+"/retirar", nil), http.StatusSeeOther)
	if rows, _ := e.q.ListMyMemberInvites(ctx, caro.ID); len(rows) != 0 {
		t.Fatalf("retirada del proyecto: %+v", rows)
	}
	// Con una invitación pendiente, quien pasa a ser de la organización recibe el acceso directo y el aviso lo dice así.
	expect(t, e.cpost(t, base+"/usuario", url.Values{"usuario": {"caro"}, "rol": {"reader"}}), http.StatusSeeOther)
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: caro.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	w = e.cpost(t, base+"/usuario", url.Values{"usuario": {"caro"}, "rol": {"contributor"}})
	expect(t, e.follow(t, w, base), 200, "Acceso guardado")
	if rows, _ := e.q.ListMyMemberInvites(ctx, caro.ID); len(rows) != 0 {
		t.Fatalf("la vieja queda anulada: %+v", rows)
	}
}

func TestInvitacionPorNombreEnUnaEmpresaSumaDirectamente(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"contributor"}})
	b := expect(t, e.follow(t, w, "/orgs/equipo/miembros"), 200, "Miembro añadido", "Añadir a alguien que ya tiene cuenta")
	if strings.Contains(b, "Invitaciones sin contestar") {
		t.Error("en la instalación de una empresa no hay invitaciones por nombre")
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err != nil {
		t.Fatalf("queda dentro: %v", err)
	}
	e.sessionFor(t, u.ID)
	if b := body(e.get(t, "/orgs")); strings.Contains(b, "Invitaciones por contestar") {
		t.Error("nada que contestar")
	}
}

// En la nube, entrar por SSO nunca acepta: ni por un enlace puesto en un README o en un issue (es GET y sale de jighub), ni
// desde otra web, ni desde el panel del proveedor. A una cuenta que ya existía se le deja la invitación y la acepta ella, con
// un botón propio que dice la organización y el rol.
func TestSSOEnLaNubeEntrarNoAcepta(t *testing.T) {
	e := &samlEnv{ssoEnv: newSSOEnv(t, func(c *config.Config) { c.Mode, c.OwnerStorageMB = config.ModeCloud, 5120 }), saml: samltest.New(t)}
	ctx := context.Background()
	e.login(t)
	ana := e.cookie
	admin := mustUser(t, e.env, "ana")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f := e.form()
	f.Set("iniciada", "si")
	e.configure(t, f)
	org := mustOrg(t, e.env)

	o := samltest.Options{ACS: samlACS, SPEntityID: samlSP, NameID: "beto@empresa.test", Email: "beto@empresa.test", Name: "Beto"}
	panel := func(cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		o.AssertionID, o.InResponseTo, o.Sign = "", "", 0
		return e.deliver(t, e.saml.Response(t, o), "", cookies...)
	}
	// link sigue un enlace a la entrada; from es la página donde estaba y site lo que el navegador dice de ella.
	link := func(from, site string, atCallback ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, origin+"/sso/"+ssoRef+"/saml/entrar", nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Referer", from)
		r.RemoteAddr = "10.9.9.9:4000"
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		cer := cookieOf(w, auth.CeremonyCookie)
		if w.Code != http.StatusSeeOther || cer == nil {
			t.Fatalf("empezar: %d", w.Code)
		}
		req := e.saml.ReadRequest(t, w.Header().Get("Location"), nil)
		resp := e.saml.Response(t, samltest.Options{ACS: samlACS, SPEntityID: samlSP, InResponseTo: req.ID, Sign: samltest.SignAssertion,
			NameID: o.NameID, Email: o.Email, Name: o.Name})
		return e.deliver(t, resp, req.RelayState, append(atCallback, cer)...)
	}

	// Primer acceso: el proveedor crea la cuenta, que no era de nadie. Luego deja de ser miembro (la quitan).
	if w := e.aceptar(t, link(origin+"/", "same-origin")); cookieOf(w, auth.CookieName) == nil {
		t.Fatalf("primer acceso: %d %s", w.Code, body(w))
	}
	var beto uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT user_id FROM identities WHERE subject = 'beto@empresa.test'`).Scan(&beto); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `DELETE FROM org_members WHERE user_id = $1`, beto); err != nil {
		t.Fatal(err)
	}
	var handle string
	if err := e.pl.QueryRow(ctx, `SELECT handle FROM users WHERE id = $1`, beto).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	asked := func(name string, w *httptest.ResponseRecorder, contains ...string) {
		t.Helper()
		expect(t, w, 200, append(contains, "pasar por tu proveedor no cuenta como aceptar", "Contribuidor")...)
		if cookieOf(w, auth.CookieName) != nil {
			t.Errorf("%s: abrió sesión", name)
		}
		if n := e.count(t, `SELECT count(*) FROM org_members WHERE user_id = $1`, beto); n != 0 {
			t.Errorf("%s: entró sin aceptar", name)
		}
		if n := e.count(t, `SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL`, beto); n != 1 {
			t.Errorf("%s: invitaciones pendientes: %d", name, n)
		}
	}
	login := `href="/entrar?volver=%2Forgs%23invitaciones"`
	// A quien solo entraba por SSO el acceso se lo da la administración, y la pantalla lo dice.
	asked("enlace en un README", link(origin+"/"+org.Slug+"/web", "same-origin"), login, "un enlace de acceso para @"+handle)
	// La oferta vence como una invitación a mano.
	if n := e.count(t, `SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL AND expires_at < now() + interval '8 days'`, beto); n != 1 {
		t.Fatal("la oferta del SSO no vence a los 7 días")
	}
	asked("enlace en un issue", link(origin+"/"+org.Slug+"/web/issues/1", "same-origin"), login)
	asked("enlace en otra web", link("https://otro.ejemplo/", "cross-site"), login)
	asked("panel del proveedor", panel(), login)
	asked("con otra sesión, desde el panel", panel(ana), "Cerrar la sesión de @ana")
	asked("con otra sesión abierta a mitad", link(origin+"/", "same-origin", ana), "Cerrar la sesión de @ana")

	// Lo que la pantalla promete: por correo no se recupera (el del directorio no cuenta) y el enlace de la administración sí
	// le abre sesión, y con ella acepta.
	if found, err := e.q.ListAccountsByProvenEmail(ctx, "beto@empresa.test"); err != nil || len(found) != 0 {
		t.Fatalf("/recuperar la encontraría: %v %v", found, err)
	}
	recovery, err := e.service.RecoveryLinkFor(ctx, origin, handle)
	if err != nil {
		t.Fatal(err)
	}
	mine := cookieOf(e.useLink(t, recovery), auth.CookieName)
	if mine == nil {
		t.Fatal("el enlace de la administración no abrió sesión")
	}
	// Con su propia sesión, la pantalla trae el botón, y el enlace se para antes de ir al proveedor.
	asked("con su sesión, desde el panel", panel(mine), "Entrar en "+org.Name+" como Contribuidor", "/orgs/"+org.Slug+"/responder-invitacion")
	if w := e.do(t, "GET", "/sso/"+ssoRef+"/saml/entrar", nil, mine); cookieOf(w, auth.CeremonyCookie) != nil {
		t.Errorf("el enlace con sesión no empieza nada: %d", w.Code)
	}
	pendingID := func() (id string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT id FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL`, beto).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	answer := func(value string) {
		t.Helper()
		e.cookie = mine
		expect(t, e.cpost(t, "/orgs/"+org.Slug+"/responder-invitacion", url.Values{"id": {pendingID()}, "rol": {"contributor"}, "respuesta": {value}}), http.StatusSeeOther)
	}
	// Rechazada, entrar otra vez no la repite.
	answer("rechazar")
	expect(t, panel(), 200, "no hay ninguna invitación que aceptar")
	if n := e.count(t, `SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL`, beto); n != 0 {
		t.Fatalf("repite tras el rechazo: %d", n)
	}
	// Pasada la pausa se vuelve a ofrecer, y el botón la acepta.
	if _, err := e.pl.Exec(ctx, `UPDATE org_member_invites SET closed_at = now() - interval '31 days' WHERE user_id = $1`, beto); err != nil {
		t.Fatal(err)
	}
	pending := func() int {
		return e.count(t, `SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL`, beto)
	}
	jit := func(on bool) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET jit_enabled = $1`, on); err != nil {
			t.Fatal(err)
		}
	}
	// Con el alta al primer acceso apagada, la que se rechazó no vuelve.
	jit(false)
	panel()
	if n := pending(); n != 0 {
		t.Fatalf("con el alta apagada, ofrecida otra vez: %d", n)
	}
	// Rechazar una mandada a mano no abre nada con el alta apagada.
	if _, err := e.pl.Exec(ctx, `UPDATE org_member_invites SET by_sso = false, from_directory = false, closed_at = now() WHERE user_id = $1 AND outcome = 'rejected'`, beto); err != nil {
		t.Fatal(err)
	}
	if b := body(panel()); strings.Contains(b, "no hay ninguna invitación que aceptar") || pending() != 0 {
		t.Fatal("con el alta apagada, un rechazo a mano deja pasar la entrada")
	}
	// Si la que rechazó era del directorio, con el alta apagada no se le dice que no está dada de alta, y pasada la pausa se le
	// vuelve a ofrecer.
	rejected := func(days int) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE org_member_invites SET by_sso = false, from_directory = true, closed_at = now() - make_interval(days => $2) WHERE user_id = $1 AND outcome = 'rejected'`, beto, days); err != nil {
			t.Fatal(err)
		}
	}
	rejected(1)
	expect(t, panel(), 200, "no hay ninguna invitación que aceptar")
	rejected(31)
	asked("del directorio, con el alta apagada", panel(), login)
	jit(true)
	asked("tras la pausa", panel(), login)
	// Apagada la conexión, la oferta que dejó el SSO ya no se acepta.
	connection := func(state string) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET state = $1`, state); err != nil {
			t.Fatal(err)
		}
	}
	connection("draft")
	answer("aceptar")
	if n := e.count(t, `SELECT count(*) FROM org_members WHERE user_id = $1`, beto); n != 0 || pending() != 1 {
		t.Fatalf("aceptada con la conexión apagada: %d miembros, %d pendientes", n, pending())
	}
	connection("active")
	// Retirada por quien gestiona la organización, entrar por SSO no crea otra; invitada a mano, la acepta.
	e.cookie = ana
	expect(t, e.cpost(t, "/orgs/"+org.Slug+"/invitados/"+pendingID()+"/retirar", nil), http.StatusSeeOther)
	expect(t, panel(), 200, "no hay ninguna invitación que aceptar")
	if n := pending(); n != 0 {
		t.Fatalf("retirada y ofrecida otra vez: %d", n)
	}
	e.cookie = ana
	expect(t, e.cpost(t, "/orgs/"+org.Slug+"/miembros", url.Values{"usuario": {handle}, "rol": {"contributor"}}), http.StatusSeeOther)
	answer("aceptar")
	if n := e.count(t, `SELECT count(*) FROM org_members WHERE user_id = $1 AND role = 'contributor'`, beto); n != 1 {
		t.Fatal("el botón la suma con el rol que decía")
	}
	if w := e.aceptar(t, link(origin+"/", "same-origin")); cookieOf(w, auth.CookieName) == nil {
		t.Fatalf("ya miembro, entra: %d %s", w.Code, body(w))
	}
}
