package web_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// postCover sube un archivo como portada con la sesión del entorno, desde el origen `from`.
func (e *env) postCover(t *testing.T, path, from string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, err := mw.CreateFormFile("portada", "portada.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, origin+path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", from)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func photo(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1600, 900)), nil); err != nil {
		t.Fatal(err)
	}
	// Un bloque de metadatos justo tras el inicio del archivo.
	meta := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x00GPS-SECRETO")
	seg := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(meta)+2))
	out := append([]byte{}, b.Bytes()[:2]...)
	out = append(out, append(seg, meta...)...)
	return append(out, b.Bytes()[2:]...)
}

func TestPortadaSubirYQuitar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const page, up = "/equipo/jig/ajustes/presentacion", "/equipo/jig/ajustes/portada"

	b := expect(t, e.get(t, page), 200, "Imagen del proyecto", `class="portada-gen"`, "portada generada", `enctype="multipart/form-data"`)
	if strings.Contains(b, "Quitar la imagen subida") {
		t.Error("sin imagen subida no hay nada que quitar")
	}
	expect(t, e.get(t, "/equipo/jig/portada"), 404)

	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"tipo falso":       {[]byte("<svg onload=alert(1)>"), "Usa JPG, PNG, WebP o GIF"},
		"demasiado pesada": {append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 5<<20)...), "pesa más de 4 MB"},
		"vacía":            {nil, "Elige una imagen"},
	} {
		w := e.postCover(t, up, origin, c.data)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != page {
			t.Fatalf("%s: %d a %q", name, w.Code, w.Header().Get("Location"))
		}
		expect(t, e.follow(t, w, page), 200, c.want)
	}
	if w := e.postCover(t, up, origin, make([]byte, 11<<20)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("11 MB: %d", w.Code)
	}
	if w := e.postCover(t, up, "https://otro.sitio", photo(t)); w.Code != http.StatusForbidden {
		t.Errorf("de otro origen: %d", w.Code)
	}

	w := e.postCover(t, up, origin, photo(t))
	expect(t, w, 303)
	b = expect(t, e.follow(t, w, page), 200, "Imagen guardada.", "la imagen que subiste", "Quitar la imagen subida")
	src := regexp.MustCompile(`/equipo/jig/portada\?v=[0-9a-f]{16}`).FindString(b)
	if src == "" {
		t.Fatal("la vista previa no apunta a la portada subida")
	}
	got := e.get(t, src)
	expect(t, got, 200)
	h := got.Header()
	if h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("ETag") == "" ||
		h.Get("Cache-Control") != "no-store" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("cabeceras: %v", h)
	}
	stored := got.Body.Bytes()
	if bytes.Contains(got.Body.Bytes(), []byte("GPS-SECRETO")) {
		t.Error("los metadatos siguen en lo servido")
	}
	var saved []byte
	if err := e.pool(t).QueryRow(context.Background(), `SELECT data FROM project_covers`).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(saved))
	if err != nil || cfg.Width != 1280 || cfg.Height != 720 || bytes.Contains(saved, []byte("Exif")) {
		t.Errorf("guardado: %+v %v (%d bytes servidos)", cfg, err, len(stored))
	}

	// La copia al día no vuelve a bajar.
	r := httptest.NewRequest(http.MethodGet, origin+src, nil)
	r.AddCookie(e.cookie)
	r.Header.Set("If-None-Match", h.Get("ETag"))
	again := httptest.NewRecorder()
	e.h.ServeHTTP(again, r)
	if again.Code != http.StatusNotModified {
		t.Errorf("con ETag: %d", again.Code)
	}

	// Quien no mantiene el proyecto no sube ni quita; sin sesión, tampoco.
	owner := e.cookie
	miembro := e.addUser(t, "carla", "reader", false)
	e.sessionFor(t, miembro.ID)
	if w := e.postCover(t, up, origin, photo(t)); w.Code == http.StatusSeeOther && w.Header().Get("Location") == page {
		t.Errorf("un miembro sin el proyecto subió una portada")
	}
	e.cookie = nil
	if w := e.cpost(t, up+"/quitar", url.Values{}); w.Code == http.StatusOK {
		t.Errorf("sin sesión: %d", w.Code)
	}
	var n int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM project_covers`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("la portada debía seguir: %d %v", n, err)
	}

	e.cookie = owner
	w = e.cpost(t, up+"/quitar", url.Values{})
	expect(t, w, 303)
	expect(t, e.follow(t, w, page), 200, "Imagen quitada.", "portada generada")
	expect(t, e.get(t, "/equipo/jig/portada"), 404)
}

// Con RLS (modo cloud), dos organizaciones y un proyecto privado: la ruta exige el mismo permiso que leer el proyecto.
func TestPortadaPermisosEntreOrganizaciones(t *testing.T) {
	e := newDeriveEnv(t) // equipo/jig público; acme, con bea como mantenedora
	ctx := context.Background()
	secret, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	_ = png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 400, 200)))
	for _, p := range []store.Project{e.origin, secret} {
		if err := e.q.UpsertProjectCover(ctx, store.UpsertProjectCoverParams{ProjectID: p.ID, Mime: "image/jpeg", Data: photo(t), Version: "v1"}); err != nil {
			t.Fatal(err)
		}
	}
	bea := e.cookie
	ajena := e.addUser(t, "carla", "reader", false) // de «equipo», sin nada en acme

	anon := func(path string) *httptest.ResponseRecorder {
		e.cookie = nil
		return e.get(t, path)
	}
	expect(t, anon("/equipo/jig/portada"), 200)
	hidden := body(anon("/acme/secreto/portada"))
	missing := anon("/acme/no-existe/portada")
	if w := anon("/acme/secreto/portada"); w.Code != http.StatusNotFound || missing.Code != http.StatusNotFound {
		t.Fatalf("privado sin sesión: %d; inexistente: %d", w.Code, missing.Code)
	}
	strip := regexp.MustCompile(`nonce="[^"]*"|/acme/(secreto|no-existe)/portada|secreto|no-existe|%2F[a-z%0-9-]+`)
	if a, b := strip.ReplaceAllString(hidden, ""), strip.ReplaceAllString(body(missing), ""); len(a) != len(b) {
		t.Errorf("lo privado se distingue de lo que no existe (%d y %d bytes)", len(a), len(b))
	}
	e.sessionFor(t, ajena.ID)
	expect(t, e.get(t, "/acme/secreto/portada"), 404)
	expect(t, e.get(t, "/equipo/jig/portada"), 200)
	if w := e.postCover(t, "/acme/secreto/ajustes/portada", origin, photo(t)); w.Code != http.StatusNotFound {
		t.Errorf("subir a un proyecto que no se ve: %d", w.Code)
	}
	// Ser de la organización no basta para un proyecto privado; su dueña sí lo ve.
	e.cookie = bea
	expect(t, e.get(t, "/acme/secreto/portada"), 404)
	olga := e.addUser(t, "olga", "", false)
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: e.acme.ID, UserID: olga.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, olga.ID)
	expect(t, e.get(t, "/acme/secreto/portada"), 200)

	// Sin portada subida sale la imagen del repositorio: solo la ruta anotada, y un SVG sin poder ejecutar nada.
	if _, err := e.pl.Exec(ctx, `DELETE FROM project_covers`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/portada"), 404) // sin fila de la galería no hay imagen
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"docs/banner.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="900" height="300"><script>alert(1)</script></svg>`,
		"docs/pagina.svg": `<!doctype html><script>alert(1)</script>`}
	lastJigd.mu.Unlock()
	row := func(image string) {
		t.Helper()
		if err := e.q.UpsertProjectGallery(ctx, store.UpsertProjectGalleryParams{ProjectID: e.origin.ID, Image: image, Tip: 3}); err != nil {
			t.Fatal(err)
		}
	}
	row("docs/banner.svg")
	e.cookie = nil
	w := e.get(t, "/equipo/jig/portada?ruta=CODEOWNERS")
	expect(t, w, 200, "<svg")
	if h := w.Header(); h.Get("Content-Type") != "image/svg+xml" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") ||
		h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("cabeceras del SVG: %v", h)
	}
	for name, image := range map[string]string{"una página no es imagen": "docs/pagina.svg", "ya no está": "docs/nada.png",
		"las de fuera van por el proxy": "https://ejemplo.dev/x.png"} {
		row(image)
		if w := e.get(t, "/equipo/jig/portada"); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}
