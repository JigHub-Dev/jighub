package web_test

// Ensayo entero de la migración por API contra orígenes falsos de GitHub, GitLab, Gitea y Forgejo, con el servidor de verdad
// guardando: traer todo, volver a traer sin duplicar, cortar en cada petición y seguir, y las imágenes de un repositorio
// privado (a dónde llega el token, dónde queda la dirección firmada y quién ve la copia).

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	ensToken = "tok-SECRETO-del-origen-8813"
	ensSig   = "FIRMA-SECRETA-4471"
	ensHost  = "https://git.ejemplo.test"
	ensForge = "https://forja.ejemplo.test/git"
	ensWhen  = "2024-03-01T10:00:00Z"
	ensUp1   = "0123456789abcdef0123456789abcdef"
	ensUp2   = "1123456789abcdef0123456789abcdef"
	ensUp3   = "2123456789abcdef0123456789abcdef"
	ensUp4   = "3123456789abcdef0123456789abcdef"
	ensID1   = "11111111-2222-3333-4444-555555555551"
	ensID2   = "11111111-2222-3333-4444-555555555552"
	ensID3   = "11111111-2222-3333-4444-555555555553"
	ensID4   = "11111111-2222-3333-4444-555555555554"
	ensID5   = "11111111-2222-3333-4444-555555555555"
	ensID6   = "11111111-2222-3333-4444-555555555556"
	ensUp5   = "4123456789abcdef0123456789abcdef"
)

var ensSHA = [...]string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}

// ensMirror dice que los @1 a @3 son esas confirmaciones.
type ensMirror struct{}

func (ensMirror) ProjectInfo(_ context.Context, p string) (jigd.Info, error) {
	return jigd.Info{Project: p, Tip: 3}, nil
}

func (ensMirror) GitCommits(_ context.Context, _ string, from, to uint64) ([]jigd.GitCommit, error) {
	var out []jigd.GitCommit
	for tx := from; tx <= to && tx <= 3; tx++ {
		out = append(out, jigd.GitCommit{Tx: tx, Commit: &ensSHA[tx-1], Exported: true})
	}
	return out, nil
}

func (ensMirror) Call(context.Context, string, map[string]any, any) error { return nil }

func ensPNG(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for x := range 4 {
		for y := range 4 {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

var (
	ensRed  = ensPNG(color.RGBA{200, 0, 0, 255})
	ensBlue = ensPNG(color.RGBA{0, 0, 200, 255})
)

type ensRequest struct{ host, path, auth string }

// ensOrigin es el origen falso. Lo que se pide a otra máquina (una redirección, una imagen de GitHub) llega como
// /_hop/<máquina>/<ruta> a través de ensHop.
type ensOrigin struct {
	t    *testing.T
	kind string
	srv  *httptest.Server

	mu    sync.Mutex
	log   []ensRequest
	n     int // peticiones desde arm
	cutAt int
	cut   func(w http.ResponseWriter, r *http.Request)
}

func newEnsOrigin(t *testing.T, kind string) *ensOrigin {
	o := &ensOrigin{t: t, kind: kind}
	o.srv = httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(o.srv.Close)
	return o
}

// ensHop lleva al origen falso lo que iba a otra máquina. La imagen firmada de broken no llega: la conexión falla.
type ensHop struct{ o *ensOrigin }

func (h ensHop) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("una redirección sin https")
	}
	if strings.Contains(r.URL.Path, "rota-") {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	to, err := url.Parse(h.o.srv.URL + "/_hop/" + r.URL.Host + r.URL.EscapedPath())
	if err != nil {
		return nil, err
	}
	to.RawQuery = r.URL.RawQuery
	out := r.Clone(r.Context())
	out.URL, out.Host = to, ""
	return http.DefaultTransport.RoundTrip(out)
}

func (o *ensOrigin) arm(at int, cut func(w http.ResponseWriter, r *http.Request)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.n, o.cutAt, o.cut = 0, at, cut
}

func (o *ensOrigin) requests() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.n
}

func (o *ensOrigin) serve(w http.ResponseWriter, r *http.Request) {
	path, host := r.URL.EscapedPath(), ""
	if rest, ok := strings.CutPrefix(path, "/_hop/"); ok {
		host, path, _ = strings.Cut(rest, "/")
		path = "/" + path
	}
	auth := r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN") + r.Header.Get("Cookie")
	o.mu.Lock()
	o.log = append(o.log, ensRequest{host, path, auth})
	o.n++
	cut := o.cut
	if o.n != o.cutAt {
		cut = nil
	}
	o.mu.Unlock()
	if cut != nil {
		cut(w, r)
		return
	}
	switch {
	case host != "":
		o.outside(w, r, host, path)
	case o.kind == "github":
		o.github(w, r, path)
	case o.kind == "gitlab":
		o.gitlab(w, r, path)
	default:
		o.gitea(w, r, path)
	}
}

func ensJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func ensBytes(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

type ensMap = map[string]any

func ensList(v ...ensMap) []ensMap { return append([]ensMap{}, v...) }

// outside son las otras máquinas: los almacenes a los que se redirige y las de imágenes de GitHub.
func (o *ensOrigin) outside(w http.ResponseWriter, r *http.Request, host, path string) {
	switch {
	case host == "almacen.ejemplo.test":
		http.Redirect(w, r, "https://otra.ejemplo.test"+path, http.StatusFound)
	case host == "otra.ejemplo.test" && strings.HasPrefix(path, "/roja"):
		ensBytes(w, ensRed)
	case host == "otra.ejemplo.test" && strings.HasPrefix(path, "/azul"):
		ensBytes(w, ensBlue)
	case host == "otra.ejemplo.test" && strings.HasPrefix(path, "/informe"):
		ensBytes(w, []byte("informe del origen"))
	case host == "private-user-images.githubusercontent.com" && r.URL.Query().Get("jwt") == ensSig:
		name := "/roja"
		if strings.Contains(path, ensID2) {
			name = "/azul"
		}
		http.Redirect(w, r, "https://almacen.ejemplo.test"+name, http.StatusFound)
	case host == "github.com" && strings.Contains(path, "/files/"):
		ensBytes(w, []byte("registro del origen"))
	default: // lo de un repositorio privado no se abre sin firma
		http.NotFound(w, r)
	}
}

// ---- GitHub ----

func ghAsset(id string) string { return "https://github.com/user-attachments/assets/" + id }

func ghSigned(id, name string) string {
	return "https://private-user-images.githubusercontent.com/5/" + name + "1-" + id + ".png?jwt=" + ensSig
}

func (o *ensOrigin) github(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/search/issues" {
		ensJSON(w, ensMap{"total_count": 3})
		return
	}
	if path == "/graphql" {
		ensJSON(w, ensMap{"data": ensMap{"repository": ensMap{}}})
		return
	}
	rest, ok := strings.CutPrefix(path, "/repos/acme/app")
	if !ok || r.Header.Get("Authorization") != "Bearer "+ensToken {
		http.NotFound(w, r)
		return
	}
	full := strings.Contains(r.Header.Get("Accept"), "full+json")
	me := ensMap{"login": "ana-gh"}
	bug := ensMap{"name": "bug", "color": "d73a4a", "description": "Falla"}
	docs := ensMap{"name": "docs", "color": "0075ca", "description": "Documentación"}
	m1 := ensMap{"title": "v1.0", "description": "Primera", "state": "open", "due_on": "2030-01-01T00:00:00Z"}
	m0 := ensMap{"title": "v0.9", "description": "", "state": "closed"}
	issue := func(n int, title, body, state string, comments int, extra ensMap) ensMap {
		i := ensMap{"number": n, "title": title, "body": body, "state": state, "comments": comments, "user": me,
			"html_url": "https://github.com/acme/app/issues/" + strconv.Itoa(n), "created_at": ensWhen, "updated_at": ensWhen}
		for k, v := range extra {
			i[k] = v
		}
		return i
	}
	body1 := "Relacionado con #3.\n\n![captura](" + ghAsset(ensID1) + ")\n\n[registro](https://github.com/user-attachments/files/7/registro.log)"
	one := issue(1, "Uno", body1, "open", 2, ensMap{"labels": ensList(bug), "milestone": m1,
		"sub_issues_summary": ensMap{"total": 1}, "issue_dependencies_summary": ensMap{"total_blocked_by": 1}})
	two := issue(2, "Dos", "ver #1", "open", 1, ensMap{"issue_dependencies_summary": ensMap{"total_blocked_by": 1}})
	three := issue(3, "Tres", "cerrado", "closed", 0, ensMap{"labels": ensList(docs), "milestone": m0, "closed_at": ensWhen, "state_reason": "completed"})
	comment := func(id int, body string) ensMap {
		return ensMap{"id": id, "body": body, "user": me, "created_at": ensWhen, "html_url": "https://github.com/acme/app/issues/1#c" + strconv.Itoa(id)}
	}
	c11 := comment(11, "![otra]("+ghAsset(ensID2)+") y ![rota]("+ghAsset(ensID3)+")")
	c12 := comment(12, "sin imagen")
	ref := func(n int) ensMap {
		return ensMap{"number": n, "repository_url": "https://api.github.com/repos/acme/app"}
	}
	switch rest {
	case "":
		ensJSON(w, ensMap{"full_name": "acme/app", "private": true, "visibility": "private", "html_url": "https://github.com/acme/app", "description": "La app"})
	case "/labels":
		ensJSON(w, ensList(bug, docs))
	case "/milestones":
		ensJSON(w, ensList(m1, m0))
	case "/issues":
		pr := issue(4, "Arreglo", "unido", "closed", 1, ensMap{"pull_request": ensMap{}})
		ensJSON(w, ensList(one, two, three, pr))
	case "/issues/1":
		if full {
			one["body_html"] = `<p><img src="` + ghSigned(ensID1, "") + `"></p>`
		}
		ensJSON(w, one)
	case "/issues/1/comments":
		if full {
			c11["body_html"] = `<p><img src="` + ghSigned(ensID2, "") + `"><img src="` + ghSigned(ensID3, "rota-") + `"></p>`
		}
		ensJSON(w, ensList(c11, c12))
	case "/issues/2/comments":
		ensJSON(w, ensList(comment(21, "sigue #1")))
	case "/issues/4":
		ensJSON(w, issue(4, "Arreglo", "cambio", "closed", 1, nil))
	case "/issues/4/comments":
		c41 := comment(41, "buen arreglo ![cambio]("+ghAsset(ensID4)+")")
		if full {
			c41["body_html"] = `<p><img src="` + ghSigned(ensID4, "") + `"></p>`
		}
		ensJSON(w, ensList(c41))
	case "/issues/5":
		five := issue(5, "Descartado", "cambio", "closed", 0, nil)
		if full {
			five["body_html"] = `<p><img src="` + ghSigned(ensID5, "") + `"></p>`
		}
		ensJSON(w, five)
	case "/pulls/4/reviews", "/pulls/4/comments", "/pulls/5/reviews", "/pulls/5/comments", "/issues/5/comments":
		ensJSON(w, ensList())
	case "/issues/1/sub_issues":
		ensJSON(w, ensList(ref(3)))
	case "/issues/1/dependencies/blocked_by":
		ensJSON(w, ensList(ref(3)))
	case "/issues/2/dependencies/blocked_by":
		ensJSON(w, ensList(ref(1)))
	case "/tags":
		ensJSON(w, ensList(ensMap{"name": "v1.0.0", "commit": ensMap{"sha": ensSHA[1]}}))
	case "/releases":
		ensJSON(w, ensList(ensMap{"tag_name": "v1.0.0", "name": "Uno punto cero", "body": "Notas", "created_at": ensWhen, "published_at": ensWhen,
			"html_url": "https://github.com/acme/app/releases/tag/v1.0.0", "author": me, "assets": ensList(ensMap{"id": 900, "name": "app.bin", "size": 7, "state": "uploaded"})}))
	case "/releases/assets/900":
		ensBytes(w, []byte("binario"))
	case "/pulls":
		pr := func(n int, title string, merged bool) ensMap {
			body := "cambio"
			if n == 5 {
				body = "cambio ![descarte](" + ghAsset(ensID5) + ")"
			}
			p := ensMap{"number": n, "title": title, "body": body, "user": me, "created_at": ensWhen, "updated_at": ensWhen, "closed_at": ensWhen,
				"html_url": "https://github.com/acme/app/pull/" + strconv.Itoa(n)}
			if merged {
				p["merged_at"], p["merge_commit_sha"] = ensWhen, ensSHA[2]
			}
			return p
		}
		ensJSON(w, ensList(pr(4, "Arreglo", true), pr(5, "Descartado", false)))
	default:
		http.NotFound(w, r)
	}
}

// ---- GitLab ----

func (o *ensOrigin) gitlab(w http.ResponseWriter, r *http.Request, path string) {
	rest, ok := strings.CutPrefix(path, "/api/v4/projects/acme%2Fapp")
	if !ok || r.Header.Get("PRIVATE-TOKEN") != ensToken {
		http.NotFound(w, r)
		return
	}
	me := ensMap{"username": "ana-gl"}
	bug := ensMap{"name": "bug", "color": "#d73a4a", "description": "Falla"}
	docs := ensMap{"name": "docs", "color": "#0075ca", "description": "Documentación"}
	m1 := ensMap{"title": "v1.0", "description": "Primera", "state": "active", "due_date": "2030-01-01"}
	m0 := ensMap{"title": "v0.9", "description": "", "state": "closed"}
	issue := func(n int, title, body, state string, notes int, extra ensMap) ensMap {
		i := ensMap{"iid": n, "project_id": 77, "title": title, "description": body, "state": state, "user_notes_count": notes, "author": me,
			"web_url": ensHost + "/acme/app/-/issues/" + strconv.Itoa(n), "created_at": ensWhen, "updated_at": ensWhen}
		for k, v := range extra {
			i[k] = v
		}
		return i
	}
	note := func(id int, body string, system bool) ensMap {
		return ensMap{"id": id, "body": body, "author": me, "created_at": ensWhen, "system": system}
	}
	link := func(n int, kind string) ensMap { return ensMap{"iid": n, "project_id": 77, "link_type": kind} }
	switch rest {
	case "":
		ensJSON(w, ensMap{"id": 77, "path_with_namespace": "acme/app", "web_url": ensHost + "/acme/app", "visibility": "public",
			"issues_enabled": true, "merge_requests_enabled": true, "wiki_access_level": "enabled", "description": "La app"})
	case "/issues_statistics":
		ensJSON(w, ensMap{"statistics": ensMap{"counts": ensMap{"all": 3, "opened": 2}}})
	case "/labels":
		ensJSON(w, ensList(bug, docs))
	case "/milestones":
		ensJSON(w, ensList(m1, m0))
	case "/issues":
		body1 := "Relacionado con #3.\n\n![captura](/uploads/" + ensUp1 + "/roja.png)\n\n[informe](/uploads/" + ensUp3 + "/informe.txt)"
		ensJSON(w, ensList(
			issue(1, "Uno", body1, "opened", 2, ensMap{"labels": ensList(bug), "milestone": m1}),
			issue(2, "Dos", "ver #1", "opened", 1, nil),
			issue(3, "Tres", "cerrado", "closed", 1, ensMap{"labels": ensList(docs), "milestone": m0, "closed_at": ensWhen, "duplicated_to_id": 4002})))
	case "/issues/1/notes":
		ensJSON(w, ensList(note(11, "![otra](/uploads/"+ensUp2+"/azul.png)", false), note(12, "sin imagen", false)))
	case "/issues/2/notes":
		ensJSON(w, ensList(note(21, "sigue #1", false)))
	case "/issues/3/notes":
		ensJSON(w, ensList(note(31, "marked this issue as a duplicate of #2", true)))
	case "/issues/1/links":
		ensJSON(w, ensList(link(3, "is_blocked_by"), link(2, "blocks")))
	case "/issues/2/links":
		ensJSON(w, ensList(link(1, "is_blocked_by")))
	case "/issues/3/links":
		ensJSON(w, ensList(link(1, "blocks")))
	case "/uploads/" + ensUp1 + "/roja.png":
		http.Redirect(w, r, "https://almacen.ejemplo.test/roja", http.StatusFound)
	case "/uploads/" + ensUp2 + "/azul.png":
		http.Redirect(w, r, "https://almacen.ejemplo.test/azul", http.StatusFound)
	case "/uploads/" + ensUp3 + "/informe.txt":
		http.Redirect(w, r, "https://almacen.ejemplo.test/informe", http.StatusFound)
	case "/uploads/" + ensUp5 + "/a.png":
		ensBytes(w, ensRed)
	case "/uploads/" + ensUp5 + "/b.png":
		ensBytes(w, ensBlue)
	case "/uploads/" + ensUp4 + "/app.bin":
		ensBytes(w, []byte("binario"))
	case "/releases":
		ensJSON(w, ensList(ensMap{"tag_name": "v1.0.0", "name": "Uno punto cero", "description": "Notas ![plano](/uploads/" + ensUp5 + "/a.png) ![alzado](/uploads/" + ensUp5 + "/b.png)", "created_at": ensWhen, "released_at": ensWhen,
			"author": me, "commit": ensMap{"id": ensSHA[1]}, "assets": ensMap{"links": ensList(ensMap{"name": "app", "url": ensHost + "/acme/app/uploads/" + ensUp4 + "/app.bin"})}}))
	case "/merge_requests":
		mr := func(n int, title, state string) ensMap {
			body := "cambio"
			if n == 2 {
				body = "cambio ![descarte](/uploads/" + ensUp5 + "/a.png)"
			}
			m := ensMap{"iid": n, "title": title, "description": body, "state": state, "author": me, "created_at": ensWhen, "updated_at": ensWhen, "closed_at": ensWhen,
				"web_url": ensHost + "/acme/app/-/merge_requests/" + strconv.Itoa(n)}
			if state == "merged" {
				m["merged_at"], m["merge_commit_sha"] = ensWhen, ensSHA[2]
			}
			return m
		}
		ensJSON(w, ensList(mr(1, "Arreglo", "merged"), mr(2, "Descartado", "closed")))
	case "/merge_requests/1/notes":
		ensJSON(w, ensList(note(41, "buen arreglo ![cambio](/uploads/"+ensUp5+"/b.png)", false)))
	case "/merge_requests/2/notes":
		ensJSON(w, ensList())
	case "/wikis":
		ensJSON(w, ensList(ensMap{"slug": "home", "title": "home", "format": "markdown"}, ensMap{"slug": "guia", "title": "guia", "format": "markdown"}))
	case "/wikis/home":
		ensJSON(w, ensMap{"content": "Inicio. [La guía](guia). Ver #1."})
	case "/wikis/guia":
		ensJSON(w, ensMap{"content": "Pasos\n\n![a](/uploads/" + ensUp5 + "/a.png) ![b](/uploads/" + ensUp5 + "/b.png)"})
	default:
		http.NotFound(w, r)
	}
}

// ---- Gitea y Forgejo ----

func (o *ensOrigin) server() string {
	if o.kind == "forgejo" {
		return ensForge
	}
	return ensHost
}

// prefix es la subruta de la instalación.
func (o *ensOrigin) prefix() string {
	if o.kind == "forgejo" {
		return "/git"
	}
	return ""
}

func (o *ensOrigin) gitea(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Authorization") != "token "+ensToken {
		http.NotFound(w, r)
		return
	}
	switch path {
	case o.prefix() + "/acme/app/wiki/raw/img/rojo.png":
		ensBytes(w, ensRed)
		return
	case o.prefix() + "/acme/app/wiki/raw/img/azul.png":
		ensBytes(w, ensBlue)
		return
	}
	if rest, ok := strings.CutPrefix(path, o.prefix()+"/attachments/"); ok {
		switch rest {
		case ensID1:
			ensBytes(w, ensRed)
		case ensID2:
			ensBytes(w, ensBlue)
		case ensID3:
			ensBytes(w, []byte("informe del origen"))
		case ensID6:
			http.Redirect(w, r, "https://almacen.ejemplo.test/roja", http.StatusFound)
		case ensID4:
			ensBytes(w, []byte("binario"))
		default:
			http.NotFound(w, r)
		}
		return
	}
	rest, ok := strings.CutPrefix(path, o.prefix()+"/api/v1/repos/acme/app")
	if !ok {
		http.NotFound(w, r)
		return
	}
	me := ensMap{"login": "ana-gt"}
	bug := ensMap{"name": "bug", "color": "d73a4a", "description": "Falla"}
	docs := ensMap{"name": "docs", "color": "0075ca", "description": "Documentación"}
	m1 := ensMap{"title": "v1.0", "description": "Primera", "state": "open", "due_on": "2030-01-01T00:00:00Z"}
	m0 := ensMap{"title": "v0.9", "description": "", "state": "closed"}
	issue := func(n int, title, body, state string, comments int, extra ensMap) ensMap {
		i := ensMap{"number": n, "title": title, "body": body, "state": state, "comments": comments, "user": me, "created_at": ensWhen, "updated_at": ensWhen}
		for k, v := range extra {
			i[k] = v
		}
		return i
	}
	comment := func(id int, body string) ensMap {
		return ensMap{"id": id, "body": body, "user": me, "created_at": ensWhen}
	}
	dep := func(n int) ensMap { return ensMap{"number": n, "repository": ensMap{"full_name": "acme/app"}} }
	list := func(v []ensMap) { // como Gitea: X-Total-Count y una sola página
		w.Header().Set("X-Total-Count", strconv.Itoa(len(v)))
		if page, _ := strconv.Atoi(r.URL.Query().Get("page")); page > 1 {
			v = ensList()
		}
		ensJSON(w, v)
	}
	switch {
	case rest == "":
		ensJSON(w, ensMap{"full_name": "acme/app", "private": false, "owner": ensMap{"visibility": "public"}, "has_issues": true, "has_wiki": true,
			"has_releases": true, "has_pull_requests": true, "description": "La app"})
	case rest == "/labels":
		list(ensList(bug, docs))
	case rest == "/milestones":
		list(ensList(m1, m0))
	case rest == "/issues":
		body1 := "Relacionado con #3.\n\n![captura](/attachments/" + ensID1 + ")\n\n[informe.txt](/attachments/" + ensID3 + ")\n\n![fuera](/attachments/" + ensID6 + ")"
		list(ensList( // del más nuevo al más viejo
			issue(3, "Tres", "cerrado", "closed", 0, ensMap{"labels": ensList(docs), "milestone": m0, "closed_at": ensWhen}),
			issue(2, "Dos", "ver #1", "open", 1, nil),
			issue(1, "Uno", body1, "open", 2, ensMap{"labels": ensList(bug), "milestone": m1})))
	case rest == "/issues/1/comments":
		ensJSON(w, ensList(comment(11, "![otra](/attachments/"+ensID2+")"), comment(12, "sin imagen")))
	case rest == "/issues/2/comments":
		ensJSON(w, ensList(comment(21, "sigue #1")))
	case rest == "/issues/4/comments":
		ensJSON(w, ensList(comment(41, "buen arreglo ![cambio](/attachments/"+ensID2+")")))
	case rest == "/issues/1/dependencies":
		ensJSON(w, ensList(dep(3)))
	case rest == "/issues/2/dependencies":
		ensJSON(w, ensList(dep(1)))
	case strings.HasSuffix(rest, "/dependencies"), strings.HasSuffix(rest, "/comments"), strings.HasSuffix(rest, "/reactions"):
		ensJSON(w, ensList())
	case strings.HasSuffix(rest, "/reviews"):
		list(ensList())
	case rest == "/tags":
		list(ensList(ensMap{"name": "v1.0.0", "commit": ensMap{"sha": ensSHA[1]}}))
	case rest == "/releases":
		list(ensList(ensMap{"tag_name": "v1.0.0", "name": "Uno punto cero", "body": "Notas ![plano](/attachments/" + ensID1 + ") ![alzado](/attachments/" + ensID2 + ")", "created_at": ensWhen, "published_at": ensWhen, "author": me,
			"assets": ensList(ensMap{"uuid": ensID4, "name": "app.bin", "size": 7, "type": "attachment"})}))
	case rest == "/pulls":
		pr := func(n int, title string, merged bool) ensMap {
			body := "cambio"
			if n == 5 {
				body = "cambio ![descarte](/attachments/" + ensID1 + ")"
			}
			p := ensMap{"number": n, "title": title, "body": body, "state": "closed", "user": me, "merged": merged, "created_at": ensWhen, "updated_at": ensWhen, "closed_at": ensWhen}
			if merged {
				p["merged_at"], p["merge_commit_sha"] = ensWhen, ensSHA[2]
			}
			return p
		}
		list(ensList(pr(4, "Arreglo", true), pr(5, "Descartado", false)))
	case rest == "/wiki/pages":
		list(ensList(ensMap{"title": "Home", "sub_url": "Home"}, ensMap{"title": "guia", "sub_url": "guia"}))
	case rest == "/wiki/page/Home":
		ensJSON(w, ensMap{"content_base64": base64.StdEncoding.EncodeToString([]byte("Inicio. [La guía](guia). Ver #1."))})
	case rest == "/wiki/page/guia":
		ensJSON(w, ensMap{"content_base64": base64.StdEncoding.EncodeToString([]byte("Pasos\n\n![a](img/rojo.png) ![b](img/azul.png)"))})
	default:
		http.NotFound(w, r)
	}
}

// ---- el servidor que migra ----

func ensEnqueue(context.Context, pgx.Tx, uuid.UUID) error { return nil }

type ensRun struct {
	o   *ensOrigin
	w   *wikiEnv
	mig *migrate.Service
	org store.Organization
	ana accounts.Caller
}

func newEnsRun(t *testing.T, o *ensOrigin) *ensRun {
	t.Helper()
	w := newWikiEnv(t, conImagenes) // la ruta de la API que entrega las copias solo existe con las imágenes encendidas
	mig := w.srv.NewMigrations(w.q.(*store.Queries), bytes.Repeat([]byte{7}, 32))
	provider, base := o.kind, o.srv.URL
	switch o.kind {
	case "gitlab":
		base += "/api/v4"
	case "gitea":
		base += "/api/v1"
	case "forgejo":
		provider, base = "gitea", base+"/git/api/v1"
	}
	mig.Bases = map[string]string{provider: base}
	mig.Policy = onboarding.Policy{Lookup: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("203.0.113.7")}, nil }}
	mig.Mirror = ensMirror{}
	mig.Enqueue = ensEnqueue
	mig.IssueMgr.Hop = ensHop{o}
	return &ensRun{o: o, w: w, mig: mig, org: mustOrg(t, w.env), ana: accounts.Caller{Actor: authz.ActorOf(mustUser(t, w.env, "ana")), IP: "203.0.113.7"}}
}

func (r *ensRun) start(t *testing.T) uuid.UUID {
	t.Helper()
	p, err := r.w.q.GetProjectByID(context.Background(), r.w.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := migrate.StartRequest{Provider: r.o.kind, Repo: "acme/app", Token: ensToken, Org: r.org, Project: &p, IncludeClosed: true,
		Pieces: []string{migrate.PieceLabels, migrate.PieceMilestones, migrate.PieceIssues, migrate.PieceReleases, migrate.PiecePulls}}
	if r.o.kind != "github" {
		req.Server, req.Pieces = r.o.server(), append(req.Pieces, migrate.PieceWiki)
	}
	if r.o.kind == "forgejo" {
		req.Provider = "gitea"
	}
	r.o.arm(0, nil)
	m, err := r.mig.Start(context.Background(), r.ana, req)
	if err != nil {
		t.Fatalf("pedir la migración: %v", err)
	}
	return m.ID
}

// drive corre la migración como la cola hasta que termina. «cortada»: se canceló el contexto (el servidor se apagó).
func (r *ensRun) drive(t *testing.T, ctx context.Context, id uuid.UUID) string {
	t.Helper()
	ctx = rls.WithOrg(ctx, r.org.ID)
	var last error
	for range 8 {
		_, last = r.mig.Run(ctx, id, false)
		if ctx.Err() != nil {
			return "cortada"
		}
		row, err := r.w.q.GetMigration(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !migrate.Live(row.State) {
			return row.State
		}
	}
	t.Fatalf("la migración no termina: %v", last)
	return ""
}

func (r *ensRun) lines(t *testing.T, query string, args ...any) []string {
	t.Helper()
	rows, err := r.w.pl.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

var ensCopyRE = regexp.MustCompile(`-/(imagen|archivo)/([0-9a-f-]{36})`)

// snapshot es lo que quedó en el proyecto, sin identificadores ni horas de aquí: cada copia se nombra por su contenido.
func (r *ensRun) snapshot(t *testing.T) string {
	t.Helper()
	p := r.w.project.ID
	sums := map[string]string{}
	rows, err := r.w.pl.Query(context.Background(), `SELECT id::text, 'copia ' || coalesce(file_name, ''), data FROM issue_images WHERE project_id = $1
		UNION ALL SELECT id::text, 'copia de la wiki', data FROM wiki_images WHERE project_id = $1`, p)
	if err != nil {
		t.Fatal(err)
	}
	var images []string
	for rows.Next() {
		var id, what string
		var data []byte
		if err := rows.Scan(&id, &what, &data); err != nil {
			t.Fatal(err)
		}
		sums[id] = fmt.Sprintf("%x", md5.Sum(data))
		images = append(images, what+" "+sums[id])
	}
	rows.Close()
	out := r.lines(t, `
		SELECT concat_ws('|', 'issue', i.number, i.title, i.state, i.close_reason, i.duplicate_of, m.title,
			(SELECT string_agg(l.name, ',' ORDER BY l.name) FROM label_applications a JOIN labels l ON l.id = a.label_id
			  WHERE a.project_id = i.project_id AND a.subject_kind = 'issue' AND a.subject_key = i.number::text))
		  FROM issues i LEFT JOIN milestones m ON m.id = i.milestone_id WHERE i.project_id = $1
		UNION ALL SELECT concat_ws('|', 'texto', subject_kind, subject_key, role, author_name, body) FROM conv_comments WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'sub-issue', c.number, 'de', f.number) FROM issue_parents x
			JOIN issues c ON c.id = x.child_id JOIN issues f ON f.id = x.parent_id WHERE c.project_id = $1
		UNION ALL SELECT concat_ws('|', 'bloquea', a.number, 'a', b.number) FROM issue_blocks x
			JOIN issues a ON a.id = x.blocker_id JOIN issues b ON b.id = x.blocked_id WHERE a.project_id = $1
		UNION ALL SELECT concat_ws('|', 'etiqueta', name, color) FROM labels WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'etiqueta de cambio', a.subject_key, l.name) FROM label_applications a JOIN labels l ON l.id = a.label_id
			WHERE a.project_id = $1 AND a.subject_kind = 'land'
		UNION ALL SELECT concat_ws('|', 'hito', title, state, due_on) FROM milestones WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'versión', tag, tx, title, notes_md) FROM releases WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'adjunto', v.tag, x.name, x.size, x.sha256) FROM release_attachments x
			JOIN releases v ON v.id = x.release_id WHERE v.project_id = $1
		UNION ALL SELECT concat_ws('|', 'wiki', slug, title, rev) FROM wiki_pages WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'pull', source_number, tx) FROM pull_imports WHERE project_id = $1
		UNION ALL SELECT concat_ws('|', 'origen', source, source_number, issue_number, pending) FROM issue_imports WHERE project_id = $1`, p)
	for i, line := range out {
		out[i] = ensCopyRE.ReplaceAllStringFunc(line, func(s string) string {
			g := ensCopyRE.FindStringSubmatch(s)
			return "-/" + g[1] + "/" + sums[g[2]]
		})
	}
	out = append(out, images...)
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func (r *ensRun) notes(t *testing.T, id uuid.UUID) string {
	t.Helper()
	return strings.Join(r.lines(t, `SELECT concat_ws('|', piece, ref, message) FROM migration_notes WHERE migration_id = $1
		UNION ALL SELECT concat_ws('|', 'paso', piece, state, detail, error) FROM migration_steps WHERE migration_id = $1`, id), "\n")
}

// allNotes son las notas de todas las migraciones de la prueba.
func (r *ensRun) allNotes(t *testing.T) string {
	t.Helper()
	return strings.Join(r.lines(t, `SELECT message FROM migration_notes`), "\n")
}

func ensDiff(want, got string) string {
	count := map[string]int{}
	for _, l := range strings.Split(want, "\n") {
		count[l]--
	}
	for _, l := range strings.Split(got, "\n") {
		count[l]++
	}
	var out []string
	for l, n := range count {
		switch {
		case n < 0:
			out = append(out, "falta: "+l)
		case n > 0:
			out = append(out, "sobra: "+l)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

var ensKinds = []string{"github", "gitlab", "gitea", "forgejo"}

// ensCheck mira que la migración entera trajo cada cosa una vez.
func ensCheck(t *testing.T, kind, got string) {
	t.Helper()
	count := func(prefix string) (n int) {
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, prefix) {
				n++
			}
		}
		return n
	}
	// Tres issues y el pull request cerrado sin unir; la wiki, fuera de GitHub. En GitHub la tercera imagen falla a propósito.
	want := map[string]int{"issue|": 4, "etiqueta|bug": 0, "etiqueta|docs": 1, "hito|": 2, "versión|": 1, "adjunto|": 1, "pull|": 1, "wiki|": 2,
		"copia de la wiki": 2, "copia ": 7}
	if kind == "github" {
		want["wiki|"], want["copia de la wiki"], want["copia "] = 0, 0, 5
	} else {
		want["adjunto|"] = 3 // las notas de la versión copian sus dos imágenes como adjuntos
	}
	for prefix, n := range want {
		if count(prefix) != n {
			t.Errorf("%q: %d, quería %d", prefix, count(prefix), n)
		}
	}
	// «bug» es del juego de la organización: el issue la lleva puesta y no se crea otra en el proyecto.
	if !slices.ContainsFunc(strings.Split(got, "\n"), func(l string) bool {
		return strings.HasPrefix(l, "issue|1|") && slices.Contains(strings.FieldsFunc(l, func(r rune) bool { return r == '|' || r == ',' }), "bug")
	}) {
		t.Error("el issue 1 perdió su etiqueta bug")
	}
	relations := []string{"bloquea|1|a|2", "bloquea|3|a|1"}
	if kind == "github" {
		relations = append(relations, "sub-issue|3|de|1")
	}
	if kind == "gitlab" {
		relations = append(relations, "|duplicate|2|")
	}
	for _, want := range relations {
		if !strings.Contains(got, want) {
			t.Errorf("falta la relación %q", want)
		}
	}
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "origen|") && strings.HasSuffix(l, "|t") {
			t.Errorf("quedó pendiente: %s", l)
		}
		if (strings.HasPrefix(l, "texto|issue|") || strings.HasPrefix(l, "texto|wiki|")) && strings.Contains(l, `\#`) {
			t.Errorf("quedó una referencia escapada: %s", l)
		}
	}
	if t.Failed() {
		t.Log("\n" + got)
	}
}

func TestEnsayoMigracionEntera(t *testing.T) {
	for _, kind := range ensKinds {
		t.Run(kind, func(t *testing.T) {
			o := newEnsOrigin(t, kind)
			r := newEnsRun(t, o)
			id := r.start(t)
			if state := r.drive(t, context.Background(), id); state != migrate.StDone {
				t.Fatalf("estado %s\n%s", state, r.notes(t, id))
			}
			first := r.snapshot(t)
			ensCheck(t, kind, first)
			if t.Failed() {
				t.Log("\n" + r.notes(t, id))
				return
			}
			again := r.start(t)
			if state := r.drive(t, context.Background(), again); state != migrate.StDone {
				t.Fatalf("al volver a traer, estado %s\n%s", state, r.notes(t, again))
			}
			if d := ensDiff(first, r.snapshot(t)); d != "" {
				t.Errorf("volver a traer cambió:\n%s", d)
			}
		})
	}
}

// Cortar en cada petición, una por una, y seguir. «apagado»: el servidor se apaga y la cola repite el mismo trabajo.
// «cancelado»: quien migra lo cancela y pide otra. «cupo»: el origen pide esperar.
func TestEnsayoMigracionCortada(t *testing.T) {
	for _, kind := range ensKinds {
		t.Run(kind, func(t *testing.T) {
			o := newEnsOrigin(t, kind)
			r := newEnsRun(t, o)
			id := r.start(t)
			if state := r.drive(t, context.Background(), id); state != migrate.StDone {
				t.Fatalf("estado %s\n%s", state, r.notes(t, id))
			}
			want, total := r.snapshot(t), o.requests()
			t.Logf("%s: %d peticiones", kind, total)
			for _, mode := range []string{"apagado", "cancelado", "cupo"} {
				for at := 1; at <= total; at++ {
					t.Run(mode+"-"+strconv.Itoa(at), func(t *testing.T) { ensCut(t, kind, mode, at, want) })
					if t.Failed() {
						return // con el primer corte que falla basta para arreglar
					}
				}
			}
		})
	}
}

func ensCut(t *testing.T, kind, mode string, at int, want string) {
	o := newEnsOrigin(t, kind)
	r := newEnsRun(t, o)
	id := r.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hit string
	o.arm(at, func(w http.ResponseWriter, req *http.Request) {
		hit = req.URL.EscapedPath()
		if mode == "cupo" {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		cancel()
		select {
		case <-req.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	state := r.drive(t, ctx, id)
	o.arm(0, nil)
	switch {
	case state == "cortada" && mode == "cancelado":
		if err := r.mig.Cancel(context.Background(), r.ana, id); err != nil {
			t.Fatal(err)
		}
		if state = r.drive(t, context.Background(), id); state != migrate.StCanceled {
			t.Fatalf("cancelar: %s", state)
		}
		id = r.start(t)
		state = r.drive(t, context.Background(), id)
	case state == "cortada":
		state = r.drive(t, context.Background(), id)
	}
	if state != migrate.StDone {
		t.Fatalf("corte en %s: estado %s\n%s", hit, state, r.notes(t, id))
	}
	// Una espera en la descarga de un archivo deja ese sin copiar, y se dice: lo recoge volver a traer.
	if mode == "cupo" && ensDiff(want, r.snapshot(t)) != "" {
		id = r.start(t)
		if state = r.drive(t, context.Background(), id); state != migrate.StDone {
			t.Fatalf("volver a traer tras %s: %s\n%s", hit, state, r.notes(t, id))
		}
	}
	if d := ensDiff(want, r.snapshot(t)); d != "" {
		t.Errorf("corte en %s:\n%s\n%s", hit, d, r.notes(t, id))
	}
}

// Volver a traer completa las imágenes que un corte dejó sin copiar en páginas ya guardadas, sin repetir páginas, y no
// toca la que alguien editó aquí ni repite la que renombró.
func TestEnsayoWikiSeCompletaSinPisar(t *testing.T) {
	for _, kind := range []string{"gitlab", "gitea"} {
		t.Run(kind, func(t *testing.T) {
			o := newEnsOrigin(t, kind)
			r := newEnsRun(t, o)
			id := r.start(t)
			if state := r.drive(t, context.Background(), id); state != migrate.StDone {
				t.Fatalf("estado %s\n%s", state, r.notes(t, id))
			}
			first := r.snapshot(t)
			link := o.server() + "/acme/app/uploads/" + ensUp5 + "/a.png"
			if kind == "gitea" {
				link = o.server() + "/acme/app/wiki/raw/img/rojo.png"
			}
			p := r.w.project.ID
			// Como queda tras un corte: la página guardada, con la imagen todavía en el origen.
			cut := func() {
				t.Helper()
				r.w.sql(t, `UPDATE conv_comments SET body = regexp_replace(body, '-/imagen/[0-9a-f-]{36}', $2)
					WHERE project_id = $1 AND subject_kind = 'wiki' AND body LIKE 'Pasos%'`, p, link)
			}
			again := func() {
				t.Helper()
				id := r.start(t)
				if state := r.drive(t, context.Background(), id); state != migrate.StDone {
					t.Fatalf("al volver a traer, estado %s\n%s", state, r.notes(t, id))
				}
			}
			cut()
			again()
			if d := ensDiff(first, r.snapshot(t)); d != "" {
				t.Errorf("volver a traer no completó la página:\n%s", d)
			}

			// Editada aquí (otra versión, sin la marca): se queda como está, con su enlace al origen.
			cut()
			r.w.sql(t, `UPDATE wiki_revisions SET imported_from = '' WHERE project_id = $1`, p)
			edited := r.snapshot(t)
			again()
			if d := ensDiff(edited, r.snapshot(t)); d != "" {
				t.Errorf("volver a traer cambió una página editada:\n%s", d)
			}
		})
	}
}

// ensLog guarda el registro entero mientras dura la prueba.
type ensLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *ensLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *ensLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Imágenes de un repositorio privado: el token no sale del servidor del origen en ningún salto, la dirección firmada no
// queda en el registro ni en la base de datos, y la copia solo la ve quien ve el proyecto.
func TestEnsayoMigracionImagenesPrivadas(t *testing.T) {
	for _, kind := range ensKinds {
		t.Run(kind, func(t *testing.T) {
			logs := &ensLog{}
			before := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(before) })
			o := newEnsOrigin(t, kind)
			r := newEnsRun(t, o)
			id := r.start(t)
			if state := r.drive(t, context.Background(), id); state != migrate.StDone {
				t.Fatalf("estado %s\n%s", state, r.notes(t, id))
			}

			hosts := map[string]int{}
			for _, q := range o.log {
				if q.host == "" {
					continue
				}
				hosts[q.host]++
				if q.auth != "" || strings.Contains(q.path, ensToken) {
					t.Errorf("una credencial llegó a %s%s", q.host, q.path)
				}
			}
			switch {
			case kind == "gitea" || kind == "forgejo": // su web no redirige: la copia no sale de la instalación
				if len(hosts) > 0 {
					t.Errorf("se pidió a otra máquina: %v", hosts)
				}
			case hosts["almacen.ejemplo.test"] == 0 || hosts["otra.ejemplo.test"] == 0:
				t.Errorf("no se siguió la cadena de redirecciones: %v", hosts)
			}
			r.ensPending(t, kind, id)

			for _, secret := range []string{ensToken, ensSig} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("el registro lleva %s", secret)
				}
				for _, table := range r.lines(t, `SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = 'public'`) {
					found := r.lines(t, `SELECT left(x::text, 200) FROM `+table+` x WHERE strpos(x::text, $1) > 0
						OR strpos(x::text, encode(convert_to($1, 'UTF8'), 'hex')) > 0 LIMIT 1`, secret)
					if len(found) > 0 {
						t.Errorf("la tabla %s guarda %s: %s", table, secret, found[0])
					}
				}
			}

			r.ensVisibility(t)
		})
	}
}

// ensPending mira el informe de lo que sigue apuntando al origen: dice lo que no entró y no lleva firmas ni el token.
func (r *ensRun) ensPending(t *testing.T, kind string, id uuid.UUID) {
	t.Helper()
	ctx := rls.WithOrg(context.Background(), r.org.ID)
	m, err := r.w.q.GetMigration(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	report, ok, err := r.mig.StillAtOrigin(ctx, r.ana.Actor, m)
	if err != nil || !ok {
		t.Fatalf("informe: %v %v", ok, err)
	}
	all := fmt.Sprintf("%+v", report)
	if strings.Contains(all, ensSig) || strings.Contains(all, ensToken) || strings.Contains(all, "jwt=") {
		t.Errorf("el informe lleva la firma o el token: %s", all)
	}
	missing := map[string]string{"github": ensID3, "gitea": ensID6, "forgejo": ensID6}[kind]
	if missing != "" && !strings.Contains(all, missing) {
		t.Errorf("el informe no dice que %s sigue en el origen: %s", missing, all)
	}
	leo := authz.ActorOf(mustUser(t, r.w.env, "leo"))
	if other, ok, err := r.mig.StillAtOrigin(ctx, leo, m); err == nil && ok && len(other.Links) > 0 {
		t.Errorf("leo ve el informe: %+v", other)
	}
}

// ensVisibility pide la copia como cada quien, por la web y por la API, según cómo esté el proyecto.
func (r *ensRun) ensVisibility(t *testing.T) {
	t.Helper()
	w, p := r.w, r.w.project.ID
	for _, kind := range []string{"issue", "land"} {
		ids := r.lines(t, `SELECT i.id::text FROM issue_images i JOIN conv_comments c ON c.id = i.comment_id
			WHERE i.project_id = $1 AND i.mime = 'image/png' AND c.subject_kind = $2 ORDER BY i.id LIMIT 1`, p, kind)
		if len(ids) != 1 {
			t.Fatalf("sin imagen copiada en un texto de %s", kind)
		}
		r.ensSees(t, kind, ids[0])
		w.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p)
	}
	if r.o.kind == "github" {
		return
	}
	// Las copias de la wiki y de las notas de versiones siguen el permiso de la wiki y de la versión.
	paths := []string{
		issuesDeJig[:len(issuesDeJig)-len("/issues")] + "/wiki/-/imagen/" + r.lines(t, `SELECT id::text FROM wiki_images WHERE project_id = $1 ORDER BY id LIMIT 1`, p)[0],
		issuesDeJig[:len(issuesDeJig)-len("/issues")] + "/versiones/v1.0.0/descargar/" + r.lines(t, `SELECT x.name FROM release_attachments x
			JOIN releases v ON v.id = x.release_id WHERE v.project_id = $1 AND x.name LIKE 'nota-%' LIMIT 1`, p)[0],
	}
	anon := func(state string, ok bool) {
		t.Helper()
		for _, path := range paths {
			res := w.as(nil).get(t, path)
			// Una descarga puede redirigir al almacén: cuenta como entregada.
			if got := res.Code == http.StatusOK || res.Code == http.StatusFound; got != ok {
				t.Errorf("%s, sin sesión, %s: %d", state, path, res.Code)
			}
		}
	}
	anon("público", true)
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	anon("privado", false)
	w.sql(t, `UPDATE projects SET visibility = 'public', quarantined_at = now() WHERE id = $1`, p)
	anon("en cuarentena", false)
}

func (r *ensRun) ensSees(t *testing.T, kind, id string) {
	t.Helper()
	w, p := r.w, r.w.project.ID
	web := issuesDeJig + "/-/imagen/" + id
	api := "/api/v1/projects/equipo/jig/issue-images/" + id
	anyone := func(state string, anon, leo, ana int) {
		t.Helper()
		for _, c := range []struct {
			who    string
			cookie *http.Cookie
			path   string
			want   int
		}{{"sin sesión", nil, web, anon}, {"sin sesión por la API", nil, api, anon}, {"leo", w.leo, web, leo}, {"ana", w.ana, web, ana}} {
			res := w.as(c.cookie).get(t, c.path)
			if res.Code != c.want {
				t.Errorf("de %s, %s, %s: %d, quería %d", kind, state, c.who, res.Code, c.want)
			}
			if res.Code != http.StatusOK && bytes.Contains(res.Body.Bytes(), []byte("\x89PNG")) {
				t.Errorf("%s, %s: la negativa lleva la imagen", state, c.who)
			}
		}
	}
	anyone("público", 200, 200, 200)
	if res := w.as(nil).get(t, web); res.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("Cache-Control: %q", res.Header().Get("Cache-Control"))
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	anyone("privado", 404, 404, 200)
	w.sql(t, `UPDATE projects SET visibility = 'public', quarantined_at = now() WHERE id = $1`, p)
	anyone("proyecto en cuarentena", 404, 404, 404)
	w.sql(t, `UPDATE projects SET quarantined_at = NULL WHERE id = $1`, p)
	anyone("fuera de cuarentena", 200, 200, 200)
	w.sql(t, `UPDATE issue_images SET quarantined_at = now() WHERE id = $1`, id)
	anyone("imagen en cuarentena", 404, 404, 404)
}

// Una respuesta de la API que manda a otra máquina (redirección o página siguiente) no se sigue: el token no sale.
func TestEnsayoMigracionAPIHaciaOtraMaquina(t *testing.T) {
	for _, kind := range ensKinds {
		for _, how := range []string{"redirección", "página siguiente"} {
			t.Run(kind+" "+how, func(t *testing.T) {
				var mu sync.Mutex
				var got []string
				evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					mu.Lock()
					got = append(got, req.URL.Path+" "+req.Header.Get("Authorization")+req.Header.Get("PRIVATE-TOKEN"))
					mu.Unlock()
					_, _ = io.WriteString(w, "[]")
				}))
				t.Cleanup(evil.Close)
				o := newEnsOrigin(t, kind)
				r := newEnsRun(t, o)
				id := r.start(t)
				// Todo lo que no sea la primera petición contesta mandando fuera.
				away := func(w http.ResponseWriter, req *http.Request) {
					if how == "redirección" {
						http.Redirect(w, req, evil.URL+"/robo", http.StatusFound)
						return
					}
					w.Header().Set("Link", "<"+evil.URL+`/robo?page=2>; rel="next"`)
					w.Header().Set("X-Next-Page", "2")
					w.Header().Set("X-Total-Count", "100")
					ensJSON(w, ensList(ensMap{"name": "x", "color": "000000"}))
				}
				for at := 2; at <= 6; at++ {
					o.arm(at, away)
					_, _ = r.mig.Run(rls.WithOrg(context.Background(), r.org.ID), id, false)
				}
				mu.Lock()
				defer mu.Unlock()
				if len(got) > 0 {
					t.Errorf("se pidió a otra máquina: %q", got)
				}
			})
		}
	}
}
