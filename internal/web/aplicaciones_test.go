package web_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// subirCaptura sube una captura como el formulario de la ficha.
func (e *env) subirCaptura(t *testing.T, path string, data []byte, texto string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	_ = m.WriteField("texto", texto)
	f, err := m.CreateFormFile("captura", "pantalla.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(data)
	_ = m.Close()
	r := httptest.NewRequest(http.MethodPost, origin+path, &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	r.Header.Set("Origin", origin)
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// ruidoPNG es una imagen que casi no se comprime: pasa del tope de los formularios corrientes.
func ruidoPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	rnd := rand.New(rand.NewSource(1))
	_, _ = rnd.Read(img.Pix)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDirectorioDeAplicacionesEnLaWeb(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	app, err := e.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jhc_panel", Name: "Panel de revisión", HomepageUrl: "https://panel.example.com",
		OwnerUserID: &ana.ID, RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	ficha := "/ajustes/desarrollador/aplicaciones/" + app.ID.String()
	expect(t, e.get(t, ficha+"/ficha"), http.StatusOK, "Ficha de Panel de revisión", "Borrador: solo la ves tú.", "Por qué pide")

	form := url.Values{"resumen": {"Ordena las propuestas que esperan revisión."}, "explicacion": {"Primer párrafo.\r\n\r\nSegundo párrafo."},
		"categoria": {"revision"}, "ayuda": {"https://panel.example.com/ayuda"}, "privacidad": {"https://panel.example.com/privacidad"},
		"motivo-project.read": {"Para enseñar la lista."}}
	expect(t, e.cpost(t, ficha+"/ficha", form), http.StatusSeeOther)

	expect(t, e.subirCaptura(t, ficha+"/capturas", ruidoPNG(t), "La lista de propuestas"), http.StatusSeeOther)
	var shot uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM app_screenshots WHERE app_id = $1`, app.ID).Scan(&shot); err != nil {
		t.Fatalf("la captura no se guardó: %v", err)
	}
	imagen := "/aplicaciones/jhc_panel/capturas/" + shot.String()

	// Sin aprobar no existe para quien no la gestiona.
	expect(t, e.anon(t, "/aplicaciones/jhc_panel"), http.StatusNotFound)
	expect(t, e.anon(t, imagen), http.StatusNotFound)
	if b := expect(t, e.anon(t, "/aplicaciones"), http.StatusOK); strings.Contains(b, "Panel de revisión") {
		t.Error("el directorio enseña una ficha sin aprobar")
	}

	expect(t, e.cpost(t, ficha+"/ficha/enviar", url.Values{}), http.StatusSeeOther)
	expect(t, e.get(t, "/admin/aplicaciones"), http.StatusOK, "Panel de revisión", "Para enseñar la lista.", oauthBack)
	rev := e.cuenta(t, `SELECT revision FROM app_listings WHERE app_id = $1`, app.ID)
	expect(t, e.cpost(t, "/admin/aplicaciones/"+app.ID.String()+"/aprobar", url.Values{"revision": {strconv.Itoa(rev)}}), http.StatusSeeOther)

	publicada := strconv.Itoa(rev)

	// Publicada: se ve sin cuenta.
	expect(t, e.anon(t, "/aplicaciones?q=panel&categoria=revision"), http.StatusOK, "Panel de revisión", "Ordena las propuestas")
	expect(t, e.anon(t, "/aplicaciones/jhc_panel"), http.StatusOK, "Segundo párrafo.", "Para enseñar la lista.", "Entra para instalarla", "La lista de propuestas")
	if w := e.anon(t, imagen); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("captura publicada: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := e.anon(t, "/aplicaciones/jhc_panel/instalar"); w.Code == http.StatusOK {
		t.Error("instalar pide cuenta")
	}

	// Instalar en la organización, verla y quitarla. Sin la revisión leída no se instala.
	expect(t, e.cpost(t, "/aplicaciones/jhc_panel/instalar", url.Values{"org": {"equipo"}, "revision": {"0"}, "alcance": {"todos"}}), http.StatusUnprocessableEntity, "cambió desde que abriste")
	expect(t, e.get(t, "/aplicaciones/jhc_panel/instalar?org=equipo"), http.StatusOK, "Lo que podrá hacer", "Todos los de la organización", `aria-current="page"`)
	expect(t, e.cpost(t, "/aplicaciones/jhc_panel/instalar", url.Values{"org": {"equipo"}, "revision": {publicada}, "alcance": {"algunos"}}), http.StatusUnprocessableEntity, "Elige al menos un proyecto")
	expect(t, e.cpost(t, "/aplicaciones/jhc_panel/instalar", url.Values{"org": {"equipo"}, "revision": {publicada}, "alcance": {"todos"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/orgs/equipo/aplicaciones"), http.StatusOK, "Instaladas y en uso", "Panel de revisión", "En todos los proyectos", "Sin usar")
	expect(t, e.cpost(t, "/orgs/equipo/aplicaciones/instaladas/"+app.ID.String()+"/quitar", url.Values{}), http.StatusSeeOther)
	expect(t, e.get(t, "/orgs/equipo/aplicaciones"), http.StatusOK, "Quitada")

	// En la cuenta.
	expect(t, e.cpost(t, "/aplicaciones/jhc_panel/instalar", url.Values{"revision": {publicada}, "alcance": {"todos"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/ajustes/aplicaciones"), http.StatusOK, "Aplicaciones instaladas", "Instaladas en tu cuenta", "Panel de revisión")
	expect(t, e.cpost(t, "/ajustes/aplicaciones/instaladas/"+app.ID.String()+"/quitar", url.Values{}), http.StatusSeeOther)

	// Retirada: deja de existir, pero se puede seguir denunciando.
	expect(t, e.cpost(t, "/admin/aplicaciones/retirar", url.Values{"cliente": {"jhc_panel"}, "motivo": {"Pide de más."}}), http.StatusSeeOther)
	// Lo denuncia otra persona: nadie reporta lo suyo.
	otra, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	deAna := e.cookie
	e.sessionFor(t, otra.ID)
	expect(t, e.cpost(t, "/reportar", url.Values{"direccion": {"/oauth/apps/jhc_panel"}, "motivo": {"spam"}, "detalle": {"Sigue saliendo."}}), http.StatusSeeOther)
	e.cookie = deAna
	if n := e.cuenta(t, `SELECT count(*) FROM reports WHERE target_kind = 'app' AND target_id = $1`, app.ID.String()); n != 1 {
		t.Errorf("la retirada debe poder denunciarse como aplicación: %d", n)
	}
	expect(t, e.anon(t, "/aplicaciones/jhc_panel"), http.StatusNotFound)
	expect(t, e.get(t, "/admin/aplicaciones"), http.StatusOK, "Retiradas", "Pide de más.")
}
