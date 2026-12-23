package web_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// llamada es una petición de la máquina a jigd por la red, como las hace `jig`: el token que le dio jighub y la prueba DPoP
// de su clave. Devuelve la respuesta entera, el `code` del fallo y su `details.reason`.
func (m maquina) llamada(t *testing.T, client *http.Client, public, token, op string, args map[string]any) (raw, code, reason string) {
	t.Helper()
	htu := public + "/v1/" + op
	sum := sha256.Sum256([]byte(token))
	hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64url.EncodeToString(m.pub)}})
	claims, _ := json.Marshal(map[string]any{"jti": uuid.NewString(), "htm": "POST", "htu": htu, "iat": time.Now().Unix(), "ath": b64url.EncodeToString(sum[:])})
	signing := b64url.EncodeToString(hdr) + "." + b64url.EncodeToString(claims)
	body, _ := json.Marshal(map[string]any{"id": uuid.NewString(), "op": op, "args": args})
	r, err := http.NewRequest(http.MethodPost, htu, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "DPoP "+token)
	r.Header.Set("DPoP", signing+"."+b64url.EncodeToString(ed25519.Sign(m.priv, []byte(signing))))
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: %d %s", op, resp.StatusCode, b)
	}
	if !out.OK && out.Error.Code == "" {
		t.Fatalf("%s: %d %s", op, resp.StatusCode, b)
	}
	return string(b), out.Error.Code, out.Error.Details.Reason
}

// Una cuenta recién creada aprueba `jig login` con «Todos» antes de tener ningún proyecto. La sesión queda guardada sin
// alcance, y el proyecto que cree después lo usa esa misma máquina al renovar, sin otro login; lo privado de otra cuenta, no.
func TestRealJigLoginSinProyectos(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	q := store.New(admin)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := redJigd(t, keys.JWKS(ctx))
	issuer := &jigdauth.Issuer{Iss: origin, Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir(),
		SecretKey: base64.StdEncoding.EncodeToString(master), JigdAudiences: []string{public}, JigdPublicURL: public}
	srv, err := web.New(rls.Maintenance(ctx, "prueba: arranque"), cfg, app, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(rls.Maintenance(ctx, "prueba: arranque"))
	proyectos, err := onboarding.New(app, nc, authz.New(store.New(app)), master, onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	proyectos.Enqueue = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	srv.SetOnboarding(proyectos)
	svc, _ := auth.New(admin, q, cfg.BaseURL, false)
	e := &devEnv{env: &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: admin}}

	cuentas := accounts.New(admin, authz.New(q))
	cuentas.OpenOrgCreation = true
	alta := func(handle string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := cuentas.CreatePersonalSpace(ctx, u, "203.0.113.1"); err != nil {
			t.Fatal(err)
		}
		return u
	}
	crear := func(owner, name string) (jigdName string) {
		w := e.cpost(t, "/nuevo", url.Values{"org": {owner}, "nombre": {name}, "visibilidad": {"private"}})
		if w.Code != http.StatusSeeOther {
			_, msg, _ := strings.Cut(body(w), "<main")
			t.Fatalf("crear %s/%s: %d %.1500s", owner, name, w.Code, strings.Join(strings.Fields(msg), " "))
		}
		if err := admin.QueryRow(ctx, `SELECT p.jigd_project FROM projects p JOIN organizations o ON o.id = p.org_id WHERE o.slug = $1 AND p.slug = $2`, owner, name).Scan(&jigdName); err != nil {
			t.Fatal(err)
		}
		return jigdName
	}
	otra, nueva := alta("otra"), alta("nueva")
	e.sessionFor(t, otra.ID)
	ajeno := crear("otra", "secreto")
	e.sessionFor(t, nueva.ID)

	pem, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	m := nuevaMaquina(t, "203.0.113.7")
	device, user := e.begin(t, m, "jig")
	b := expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "Todavía no tienes proyectos que marcar")
	if !strings.Contains(strings.Join(strings.Fields(b), " "), `value="todo" checked`) {
		t.Error("sin proyectos, «Todos» sale marcado")
	}
	// «Solo los que marque» sin nada marcado sigue sin aprobar.
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}}), 200, "No se aprobó")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"todo"}}), 200,
		"Máquina conectada", "Todavía no tienes proyectos")

	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	sin := out["access_token"].(string)
	if s := jwtClaims(t, out)["scope"]; s != "" {
		t.Fatalf("sin proyectos, el token no lleva alcance: %q", s)
	}
	cerrado := func(token, name string) {
		t.Helper()
		for op, args := range map[string]map[string]any{
			"log":  {"project": name},
			"cat":  {"project": name, "path": "README.md"},
			"land": {"project": name, "base": "@0", "files": []map[string]any{{"path": "x.txt", "content": "x"}}, "motive": "m", "task": "t", "agent": "prueba"},
		} {
			if raw, code, reason := m.llamada(t, client, public, token, op, args); code != "Forbidden" || reason != "scope" {
				t.Errorf("%s en %s: %q %q %.300s", op, name, code, reason, raw)
			}
		}
		if raw, _, _ := m.llamada(t, client, public, token, "projects", map[string]any{}); strings.Contains(raw, ajeno) {
			t.Errorf("la lista nombra lo ajeno: %.400s", raw)
		}
	}
	cerrado(sin, ajeno)

	// Renovar antes de tener proyectos no revoca la sesión ni le da nada.
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	if got != 200 || jwtClaims(t, out)["scope"] != "" {
		t.Fatalf("renovar sin proyectos: %d %v", got, out)
	}

	mio := crear("nueva", "mio")
	// El token de antes aún no lo lleva: jig ve «falta alcance» y renueva.
	cerrado(out["access_token"].(string), mio)
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	if got != 200 {
		t.Fatalf("renovar con proyecto: %d %v", got, out)
	}
	if want, s := "project:"+mio+":land project:"+mio+":read", jwtClaims(t, out)["scope"]; s != want {
		t.Fatalf("alcance %q, quería %q", s, want)
	}
	con := out["access_token"].(string)
	land := map[string]any{"project": mio, "base": "@0", "files": []map[string]any{{"path": "nuevo.txt", "content": "hola\n"}},
		"motive": "primer cambio", "task": "t", "agent": "prueba"}
	if raw, code, _ := m.llamada(t, client, public, con, "land", land); code != "" {
		t.Fatalf("entrar un cambio: %.600s", raw)
	}
	if got, _, err := jigd.New(jd.Socket).ReadFile(ctx, mio, 0, "nuevo.txt", 1<<20); err != nil || string(got) != "hola\n" {
		t.Fatalf("lo entrado: %q %v", got, err)
	}
	cerrado(con, ajeno)
}
