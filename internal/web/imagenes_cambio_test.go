package web_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Una imagen subida y nombrada en un comentario de un cambio (por la web o por la API, como hace jh) se queda, la página del
// cambio la pide donde existe y la ve quien puede leer ese comentario; los demás no reciben nada.
func TestImagenEnComentarioDeUnCambio(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	const cambio = "/equipo/jig/cambio/1"
	const apiBase = origin + "/api/v1/projects/equipo/jig"

	id, md := w.as(w.carla).subida(t)
	img := "/equipo/jig/cambio/-/imagen/" + id
	expect(t, w.cpost(t, cambio+"/comentarios", url.Values{"body": {"Mira " + md}}), http.StatusSeeOther)

	// La de jh: subida y comentario por la API.
	token := w.newToken(t, "de-carla", "project.read", "project.comment")
	api := func(method, path, bearer, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, apiBase+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res
	}
	res := api(http.MethodPost, "/issue-images", token, `{"content_base64":"`+base64.StdEncoding.EncodeToString(photo(t))+`"}`)
	var up struct{ ID, Markdown string }
	if res.Code != http.StatusCreated || json.Unmarshal(res.Body.Bytes(), &up) != nil {
		t.Fatalf("subir por la API: %d %s", res.Code, res.Body.String())
	}
	expect(t, api(http.MethodPost, "/changes/1/comments", token, `{"body":"`+up.Markdown+`"}`), http.StatusCreated)

	// Publicadas: la limpieza de lo que nadie publicó no se las lleva.
	w.sql(t, `UPDATE issue_images SET created_at = now() - interval '2 days'`)
	if n, err := w.q.SweepIssueImages(context.Background()); err != nil || n != 0 {
		t.Fatalf("la limpieza borró %d imágenes de comentarios de un cambio (%v)", n, err)
	}
	got := w.get(t, cambio).Body.String()
	for _, want := range []string{img, "/equipo/jig/cambio/-/imagen/" + up.ID} {
		if !strings.Contains(got, want) {
			t.Errorf("la página del cambio no pide %s", want)
		}
	}
	w.ve(t, img, nil, http.StatusOK)

	cid := w.text(t, `SELECT comment_id::text FROM issue_images WHERE id = '`+id+`'`)
	expect(t, w.as(w.carla).cpost(t, "/equipo/jig/comentarios/"+cid+"/editar", url.Values{"body": {"Mira otra vez " + md}}), http.StatusSeeOther)
	if b := body(w.get(t, "/equipo/jig/comentarios/"+cid+"/historial")); !strings.Contains(b, `src="`+img+`"`) {
		t.Error("el historial no enseña la imagen")
	}

	// Oculto por moderación: solo quien modera.
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"fuera-de-tema"}}), http.StatusSeeOther)
	w.ve(t, img, nil, http.StatusNotFound)
	w.ve(t, img, w.carla, http.StatusNotFound)
	w.ve(t, img, w.ana, http.StatusOK)
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid+"/mostrar", url.Values{}), http.StatusSeeOther)

	// Proyecto privado: quien no puede leerlo no recibe nada, ni por la web ni por la API.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.ve(t, img, nil, http.StatusNotFound)
	w.ve(t, img, w.leo, http.StatusNotFound)
	w.ve(t, img, w.carla, http.StatusOK)
	leo := w.as(w.leo).newToken(t, "de-leo", "project.read")
	for _, bearer := range []string{"", leo} {
		if res := api(http.MethodGet, "/issue-images/"+id, bearer, ""); res.Code == http.StatusOK {
			t.Errorf("la API la entregó a quien no lee el proyecto (con token: %t): %d", bearer != "", res.Code)
		}
	}
	if res := api(http.MethodGet, "/issue-images/"+id, token, ""); res.Code != http.StatusOK {
		t.Errorf("la API no la entregó a quien lee el comentario: %d", res.Code)
	}
}
