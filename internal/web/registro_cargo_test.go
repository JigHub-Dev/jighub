package web_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// cargoBody es el cuerpo que manda `cargo publish`, con su .crate. Devuelve también la suma del .crate.
func cargoBody(t *testing.T, name, version, extra string) ([]byte, string) {
	t.Helper()
	manifest := "[package]\nname = \"" + name + "\"\nversion = \"" + version + "\"\n" + extra
	var crate bytes.Buffer
	gz := gzip.NewWriter(&crate)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name + "-" + version + "/Cargo.toml", Mode: 0o644, Size: int64(len(manifest)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(manifest))
	_ = tw.Close()
	_ = gz.Close()
	meta, _ := json.Marshal(map[string]any{"name": name, "vers": version, "deps": []any{}, "features": map[string]any{}})
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(meta)))
	out.Write(meta)
	_ = binary.Write(&out, binary.LittleEndian, uint32(crate.Len()))
	out.Write(crate.Bytes())
	sum := sha256.Sum256(crate.Bytes())
	return out.Bytes(), hex.EncodeToString(sum[:])
}

// cargo manda el token suelto en Authorization.
func (e pkgEnv) cargo(t *testing.T, method, path, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:8080/registry/cargo/"+path, bytes.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestCargoPermisosPrivacidadYYank(t *testing.T) {
	e := newPkgEnv(t) // el proyecto `demo` es privado
	ctx := context.Background()
	body, sum := cargoBody(t, "demo", "1.0.0", "")
	publish := func(token string, b []byte) *httptest.ResponseRecorder {
		return e.cargo(t, http.MethodPut, "equipo/privado/api/v1/crates/new", token, b)
	}
	for _, token := range []string{"", e.read, e.all} {
		if w := publish(token, body); w.Code < 400 {
			t.Fatalf("publicó sin package.publish: %d %s", w.Code, w.Body)
		}
	}
	expect(t, publish(e.publish, body), 200)
	expect(t, publish(e.publish, body), 409, "no se sobrescribe")
	again, _ := cargoBody(t, "demo", "1.0.0+otra", "")
	expect(t, publish(e.publish, again), 409)
	dash, _ := cargoBody(t, "mi-caja", "1.0.0", "repository = \"http://localhost:8080/equipo/demo\"\n")
	expect(t, publish(e.publish, dash), 200)
	under, _ := cargoBody(t, "mi_caja", "2.0.0", "repository = \"http://localhost:8080/equipo/demo\"\n")
	expect(t, publish(e.publish, under), 409, "mismo nombre")

	// Ataque: ni quien no trae token ni una cuenta ajena distinguen el crate privado de uno que no existe.
	q := store.New(e.pool)
	eve, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider, _, err := tokens.New(e.pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(eve), IP: "203.0.113.2"},
		tokens.CreateInput{Owner: eve, Name: "ajeno", Permissions: []authz.Action{authz.PackageRead, authz.PackagePublish}})
	if err != nil {
		t.Fatal(err)
	}
	same := func(what, method, token, real, fake string) {
		t.Helper()
		a, b := e.cargo(t, method, real, token, nil), e.cargo(t, method, fake, token, nil)
		if a.Code < 400 || a.Code != b.Code || a.Body.String() != b.Body.String() {
			t.Errorf("%s se distingue: %d %s / %d %s", what, a.Code, a.Body, b.Code, b.Body)
		}
	}
	for _, token := range []string{"", outsider} {
		for _, at := range []string{"equipo/", "equipo/privado/"} {
			same("índice", http.MethodGet, token, at+"de/mo/demo", at+"na/da/nada")
			same("descarga", http.MethodGet, token, at+"api/v1/crates/demo/1.0.0/download", at+"api/v1/crates/nada/1.0.0/download")
			same("yank", http.MethodDelete, token, at+"api/v1/crates/demo/1.0.0/yank", at+"api/v1/crates/nada/1.0.0/yank")
			same("unyank", http.MethodPut, token, at+"api/v1/crates/demo/1.0.0/unyank", at+"api/v1/crates/nada/1.0.0/unyank")
		}
		a := e.cargo(t, http.MethodGet, "equipo/api/v1/crates?q=demo", token, nil)
		b := e.cargo(t, http.MethodGet, "equipo/api/v1/crates?q=nada", token, nil)
		if a.Body.String() != b.Body.String() {
			t.Errorf("la búsqueda delata: %s", a.Body)
		}
	}
	expect(t, e.cargo(t, http.MethodGet, "equipo/privado/config.json", "", nil), 401)

	// Con token: integridad, y yank es la papelera.
	index := func() map[string]any {
		t.Helper()
		var line map[string]any
		w := e.cargo(t, http.MethodGet, "equipo/privado/de/mo/demo", e.read, nil)
		expect(t, w, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &line); err != nil {
			t.Fatal(err, w.Body.String())
		}
		return line
	}
	if l := index(); l["cksum"] != sum || l["yanked"] != false || l["vers"] != "1.0.0" {
		t.Fatalf("índice: %v", l)
	}
	const one = "equipo/privado/api/v1/crates/demo/1.0.0/"
	expect(t, e.cargo(t, http.MethodDelete, one+"yank", e.read, nil), 403)
	expect(t, e.cargo(t, http.MethodDelete, one+"yank", e.publish, nil), 200, `"ok":true`)
	if index()["yanked"] != true {
		t.Fatal("yank no se ve en el índice")
	}
	w := e.cargo(t, http.MethodGet, one+"download", e.read, nil)
	if got := sha256.Sum256(w.Body.Bytes()); w.Code != 200 || hex.EncodeToString(got[:]) != sum {
		t.Fatalf("lo que ya estaba fijado dejó de bajarse: %d", w.Code)
	}
	expect(t, publish(e.publish, body), 409)
	expect(t, e.cargo(t, http.MethodPut, one+"unyank", e.publish, nil), 200)
	if index()["yanked"] != false {
		t.Fatal("unyank no lo devolvió")
	}

	// Público: sin token; y la entrada privada sigue pidiéndolo.
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET visibility = $1`, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cargo(t, http.MethodGet, "equipo/config.json", "", nil), 200, `"auth-required":false`)
	expect(t, e.cargo(t, http.MethodGet, "equipo/de/mo/demo", "", nil), 200, sum)
	expect(t, e.cargo(t, http.MethodGet, "equipo/api/v1/crates/demo/1.0.0/download", "", nil), 200)
	expect(t, e.cargo(t, http.MethodGet, "equipo/api/v1/crates?q=de", "", nil), 200, `"name":"demo"`)
	expect(t, e.cargo(t, http.MethodGet, "equipo/privado/de/mo/demo", "", nil), 401)
	expect(t, e.cargo(t, http.MethodGet, "equipo/privado/config.json", e.read, nil), 200, `"auth-required":true`)
}
