package web_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/conv"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/web"
)

const issuesDeJig = "/equipo/jig/issues"

func conImagenes(c *config.Config) { c.IssueImages = true }

func (w *wikiEnv) sube(t *testing.T, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("imagen", "captura.jpg")
	_, _ = fw.Write(data)
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, origin+issuesDeJig+"/-/imagenes", bytes.NewReader(b.Bytes()))
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Origin", origin)
	if w.cookie != nil {
		r.AddCookie(w.cookie)
	}
	res := httptest.NewRecorder()
	w.h.ServeHTTP(res, r)
	return res
}

// subida sube una foto y devuelve su identificador y lo que hay que escribir en el texto.
func (w *wikiEnv) subida(t *testing.T) (id, markdown string) {
	t.Helper()
	res := w.sube(t, photo(t))
	var out struct{ Markdown string }
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &out) != nil {
		t.Fatalf("subir: %d %s", res.Code, res.Body.String())
	}
	id = strings.TrimSuffix(strings.TrimPrefix(out.Markdown, "![imagen](-/imagen/"), ")")
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("respuesta inesperada: %q", out.Markdown)
	}
	return id, out.Markdown
}

// ve comprueba con qué código ve cada uno la imagen; nil es una visita sin cuenta.
func (w *wikiEnv) ve(t *testing.T, path string, who *http.Cookie, want int) {
	t.Helper()
	res := w.as(who).get(t, path)
	if res.Code != want {
		t.Errorf("%s: %d, quería %d", path, res.Code, want)
	}
}

func TestIssueImagenesApagadas(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana)
	if res := w.sube(t, photo(t)); res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
		t.Errorf("apagadas no hay ruta de subida: %d", res.Code)
	}
	if strings.Contains(body(w.get(t, issuesDeJig+"/nuevo?plantilla=-")), "data-imagenes") {
		t.Error("apagadas no se ofrece subir")
	}
}

func TestIssueImagenesPermisos(t *testing.T) {
	w := newWikiEnv(t, conImagenes)

	// Sin cuenta no se sube, y lo que no es una imagen admitida no entra.
	expect(t, w.as(nil).sube(t, photo(t)), http.StatusUnauthorized)
	expect(t, w.as(w.carla).sube(t, []byte("<svg onload=alert(1)>")), http.StatusUnprocessableEntity)
	id, md := w.subida(t)
	img := issuesDeJig + "/-/imagen/" + id
	if w.count(t, `SELECT count(*) FROM issue_images WHERE comment_id IS NULL AND position('GPS-SECRETO'::bytea IN data) = 0`) != 1 {
		t.Fatal("la imagen guardó metadatos o quedó publicada sin texto")
	}

	// Sin publicar, solo quien la subió.
	w.ve(t, img, w.carla, http.StatusOK)
	w.ve(t, img, w.ana, http.StatusNotFound)
	w.ve(t, img, nil, http.StatusNotFound)

	// Citarla no la publica si quien escribe no la subió.
	expect(t, w.as(w.ana).cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {md}}), http.StatusSeeOther)
	w.ve(t, img, nil, http.StatusNotFound)

	expect(t, w.as(w.carla).cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"Mira " + md}}), http.StatusSeeOther)
	cid := w.text(t, `SELECT comment_id::text FROM issue_images`)
	w.ve(t, img, nil, http.StatusOK)
	res := w.get(t, img)
	for h, want := range map[string]string{"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff",
		"Cache-Control": "private, no-store", "Content-Security-Policy": "default-src 'none'; sandbox"} {
		if got := res.Header().Get(h); got != want {
			t.Errorf("%s: %q", h, got)
		}
	}

	// En el historial de ediciones la imagen se pide donde existe: la ruta relativa del texto no vale desde esa página.
	expect(t, w.as(w.carla).cpost(t, "/equipo/jig/comentarios/"+cid+"/editar", url.Values{"body": {"Mira otra vez " + md}}), http.StatusSeeOther)
	if b := body(w.get(t, "/equipo/jig/comentarios/"+cid+"/historial")); !strings.Contains(b, `src="`+img+`"`) {
		t.Error("el historial no enseña la imagen")
	}

	// Oculta por moderación: solo quien modera.
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"fuera-de-tema"}}), http.StatusSeeOther)
	w.ve(t, img, nil, http.StatusNotFound)
	w.ve(t, img, w.carla, http.StatusNotFound)
	w.ve(t, img, w.ana, http.StatusOK)
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid+"/mostrar", url.Values{}), http.StatusSeeOther)

	// Proyecto privado: se mira en cada petición.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.ve(t, img, nil, http.StatusNotFound)
	w.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, w.project.ID)

	// Borrado: como su texto, su autora y quien modera.
	expect(t, w.as(w.carla).cpost(t, "/equipo/jig/comentarios/"+cid+"/borrar", url.Values{}), http.StatusSeeOther)
	w.ve(t, img, nil, http.StatusNotFound)
	w.ve(t, img, w.leo, http.StatusNotFound)
	w.ve(t, img, w.carla, http.StatusOK)

	// Solo quien modera la quita.
	expect(t, w.as(w.carla).cpost(t, "/equipo/jig/comentarios/"+cid+"/quitar-imagenes", url.Values{}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM issue_images`) != 1 {
		t.Fatal("quien no modera quitó la imagen")
	}
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid+"/quitar-imagenes", url.Values{}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM issue_images`) != 0 {
		t.Fatal("quien modera no pudo quitarla")
	}
}

func TestIssueImagenesBorrados(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	ctx := context.Background()
	w.as(w.ana)

	// Eliminar para siempre se la lleva.
	_, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {md}}), http.StatusSeeOther)
	cid := w.text(t, `SELECT comment_id::text FROM issue_images`)
	expect(t, w.cpost(t, "/equipo/jig/comentarios/"+cid+"/borrar", url.Values{}), http.StatusSeeOther)
	ana := mustUser(t, w.env, "ana")
	svc := conv.New(w.pl, w.q)
	if _, done, err := svc.PurgeBy(ctx, w.project.ID, uuid.MustParse(cid), ana.ID, nil); done || !errors.Is(err, conv.ErrPurgeOff) {
		t.Fatalf("con la eliminación apagada no se elimina: %v %v", done, err)
	}
	svc.PurgeEnabled = true
	if _, done, err := svc.PurgeBy(ctx, w.project.ID, uuid.MustParse(cid), ana.ID, nil); !done || err != nil {
		t.Fatalf("eliminar para siempre: %v %v", done, err)
	}
	if w.count(t, `SELECT count(*) FROM issue_images`) != 0 {
		t.Fatal("eliminar para siempre dejó la imagen")
	}

	// Lo que nadie publicó caduca en un día; lo publicado se queda.
	_, publicada := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {publicada}}), http.StatusSeeOther)
	w.subida(t)
	w.sql(t, `UPDATE issue_images SET created_at = now() - interval '25 hours'`)
	if n, err := w.q.SweepIssueImages(ctx); err != nil || n != 1 {
		t.Fatalf("barrido: %d %v", n, err)
	}

	// Cuenta en el espacio de quien la sube.
	sum, err := w.q.SumStoredFileBytes(ctx, store.SumStoredFileBytesParams{PersonID: &ana.ID, OrgIds: []uuid.UUID{}})
	if err != nil || sum.IssueImages <= 0 {
		t.Errorf("espacio: %d %v", sum.IssueImages, err)
	}
	carla := mustUser(t, w.env, "carla")
	sum, err = w.q.SumStoredFileBytes(ctx, store.SumStoredFileBytesParams{PersonID: &carla.ID, OrgIds: []uuid.UUID{}})
	if err != nil || sum.IssueImages != 0 {
		t.Errorf("no cuenta a otra persona: %d %v", sum.IssueImages, err)
	}

	// Tope por persona y hora.
	w.sql(t, `INSERT INTO issue_images (project_id, uploader_id, mime, data) SELECT $1, $2, 'image/png', ''::bytea FROM generate_series(1, $3::int)`,
		w.project.ID, ana.ID, conv.MaxImagesPerHour)
	expect(t, w.sube(t, photo(t)), http.StatusTooManyRequests)

	// El proyecto se lleva las suyas.
	w.sql(t, `DELETE FROM projects WHERE id = $1`, w.project.ID)
	if w.count(t, `SELECT count(*) FROM issue_images`) != 0 {
		t.Error("quedaron imágenes de un proyecto borrado")
	}
}

// Un issue transferido se lleva sus imágenes: en el origen dejan de existir y en el destino mandan sus permisos.
func TestIssueImagenesTransferido(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	org := mustOrg(t, w.env)
	otro, err := w.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	w.as(w.ana)
	id, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Viaja"}, "body": {md}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/transferir", url.Values{"proyecto": {"otro"}}), http.StatusSeeOther)
	w.ve(t, issuesDeJig+"/-/imagen/"+id, w.ana, http.StatusNotFound)
	dst := "/equipo/otro/issues/-/imagen/" + id
	w.ve(t, dst, nil, http.StatusOK)
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, otro.ID)
	w.ve(t, dst, nil, http.StatusNotFound)
}

// La que quita quien modera no vuelve al restaurar un respaldo anterior.
func TestIssueImagenesQuitadasNoVuelven(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	ctx := context.Background()
	w.as(w.ana)
	id, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {md}}), http.StatusSeeOther)
	cid := w.text(t, `SELECT comment_id::text FROM issue_images`)
	w.sql(t, `CREATE TABLE respaldo AS SELECT * FROM issue_images`)
	expect(t, w.cpost(t, "/equipo/jig/comentarios/"+cid+"/quitar-imagenes", url.Values{}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM purged_log WHERE line LIKE '% imagen %' AND position($1 IN line) > 0`, id) != 1 {
		t.Fatal("no quedó en la lista de lo eliminado")
	}

	// La base vuelve a como estaba antes de quitarla; la lista, que va fuera, no.
	w.sql(t, `INSERT INTO issue_images SELECT * FROM respaldo`)
	w.sql(t, `DELETE FROM purged_log`)
	w.srv.Conversation().PurgeEnabled = true // la lista solo se aplica con la eliminación encendida
	if err := w.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	if w.count(t, `SELECT count(*) FROM issue_images`) != 0 {
		t.Fatal("la imagen quitada volvió")
	}
}

// Por la API pide lo mismo que en la web, y apagadas no hay rutas.
func TestIssueImagenesPorAPI(t *testing.T) {
	const ruta = "/api/v1/projects/equipo/jig/issue-images"
	pide := func(w *wikiEnv, method, path, token, content string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(content))
		if content != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res
	}
	foto := `{"content_base64":"` + base64.StdEncoding.EncodeToString(photo(t)) + `"}`

	off := newWikiEnv(t)
	if res := pide(off, http.MethodPost, ruta, off.as(off.carla).newToken(t, "apagadas", "project.comment"), foto); res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
		t.Errorf("apagadas no hay ruta: %d", res.Code)
	}

	w := newWikiEnv(t, conImagenes)
	expect(t, pide(w, http.MethodPost, ruta, "", foto), http.StatusUnauthorized)
	expect(t, pide(w, http.MethodPost, ruta, w.as(w.carla).newToken(t, "leer", "project.read"), foto), http.StatusForbidden)
	// Comentar no incluye leer: sin project.read el token no ve el proyecto.
	expect(t, pide(w, http.MethodPost, ruta, w.as(w.carla).newToken(t, "sin-leer", "project.comment"), foto), http.StatusNotFound)
	token := w.as(w.carla).newToken(t, "comentar", "project.comment", "project.read")
	res := pide(w, http.MethodPost, ruta, token, foto)
	var out struct{ ID, Markdown string }
	if res.Code != http.StatusCreated || json.Unmarshal(res.Body.Bytes(), &out) != nil || out.Markdown != "![imagen](-/imagen/"+out.ID+")" {
		t.Fatalf("subir: %d %s", res.Code, res.Body.String())
	}
	img := ruta + "/" + out.ID
	expect(t, pide(w, http.MethodGet, img, token, ""), http.StatusOK)
	expect(t, pide(w, http.MethodGet, img, "", ""), http.StatusNotFound)
	expect(t, w.as(w.carla).cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {out.Markdown}}), http.StatusSeeOther)
	if got := pide(w, http.MethodGet, img, "", ""); got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("publicada: %d %v", got.Code, got.Header())
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	expect(t, pide(w, http.MethodGet, img, "", ""), http.StatusNotFound)
}

// Las que se van con la baja de una cuenta, también de issues ajenos y de sus proyectos, quedan en la lista de lo eliminado y
// no vuelven al restaurar un respaldo anterior. Las de otra persona ni se borran ni se anotan.
func TestIssueImagenesDeUnaCuentaBorradaNoVuelven(t *testing.T) {
	t.Cleanup(web.OpenAccountClosingForTest())
	w := newWikiEnv(t, conImagenes)
	ctx := context.Background()

	w.as(w.ana)
	deAna, mdAna := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Ajeno"}, "body": {mdAna}}), http.StatusSeeOther)
	// De carla: una publicada en un issue ajeno y otra sin publicar.
	w.as(w.carla)
	publicada, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {md}}), http.StatusSeeOther)
	suelta, _ := w.subida(t)

	w.sql(t, `CREATE TABLE respaldo AS SELECT * FROM issue_images`)
	expect(t, w.cpost(t, "/ajustes/borrar", url.Values{"nombre": {"carla"}}), http.StatusOK, "Cuenta borrada")

	listed := func(id string) int {
		t.Helper()
		return w.count(t, `SELECT count(*) FROM purged_log WHERE line LIKE '% imagen %' AND position($1 IN line) > 0`, id)
	}
	if listed(publicada) != 1 || listed(suelta) != 1 || listed(deAna) != 0 {
		t.Fatalf("lista de lo eliminado: publicada %d, suelta %d, ajena %d", listed(publicada), listed(suelta), listed(deAna))
	}

	if w.count(t, `SELECT count(*) FROM purged_log WHERE line LIKE '% cuenta %' AND position((SELECT id::text FROM users WHERE deleted_at IS NOT NULL LIMIT 1) IN line) > 0`) != 1 {
		t.Error("la baja no anotó la cuenta en la lista")
	}

	// La base vuelve a como estaba antes de la baja; la lista, que va fuera, no.
	w.sql(t, `DELETE FROM issue_images`)
	w.sql(t, `INSERT INTO issue_images SELECT * FROM respaldo`)
	w.sql(t, `DELETE FROM purged_log`)
	w.srv.Conversation().PurgeEnabled = true
	if err := w.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM issue_images WHERE id::text IN ($1, $2)`, publicada, suelta); n != 0 {
		t.Errorf("volvieron %d imágenes de la cuenta borrada", n)
	}
	if w.count(t, `SELECT count(*) FROM issue_images WHERE id::text = $1`, deAna) != 1 {
		t.Error("se quitó la de otra persona")
	}
}

// El borrado de un proyecto de la cuenta se lleva sus imágenes antes que la cuenta: también se anotan, y siguen anotadas si
// la baja falla después. Las que otra persona subió a ese proyecto no.
func TestIssueImagenesDeProyectosBorradosConLaCuenta(t *testing.T) {
	var dir string
	w := newWikiEnv(t, conImagenes, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	svc := accounts.New(w.pl, authz.New(w.q.(*store.Queries)))
	svc.OpenOrgCreation = true
	svc.Purged = purgados.In(dir)
	eva, err := w.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CreatePersonalSpace(ctx, eva, ""); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'suyo', 'suyo', 'eva-suyo', 'private' FROM organizations WHERE slug = 'eva'`)
	ana := mustUser(t, w.env, "ana")
	insert := func(uploader uuid.UUID) string {
		t.Helper()
		return w.text(t, `INSERT INTO issue_images (project_id, uploader_id, mime, data)
			SELECT id, $1, 'image/png', ''::bytea FROM projects WHERE slug = 'suyo' RETURNING id::text`, uploader)
	}
	suya, ajena := insert(eva.ID), insert(ana.ID)

	instance := mustOrg(t, w.env)
	plan, err := svc.PlanClosing(ctx, accounts.Caller{Actor: authz.ActorOf(eva)}, instance.ID)
	if err != nil || len(plan.Projects) != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	in := accounts.ClosingInput{Typed: "eva", Delete: map[uuid.UUID]bool{plan.Projects[0].Project.ID: true}, InstanceOrg: instance.ID,
		DeleteProject: func(ctx context.Context, p store.Project) error {
			if _, err := w.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, p.ID); err != nil {
				return err
			}
			// La desactivan mientras se borraba: la cuenta sigue.
			_, err := w.pl.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, eva.ID)
			return err
		}}
	if _, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(eva)}, in); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("la cuenta tenía que seguir: %v", err)
	}
	for id, want := range map[string]int{suya: 1, ajena: 0} {
		if n := w.count(t, `SELECT count(*) FROM purged_log WHERE line LIKE '% imagen %' AND position($1 IN line) > 0`, id); n != want {
			t.Errorf("%s en la lista: %d, se esperaba %d", id, n, want)
		}
	}
}
