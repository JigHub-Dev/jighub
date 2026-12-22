package web_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
)

func (e *env) postPhoto(t *testing.T, path, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, err := mw.CreateFormFile("foto", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, origin+path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", origin)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func pngImage(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pixelBomb es un PNG de pocos bytes cuya cabecera promete 60 000 × 60 000 puntos.
func pixelBomb(t *testing.T) []byte {
	t.Helper()
	data := pngImage(t, 1, 1)
	binary.BigEndian.PutUint32(data[16:], 60000)
	binary.BigEndian.PutUint32(data[20:], 60000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

var avatarSrc = regexp.MustCompile(`src="(/avatar/[0-9a-f]{32})"`)

func TestProfilePhoto(t *testing.T) {
	e := newEnv(t, conFotos)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	const up = "/ajustes/perfil/foto"

	expect(t, e.get(t, "/ajustes/perfil"), 200, `id="foto-archivo"`, `data-island="recorte"`)
	photos := func() int {
		var n int
		if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM avatars`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	traps := map[string][]byte{
		"bomba.png":  pixelBomb(t),
		"dibujo.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"foto.png":   []byte(`<!doctype html><script>alert(1)</script>`),
		"rota.png":   pngImage(t, 40, 40)[:30],
	}
	for name, data := range traps {
		if w := e.postPhoto(t, up, name, data); w.Code != http.StatusSeeOther {
			t.Errorf("%s: %d", name, w.Code)
		}
		if photos() != 0 {
			t.Fatalf("%s no debía guardarse", name)
		}
	}

	expect(t, e.postPhoto(t, up, "yo.png", pngImage(t, 300, 200)), 303)
	m := avatarSrc.FindStringSubmatch(body(e.get(t, "/u/ana")))
	if m == nil {
		t.Fatal("el perfil no enseña la foto")
	}
	w := anon.get(t, m[1])
	expect(t, w, 200)
	img, _, err := image.Decode(w.Body)
	if err != nil || img.Bounds().Dx() != img.Bounds().Dy() {
		t.Fatalf("se sirve una imagen cuadrada: %v", err)
	}
	// Poco rato y sin immutable: una foto quitada, o de una cuenta cerrada, deja de verse.
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=600" {
		t.Errorf("caché de la foto: %q", cc)
	}
	etag := w.Header().Get("ETag")
	revalidate := func() int {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+m[1], nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	if code := revalidate(); etag == "" || code != http.StatusNotModified {
		t.Errorf("revalidar la foto: etag %q, código %d", etag, code)
	}
	// Sale donde antes iban las iniciales: la barra de cualquier página.
	expect(t, e.get(t, "/ajustes/perfil"), 200, m[1]+"/p")

	expect(t, e.cpost(t, up, url.Values{"accion": {"quitar"}}), 303)
	if photos() != 0 || avatarSrc.MatchString(body(e.get(t, "/u/ana"))) {
		t.Error("la foto quitada no se muestra")
	}
	expect(t, anon.get(t, m[1]), 404)
	if code := revalidate(); code != http.StatusNotFound {
		t.Errorf("una copia de la foto quitada no se revalida: %d", code)
	}
}

func TestAgentPhotoNeedsItsResponsible(t *testing.T) {
	e := newEnv(t, conFotos)
	e.login(t)
	ctx := context.Background()
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), 303)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	if w := other.postPhoto(t, "/ajustes/agentes/robot/foto", "r.png", pngImage(t, 40, 40)); w.Code == http.StatusSeeOther {
		t.Errorf("otra persona no cambia la foto del agente: %d", w.Code)
	}
	expect(t, e.postPhoto(t, "/ajustes/agentes/robot/foto", "r.png", pngImage(t, 40, 40)), 303)
	if !avatarSrc.MatchString(body(e.get(t, "/u/robot"))) {
		t.Error("el agente enseña su foto")
	}
}

func TestNewProfileAndSinglePageEdit(t *testing.T) {
	e := newEnv(t, conFotos)
	e.login(t)
	anon := &env{h: e.h, q: e.q}

	// Recién llegado: la propia cuenta ve qué le falta; los demás no, y nadie ve ceros en grande.
	expect(t, e.get(t, "/u/ana"), 200, "Completa tu perfil", "Subir foto", "Escribir biografía", "Editar perfil", "Se unió en")
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, "Completa tu perfil") || strings.Contains(b, "Editar perfil") || strings.Contains(b, "calendario") {
		t.Error("lo que falta solo lo ve la propia cuenta")
	}

	form := url.Values{"display_name": {"Ana Ruiz"}, "bio": {"Hace motores."}, "organizacion": {"Taller Norte"}, "lugar": {"Lima"},
		"readme": {"## Hola"}, "estado": {"de viaje"}, "enlace_etiqueta": {"Web"}, "enlace_url": {"javascript:alert(1)"}, "visibilidad_perfil": {"1"}}
	// Un enlace malo: no se guarda nada, y lo escrito vuelve en el formulario.
	expect(t, e.cpost(t, "/ajustes/perfil", form), 422, "tus cambios siguen en el formulario", "Taller Norte", "javascript:alert(1)")
	if b := body(e.get(t, "/u/ana")); strings.Contains(b, "Taller Norte") || strings.Contains(b, "de viaje") {
		t.Error("con un dato malo no se guarda ninguno")
	}
	form.Set("enlace_url", "https://ana.example")
	expect(t, e.cpost(t, "/ajustes/perfil", form), 303)
	expect(t, anon.get(t, "/u/ana"), 200, "Ana Ruiz", "Hace motores.", "Taller Norte", "Lima", "de viaje", "ana.example", "Hola")

	form.Set("oculto", "on")
	expect(t, e.cpost(t, "/ajustes/perfil", form), 303)
	expect(t, anon.get(t, "/u/ana"), 404)
}

func conFotos(c *config.Config) { c.PhotoUpload = true }

// Sin JIGHUB_FOTO_SUBIDA no se lee ninguna imagen: no se ofrece, se rechaza y «Quitar foto» sigue.
func TestPhotoUploadOff(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const off = "Subir foto está desactivado en esta instalación."
	b := expect(t, e.get(t, "/ajustes/perfil"), 200, off)
	if strings.Contains(b, `name="foto"`) {
		t.Error("apagada, no hay campo de archivo")
	}
	if strings.Contains(body(e.get(t, "/u/ana")), "Subir foto") {
		t.Error("apagada, el perfil nuevo no la pide")
	}
	w := e.postPhoto(t, "/ajustes/perfil/foto", "yo.png", pngImage(t, 40, 40))
	expect(t, e.follow(t, w, "/ajustes/perfil"), 200, off)
	var n int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM avatars`).Scan(&n); err != nil || n != 0 {
		t.Errorf("no se guarda nada: %d %v", n, err)
	}
}

// Una foto de teléfono pasa del tope de los formularios; su dirección no sale de la imagen y una cuenta cerrada deja de servirla.
func TestPhotoBigRandomAndRetired(t *testing.T) {
	e := newEnv(t, conFotos)
	e.login(t)
	noise := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	_, _ = rand.Read(noise.Pix)
	var big bytes.Buffer
	if err := png.Encode(&big, noise); err != nil {
		t.Fatal(err)
	}
	if big.Len() <= 256<<10 {
		t.Fatalf("la imagen de prueba tiene que pasar de 256 KiB: %d", big.Len())
	}
	hash := func() (h string) {
		w := e.postPhoto(t, "/ajustes/perfil/foto", "yo.png", big.Bytes())
		expect(t, e.follow(t, w, "/ajustes/perfil"), 200, "Foto guardada")
		if err := e.pool(t).QueryRow(context.Background(), `SELECT hash FROM avatars`).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	first, second := hash(), hash()
	if first == second {
		t.Error("la misma imagen no puede dar la misma dirección")
	}
	w := e.get(t, "/avatar/"+second)
	if cc := w.Header().Get("Cache-Control"); w.Code != http.StatusOK || strings.Contains(cc, "immutable") {
		t.Errorf("foto: %d %q", w.Code, cc)
	}
	e.sql(t, `UPDATE users SET disabled_at = now() WHERE handle = 'ana'`)
	if w := (&env{h: e.h, q: e.q}).get(t, "/avatar/"+second); w.Code != http.StatusNotFound {
		t.Errorf("cuenta cerrada: %d", w.Code)
	}
}
