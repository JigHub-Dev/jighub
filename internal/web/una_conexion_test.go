package web_test

// Ninguna escritura pide una segunda conexión con una transacción abierta. Con tantas escrituras a la vez como conexiones, cada
// una tendría la suya y esperaría otra: el sitio entero colgado. Aquí el servidor tiene una sola, así que basta una petición para
// que se vea: la segunda no llega en db.AcquireTimeout y el pool lo cuenta, aunque quien la pidió se haya tragado el error.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/web"
)

// hurriedKey marca la petición que hurried no deja esperar db.AcquireTimeout por cada conexión.
type hurriedKey struct{}

// hurried es el trazador de producción con un plazo más corto para las peticiones marcadas: esperar db.AcquireTimeout en cada
// consulta de una página son 40 s. Solo acorta el plazo que ya puso producción: sin él, la petición se queda colgada igual.
type hurried struct {
	pgx.QueryTracer
	pgxpool.AcquireTracer
}

func (h hurried) TraceAcquireStart(ctx context.Context, p *pgxpool.Pool, d pgxpool.TraceAcquireStartData) context.Context {
	limited := h.AcquireTracer.TraceAcquireStart(ctx, p, d)
	if end, ok := limited.Deadline(); !ok || time.Until(end) > db.AcquireTimeout || ctx.Value(hurriedKey{}) == nil {
		return limited
	}
	short, cancel := context.WithTimeout(limited, 100*time.Millisecond)
	context.AfterFunc(limited, cancel)
	return short
}

// oneConnEnv es un entorno cuyo servidor tiene un pool de una conexión; lo que prepara la prueba va por otro. check falla si
// la petición no dio want o si algo se quedó esperando conexión.
func oneConnEnv(t *testing.T, jd *jigd.Client) (e *env, one *pgxpool.Pool, check func(string, *httptest.ResponseRecorder, int)) {
	t.Helper()
	ctx := context.Background()
	wide := dbtest.Pool(t)
	pc := wide.Config()
	pc.MaxConns, pc.MinConns = 1, 0
	tracer := db.Tracer()
	pc.ConnConfig.Tracer = hurried{tracer, tracer.(pgxpool.AcquireTracer)}
	one, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	// Con tope de espacio: lo que se guarda bajo el candado del dueño (espacio.Balance) también se prueba.
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), OwnerStorageMB: 1024, JigdAudiences: []string{"jigd"}}
	srv, err := web.New(ctx, cfg, one, jd)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(wide)
	svc, _ := auth.New(wide, q, cfg.BaseURL, false)
	e = &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: wide}
	check = func(what string, w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if n := one.Stat().CanceledAcquireCount(); n > 0 {
			t.Fatalf("%s: pidió una segunda conexión (%d esperas vencidas; respondió %d)", what, n, w.Code)
		}
		if w.Code != want {
			t.Errorf("%s: %d, se esperaba %d: %.300s", what, w.Code, want, body(w))
		}
	}
	return e, one, check
}

func TestEscribirConUnaSolaConexion(t *testing.T) {
	e, one, check := oneConnEnv(t, fakeJigd(t, t.TempDir()))
	e.login(t) // ana
	ana := e.cookie
	publicJig(t, e)
	outsider := e.addUser(t, "fuera", "", false)
	member := e.addUser(t, "beto", "contributor", false)
	post := func(what, path string, form url.Values) {
		t.Helper()
		check(what, e.postForm(t, path, form), http.StatusSeeOther)
	}

	e.sessionFor(t, outsider.ID)
	post("comentario en un cambio", "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"@ana mira #1"}})
	post("issue", "/equipo/jig/issues", url.Values{"titulo": {"Algo falla"}, "body": {"@beto, ¿lo ves?"}})
	post("discusión", "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una duda"}, "texto": {"@ana ¿se puede?"}})
	post("respuesta en la discusión", "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"Sigo en ello, @beto"}})
	post("cuenta: perfil", "/ajustes/perfil", url.Values{"display_name": {"De Fuera"}, "bio": {"hola"}})

	e.sessionFor(t, member.ID)
	post("comentario en un issue ajeno", "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Lo miro."}})

	e.cookie = ana
	post("hito", "/equipo/jig/hitos", url.Values{"titulo": {"v1"}, "descripcion": {"lo primero"}, "fecha": {"2027-01-31"}})
	post("tablero", "/equipo/tableros", url.Values{"titulo": {"Ruta"}, "visibilidad": {"internal"}})
	post("borrador en el tablero", "/equipo/tableros/1/items", url.Values{"borrador": {"Pensar la migración"}, "texto": {"notas"}})
	post("discusión a issue", "/equipo/jig/discusiones/1/convertir", url.Values{})
	check("plan y uso", e.get(t, "/orgs/equipo/facturacion"), http.StatusOK)
	post("versión", "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "cambio": {"1"}, "accion": {"borrador"}})
	check("adjunto", e.postFiles(t, "/equipo/jig/versiones/v0.1/adjuntos", map[string][]byte{"app.bin": []byte("binario")}), http.StatusSeeOther)

	// Y con el pool de verdad ocupado, la petición no se queda colgada: 503 al vencer el plazo.
	held, err := one.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	r := httptest.NewRequest(http.MethodGet, origin+"/equipo/jig/", nil).WithContext(context.WithValue(context.Background(), hurriedKey{}, true))
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("sin conexión libre: %d, se esperaba 503", w.Code)
	}
}

func TestProponerYSubirConUnaSolaConexion(t *testing.T) {
	toy := newEdToy(t)
	e, _, check := oneConnEnv(t, toy.client(t))
	e.login(t)
	ana := e.cookie
	publicJig(t, e)
	outsider := e.addUser(t, "fuera", "", false)

	e.sessionFor(t, outsider.ID)
	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	check("propuesta", e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, edHash(edA2), "a.go", "a.go", nuevo, "B llama a y")), http.StatusSeeOther)
	check("comentario en la propuesta", e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"@ana, para revisar"}}), http.StatusSeeOther)

	e.cookie = ana
	sub := &subEnv{env: e, toy: toy}
	check("subida", sub.upload(t, subForm("trae una nota"), nil, subFile{"docs/nota.md", "# Nota\n"}), http.StatusSeeOther)
}

// Lo que pedía otra conexión con su transacción abierta: editar por SCIM con un token que no es de la administración, rechazar un
// canje o un refresco (lo puede provocar cualquiera) y saber si un agente de organización sigue teniendo quien responda por él.
// Las máquinas (device_code) van en una_conexion_maquinas_test.go.
func TestSCIMCanjeYAgenteConUnaSolaConexion(t *testing.T) {
	e, one, check := oneConnEnv(t, fakeJigd(t, t.TempDir()))
	e.login(t) // ana
	ctx := context.Background()
	sinSegunda := func(what string) {
		t.Helper()
		if n := one.Stat().CanceledAcquireCount(); n > 0 {
			t.Fatalf("%s: pidió una segunda conexión (%d esperas vencidas)", what, n)
		}
	}

	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	token := scimNewToken(t, e, "equipo", "Okta")
	w := scimDo(t, e, "POST", "/scim/v2/equipo/Users", token,
		`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"bea@equipo.test","emails":[{"value":"bea@equipo.test","primary":true}]}`)
	check("alta por SCIM", w, http.StatusCreated)
	id, _ := scimJSON(t, w)["id"].(string)
	e.sql(t, `UPDATE users SET is_instance_admin = false WHERE handle = 'ana'`)
	check("edición por SCIM", scimDo(t, e, "PATCH", "/scim/v2/equipo/Users/"+id, token,
		`{"schemas":["`+scimPatchOp+`"],"Operations":[{"op":"replace","path":"displayName","value":"Bea Ruiz"}]}`), http.StatusOK)

	ana := mustUser(t, e, "ana")
	caller := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.7"}
	apps := oauthsrv.New(e.pl, authz.New(e.q), origin)
	const redirect, verifier = "https://app.example.com/callback", "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(verifier))
	newApp := func() store.OauthApp {
		app, _, err := apps.CreateApp(ctx, caller, oauthsrv.Owner{UserID: ana.ID}, oauthsrv.AppInput{Name: "Panel", RedirectURIs: []string{redirect}, Scopes: []string{"project.read"}})
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	app, other := newApp(), newApp()
	code := func() string {
		req, fail := apps.ParseAuthRequest(ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s",
			CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), CodeChallengeMethod: "S256"})
		if fail != nil {
			t.Fatal(fail)
		}
		to, err := apps.Approve(ctx, caller, *req, oauthsrv.Selection{All: true})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(to)
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("code")
	}
	d := &devEnv{env: e}
	post := func(what string, want int, form url.Values) map[string]any {
		t.Helper()
		got, out := d.oauth(t, "/oauth/token", "203.0.113.7", "", form)
		sinSegunda(what)
		if got != want {
			t.Fatalf("%s: %d %v, se esperaba %d", what, got, out, want)
		}
		return out
	}
	canje := func(client *store.OauthApp, c, check string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "client_id": {client.ClientID}, "code": {c}, "redirect_uri": {redirect}, "code_verifier": {check}}
	}
	post("código de otra aplicación", 400, canje(&other, code(), verifier))
	post("verifier equivocado", 400, canje(&app, code(), strings.ToUpper(verifier)))
	refresh, _ := post("canje", 200, canje(&app, code(), verifier))["refresh_token"].(string)
	post("refresco de otra aplicación", 400, url.Values{"grant_type": {"refresh_token"}, "client_id": {other.ClientID}, "refresh_token": {refresh}})

	eq, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-casa", DisplayName: "Bot", ResponsibleOrgID: &eq.ID})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := one.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	in, end := db.WithTx(ctx, tx)
	defer end()
	ok, err := authz.New(store.New(db.Joined{Pool: one})).Usable(in, authz.ActorOf(bot).WithToken(authz.TokenScope{Issuer: &ana.ID}))
	sinSegunda("agente de organización")
	if err != nil || !ok {
		t.Errorf("su dueña sigue pudiendo administrarlo: %v %v", ok, err)
	}
}
