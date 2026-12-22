package web_test

// `jig clone https://jighub/organización/proyecto`: el descubrimiento del proyecto con el token de `jig login`, en modo nube con la RLS
// encendida.

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/onboarding"
)

// proofFor es la prueba DPoP de una petición con token: la de `jig` lleva además `ath`.
func (m maquina) proofFor(method, htu, access string) string {
	sum := sha256.Sum256([]byte(access))
	hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64url.EncodeToString(m.pub)}})
	claims, _ := json.Marshal(map[string]any{"jti": uuid.NewString(), "htm": method, "htu": htu, "iat": time.Now().Unix(), "ath": b64url.EncodeToString(sum[:])})
	signing := b64url.EncodeToString(hdr) + "." + b64url.EncodeToString(claims)
	return signing + "." + b64url.EncodeToString(ed25519.Sign(m.priv, []byte(signing)))
}

func (e *devEnv) discover(t *testing.T, page, authorization, proof string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+page+"/.well-known/jig-project", nil)
	r.RemoteAddr = "203.0.113.50:40000"
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	if proof != "" {
		r.Header.Set("DPoP", proof)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *devEnv) discoverAs(t *testing.T, m maquina, page, access string) *httptest.ResponseRecorder {
	t.Helper()
	return e.discover(t, page, "DPoP "+access, m.proofFor("GET", origin+page+"/.well-known/jig-project", access))
}

// conectar conecta una máquina como la persona en curso, con lo marcado en el formulario, y devuelve su token de acceso.
func (e *devEnv) conectar(t *testing.T, m maquina, form url.Values) string {
	t.Helper()
	device, user := e.begin(t, m, "jig")
	form.Set("user_code", user)
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	return out["access_token"].(string)
}

func TestDescubrirElProyectoParaClonar(t *testing.T) {
	e := newDeviceEnvAt(t, "https://jigd.ejemplo.com")
	// El nombre en jig sale de la base, no de la dirección.
	e.sql(t, `UPDATE projects SET jigd_project = 'equipo.jig-antiguo' WHERE id = $1`, e.jig.ID)
	m := nuevaMaquina(t, "203.0.113.51")
	access := e.conectar(t, m, url.Values{"alcance": {"todo"}})

	w := e.discoverAs(t, m, "/equipo/jig", access)
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("con acceso: %d %s", w.Code, w.Body.String())
	}
	if got["server"] != "https://jigd.ejemplo.com" || got["project"] != "equipo.jig-antiguo" {
		t.Fatalf("respuesta: %v", got)
	}

	// Lo que no existe y lo que no se puede leer contestan lo mismo, con token y sin él.
	missing := e.discoverAs(t, m, "/equipo/no-existe", access)
	for name, other := range map[string]*httptest.ResponseRecorder{
		"privado ajeno":            e.discoverAs(t, m, "/acme/secreto", access),
		"organización que no está": e.discoverAs(t, m, "/nadie/secreto", access),
		"privado sin token":        e.discover(t, "/equipo/jig", "", ""),
		"ajeno sin token":          e.discover(t, "/acme/secreto", "", ""),
	} {
		if other.Code != 404 || missing.Code != 404 || other.Body.String() != missing.Body.String() {
			t.Errorf("%s: %d %s", name, other.Code, other.Body.String())
		}
		for _, h := range []string{"Content-Type", "Cache-Control", "Vary", "Www-Authenticate", "Set-Cookie"} {
			if other.Header().Get(h) != missing.Header().Get(h) {
				t.Errorf("%s: la cabecera %s delata: %q y %q", name, h, other.Header().Get(h), missing.Header().Get(h))
			}
		}
	}

	// Sin prueba, con la de otra clave, con la de otro método o como Bearer: 401.
	page := "/equipo/jig"
	htu := origin + page + "/.well-known/jig-project"
	for name, w := range map[string]*httptest.ResponseRecorder{
		"sin prueba":  e.discover(t, page, "DPoP "+access, ""),
		"otra clave":  e.discoverAs(t, nuevaMaquina(t, m.ip), page, access),
		"sin ath":     e.discover(t, page, "DPoP "+access, m.proof("GET", htu)),
		"otro método": e.discover(t, page, "DPoP "+access, m.proofFor("POST", htu, access)),
		"Bearer":      e.discover(t, page, "Bearer "+access, ""),
	} {
		if w.Code != 401 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}

	// Un proyecto público se descubre sin token.
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, e.secreto.ID)
	expect(t, e.discover(t, "/acme/secreto", "", ""), 200, `"project":"secreto"`)

	// Perder el rol corta, aunque el token siga vigente.
	e.as(t, "beto")
	other := nuevaMaquina(t, "203.0.113.54")
	beto := e.conectar(t, other, url.Values{"alcance": {"todo"}})
	expect(t, e.discoverAs(t, other, page, beto), 200, `"project":"equipo.jig-antiguo"`)
	id := mustUser(t, e.env, "beto").ID
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, id)
	e.sql(t, `DELETE FROM org_members WHERE user_id = $1`, id)
	if w := e.discoverAs(t, other, page, beto); w.Code != 404 {
		t.Errorf("sin rol: %d %s", w.Code, w.Body.String())
	}
}

func TestDescubrirSoloLoElegidoYRevocar(t *testing.T) {
	e := newDeviceEnvAt(t, "https://jigd.ejemplo.com")
	ana := mustUser(t, e.env, "ana")
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) VALUES ($1, 'otro', 'otro', 'otro', 'private')`, e.equipo.ID)
	m := nuevaMaquina(t, "203.0.113.52")
	access := e.conectar(t, m, url.Values{"alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}})
	expect(t, e.discoverAs(t, m, "/equipo/jig", access), 200, `"project":"jig"`)
	if w := e.discoverAs(t, m, "/equipo/otro", access); w.Code != 404 {
		t.Errorf("fuera de lo aprobado: %d %s", w.Code, w.Body.String())
	}

	// Volver a entrar desde la misma máquina deja una sola sesión en la lista.
	access = e.conectar(t, m, url.Values{"alcance": {"todo"}})
	if n := e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE jkt <> '' AND revoked_at IS NULL`); n != 1 {
		t.Fatalf("sesiones vivas: %d", n)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM oauth_grants WHERE jkt <> '' AND revoked_at IS NULL AND user_id = $1`, ana.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/ajustes/maquinas/sesiones/"+id.String()+"/revocar", url.Values{})
	if w := e.discoverAs(t, m, "/equipo/jig", access); w.Code != 401 {
		t.Errorf("revocada: %d %s", w.Code, w.Body.String())
	}
}

func TestDescubrirSinJigdExpuesto(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.53")
	access := e.conectar(t, m, url.Values{"alcance": {"todo"}})
	expect(t, e.discoverAs(t, m, "/equipo/jig", access), 503, "remote_unavailable")
	if w := e.discoverAs(t, m, "/acme/secreto", access); w.Code != 404 {
		t.Errorf("lo ajeno no se entera de cómo está la instalación: %d", w.Code)
	}
}

func TestNadieSeLlamaWellKnown(t *testing.T) {
	if accounts.ValidHandle(".well-known") == nil {
		t.Error("una organización no puede llamarse .well-known")
	}
	if _, err := onboarding.ValidateName(".well-known"); err == nil {
		t.Error("un proyecto no puede llamarse .well-known")
	}
}
