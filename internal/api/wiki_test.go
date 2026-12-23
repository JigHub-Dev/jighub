package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/wiki"
)

const (
	wikiPub  = "/api/v1/projects/acme/abierto/wiki"
	wikiPriv = "/api/v1/projects/acme/cerrado/wiki"
)

func (f *fixture) withWiki() {
	svc := wiki.New(f.q, conv.New(f.pool, f.q), authz.New(f.q), community.New(f.pool, f.q))
	f.a.SetWiki(api.WikiTools{Wiki: svc})
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) writerToken(t *testing.T, u store.User) string {
	t.Helper()
	return f.token(t, u, u, authz.ProjectRead, authz.ProjectLand)
}

func TestWikiAPI(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)

	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Guía de inicio","body":"Hola **mundo**","note":"primera"}`)
	if code != 201 || obj["slug"] == "" || obj["rev"].(float64) < 1 || obj["body"] != "Hola **mundo**" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	slug, first := obj["slug"].(string), int(obj["rev"].(float64))
	page := wikiPub + "/pages/" + slug
	id := obj["id"].(string)
	// of es el principio de un cuerpo de escritura sobre esa página; q, lo mismo al borrar.
	of, q := `{"page_id":"`+id+`",`, "?page_id="+id+"&base_rev="
	if code, obj, _ := f.send("PATCH", page, ana, `{"base_rev":`+strconv.Itoa(first)+`,"body":"sin id"}`); code != 422 || errCode(obj) != "page_id_required" {
		t.Fatalf("sin page_id: %d %v", code, obj)
	}

	if code, obj, arr, _ := f.get(wikiPub+"/pages", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("índice sin token en proyecto público: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page, ""); code != 200 || obj["body"] != "Hola **mundo**" {
		t.Fatalf("leer: %d %v", code, obj)
	}
	if code, obj, arr, _ := f.get(wikiPub+"/search?q=mundo", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("buscar: %d %v", code, obj)
	}
	// Sin tildes, en cualquier orden y entre el título y el texto; una frase que no está así, no.
	if code, obj, arr, _ := f.get(wikiPub+"/search?q=MUNDO+guia", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("buscar dos palabras: %d %v", code, obj)
	}
	if code, obj, arr, _ := f.get(wikiPub+"/search?q=%22mundo+hola%22", ""); code != 200 || len(arr) != 0 {
		t.Fatalf("buscar una frase que no está: %d %v", code, obj)
	}

	// La versión base es obligatoria, y una vieja no pisa nada.
	if code, obj, _ := f.send("PATCH", page, ana, `{"body":"sin base"}`); code != 422 || errCode(obj) != "base_required" {
		t.Fatalf("sin base_rev: %d %v", code, obj)
	}
	code, obj, _ = f.send("PATCH", page, ana, of+`"base_rev":`+strconv.Itoa(first)+`,"body":"segunda"}`)
	if code != 200 || obj["body"] != "segunda" || obj["title"] != "Guía de inicio" {
		t.Fatalf("editar: %d %v", code, obj)
	}
	second := int(obj["rev"].(float64))
	if code, obj, _ := f.send("PATCH", page, ana, of+`"base_rev":`+strconv.Itoa(first)+`,"body":"pisada"}`); code != 409 || errCode(obj) != "version_changed" {
		t.Fatalf("base vieja: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", page+q+strconv.Itoa(first), ana, ""); code != 409 || errCode(obj) != "version_changed" {
		t.Fatalf("borrar con base vieja: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page, ""); code != 200 || obj["body"] != "segunda" {
		t.Fatalf("no debió cambiar: %d %v", code, obj)
	}

	if code, obj, arr, _ := f.get(page+"/history", ""); code != 200 || len(arr) != 2 {
		t.Fatalf("historia: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page+"/versions/"+strconv.Itoa(first), ""); code != 200 || obj["body"] != "Hola **mundo**" {
		t.Fatalf("versión: %d %v", code, obj)
	}
	code, obj, _, _ = f.get(page+"/compare?from="+strconv.Itoa(first)+"&to="+strconv.Itoa(second), "")
	if code != 200 || !strings.Contains(obj["diff"].(string), "segunda") {
		t.Fatalf("comparar: %d %v", code, obj)
	}
	// Sin decir cuáles: la vigente frente a la anterior. La primera no tiene anterior.
	code, obj, _, _ = f.get(page+"/compare", "")
	if code != 200 || int(obj["from"].(float64)) != first || int(obj["to"].(float64)) != second {
		t.Fatalf("comparar sin versiones: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page+"/compare?to="+strconv.Itoa(first), ""); code != 422 {
		t.Fatalf("la anterior a la primera: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page+"/compare?from=x", ""); code != 422 {
		t.Fatalf("from que no es número: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(page+"/backlinks", ""); code != 200 || len(obj["links"].([]any)) != 0 || obj["slug"] != slug {
		t.Fatalf("qué enlaza aquí: %d %v", code, obj)
	}
	code, obj, changes, _ := f.get(wikiPub+"/changes", "")
	if code != 200 || len(changes) != 2 {
		t.Fatalf("cambios recientes: %d %v", code, obj)
	}
	code, obj, _, _ = f.get(wikiPub+"/broken-links", "")
	if code != 200 || len(obj["links"].([]any)) != 0 || obj["checked"].(float64) != 1 {
		t.Fatalf("enlaces rotos: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", page+"/restore", ana, of+`"rev":`+strconv.Itoa(first)+`,"base_rev":`+strconv.Itoa(second)+`}`)
	if code != 200 || obj["body"] != "Hola **mundo**" {
		t.Fatalf("volver: %d %v", code, obj)
	}
	third := int(obj["rev"].(float64))

	// Renombrar: la dirección vieja sigue leyendo, pero no se escribe a ciegas en ella.
	code, obj, _ = f.send("PATCH", page, ana, of+`"base_rev":`+strconv.Itoa(third)+`,"title":"Manual"}`)
	if code != 200 || obj["slug"] == slug {
		t.Fatalf("renombrar: %d %v", code, obj)
	}
	newSlug, fourth := obj["slug"].(string), int(obj["rev"].(float64))
	if code, obj, _, _ := f.get(page, ""); code != 200 || obj["slug"] != newSlug {
		t.Fatalf("la dirección vieja da la actual: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", page, ana, of+`"base_rev":`+strconv.Itoa(fourth)+`,"body":"a la vieja"}`); code != 409 || errCode(obj) != "page_moved" {
		t.Fatalf("escribir en la vieja: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", wikiPub+"/pages/"+newSlug+q+strconv.Itoa(fourth), ana, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(wikiPub+"/pages/"+newSlug, ""); code != 404 {
		t.Fatalf("la borrada no se lee: %d", code)
	}
}

// Renombrada una página, otra puede ocupar su dirección con el mismo `rev`: el `page_id` impide escribir en ella.
func TestWikiAPIAnadeAlFinal(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)
	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Bitácora","body":"primera línea\n"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	page, of := wikiPub+"/pages/"+obj["slug"].(string), `{"page_id":"`+obj["id"].(string)+`","base_rev":`+strconv.Itoa(int(obj["rev"].(float64)))
	if code, obj, _ := f.send("PATCH", page, ana, of+`,"body":"x","append":"y"}`); code != 422 {
		t.Fatalf("body y append a la vez: %d %v", code, obj)
	}
	code, obj, _ = f.send("PATCH", page, ana, of+`,"append":"segunda línea"}`)
	if code != 200 || obj["body"] != "primera línea\n\nsegunda línea" {
		t.Fatalf("añadir: %d %v", code, obj)
	}
}

func TestWikiAPIDireccionDeOtraPagina(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)
	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Uno","body":"de la primera"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id, rev := obj["id"].(string), strconv.Itoa(int(obj["rev"].(float64)))
	page := wikiPub + "/pages/uno"
	of := `{"page_id":"` + id + `","base_rev":` + rev
	if code, obj, _ := f.send("PATCH", page, ana, of+`,"title":"Dos"}`); code != 200 || obj["id"] != id {
		t.Fatalf("renombrar: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", wikiPub+"/pages", ana, `{"title":"Uno","body":"de la segunda"}`)
	if code != 201 || strconv.Itoa(int(obj["rev"].(float64))) != rev {
		t.Fatalf("la segunda, con la misma versión: %d %v", code, obj)
	}
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", page, of + `,"body":"pisada"}`},
		{"POST", page + "/restore", of + `,"rev":` + rev + `}`},
		{"DELETE", page + "?page_id=" + id + "&base_rev=" + rev, ""},
	} {
		if code, obj, _ := f.send(c.method, c.path, ana, c.body); code != 409 || errCode(obj) != "page_moved" {
			t.Errorf("%s: %d %v", c.method, code, obj)
		}
	}
	if code, obj, _, _ := f.get(page, ""); code != 200 || obj["body"] != "de la segunda" {
		t.Errorf("se tocó la otra: %d %v", code, obj)
	}
	// Borrada la suya, lo que queda en la dirección es otra página.
	code, obj, _, _ = f.get(wikiPub+"/pages/dos", ana)
	if code != 200 {
		t.Fatalf("leer la renombrada: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", wikiPub+"/pages/dos?page_id="+id+"&base_rev="+strconv.Itoa(int(obj["rev"].(float64))), ana, ""); code != 204 {
		t.Fatalf("borrar la suya: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", page, ana, of+`,"body":"pisada"}`); code != 409 || errCode(obj) != "page_changed" {
		t.Errorf("sin la suya: %d %v", code, obj)
	}
}

func TestWikiAPIPermisos(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ctx := context.Background()
	eva, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "EVA"})
	if err != nil {
		t.Fatal(err)
	}
	ana, beto, outsider := f.writerToken(t, f.ana), f.writerToken(t, f.beto), f.writerToken(t, eva)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)

	code, obj, _ := f.send("POST", wikiPriv+"/pages", ana, `{"title":"Secreto","body":"clave interna"}`)
	if code != 201 {
		t.Fatalf("crear en el privado: %d %v", code, obj)
	}
	slug, rev := obj["slug"].(string), int(obj["rev"].(float64))
	priv := wikiPriv + "/pages/" + slug

	// Sin acceso, el privado es como si no existiera: ni leer, ni buscar, ni escribir.
	for _, tok := range []string{"", beto, outsider} {
		for _, path := range []string{wikiPriv + "/pages", priv, priv + "/history", priv + "/versions/" + strconv.Itoa(rev),
			wikiPriv + "/broken-links", wikiPriv + "/changes", priv + "/backlinks", priv + "/compare?from=" + strconv.Itoa(rev) + "&to=" + strconv.Itoa(rev), wikiPriv + "/search?q=clave", wikiPriv + "/images"} {
			if code, obj, _, _ := f.get(path, tok); code != 404 {
				t.Errorf("GET %s sin acceso: %d %v", path, code, obj)
			}
		}
	}
	for _, tok := range []string{beto, outsider} {
		if code, _, _ := f.send("POST", wikiPriv+"/pages", tok, `{"title":"x","body":"y"}`); code != 404 {
			t.Errorf("crear sin acceso: %d", code)
		}
		if code, _, _ := f.send("PATCH", priv, tok, `{"base_rev":`+strconv.Itoa(rev)+`,"body":"y"}`); code != 404 {
			t.Errorf("editar sin acceso: %d", code)
		}
		if code, _, _ := f.send("DELETE", priv+"?base_rev="+strconv.Itoa(rev), tok, ""); code != 404 {
			t.Errorf("borrar sin acceso: %d", code)
		}
	}
	// Una página de otro proyecto no se alcanza por la ruta del público.
	if code, _, _, _ := f.get(wikiPub+"/pages/"+slug, ana); code != 404 {
		t.Errorf("la página del privado por la ruta del público: %d", code)
	}

	// En el público: quien no es del equipo lee y no escribe; sin token, 401; un token sin project.land, 403.
	if code, _, _ := f.send("POST", wikiPub+"/pages", "", `{"title":"x","body":"y"}`); code != 401 {
		t.Errorf("sin token: %d", code)
	}
	if code, _, _ := f.send("POST", wikiPub+"/pages", outsider, `{"title":"x","body":"y"}`); code != 403 {
		t.Errorf("sin rol: %d", code)
	}
	if code, _, _ := f.send("POST", wikiPub+"/pages", reader, `{"title":"x","body":"y"}`); code != 403 {
		t.Errorf("token de solo lectura: %d", code)
	}

	// Bloqueado y archivado, como en la web.
	f.exec(t, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, f.pub.ID, f.beto.ID)
	if code, obj, _ := f.send("POST", wikiPub+"/pages", beto, `{"title":"x","body":"y"}`); code != 403 || errCode(obj) != "blocked_in_project" {
		t.Errorf("bloqueado: %d %v", code, obj)
	}
	f.exec(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, f.priv.ID)
	if code, obj, _ := f.send("PATCH", priv, ana, `{"base_rev":`+strconv.Itoa(rev)+`,"body":"y"}`); code != 403 || errCode(obj) != "project_archived" {
		t.Errorf("archivado: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(priv, ana); code != 200 {
		t.Errorf("archivado se sigue leyendo: %d", code)
	}
}

// Una página oculta no se toca: a quien no modera y usa su título se le guarda la suya con un final en la dirección.
func TestWikiAPIPaginaOcultaConservaSuDireccion(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana, beto := f.writerToken(t, f.ana), f.writerToken(t, f.beto)
	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Secreto","body":"Lo que se ocultó."}`)
	if code != 201 || obj["slug"] != "secreto" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	var comment uuid.UUID
	if err := f.pool.QueryRow(context.Background(), `SELECT comment_id FROM wiki_pages WHERE slug = 'secreto'`).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE id = $1`, comment)

	suffixed := regexp.MustCompile(`^secreto-[0-9a-f]{8}$`)
	code, obj, _ = f.send("POST", wikiPub+"/pages", beto, `{"title":"Secreto","body":"Nueva."}`)
	if code != 201 || obj["body"] != "Nueva." || !suffixed.MatchString(obj["slug"].(string)) {
		t.Fatalf("crear con el título de la oculta: %d %v", code, obj)
	}
	created := obj["slug"].(string)
	code, obj, _ = f.send("POST", wikiPub+"/pages", beto, `{"title":"Borrador","body":"Otra."}`)
	if code != 201 {
		t.Fatalf("crear el borrador: %d %v", code, obj)
	}
	code, obj, _ = f.send("PATCH", wikiPub+"/pages/borrador", beto, `{"page_id":"`+obj["id"].(string)+`","base_rev":`+strconv.Itoa(int(obj["rev"].(float64)))+`,"title":"Secreto"}`)
	if code != 200 || obj["slug"] == created || !suffixed.MatchString(obj["slug"].(string)) {
		t.Fatalf("renombrar al título de la oculta: %d %v", code, obj)
	}

	if _, err := conv.New(f.pool, f.q).ShowComment(context.Background(), comment, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if code, obj, _, _ := f.get(wikiPub+"/pages/secreto", beto); code != 200 || obj["body"] != "Lo que se ocultó." {
		t.Fatalf("restaurada: %d %v", code, obj)
	}
}

// revokeOnRead revoca el token cuando el servidor empieza a leer el cuerpo: lo que se comprobó antes ya no vale.
type revokeOnRead struct {
	r      io.Reader
	revoke func()
}

func (x *revokeOnRead) Read(p []byte) (int, error) {
	if x.revoke != nil {
		x.revoke()
		x.revoke = nil
	}
	return x.r.Read(p)
}

func TestWikiAPITokenRevocadoMientrasLlegaElCuerpo(t *testing.T) {
	f := setup(t)
	f.withWiki()
	raw, row, err := f.tok.Create(context.Background(), f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "t", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	body := &revokeOnRead{r: strings.NewReader(`{"title":"Tarde","body":"y"}`), revoke: func() {
		if err := f.tok.Revoke(context.Background(), f.caller(f.ana), row.ID); err != nil {
			t.Error(err)
		}
	}}
	req := httptest.NewRequest("POST", wikiPub+"/pages", body)
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+raw)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("token revocado: %d %s", w.Code, w.Body)
	}
	if _, _, arr, _ := f.get(wikiPub+"/pages", ""); len(arr) != 0 {
		t.Fatalf("no debió crearse: %v", arr)
	}
}

func TestWikiAPIImagenes(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana, beto := f.writerToken(t, f.ana), f.writerToken(t, f.beto)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(map[string]string{"name": "plano.png", "content_base64": base64.StdEncoding.EncodeToString(buf.Bytes())})

	code, obj, _ := f.send("POST", wikiPub+"/images", beto, string(in))
	if code != 201 || obj["name"] != "plano" || !strings.HasPrefix(obj["markdown"].(string), "![plano](-/imagen/") {
		t.Fatalf("subir: %d %v", code, obj)
	}
	img := wikiPub + "/images/" + obj["id"].(string)
	if code, obj, arr, _ := f.get(wikiPub+"/images", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("listar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", wikiPub+"/images", beto, `{"content_base64":"aG9sYQ=="}`); code != 422 {
		t.Fatalf("lo que no es una imagen: %d %v", code, obj)
	}

	// Quien la subió y ya no puede editar no la borra.
	f.exec(t, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, f.pub.ID, f.beto.ID)
	if code, obj, _ := f.send("DELETE", img, beto, ""); code != 403 {
		t.Fatalf("bloqueado borra su imagen: %d %v", code, obj)
	}
	f.exec(t, `DELETE FROM project_blocks`)
	if code, _, _ := f.send("DELETE", wikiPriv+"/images/"+obj["id"].(string), ana, ""); code != 404 {
		t.Fatalf("la imagen por la ruta de otro proyecto: %d", code)
	}
	// Borrarla no tiene vuelta: un agente no puede, ni la de otro ni la que subió él, aunque mantenga el proyecto.
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	code, obj, _ = f.send("POST", wikiPub+"/images", bot, string(in))
	if code != 201 {
		t.Fatalf("el agente sube: %d %v", code, obj)
	}
	delAgent := wikiPub + "/images/" + obj["id"].(string)
	for _, path := range []string{img, delAgent} {
		if code, obj, _ := f.send("DELETE", path, bot, ""); code != 403 || errCode(obj) != "people_only" {
			t.Fatalf("un agente borra una imagen: %d %v", code, obj)
		}
	}
	if code, obj, arr, _ := f.get(wikiPub+"/images", ""); code != 200 || len(arr) != 2 {
		t.Fatalf("siguen las dos: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", img, beto, ""); code != 204 {
		t.Fatalf("borrar la propia: %d %v", code, obj)
	}
	// Borrar lo ajeno es moderar: el token tiene que llevar project.settings.
	mantiene := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	if code, obj, _ := f.send("DELETE", delAgent, mantiene, ""); code != 204 {
		t.Fatalf("quien mantiene borra la del agente: %d %v", code, obj)
	}
}
