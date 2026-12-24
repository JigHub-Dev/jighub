package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/secret"
	"jighub/internal/store"
)

var (
	nonceRe  = regexp.MustCompile(`nonce="[^"]*"|"inlineScriptNonce":"[^"]*"`)
	enlaceRe = regexp.MustCompile(`http://localhost:8080(/invitacion/jh_inv_[0-9A-Za-z]{32})`)
)

// enlaceDeProyecto crea como ana un enlace al proyecto equipo/jig y devuelve su ruta.
func enlaceDeProyecto(t *testing.T, e *env, rol string) string {
	t.Helper()
	b := expect(t, e.cpost(t, "/equipo/jig/ajustes/acceso/enlaces", url.Values{"rol": {rol}, "nota": {"para Eva"}}), 200, "Copia el enlace ahora", "para Eva", "Anular")
	m := enlaceRe.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("falta el enlace: %.600s", b)
	}
	return m[1]
}

func TestEnlaceDeProyectoEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	path := enlaceDeProyecto(t, e, "contributor")
	if page := expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200, "para Eva", "De @ana."); strings.Contains(page, path) {
		t.Fatal("el enlace solo se enseña al crearlo")
	}
	eva, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie

	// Sin sesión: se ve quién invita, a qué y con qué rol. El registro de este entorno está cerrado y el enlace no lo abre.
	e.cookie = nil
	if page := expect(t, e.get(t, path), 200, "Te invitaron al proyecto", "@ana", "equipo/jig", "Contribuidor", "solo sirve para una cuenta que ya exista"); strings.Contains(page, "Crear cuenta con passkey") {
		t.Fatal("con el registro cerrado el enlace no ofrece crear una cuenta")
	}

	// Con sesión: abrir no acepta; se acepta con el botón.
	e.cookie = e.loginAs(t, "eva")
	rol := func() string {
		p, err := e.q.GetOrgBySlug(context.Background(), "equipo")
		if err != nil {
			t.Fatal(err)
		}
		pr, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: p.ID, Slug: "jig"})
		if err != nil {
			t.Fatal(err)
		}
		r, _ := e.q.DirectProjectRole(context.Background(), store.DirectProjectRoleParams{Project: pr.ID, Member: eva.ID})
		return r
	}
	expect(t, e.get(t, path), 200, "Aceptar como @eva")
	if r := rol(); r != "" {
		t.Fatalf("un GET no acepta nada: %q", r)
	}
	w := e.cpost(t, path+"/aceptar", nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/" || rol() != "contributor" {
		t.Fatalf("aceptar: %d %s, rol %q", w.Code, w.Header().Get("Location"), rol())
	}
	// La portada dice que ya tienes acceso y enlaza cómo empezar.
	expect(t, e.getAfter(t, "/equipo/jig/", w), 200, "Ya tienes acceso a jig.", `href="/equipo/jig/primeros-pasos"`, "Cómo empezar a trabajar en él.")
	// El enlace gastado dice por dónde se sale, con sesión y sin ella.
	expect(t, e.get(t, path), 404, "Esa invitación ya no sirve", "está en Proyectos")
	e.cookie = nil
	expect(t, e.get(t, path), 404, "Esa invitación ya no sirve", "entra con tu cuenta")
	e.cookie = owner
	expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200, "No hay enlaces sin usar.")
}

// La caja del enlace recién creado dice los usos y el vencimiento que se eligieron, no los de por omisión.
func TestEnlaceReciénCreadoDiceSusUsosYPlazo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	crear := func(f url.Values) string {
		return expect(t, e.cpost(t, "/equipo/jig/ajustes/acceso/enlaces", f), 200, "Copia el enlace ahora")
	}
	if b := crear(url.Values{"rol": {"reader"}}); !strings.Contains(b, "vale una sola vez y vence el ") {
		t.Fatalf("un uso: %.600s", b)
	}
	b := crear(url.Values{"rol": {"reader"}, "usos": {"3"}, "dias": {"1"}})
	if !strings.Contains(b, "vale para 3 usos y vence el ") || strings.Contains(b, "vale una sola vez y vence") {
		t.Fatalf("tres usos: %.600s", b)
	}
}

// Un enlace anulado, usado o inventado responde lo mismo, sin nombrar nada y sin repetir el secreto.
func TestEnlaceQueNoValeRespondeIgual(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	path := enlaceDeProyecto(t, e, "reader")
	m := regexp.MustCompile(`/ajustes/acceso/enlaces/([0-9a-f-]{36})/revocar`).FindStringSubmatch(expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200))
	if m == nil {
		t.Fatal("falta el botón de anular")
	}
	if w := e.cpost(t, "/equipo/jig/ajustes/acceso/enlaces/"+m[1]+"/revocar", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("anular: %d", w.Code)
	}
	const inventado = "/invitacion/jh_inv_00000000000000000000000000000000"
	session := e.cookie
	for name, cookie := range map[string]*http.Cookie{"sin sesión": nil, "con sesión": session} {
		e.cookie = cookie
		a, b := e.get(t, path), e.get(t, inventado)
		body := nonceRe.ReplaceAllString(a.Body.String(), "")
		if a.Code != 404 || b.Code != 404 || body != nonceRe.ReplaceAllString(b.Body.String(), "") {
			t.Fatalf("%s: %d y %d no responden igual", name, a.Code, b.Code)
		}
		if strings.Contains(body, strings.TrimPrefix(path, "/invitacion/")) || strings.Contains(body, "para Eva") {
			t.Fatalf("%s: la página de un enlace que no vale cuenta algo de él", name)
		}
		if a.Header().Get("Referrer-Policy") != "strict-origin" || a.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: cabeceras %v", name, a.Header())
		}
	}
	e.cookie = session // el mapa no tiene orden: pudo acabar sin sesión
	if w := e.cpost(t, path+"/aceptar", nil); w.Code != 404 {
		t.Fatalf("aceptar uno anulado: %d", w.Code)
	}
}

func TestEnlaceTopeDiario(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.pl.Exec(context.Background(), `UPDATE users SET is_instance_admin = false WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	for range accounts.MaxInvitesPerDay {
		enlaceDeProyecto(t, e, "reader")
	}
	w := e.cpost(t, "/equipo/jig/ajustes/acceso/enlaces", url.Values{"rol": {"reader"}})
	expect(t, w, http.StatusTooManyRequests, "Puedes volver a invitar dentro de")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("un 429 dice cuándo")
	}
}

// Una sesión nacida de un SSO abre los enlaces de su organización y no los de otra.
func TestEnlaceConSesionDeSSO(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	suyo := enlaceDeProyecto(t, e.env, "maintainer")

	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const token = "jh_inv_11111111111111111111111111111111"
	var vence pgtype.Timestamptz
	if err := e.pl.QueryRow(ctx, `SELECT now() + interval '1 day'`).Scan(&vence); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateInvitation(ctx, store.CreateInvitationParams{OrgID: otra.ID, Role: "reader", TokenHash: secret.Hash(token), CreatedBy: &ana.ID, ExpiresAt: vence, MaxUses: 1}); err != nil {
		t.Fatal(err)
	}

	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	ses := cookieOf(e.flow(t, "/sso/"+ssoRef+"/entrar"), auth.CookieName)
	if ses == nil {
		t.Fatal("no entró por SSO")
	}
	expect(t, e.do(t, http.MethodGet, suyo, nil, ses), 200, "Aceptar como @nora")
	ajeno := expect(t, e.do(t, http.MethodGet, "/invitacion/"+token, nil, ses), 200, "Te invitaron a Otra")
	if strings.Contains(ajeno, "Aceptar como") {
		t.Fatal("una sesión de SSO no vale para otra organización")
	}
	if w := e.do(t, http.MethodPost, "/invitacion/"+token+"/aceptar", url.Values{}, ses); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("aceptar en otra organización: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := e.do(t, http.MethodPost, suyo+"/aceptar", url.Values{}, ses); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/" {
		t.Fatalf("aceptar el de su organización: %d %s", w.Code, w.Header().Get("Location"))
	}
}

// Los tres modos de registro con un enlace de la administración de la instalación y con uno de otra persona, de organización
// y de proyecto: quién crea una cuenta, y qué lee quien crea el enlace.
func TestEnlaceSegunElRegistro(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{auth.SignupInvite, auth.SignupOpen, auth.SignupClosed} {
		// Una instalación por modo de registro: lo que hace un enlace no depende de los que haya creado otra cuenta.
		t.Run(mode, func(t *testing.T) {
			p := newPuerta(t, mode, true, true)
			e := newEnv(t, func(c *config.Config) { c.Signup = mode })
			e.srv.SetAccessMail(p.mailer) // la misma instalación que p: con correo, quien crea el enlace no ve el aviso de que falta
			e.login(t)
			// Primero quien no administra: después ana asciende en e y ya no vuelve atrás.
			for _, admin := range []bool{false, true} {
				creador := "duena"
				if admin {
					creador = "jefa"
				}
				token := invitacionDe(t, p, creador, admin)
				for _, ambito := range []string{"organizacion", "proyecto"} {
					t.Run(fmt.Sprintf("admin=%v/%s", admin, ambito), func(t *testing.T) {
						clear(p.jar) // quien abre el enlace no trae la cuenta del caso anterior
						token := token
						if ambito == "proyecto" {
							q := p.q.(*store.Queries)
							org, err := q.GetOrgBySlug(ctx, "equipo")
							if err != nil {
								t.Fatal(err)
							}
							pr, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
							if err != nil {
								t.Fatal(err)
							}
							u, err := q.GetUserByHandle(ctx, creador)
							if err != nil {
								t.Fatal(err)
							}
							token, _, err = accounts.New(p.pl, authz.New(q)).CreateProjectInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(u)}, pr, authz.RoleReader, "")
							if err != nil {
								t.Fatal(err)
							}
						}
						path := "/invitacion/" + token
						switch {
						case admin:
							expect(t, p.visit(t, path), 200, "Crear cuenta con passkey")
							if w := register(t, p, path+"/inicio", path+"/fin", map[string]string{"handle": "eva-" + ambito}); w.Code != 200 || p.jar[auth.CookieName] == nil {
								t.Fatalf("el enlace de la administración crea la cuenta: %d %s", w.Code, w.Body.String())
							}
						case mode == auth.SignupClosed:
							expect(t, p.visit(t, path), 200, "solo sirve para una cuenta que ya exista")
							sinAlta(t, p, token)
						default:
							expect(t, p.visit(t, path), 200, "Mandarme el código")
						}
					})
				}
				t.Run(fmt.Sprintf("admin=%v/al crear", admin), func(t *testing.T) {
					if admin {
						if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: mustUser(t, e, "ana").ID, IsInstanceAdmin: true}); err != nil {
							t.Fatal(err)
						}
						expect(t, e.get(t, "/admin"), 200, mode+": ")
					}
					for _, ruta := range []string{"/orgs/equipo/invitaciones", "/equipo/jig/ajustes/acceso/enlaces"} {
						page := expect(t, e.cpost(t, ruta, url.Values{"rol": {"reader"}}), 200, "Copia el enlace ahora")
						closed := mode == auth.SignupClosed
						if got := strings.Contains(page, "no crea cuentas"); got != (closed && !admin) {
							t.Errorf("%s: el aviso de que no crea cuentas: %v", ruta, got)
						}
						if got := strings.Contains(page, "sí crea la cuenta"); got != (closed && admin) {
							t.Errorf("%s: el aviso de la administración: %v", ruta, got)
						}
					}
				})
			}
		})
	}
}

// Ascender después a quien creó el enlace no lo convierte en uno de la administración: al crearlo se le dijo que no crea cuentas.
func TestEnlaceDeQuienAscendieronDespuesNoCreaCuentas(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{auth.SignupClosed, auth.SignupInvite} {
		t.Run(mode, func(t *testing.T) {
			p := newPuerta(t, mode, true, true)
			token := invitacionDe(t, p, "duena", false)
			q := p.q.(*store.Queries)
			duena, err := q.GetUserByHandle(ctx, "duena")
			if err != nil {
				t.Fatal(err)
			}
			if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: duena.ID, IsInstanceAdmin: true}); err != nil {
				t.Fatal(err)
			}
			want := "solo sirve para una cuenta que ya exista"
			if mode == auth.SignupInvite {
				want = "Mandarme el código"
			}
			expect(t, p.visit(t, "/invitacion/"+token), 200, want)
			sinAlta(t, p, token)
			// Uno creado cuando ya administraba sí da de alta.
			expect(t, p.visit(t, "/invitacion/"+invitacionDe(t, p, "jefa", true)), 200, "Crear cuenta con passkey")
		})
	}
}
