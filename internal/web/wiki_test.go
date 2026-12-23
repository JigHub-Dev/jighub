package web_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
)

const wikiBase = "/equipo/jig/wiki"

// wikiEnv es el proyecto «jig» con ana (dueña, con sesión), carla (contribuidora) y leo (una cuenta sin rol: solo lee).
type wikiEnv struct {
	*env
	ana, carla, leo *http.Cookie
	project         store.Project
}

func newWikiEnv(t *testing.T, opts ...func(*config.Config)) *wikiEnv {
	t.Helper()
	e := newEnv(t, opts...)
	e.login(t)
	ctx := context.Background()
	w := &wikiEnv{env: e, ana: e.cookie}
	org := mustOrg(t, e)
	expect(t, e.get(t, wikiBase), 200, "Wiki", "Nueva página")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	w.project = p
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p.ID)
	for _, h := range []string{"carla", "leo"} {
		if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h}); err != nil {
			t.Fatal(err)
		}
	}
	carla := mustUser(t, e, "carla")
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &carla.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	w.carla, w.leo = e.loginAs(t, "carla"), e.loginAs(t, "leo")
	return w
}

func (w *wikiEnv) as(c *http.Cookie) *wikiEnv { w.cookie = c; return w }

func (w *wikiEnv) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.pl.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *wikiEnv) text(t *testing.T, query string, args ...any) string {
	t.Helper()
	var s string
	if err := w.pl.QueryRow(context.Background(), query, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// create crea una página como quien tenga la sesión y exige que se guarde.
func (w *wikiEnv) create(t *testing.T, title, body, note string) {
	t.Helper()
	res := w.cpost(t, wikiBase, url.Values{"titulo": {title}, "texto": {body}, "motivo": {note}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("crear %q: %d %s", title, res.Code, res.Body.String())
	}
}

func (w *wikiEnv) rev(t *testing.T, slug string) string {
	t.Helper()
	return w.text(t, `SELECT rev::text FROM wiki_pages WHERE slug = $1 AND deleted_at IS NULL`, slug)
}

func (w *wikiEnv) body(t *testing.T, slug string) string {
	t.Helper()
	return w.text(t, `SELECT c.body FROM wiki_pages p JOIN conv_comments c ON c.id = p.comment_id WHERE p.slug = $1 AND p.deleted_at IS NULL`, slug)
}

// seen es lo que manda un formulario abierto ahora sobre la página de slug (cuál es, su título y su versión), más extra.
func (w *wikiEnv) seen(t *testing.T, slug string, extra url.Values) url.Values {
	t.Helper()
	const q = ` FROM wiki_pages WHERE slug = $1 AND deleted_at IS NULL`
	v := url.Values{"pagina": {w.text(t, `SELECT id::text`+q, slug)}, "titulo_base": {w.text(t, `SELECT title`+q, slug)}, "base": {w.rev(t, slug)}}
	for k, x := range extra {
		v[k] = x
	}
	return v
}

// Un formulario abierto antes de que su página cambiara de nombre no escribe en la que ocupa después el título viejo, aunque
// las dos vayan por la misma versión.
func TestWikiFormularioDeOtraPagina(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Uno", "de la primera", "")
	const old, renamed = wikiBase + "/uno", wikiBase + "/dos"
	edit := w.seen(t, "uno", url.Values{"titulo": {"Uno"}, "texto": {"escrito antes"}})
	remove := w.seen(t, "uno", url.Values{"confirmo": {"si"}})
	restore := w.seen(t, "uno", url.Values{"rev": {w.rev(t, "uno")}})
	expect(t, w.cpost(t, old, w.seen(t, "uno", url.Values{"titulo": {"Dos"}, "texto": {"de la primera"}})), http.StatusSeeOther)
	w.create(t, "Uno", "de la segunda", "")
	if got := w.rev(t, "uno"); got != edit.Get("base") {
		t.Fatalf("la prueba pide la misma versión: %s y %s", got, edit.Get("base"))
	}

	expect(t, w.cpost(t, old, edit), http.StatusConflict, "cambió el nombre", "escrito antes",
		`name="pagina" value="`+edit.Get("pagina")+`"`, `action="`+renamed+`"`)
	expect(t, w.cpost(t, old+"/borrar", remove), http.StatusConflict)
	expect(t, w.cpost(t, old+"/volver", restore), http.StatusConflict)
	if a, b := w.body(t, "uno"), w.body(t, "dos"); a != "de la segunda" || b != "de la primera" {
		t.Errorf("se escribió: %q y %q", a, b)
	}

	// Borrada la suya, el formulario queda para crearla de nuevo y la otra sigue igual.
	expect(t, w.cpost(t, renamed+"/borrar", w.seen(t, "dos", url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	b := expect(t, w.cpost(t, old, edit), http.StatusConflict, "se borró u ocultó", "escrito antes")
	if strings.Contains(b, `name="pagina"`) || w.body(t, "uno") != "de la segunda" {
		t.Error("el formulario de la borrada apunta a otra página")
	}
}

// Tras un choque con un cambio de nombre, guardar encima sin haber tocado el título deja el nombre nuevo.
func TestWikiGuardarEncimaNoDeshaceElNombre(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Uno", "texto", "")
	const old, renamed = wikiBase + "/uno", wikiBase + "/dos"
	first := w.rev(t, "uno")
	mine := w.seen(t, "uno", url.Values{"titulo": {"Uno"}, "texto": {"de ana"}})
	expect(t, w.as(w.carla).cpost(t, old, w.seen(t, "uno", url.Values{"titulo": {"Dos"}, "texto": {"texto"}})), http.StatusSeeOther)

	b := expect(t, w.as(w.ana).cpost(t, old, mine), http.StatusConflict, "cambió el nombre", `name="titulo_base" value="Dos"`)
	if strings.Contains(b, `value="Uno"`) {
		t.Error("el formulario conserva el título viejo")
	}
	// Quien sí cambió el título lo conserva.
	mine.Set("titulo", "Tres")
	expect(t, w.cpost(t, old, mine), http.StatusConflict, `value="Tres"`, `name="titulo_base" value="Dos"`)

	expect(t, w.cpost(t, renamed, w.seen(t, "dos", url.Values{"titulo": {"Dos"}, "texto": {"de ana"}, "base": {first}, "revisada": {w.rev(t, "dos")}})), http.StatusSeeOther)
	if got := w.body(t, "dos"); got != "de ana" {
		t.Errorf("el texto: %q", got)
	}
}

// Con la eliminación automática apagada (lo de por defecto), una página borrada se elimina a mano: la de varios, borrada por
// uno de ellos, entre dos; la que borró alguien que no escribió en ella se guarda de quien la escribió.
func TestWikiEliminarPaginaBorrada(t *testing.T) {
	w := newWikiEnv(t)
	carla := mustUser(t, w.env, "carla")
	if err := w.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: w.project.OrgID, ProjectID: w.project.ID, UserID: &carla.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	const trash, purge = "/equipo/jig/ajustes/borrado", "/equipo/jig/ajustes/borrado/eliminar"
	erase := func(c *http.Cookie, slug string) (string, *httptest.ResponseRecorder) {
		id := w.text(t, `SELECT comment_id::text FROM wiki_pages WHERE slug = $1 AND deleted_at IS NOT NULL`, slug)
		res := w.as(c).cpost(t, purge, url.Values{"confirmar": {"si"}, "id": {id}})
		expect(t, res, http.StatusSeeOther)
		return id, res
	}
	remove := func(c *http.Cookie, slug string) {
		expect(t, w.as(c).cpost(t, wikiBase+"/"+slug+"/borrar", w.seen(t, slug, url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	}

	w.as(w.ana).create(t, "Varios", "de ana", "")
	expect(t, w.as(w.carla).cpost(t, wikiBase+"/varios", w.seen(t, "varios", url.Values{"titulo": {"Varios"}, "texto": {"de ana y de carla"}})), http.StatusSeeOther)
	remove(w.ana, "varios")
	expect(t, w.as(w.ana).get(t, trash), 200, purge)
	// Sin rol de mantenedor no se elimina nada, ni pidiéndolo.
	expect(t, w.as(w.leo).cpost(t, purge, url.Values{"confirmar": {"si"}, "id": {w.text(t, `SELECT comment_id::text FROM wiki_pages WHERE slug = 'varios'`)}}), http.StatusForbidden)
	id, _ := erase(w.ana, "varios") // queda pedido: pide una segunda persona
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE id = $1::text::uuid AND purged_at IS NULL`, id) != 1 {
		t.Fatal("la eliminó una sola persona")
	}
	erase(w.carla, "varios")
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE id = $1::text::uuid AND purged_at IS NOT NULL AND body = ''`, id) != 1 ||
		w.count(t, `SELECT count(*) FROM wiki_pages`) != 0 {
		t.Fatal("entre dos no se eliminó")
	}

	w.as(w.carla).create(t, "Solo", "de carla", "")
	remove(w.ana, "solo")
	_, res := erase(w.carla, "solo")
	if next := expect(t, w.getAfter(t, trash, res), 200); !strings.Contains(strings.ToLower(next), "eliminar del todo por ahora") {
		t.Errorf("lo que borró otra persona no se guardó: %.600s", next)
	}
	if w.count(t, `SELECT count(*) FROM wiki_pages`) != 1 {
		t.Error("se eliminó lo que borró la moderación")
	}

	// Con un reporte abierto tampoco entre dos, aunque la borrara quien la escribió.
	w.as(w.ana).create(t, "Reportada", "de ana", "")
	expect(t, w.as(w.carla).cpost(t, wikiBase+"/reportada", w.seen(t, "reportada", url.Values{"titulo": {"Reportada"}, "texto": {"de las dos"}})), http.StatusSeeOther)
	remove(w.ana, "reportada")
	w.sql(t, `INSERT INTO reports (target_kind, target_id, project_id, reason)
		SELECT 'comment', c.id::text, c.project_id, 'abuso' FROM wiki_pages p JOIN conv_comments c ON c.id = p.comment_id WHERE p.slug = 'reportada'`)
	id, _ = erase(w.ana, "reportada")
	erase(w.carla, "reportada")
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE id = $1::text::uuid AND purged_at IS NULL`, id) != 1 {
		t.Error("se eliminó con un reporte abierto")
	}
}

func TestWikiEscribirHistoriaYRenombrar(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Cómo se despliega", "Ver [[Claves]] y <script>alert(1)</script> [x](javascript:alert(2))", "primera versión")
	const page = wikiBase + "/como-se-despliega"
	b := expect(t, w.get(t, page), 200, "Cómo se despliega", "primera versión", "wiki-falta", wikiBase+"/nueva?titulo=Claves")
	for _, bad := range []string{"<script>alert(1)", `href="javascript:`} {
		if strings.Contains(b, bad) {
			t.Errorf("la página trae %q", bad)
		}
	}
	first := w.rev(t, "como-se-despliega")

	// Guardar sobre la versión de la que se partió.
	res := w.cpost(t, page, w.seen(t, "como-se-despliega", url.Values{"titulo": {"Cómo se despliega"}, "texto": {"Segunda"}, "motivo": {"corrige"}}))
	expect(t, res, http.StatusSeeOther)
	second := w.rev(t, "como-se-despliega")

	// Con una base vieja no se pisa nada y lo escrito vuelve en el formulario.
	res = w.cpost(t, page, w.seen(t, "como-se-despliega", url.Values{"titulo": {"Cómo se despliega"}, "texto": {"Pisotón"}, "base": {first}}))
	expect(t, res, http.StatusConflict, "Otra persona guardó", "Pisotón", "revisada")
	if got := w.body(t, "como-se-despliega"); got != "Segunda" {
		t.Errorf("se pisó: %q", got)
	}

	// Renombrar: la dirección vieja redirige.
	res = w.cpost(t, page, w.seen(t, "como-se-despliega", url.Values{"titulo": {"Despliegue"}, "texto": {"Tercera"}, "base": {second}}))
	expect(t, res, http.StatusSeeOther)
	res = w.get(t, page)
	if res.Code != http.StatusFound || res.Header().Get("Location") != wikiBase+"/despliegue" {
		t.Errorf("la dirección vieja: %d %q", res.Code, res.Header().Get("Location"))
	}

	expect(t, w.get(t, wikiBase+"/despliegue/historia"), 200, "primera versión", "corrige", "Comparar con la vigente")
	expect(t, w.get(t, wikiBase+"/despliegue/version/"+first), 200, "Volver a esta versión", "Claves")
	expect(t, w.get(t, wikiBase+"/despliegue/comparar?de="+first+"&a="+second), 200, "Segunda")
	// La historia enlaza lo que cambió cada guardado y deja elegir dos; sin parámetros se compara la última con la anterior.
	expect(t, w.get(t, wikiBase+"/despliegue/historia"), 200, "Ver qué cambió", `name="de"`, `name="a"`,
		wikiBase+"/despliegue/comparar?de="+first+"&amp;a="+second)
	expect(t, w.get(t, wikiBase+"/despliegue/comparar"), 200, "Segunda")
	expect(t, w.get(t, wikiBase+"/despliegue/comparar?de=x"), 404)
	res = w.cpost(t, wikiBase+"/despliegue/volver", w.seen(t, "despliegue", url.Values{"rev": {second}}))
	expect(t, res, http.StatusSeeOther)
	if got := w.body(t, "despliegue"); got != "Segunda" {
		t.Errorf("volver: %q", got)
	}
	expect(t, w.get(t, wikiBase+"?q=segunda"), 200, "Despliegue")
	expect(t, w.get(t, wikiBase+"/-/p/1"), http.StatusFound)

	// Los caminos genéricos de la conversación no tocan una página.
	id := w.text(t, `SELECT comment_id::text FROM wiki_pages WHERE number = 1`)
	w.cpost(t, "/equipo/jig/comentarios/"+id+"/editar", url.Values{"body": {"por la puerta de atrás"}, "rev": {w.rev(t, "despliegue")}})
	w.cpost(t, "/equipo/jig/comentarios/"+id+"/borrar", url.Values{})
	if got := w.body(t, "despliegue"); got != "Segunda" {
		t.Errorf("un camino genérico cambió la página: %q", got)
	}
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE id = $1 AND deleted_at IS NULL`, id) != 1 {
		t.Error("un camino genérico borró el texto de la página")
	}

	// Eliminar el texto de una versión elimina también su motivo, su título y la dirección que tenía.
	w.sql(t, `UPDATE conv_revisions SET body = '', purged_at = now() WHERE comment_id = $1 AND rev = $2::text::integer`, id, first)
	if w.count(t, `SELECT count(*) FROM wiki_revisions WHERE rev = $1::text::integer AND note = '' AND title = '' AND slug = ''`, first) != 1 {
		t.Error("el motivo y el título de la versión eliminada siguen guardados")
	}
	expect(t, w.get(t, wikiBase+"/despliegue/version/"+first), 200, "ya no se conserva")
}

func TestWikiPermisos(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Inicio", "Hola", "")
	form := func(title string) url.Values { return url.Values{"titulo": {title}, "texto": {"texto"}} }
	pages := func() int { return w.count(t, `SELECT count(*) FROM wiki_pages WHERE deleted_at IS NULL`) }

	// Quien solo lee: ve, no escribe.
	w.as(w.leo)
	expect(t, w.get(t, wikiBase+"/inicio"), 200, "Hola")
	expect(t, w.cpost(t, wikiBase, form("De leo")), http.StatusForbidden, "rol de escritura")
	expect(t, w.get(t, wikiBase+"/inicio/editar"), http.StatusForbidden)
	expect(t, w.cpost(t, wikiBase+"/inicio/borrar", w.seen(t, "inicio", url.Values{"confirmo": {"si"}})), http.StatusForbidden)

	// Sin cuenta, tampoco.
	w.as(nil)
	expect(t, w.anon(t, wikiBase+"/inicio"), 200, "Hola")
	if res := w.cpost(t, wikiBase, form("De nadie")); res.Code == http.StatusOK || pages() != 1 {
		t.Errorf("anónimo creó una página: %d", res.Code)
	}

	w.as(w.carla).create(t, "De carla", "texto", "")
	expect(t, w.cpost(t, wikiBase+"/-/ajustes", url.Values{"solo": {"1"}}), http.StatusForbidden)

	// Solo quien mantiene.
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/-/ajustes", url.Values{"solo": {"1"}}), http.StatusSeeOther)
	expect(t, w.as(w.carla).cpost(t, wikiBase, form("Otra")), http.StatusForbidden, "solo editan")
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/-/ajustes", url.Values{}), http.StatusSeeOther)

	// Bloqueada.
	carla := mustUser(t, w.env, "carla")
	w.sql(t, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, w.project.ID, carla.ID)
	expect(t, w.as(w.carla).cpost(t, wikiBase, form("Bloqueada")), http.StatusForbidden)
	w.sql(t, `DELETE FROM project_blocks`)

	// Oculta por moderación: solo la ve quien modera, y no sale en la búsqueda ni en el índice.
	w.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE id = (SELECT comment_id FROM wiki_pages WHERE slug = 'inicio')`)
	w.as(w.leo)
	expect(t, w.get(t, wikiBase+"/inicio"), http.StatusNotFound)
	for _, path := range []string{wikiBase, wikiBase + "?q=Hola"} {
		if strings.Contains(expect(t, w.get(t, path), 200), wikiBase+"/inicio\"") {
			t.Errorf("%s enseña una página oculta", path)
		}
	}
	expect(t, w.as(w.ana).get(t, wikiBase+"/inicio"), 200, "oculta por moderación")

	// Archivado: solo lectura.
	w.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, w.project.ID)
	before := pages()
	expect(t, w.as(w.ana).cpost(t, wikiBase, form("Archivado")), http.StatusForbidden)
	if pages() != before {
		t.Error("se escribió en un proyecto archivado")
	}

	// Privado: para quien no lo lee no existe nada de la wiki.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.as(w.leo)
	for _, path := range []string{wikiBase, wikiBase + "?q=Hola", wikiBase + "/de-carla", wikiBase + "/de-carla/historia", wikiBase + "/-/imagenes", wikiBase + "/-/p/2"} {
		expect(t, w.get(t, path), http.StatusNotFound)
	}
}

func TestWikiBorrar(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Sobra", "texto", "")
	const page = wikiBase + "/sobra"
	expect(t, w.cpost(t, page+"/borrar", w.seen(t, "sobra", nil)), http.StatusSeeOther)
	expect(t, w.get(t, page), 200)
	expect(t, w.cpost(t, page+"/borrar", w.seen(t, "sobra", url.Values{"base": {"0"}, "confirmo": {"si"}})), http.StatusConflict)
	expect(t, w.cpost(t, page+"/borrar", w.seen(t, "sobra", url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	expect(t, w.get(t, page), http.StatusNotFound)
	expect(t, w.get(t, page+"/historia"), http.StatusNotFound)
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE subject_kind = 'wiki' AND deleted_at IS NOT NULL AND deleted_by_author`) != 1 {
		t.Error("el texto borrado por quien lo escribió no quedó en la papelera a su nombre")
	}
	w.create(t, "Sobra", "otra vez", "")
}

func (w *wikiEnv) upload(t *testing.T, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("imagen", "esquema](x).jpg")
	_, _ = fw.Write(data)
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, origin+wikiBase+"/-/imagenes", bytes.NewReader(b.Bytes()))
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", origin)
	r.AddCookie(w.cookie)
	res := httptest.NewRecorder()
	w.h.ServeHTTP(res, r)
	return res
}

func TestWikiImagenes(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.leo)
	expect(t, w.upload(t, photo(t)), http.StatusForbidden)
	w.as(w.carla)
	expect(t, w.upload(t, []byte("<svg onload=alert(1)>")), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM wiki_images`) != 0 {
		t.Fatal("entró algo que no es una imagen admitida")
	}
	expect(t, w.upload(t, photo(t)), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM wiki_images WHERE position('GPS-SECRETO'::bytea IN data) = 0 AND name !~ '[][()]'`) != 1 {
		t.Fatal("la imagen guardó metadatos o un nombre que rompe el Markdown")
	}
	id := w.text(t, `SELECT id::text FROM wiki_images`)
	img := wikiBase + "/-/imagen/" + id
	res := w.get(t, img)
	if res.Code != 200 || res.Header().Get("Content-Type") != "image/jpeg" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("imagen: %d %v", res.Code, res.Header())
	}
	w.create(t, "Con imagen", "![uno](-/imagen/"+id+")", "")
	expect(t, w.get(t, wikiBase+"/con-imagen"), 200, `src="`+img+`"`)

	// Leo no la borra, y Carla, que la subió, tampoco cuando ya no puede editar; quien mantiene sí.
	expect(t, w.as(w.leo).cpost(t, img+"/borrar", url.Values{}), http.StatusForbidden)
	w.sql(t, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, w.project.ID, mustUser(t, w.env, "carla").ID)
	expect(t, w.as(w.carla).cpost(t, img+"/borrar", url.Values{}), http.StatusForbidden)
	w.sql(t, `DELETE FROM project_blocks`)
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/-/ajustes", url.Values{"solo": {"1"}}), http.StatusSeeOther)
	expect(t, w.as(w.carla).cpost(t, img+"/borrar", url.Values{}), http.StatusForbidden, "solo editan")
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/-/ajustes", url.Values{}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM wiki_images`) != 1 {
		t.Fatal("quien ya no puede editar borró su imagen")
	}
	w.as(w.leo)

	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	expect(t, w.get(t, img), http.StatusNotFound)
	expect(t, w.as(w.ana).cpost(t, img+"/borrar", url.Values{}), http.StatusSeeOther)
	expect(t, w.get(t, img), http.StatusNotFound)
}

// Al borrar la cuenta, su nombre se va también de las versiones y las imágenes de la wiki.
func TestWikiBajaCambiaLaFirma(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.carla).create(t, "De carla", "texto", "")
	expect(t, w.upload(t, photo(t)), http.StatusSeeOther)
	carla := mustUser(t, w.env, "carla")
	if err := w.q.BajaFirmas(context.Background(), store.BajaFirmasParams{UserID: carla.ID, Nuevo: "cuenta borrada"}); err != nil {
		t.Fatal(err)
	}
	if got := w.text(t, `SELECT author_name FROM wiki_revisions`); got != "cuenta borrada" {
		t.Errorf("la versión sigue firmada: %q", got)
	}
	if got := w.text(t, `SELECT uploaded_by_name FROM wiki_images`); got != "cuenta borrada" {
		t.Errorf("la imagen sigue firmada: %q", got)
	}
}

// Un enlace suelto a líneas sin @N se fija al guardar la página y no se mueve al editarla.
func TestWikiFijaLosEnlacesALineas(t *testing.T) {
	w := newWikiEnv(t)
	const suelto = "<http://localhost:8080/equipo/jig/archivo/a.go#L1>"
	w.create(t, "Citas", suelto, "")
	got := w.body(t, "citas")
	if !strings.Contains(got, "/equipo/jig/archivo/@") {
		t.Fatalf("sin fijar: %q", got)
	}
	expect(t, w.cpost(t, wikiBase+"/citas", w.seen(t, "citas", url.Values{"titulo": {"Citas"}, "texto": {suelto + " y más"}})), http.StatusSeeOther)
	if again := w.body(t, "citas"); again != got+" y más" {
		t.Errorf("al editar se movió: %q", again)
	}
}
