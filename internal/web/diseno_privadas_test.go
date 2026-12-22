package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Una imagen de un borrador solo la ve su dueña; publicada, cualquiera; al despublicar o quitarla, vuelve a ser privada.
func TestImagenDelBorradorEsPrivada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	const src, hash = "https://ejemplo.invalid/foto.png", "0123456789abcdef0123456789abcdef"
	// Ya guardada: así guardar el diseño no sale a la red.
	if err := e.q.PutProfileDesignImage(ctx, store.PutProfileDesignImageParams{UserID: ana.ID, Hash: hash, Src: src, ContentType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}); err != nil {
		t.Fatal(err)
	}
	send := func(action, html string) {
		t.Helper()
		form := url.Values{"accion": {action}, "modo": {"codigo"}, "html": {html}, "css": {""}}
		if w := e.post(t, "/ajustes/perfil/diseno", form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d %s", action, w.Code, body(w))
		}
	}
	path := "/u/ana/diseno-img/" + hash
	anon := func(target string, want int, cache string) {
		t.Helper()
		session := e.cookie
		e.cookie = nil
		defer func() { e.cookie = session }()
		w := e.get(t, target)
		if w.Code != want || w.Header().Get("Cache-Control") != cache {
			t.Fatalf("sin cuenta, %s: %d %q; quería %d %q", target, w.Code, w.Header().Get("Cache-Control"), want, cache)
		}
	}
	const private, public = "private, no-store", "private, no-cache"
	img := `<img src="` + src + `" alt="x">`

	send("guardar", img)
	anon(path, http.StatusNotFound, private)
	if w := e.get(t, path); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != private {
		t.Fatalf("la dueña: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	signed := regexp.MustCompile(regexp.QuoteMeta(path) + `\?k=[0-9]+\.[A-Za-z0-9_-]+`).FindString(body(e.frame("/u/ana/diseno-doc?borrador=1")))
	if signed == "" {
		t.Fatal("el borrador no lleva la dirección firmada")
	}
	anon(signed, http.StatusOK, private) // el marco la pide sin cookies
	anon(signed+"x", http.StatusNotFound, private)
	anon(path+"?k=1."+strings.SplitN(signed, ".", 2)[1], http.StatusNotFound, private) // caducada

	send("publicar", img)
	anon(path, http.StatusOK, public)
	send("normal", img)
	anon(path, http.StatusNotFound, private)
	send("publicar", img)
	send("publicar", "<p>sin imagen</p>")
	anon(path, http.StatusNotFound, private)
}

// frame pide una dirección como la pide el marco del perfil.
func (e *env) frame(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.Header.Set("Sec-Fetch-Dest", "iframe")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// El aislamiento del marco: sandbox sin código ni mismo origen, CSP que no deja pedir nada fuera, y una imagen puesta en
// style="…" sale con la dirección guardada.
func TestDisenoMarcoAislado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	const src, hash = "https://ejemplo.invalid/fondo.png", "abcdef0123456789abcdef0123456789"
	if err := e.q.PutProfileDesignImage(ctx, store.PutProfileDesignImageParams{UserID: ana.ID, Hash: hash, Src: src, ContentType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {`<p style="background:url(` + src + `)">x</p>`}, "css": {""}}
	if w := e.post(t, "/ajustes/perfil/diseno", form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	w := e.frame("/u/ana/diseno-doc")
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"sandbox allow-top-navigation-by-user-activation; default-src 'none'; style-src 'unsafe-inline'; img-src ",
		"/u/ana/; font-src ", "base-uri 'none'; form-action 'none'; frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("a la CSP le falta %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"allow-scripts", "allow-same-origin", "allow-popups", "allow-forms", "script-src", "connect-src", "frame-src"} {
		if strings.Contains(csp, bad) {
			t.Errorf("la CSP no puede llevar %q: %s", bad, csp)
		}
	}
	if doc := body(w); !strings.Contains(doc, "/u/ana/diseno-img/"+hash) || strings.Contains(doc, "jh-img:") {
		t.Errorf("la imagen de style no sale: %.900s", doc)
	}
	profile := httptest.NewRequest(http.MethodGet, origin+"/u/ana", nil)
	profile.Header.Set("Sec-Fetch-Dest", "document")
	pw := httptest.NewRecorder()
	e.h.ServeHTTP(pw, profile)
	if b := body(pw); !strings.Contains(b, `sandbox="allow-top-navigation-by-user-activation"`) {
		t.Errorf("el marco del perfil cambió de sandbox: %d", pw.Code)
	}

	for _, own := range []string{origin + "/oauth/authorize", "http://localhost:9/x", "http://localhost./x"} {
		if w := e.get(t, "/enlace?u="+url.QueryEscape(own)); w.Code != http.StatusNotFound {
			t.Errorf("/enlace no ofrece %s: %d", own, w.Code)
		}
	}
	for _, p := range []string{"@1/a.png", "@1/a.html", "a.png"} {
		if w := e.get(t, "/u/ana/diseno-readme/"+p); w.Code != http.StatusNotFound {
			t.Errorf("sin proyecto perfil, %s: %d", p, w.Code)
		}
	}
}

// Una cuenta no acapara el proxy: diez descargas por minuto, y el resto se dice en un solo aviso.
func TestDisenoDescargasConTope(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	var html strings.Builder
	for i := range 14 {
		html.WriteString(`<img src="https://ejemplo.invalid/` + strconv.Itoa(i) + `.png" alt="x">`)
	}
	w := e.post(t, "/ajustes/perfil/diseno", url.Values{"accion": {"guardar"}, "modo": {"codigo"}, "html": {html.String()}, "css": {""}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d", w.Code)
	}
	r := httptest.NewRequest(http.MethodGet, origin+"/ajustes/perfil/diseno", nil)
	r.AddCookie(e.cookie)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	page := httptest.NewRecorder()
	e.h.ServeHTTP(page, r)
	expect(t, page, 200, "quedan para después: 4 ", "Otros avisos: 10.")
}

// Antes de salir se ve el nombre real; con letras de otro alfabeto (la «і» es cirílica), las dos formas.
func TestEnlaceEnsenaLasDosFormas(t *testing.T) {
	e := newEnv(t)
	for _, u := range []string{"https://gіthub.com/x", "https://xn--gthub-n2e.com/x"} {
		expect(t, e.get(t, "/enlace?u="+url.QueryEscape(u)), 200, "Se lee <b>gіthub.com</b>", `el sitio es <b class="mono">xn--gthub-n2e.com</b>`)
	}
	if b := body(e.get(t, "/enlace?u="+url.QueryEscape("https://GitHub.com/x"))); !strings.Contains(b, "github.com") || strings.Contains(b, "Se lee") {
		t.Errorf("un nombre corriente no lleva aviso: %.600s", b)
	}
	// La consulta no puede dar la vuelta al texto que se enseña.
	const flip = "\u202e"
	if b := body(e.get(t, "/enlace?u="+url.QueryEscape("https://a.example/x?q="+flip+"gpj.exe"))); !strings.Contains(b, "q=%E2%80%AEgpj.exe") || strings.Contains(b, flip) {
		t.Errorf("la consulta sale sin escapar: %.600s", b)
	}
}

// La imagen relativa del README se sirve como imagen y nunca como página.
func TestDisenoReadmeSoloComoImagen(t *testing.T) {
	e, toy := newEdEnv(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ana", Name: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "perfil", Name: "perfil", JigdProject: "jig", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	toy.mu.Lock()
	toy.cambio("ana", "un dibujo", "falso.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, false)
	tx := toy.tip()
	toy.mu.Unlock()
	if w := e.post(t, "/ajustes/perfil/diseno", url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {"<p>x</p>"}, "css": {""}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	ask := func(dest, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, origin+"/u/ana/diseno-readme/"+path, nil)
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	file := "@" + strconv.Itoa(tx) + "/falso.svg"
	if w := ask("image", file); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("como imagen: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	for _, dest := range []string{"document", "iframe", ""} {
		if w := ask(dest, file); w.Code != http.StatusNotFound || strings.Contains(body(w), "<svg xmlns=\"http://www.w3.org/2000/svg\"/>") {
			t.Errorf("Sec-Fetch-Dest %q: %d", dest, w.Code)
		}
	}
}

// El documento del diseño solo se entrega dentro del marco.
func TestDisenoDocSoloEnElMarco(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, dest := range []string{"", "document", "empty"} {
		r := httptest.NewRequest(http.MethodGet, origin+"/u/ana/diseno-doc?borrador=1", nil)
		r.AddCookie(e.cookie)
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/u/ana" {
			t.Fatalf("Sec-Fetch-Dest %q: %d %q", dest, w.Code, w.Header().Get("Location"))
		}
	}
	if w := e.frame("/u/ana/diseno-doc?borrador=1"); w.Code != http.StatusOK {
		t.Fatalf("en el marco: %d", w.Code)
	}
}
