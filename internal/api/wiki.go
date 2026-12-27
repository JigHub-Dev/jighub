package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tope"
	"jighub/internal/udiff"
	"jighub/internal/wiki"
)

// La wiki del proyecto por la API (docs/diseno/WIKI.md). Quién puede qué lo decide internal/wiki, el mismo servicio de la web:
// aquí se recibe lo escrito, se vuelve a leer con qué token y qué cuenta se pide cuando ya llegó entero, y se traducen los
// rechazos. Se lee con `project.read`; se escribe con `project.land` en el token y rol de contribuidor o más.
//
//	GET    …/wiki/pages                          índice
//	POST   …/wiki/pages                          crea una página
//	GET    …/wiki/pages/{slug}                   la versión vigente (una dirección vieja da la actual)
//	PATCH  …/wiki/pages/{slug}                   edita o renombra; `page_id` y `base_rev` obligatorios (409 si ya no coinciden)
//	DELETE …/wiki/pages/{slug}?page_id=&base_rev= la borra
//	GET    …/wiki/pages/{slug}/history           versiones
//	GET    …/wiki/pages/{slug}/versions/{rev}    una versión, con su texto
//	GET    …/wiki/pages/{slug}/compare?from=&to= diff entre dos
//	POST   …/wiki/pages/{slug}/restore           vuelve a una (crea una versión nueva)
//	POST   …/wiki/pages/{slug}/relink            cambia en las demás los enlaces a sus direcciones anteriores (wiki_actualizar.go)
//	GET/POST …/wiki/deleted[/{id}/restore]       las borradas (wiki_borradas.go)
//	GET    …/wiki/search?q=                      busca en títulos y textos
//	GET/POST …/wiki/images, GET/DELETE …/wiki/images/{id}
//	PUT/DELETE …/wiki/pages/{slug}/pin           fijarla al principio del índice (wiki_fijadas.go)
//	POST   …/wiki/import, GET …/wiki/zip         traerla de un zip y llevársela entera (wiki_zip.go)

const wikiPath = "/api/v1/projects/{org}/{project}/wiki"

// WikiTools conecta la wiki. Se conecta con SetWiki porque el servicio nace después que la API.
type WikiTools struct{ Wiki *wiki.Service }

// SetWiki conecta la wiki y registra sus rutas.
func (a *API) SetWiki(t WikiTools) {
	a.wiki = t.Wiki
	a.handle("GET "+wikiPath+"/pages", a.any(a.wikiList))
	a.handle("POST "+wikiPath+"/pages", a.need(a.wikiCreate))
	a.handle("POST "+wikiPath+"/import-page", a.need(a.wikiImportPage))
	a.handle("GET "+wikiPath+"/pages/{slug}", a.any(a.wikiGet))
	a.handle("PATCH "+wikiPath+"/pages/{slug}", a.need(a.wikiEdit))
	a.handle("DELETE "+wikiPath+"/pages/{slug}", a.need(a.wikiDelete))
	a.handle("GET "+wikiPath+"/pages/{slug}/backlinks", a.any(a.wikiBacklinks)) // wiki_enlazan.go
	a.handle("GET "+wikiPath+"/pages/{slug}/history", a.any(a.wikiHistory))
	a.handle("GET "+wikiPath+"/pages/{slug}/versions/{rev}", a.any(a.wikiVersion))
	a.handle("GET "+wikiPath+"/pages/{slug}/compare", a.any(a.wikiCompare))
	a.handle("POST "+wikiPath+"/pages/{slug}/restore", a.need(a.wikiRestore))
	a.handle("POST "+wikiPath+"/pages/{slug}/relink", a.need(a.wikiRelink)) // wiki_actualizar.go
	a.handle("PUT "+wikiPath+"/pages/{slug}/pin", a.need(a.wikiPin))        // wiki_fijadas.go
	a.handle("DELETE "+wikiPath+"/pages/{slug}/pin", a.need(a.wikiUnpin))   // wiki_fijadas.go
	a.handle("GET "+wikiPath+"/deleted", a.need(a.wikiDeleted))
	a.handle("POST "+wikiPath+"/deleted/{id}/restore", a.need(a.wikiUndelete))
	a.handle("GET "+wikiPath+"/search", a.any(a.wikiSearch))
	a.handle("GET /api/v1/search/wiki", a.need(a.wikiSearchAll))        // busqueda_wiki.go
	a.handle("GET "+wikiPath+"/broken-links", a.any(a.wikiBrokenLinks)) // wiki_enlaces.go
	a.handle("GET "+wikiPath+"/changes", a.any(a.wikiChanges))          // wiki_cambios.go
	a.handle("POST "+wikiPath+"/import", a.need(a.wikiImport))          // wiki_zip.go
	a.handle("GET "+wikiPath+"/zip", a.any(a.wikiZip))                  // wiki_zip.go
	a.handle("GET "+wikiPath+"/images", a.any(a.wikiImages))
	a.handle("GET "+wikiPath+"/images/{id}", a.any(a.wikiImageGet))
	a.handle("POST "+wikiPath+"/images", a.need(a.wikiImageUpload))
	a.handle("DELETE "+wikiPath+"/images/{id}", a.need(a.wikiImageDelete))
	a.registerWikiSettings()    // wiki_ajustes.go
	a.registerWikiSuggestions() // wiki_sugerencias.go
}

const (
	// maxWikiBody deja pasar una página de 256 KiB en JSON aunque cada byte vaya escapado.
	maxWikiBody = 2 << 20
	// maxWikiImageBody: una imagen de 4 MB en base64, con su nombre.
	maxWikiImageBody = 6 << 20
)

// wikiUploads acota cuántas imágenes ya recibidas se procesan a la vez por la API, como en la web.
var wikiUploads = tope.New(8, 1, 2*time.Second)

// ---- formas ----

type wikiEntryJSON struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Folder    string    `json:"folder,omitempty"` // lo que va delante del último « / » del título
	UpdatedAt time.Time `json:"updated_at"`
	By        string    `json:"by"`
	ByKind    string    `json:"by_kind"` // user | agent
	Hidden    bool      `json:"hidden,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	URL       string    `json:"url"`
}

type wikiDocJSON struct {
	ID        string    `json:"id"` // cuál es la página aunque cambie de dirección (`page_id` al escribir)
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Rev       int       `json:"rev"` // la base de quien la edite (`base_rev`)
	UpdatedAt time.Time `json:"updated_at"`
	By        string    `json:"by"`
	ByKind    string    `json:"by_kind"`
	Note      string    `json:"note,omitempty"` // por qué se hizo la última versión
	Hidden    bool      `json:"hidden,omitempty"`
	// HiddenText: el título, el motivo o el texto llevan algo que la web no enseña.
	HiddenText bool   `json:"hidden_text,omitempty"`
	URL        string `json:"url"`
	// Headings es el índice de títulos («En esta página» de la web), con tres apartados o más; solo al leer la página.
	Headings []md.PageSection `json:"headings,omitempty"`
	// Section es el título del apartado cuando se pidió uno: `body` es solo ese.
	Section string `json:"section,omitempty"`
}

type wikiHitJSON struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Snippet   string    `json:"snippet"`
	InTitle   bool      `json:"in_title"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type wikiRevisionJSON struct {
	Rev     int       `json:"rev"`
	Title   string    `json:"title"`
	Note    string    `json:"note,omitempty"`
	By      string    `json:"by"`
	ByKind  string    `json:"by_kind"`
	At      time.Time `json:"at"`
	Current bool      `json:"current"`
	Kept    bool      `json:"kept"` // false: su texto ya no se conserva
}

type wikiVersionDocJSON struct {
	wikiRevisionJSON
	Body       string `json:"body,omitempty"`
	HiddenText bool   `json:"hidden_text,omitempty"`
}

type wikiCompareJSON struct {
	Slug    string `json:"slug"`
	From    int    `json:"from"`
	To      int    `json:"to"`
	Diff    string `json:"diff"` // unificado, sin las cabeceras ---/+++
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	// Compared false: los textos difieren y pasan del tope para compararlos línea a línea.
	Compared   bool `json:"compared"`
	HiddenText bool `json:"hidden_text,omitempty"`
}

type wikiImageJSON struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	MIME       string    `json:"mime"`
	Bytes      int64     `json:"bytes"`
	By         string    `json:"by"`
	UploadedAt time.Time `json:"uploaded_at"`
	Markdown   string    `json:"markdown"` // lo que se escribe en una página para enseñarla
	URL        string    `json:"url"`
}

type wikiCreateIn struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Note  string `json:"note,omitempty"`
}

type wikiEditIn struct {
	BaseRev int     `json:"base_rev"`
	PageID  string  `json:"page_id"`
	Title   *string `json:"title,omitempty"`
	Body    *string `json:"body,omitempty"`
	Append  *string `json:"append,omitempty"` // se añade al final, sin mandar el resto; no va junto a body
	// Edits cambia trozos de la página sin mandarla entera (como en POST …/commits); no va junto a body ni append.
	Edits []commitEdit `json:"edits,omitempty"`
	// Section cambia solo ese apartado (su título o «#ancla») por `body`.
	Section string `json:"section,omitempty"`
	Note    string `json:"note,omitempty"`
}

type wikiRestoreIn struct {
	Rev     int    `json:"rev"`
	BaseRev int    `json:"base_rev"`
	PageID  string `json:"page_id"`
}

type wikiImageIn struct {
	Name          string `json:"name,omitempty"`
	ContentBase64 string `json:"content_base64"`
}

// ---- quién y qué proyecto ----

type wikiCtx struct {
	p store.Project
	// base es la ruta web del proyecto, «/organización/proyecto».
	base string
}

// wikiFor resuelve el proyecto de la ruta para quien lo lee. Con falso ya contestó.
func (a *API) wikiFor(w http.ResponseWriter, r *http.Request, c caller) (wikiCtx, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return wikiCtx{}, false
	}
	if a.wiki == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La wiki no está disponible.")
		return wikiCtx{}, false
	}
	return wikiCtx{p: p, base: "/" + org.Slug + "/" + p.Slug}, true
}

// wikiWho arma quién pide con la cuenta leída ahora y el actor con los límites de su token.
func (a *API) wikiWho(w http.ResponseWriter, r *http.Request, c caller) (wiki.Who, bool) {
	if c.actor.IsAnonymous() {
		return wiki.Who{Actor: c.actor}, true
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return wiki.Who{}, false
	}
	return wiki.Who{User: u, Actor: c.actor}, true
}

// wikiRead es wikiFor y wikiWho: lo de toda lectura.
func (a *API) wikiRead(w http.ResponseWriter, r *http.Request, c caller) (wikiCtx, wiki.Who, bool) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return wc, wiki.Who{}, false
	}
	who, good := a.wikiWho(w, r, c)
	return wc, who, good
}

// wikiMayWrite niega, antes de recibir nada, a quien su rol o su token no dejan escribir.
func (a *API) wikiMayWrite(w http.ResponseWriter, r *http.Request, c caller) (wikiCtx, bool) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return wc, false
	}
	if !a.can(r.Context(), c, authz.ProjectWiki, wc.p) {
		a.deny(w, r, c, authz.ProjectWiki, "project", wc.p.ID.String())
		return wc, false
	}
	return wc, true
}

// wikiNow repite, ya recibido todo, lo comprobado antes (stillMay: el token, el proyecto, el archivado y los bloqueos) y arma
// quién pide con lo leído ahora.
func (a *API) wikiNow(w http.ResponseWriter, r *http.Request, c caller, wc wikiCtx) (wikiCtx, wiki.Who, bool) {
	c, p, good := a.stillMay(w, r, c, wc.p, authz.ProjectWiki)
	if !good {
		return wc, wiki.Who{}, false
	}
	wc.p = p
	who, good := a.wikiWho(w, r, c)
	return wc, who, good
}

// readWiki lee el cuerpo y rechaza los campos que la ruta no acepta.
func readWiki(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: maxWikiBody, strict: true})
}

// failWiki traduce un rechazo de la wiki, de los topes de texto o de la cuota.
func (a *API) failWiki(w http.ResponseWriter, err error) {
	var we *wiki.Error
	var full *quota.Exceeded
	var ae *accounts.Error
	switch {
	case errors.As(err, &we):
		code := "invalid"
		switch {
		case we == wiki.ErrStale:
			code = "version_changed"
		case we == wiki.ErrBusy:
			code = "server_busy"
			w.Header().Set("Retry-After", "5")
		case we == wiki.ErrBlocked:
			code = community.CodeBlockedInProject
		case we == wiki.ErrArchived:
			code = codeArchived
		case we == wiki.ErrReadOnly:
			code = codeSectionReadOnly
		case we == wiki.ErrGone:
			code = "version_gone"
		case we.Status == http.StatusNotFound:
			code = "not_found"
		case we.Status == http.StatusUnauthorized:
			code = "unauthorized"
		case we.Status == http.StatusForbidden:
			code = "forbidden"
		case we.Status == http.StatusConflict:
			code = "conflict"
		}
		fail(w, we.Status, code, we.Msg)
	case errors.Is(err, conv.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", wiki.ErrNotFound.Msg)
	case failLimit(w, err):
	case errors.As(err, &full):
		failQuota(w, full, full.Error())
	case errors.As(err, &ae):
		a.failAccounts(w, err)
	default:
		slog.Error("api: wiki", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación en la wiki.")
	}
}

// ---- lectura ----

func (a *API) wikiList(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	items, err := a.wiki.List(r.Context(), wc.p, who)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiEntryJSON, 0, len(items))
	only := strings.TrimSpace(r.URL.Query().Get("folder"))
	for _, i := range items {
		if only != "" && !wiki.UnderFolder(i.Title, only) {
			continue
		}
		folder, _ := wiki.SplitFolder(i.Title)
		out = append(out, wikiEntryJSON{Slug: i.Slug, Title: i.Title, Folder: folder, Pinned: i.Pinned, UpdatedAt: i.UpdatedAt, By: i.By, ByKind: i.ByKind, Hidden: i.Hidden,
			URL: a.webURL(wc.base + "/wiki/" + i.Slug)})
	}
	if pg, good := paginate(w, r, out, func(e wikiEntryJSON) string { return e.Slug }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) wikiSearch(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	hits, err := a.wiki.Search(r.Context(), wc.p, who, r.URL.Query().Get("q"))
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiHitJSON, 0, len(hits))
	for _, h := range hits {
		out = append(out, wikiHitJSON{Slug: h.Slug, Title: h.Title, Snippet: h.Snippet, InTitle: h.InTitle, UpdatedAt: h.UpdatedAt,
			URL: a.webURL(wc.base + "/wiki/" + h.Slug)})
	}
	if pg, good := paginate(w, r, out, func(h wikiHitJSON) string { return h.Slug }, seqKey); good {
		ok(w, pg)
	}
}

// wikiTextMemory aparta lo de pintar un texto largo antes de mirar si esconde algo. Con falso ya contestó.
func (a *API) wikiTextMemory(w http.ResponseWriter, r *http.Request, body string) (*http.Request, bool) {
	if len(body) <= 16<<10 {
		return r, true
	}
	return a.heavy(w, r, renderMemory+60*int64(len(body)))
}

// wikiHidden dice si lo escrito lleva algo que la web no enseña.
func wikiHidden(r *http.Request, body string, lines ...string) bool {
	if hiddenLines(lines...) {
		return true
	}
	if body == "" {
		return false
	}
	page, err := md.RenderRichWith([]byte(body), nil, md.RichOptions{Ctx: r.Context()})
	if err != nil && !errors.Is(err, md.ErrNoColor) {
		page = ""
	}
	return hiddenMarkdown(body, page)
}

// wikiDoc arma la página vigente. Con falso ya contestó.
func (a *API) wikiDoc(w http.ResponseWriter, r *http.Request, wc wikiCtx, pg wiki.Page) (wikiDocJSON, bool) {
	r, good := a.wikiTextMemory(w, r, pg.Body)
	if !good {
		return wikiDocJSON{}, false
	}
	return wikiDocJSON{ID: pg.ID.String(), Slug: pg.Slug, Title: pg.Title, Body: pg.Body, Rev: int(pg.Rev), UpdatedAt: pg.UpdatedAt, By: pg.By, ByKind: pg.ByKind,
		Note: pg.Note, Hidden: pg.Hidden, HiddenText: wikiHidden(r, pg.Body, pg.Title, pg.Note), URL: a.webURL(wc.base + "/wiki/" + pg.Slug)}, true
}

func (a *API) wikiGet(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	pg, moved, err := a.wiki.Get(r.Context(), wc.p, who, r.PathValue("slug"))
	if err == nil && moved != "" { // la dirección vieja da la página de ahora: su `slug` dice cuál es
		pg, _, err = a.wiki.Get(r.Context(), wc.p, who, moved)
	}
	if err != nil {
		a.failWiki(w, err)
		return
	}
	if out, good := a.wikiDoc(w, r, wc, pg); good {
		// Se pinta como en la web para que las anclas sean las mismas; si no se pudo, va sin índice.
		if html, err := md.RenderRichWith([]byte(pg.Body), nil, md.RichOptions{Ctx: r.Context(), Wiki: &md.WikiLinks{}}); err == nil {
			out.Headings = md.PageSections(html)
		}
		if name := r.URL.Query().Get("section"); name != "" {
			sec, good := wikiSectionOf(w, pg.Body, name)
			if !good {
				return
			}
			out.Body, out.Section = pg.Body[sec.Start:sec.End], sec.Title
		}
		okDiff(w, out)
	}
}

// wikiRevNumber lee un número de versión; 0 si no lo es.
func wikiRevNumber(s string) int32 {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || n <= 0 {
		return 0
	}
	return int32(n)
}

func wikiRevisionView(v wiki.Version) wikiRevisionJSON {
	return wikiRevisionJSON{Rev: int(v.Rev), Title: v.Title, Note: v.Note, By: v.By, ByKind: v.ByKind, At: v.At, Current: v.Current, Kept: v.Kept}
}

// wikiHistory pagina por número de versión: el servicio da como mucho wiki.PageSize por tanda.
func (a *API) wikiHistory(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var before int32
	if cursor != "" {
		if before = wikiRevNumber(cursor); before == 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
	}
	_, versions, next, err := a.wiki.History(r.Context(), wc.p, who, r.PathValue("slug"), before)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	if len(versions) > limit {
		versions = versions[:limit]
		next = versions[limit-1].Rev
	}
	out := Page[wikiRevisionJSON]{Data: []wikiRevisionJSON{}}
	for _, v := range versions {
		out.Data = append(out.Data, wikiRevisionView(v))
	}
	if next > 0 {
		cur := encodeCursor(strconv.Itoa(int(next)))
		out.NextCursor = &cur
		setNextLink(w, r, cur)
	}
	ok(w, out)
}

func (a *API) wikiVersion(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	rev := wikiRevNumber(r.PathValue("rev"))
	if rev == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa versión.")
		return
	}
	_, v, err := a.wiki.Version(r.Context(), wc.p, who, r.PathValue("slug"), rev)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	r, good = a.wikiTextMemory(w, r, v.Body)
	if !good {
		return
	}
	okDiff(w, wikiVersionDocJSON{wikiRevisionJSON: wikiRevisionView(v), Body: v.Body, HiddenText: wikiHidden(r, v.Body, v.Title, v.Note)})
}

// wikiCompare: sin `to`, la vigente; sin `from`, la anterior a `to`.
func (a *API) wikiCompare(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	var revs [2]int32
	for i, k := range []string{"from", "to"} {
		v := r.URL.Query().Get(k)
		if v == "" {
			continue
		}
		if revs[i] = wikiRevNumber(v); revs[i] == 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`from` y `to` son números de versión de la página.")
			return
		}
	}
	cmp, err := a.wiki.Compare(r.Context(), wc.p, who, r.PathValue("slug"), revs[0], revs[1])
	if err != nil {
		a.failWiki(w, err)
		return
	}
	d := udiff.Make(r.Context(), wiki.DiffText(cmp.From.Body), wiki.DiffText(cmp.To.Body))
	if d.Busy {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas comparaciones a la vez. Vuelve a pedirla en unos segundos.")
		return
	}
	_, hidden := md.CopyableText(d.Text)
	okDiff(w, wikiCompareJSON{Slug: cmp.Page.Slug, From: int(cmp.From.Rev), To: int(cmp.To.Rev), Diff: d.Text, Added: d.Added, Removed: d.Removed,
		Compared: d.Compared(), HiddenText: hidden})
}

// ---- escritura ----

// wikiCurrent lee la página sobre la que se va a escribir y comprueba que sea la que leyó quien escribe (pageID) y la versión de
// la que partió. La dirección no basta: renombrada una, otra puede ocuparla con el mismo `rev`. Una dirección vieja no se
// sigue a ciegas: se dice cuál es la de ahora. Con falso ya contestó.
func (a *API) wikiCurrent(w http.ResponseWriter, r *http.Request, p store.Project, who wiki.Who, pageID string, base int) (wiki.Page, bool) {
	if base <= 0 || base > math.MaxInt32 {
		fail(w, http.StatusUnprocessableEntity, "base_required", "Di en `base_rev` la versión (`rev`) de la que partiste.")
		return wiki.Page{}, false
	}
	id, err := uuid.Parse(pageID)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "page_id_required", "Di en `page_id` el `id` de la página que leíste.")
		return wiki.Page{}, false
	}
	pg, moved, err := a.wiki.Get(r.Context(), p, who, r.PathValue("slug"))
	if err != nil && !errors.Is(err, wiki.ErrNotFound) {
		a.failWiki(w, err)
		return pg, false
	}
	if err != nil || moved != "" || pg.ID != id {
		a.wikiElsewhere(w, r, p, who, id, err)
		return pg, false
	}
	if int(pg.Rev) != base {
		failDetails(w, http.StatusConflict, "version_changed", wiki.ErrStale.Msg+" Ahora va por la revisión "+strconv.Itoa(int(pg.Rev))+": léela y repite sobre ella con ese `base_rev`.", map[string]any{"rev": pg.Rev})
		return pg, false
	}
	return pg, true
}

// wikiElsewhere contesta cuando en la dirección pedida no está la página id. gone es el fallo de leer esa dirección, si lo
// hubo. De una página borrada u oculta para quien pide no dice nada.
func (a *API) wikiElsewhere(w http.ResponseWriter, r *http.Request, p store.Project, who wiki.Who, id uuid.UUID, gone error) {
	now, err := a.wiki.SlugOfID(r.Context(), p, who, id)
	switch {
	case err == nil && now != r.PathValue("slug"):
		failDetails(w, http.StatusConflict, "page_moved", "La página cambió de dirección. No se guardó nada. Ahora está en «"+now+"»: léela allí y repite.", map[string]any{"slug": now})
	case err != nil && !errors.Is(err, wiki.ErrNotFound):
		a.failWiki(w, err)
	case gone != nil:
		a.failWiki(w, gone)
	default:
		failDetails(w, http.StatusConflict, "page_changed", "En esa dirección hay ahora otra página. No se guardó nada. Busca la tuya en la lista de la wiki y léela antes de repetir.", nil)
	}
}

// wikiSaved contesta con la página tal como quedó. La escritura ya está hecha: si no se puede releer, va su dirección.
func (a *API) wikiSaved(w http.ResponseWriter, r *http.Request, wc wikiCtx, who wiki.Who, slug string, status int) {
	out := wikiDocJSON{Slug: slug, URL: a.webURL(wc.base + "/wiki/" + slug)}
	if pg, moved, err := a.wiki.Get(r.Context(), wc.p, who, slug); err == nil && moved == "" {
		out = wikiDocJSON{ID: pg.ID.String(), Slug: pg.Slug, Title: pg.Title, Body: pg.Body, Rev: int(pg.Rev), UpdatedAt: pg.UpdatedAt, By: pg.By, ByKind: pg.ByKind,
			Note: pg.Note, Hidden: pg.Hidden, URL: a.webURL(wc.base + "/wiki/" + pg.Slug)}
		out.HiddenText = wikiHiddenSaved(r, pg)
	}
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

// wikiHiddenSaved es wikiHidden para la respuesta de una escritura, que ya está hecha y no puede fallar por memoria: si no hay
// hueco para pintar un texto largo, avisa por si acaso. Al volver a una versión o cambiar solo el título, el texto es de otro.
func wikiHiddenSaved(r *http.Request, pg wiki.Page) bool {
	if n := int64(len(pg.Body)); n > 16<<10 {
		release, free := tope.Heavy.TryLend(min(renderMemory+60*n, tope.Heavy.Max()))
		if !free {
			return true
		}
		defer release()
	}
	return wikiHidden(r, pg.Body, pg.Title, pg.Note)
}

func (a *API) wikiCreate(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	var in wikiCreateIn
	if !readWiki(w, r, &in) {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	slug, err := a.wiki.Create(r.Context(), wc.p, who, wiki.Draft{Title: in.Title, Body: in.Body, Note: in.Note})
	if err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiSaved(w, r, wc, who, slug, http.StatusCreated)
}

func (a *API) wikiEdit(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	var in wikiEditIn
	if !readWiki(w, r, &in) {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	cur, good := a.wikiCurrent(w, r, wc.p, who, in.PageID, in.BaseRev)
	if !good {
		return
	}
	d := wiki.Draft{Title: cur.Title, Body: cur.Body, Note: in.Note}
	if in.Title != nil {
		d.Title = *in.Title
	}
	if in.Body != nil {
		d.Body = *in.Body
	}
	if in.Append != nil {
		if in.Body != nil || strings.TrimSpace(*in.Append) == "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`append` es el texto que se añade al final: va solo, sin `body`.")
			return
		}
		d.Body = strings.TrimRight(cur.Body, "\n") + "\n\n" + *in.Append
	}
	if in.Section != "" {
		if in.Body == nil || in.Append != nil || len(in.Edits) > 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Con `section`, el texto nuevo del apartado va en `body`, sin `append` ni `edits`.")
			return
		}
		sec, good := wikiSectionOf(w, cur.Body, in.Section)
		if !good {
			return
		}
		d.Body = wikiReplaceSection(cur.Body, sec, *in.Body)
	}
	if len(in.Edits) > 0 {
		if d.Body, good = wikiEdited(w, cur.Body, in); !good {
			return
		}
	}
	slug, err := a.wiki.Save(r.Context(), wc.p, who, cur.Slug, wikiSeenOf(cur), d)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiSaved(w, r, wc, who, slug, http.StatusOK)
}

func (a *API) wikiRestore(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	var in wikiRestoreIn
	if !readWiki(w, r, &in) {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	cur, good := a.wikiCurrent(w, r, wc.p, who, in.PageID, in.BaseRev)
	if !good {
		return
	}
	if in.Rev <= 0 || in.Rev > math.MaxInt32 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`rev` es un número de versión de la página.")
		return
	}
	if err := a.wiki.Restore(r.Context(), wc.p, who, cur.Slug, wikiSeenOf(cur), int32(in.Rev)); err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiSaved(w, r, wc, who, cur.Slug, http.StatusOK)
}

func (a *API) wikiDelete(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	base, _ := strconv.Atoi(r.URL.Query().Get("base_rev"))
	cur, good := a.wikiCurrent(w, r, wc.p, who, r.URL.Query().Get("page_id"), base)
	if !good {
		return
	}
	if err := a.wiki.Delete(r.Context(), wc.p, who, cur.Slug, wikiSeenOf(cur), c.ip); err != nil {
		a.failWiki(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// wikiEdited es el texto que queda tras los edits de in sobre body. Con falso ya contestó.
func wikiEdited(w http.ResponseWriter, body string, in wikiEditIn) (string, bool) {
	switch {
	case in.Body != nil || in.Append != nil:
		fail(w, http.StatusUnprocessableEntity, "invalid", "`edits` cambia trozos de la página: va sin `body` y sin `append`.")
		return "", false
	case len(in.Edits) > maxCommitEdits:
		fail(w, http.StatusUnprocessableEntity, "too_many_edits", "Un guardado admite hasta "+strconv.Itoa(maxCommitEdits)+" cambios de texto: repártelos o manda la página entera en `body`.")
		return "", false
	}
	out, no := applyEditsIn(editInPage, body, in.Edits, wiki.MaxBody)
	if no != nil {
		fail(w, http.StatusUnprocessableEntity, no.code, no.msg+" No se guardó nada.")
		return "", false
	}
	return out, true
}

// wikiSectionOf es el apartado de body que se llama name. Con falso ya contestó.
func wikiSectionOf(w http.ResponseWriter, body, name string) (md.SourceSection, bool) {
	all := md.SourceSections(body)
	switch found := md.FindSection(all, name); len(found) {
	case 1:
		return found[0], true
	case 0:
		titles := []string{}
		for _, s := range all[:min(len(all), 40)] {
			titles = append(titles, s.Title)
		}
		msg := "La página no tiene ese apartado: di el texto de un encabezado con «#» o su ancla."
		if len(titles) == 0 {
			msg = "La página no tiene encabezados con «#»: no se puede ir por apartados."
		}
		failDetails(w, http.StatusNotFound, "section_not_found", msg, map[string]any{"sections": titles})
	default:
		fail(w, http.StatusUnprocessableEntity, "section_ambiguous", "Hay "+strconv.Itoa(len(found))+" apartados con ese título: di cuál con su ancla (el segundo acaba en «-1») o usa `edits`.")
	}
	return md.SourceSection{}, false
}

// wikiReplaceSection cambia el apartado sec de body por text. Si text no empieza con un encabezado de su nivel o superior,
// el que había se queda.
func wikiReplaceSection(body string, sec md.SourceSection, text string) string {
	text = strings.Trim(text, "\r\n")
	if h := md.SourceSections(text); len(h) == 0 || h[0].Start != 0 || h[0].Level > sec.Level {
		heading, _, _ := strings.Cut(body[sec.Start:sec.End], "\n")
		text = strings.TrimSuffix(strings.TrimRight(heading, "\r")+"\n\n"+text, "\n\n")
	}
	if rest := body[sec.End:]; rest != "" {
		return body[:sec.Start] + text + "\n\n" + rest
	}
	return body[:sec.Start] + text
}

// wikiSeenOf es la página ya comprobada por wikiCurrent, para que el servicio la vuelva a mirar con la fila bloqueada.
func wikiSeenOf(pg wiki.Page) wiki.Seen {
	return wiki.Seen{Page: pg.ID, Rev: pg.Rev, Title: pg.Title}
}

// ---- imágenes ----

func (a *API) wikiImageView(wc wikiCtx, i wiki.Image) wikiImageJSON {
	path := wiki.ImagePath(i.ID)
	return wikiImageJSON{ID: i.ID.String(), Name: i.Name, MIME: i.MIME, Bytes: i.Bytes, By: i.By, UploadedAt: i.At,
		Markdown: i.Markdown(), URL: a.webURL(wc.base + "/wiki/" + path)}
}

func (a *API) wikiImages(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	list, err := a.wiki.Images(r.Context(), wc.p, who)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiImageJSON, 0, len(list))
	for _, i := range list {
		out = append(out, a.wikiImageView(wc, i))
	}
	if pg, good := paginate(w, r, out, func(i wikiImageJSON) string { return i.ID }, seqKey); good {
		ok(w, pg)
	}
}

// wikiImageGet devuelve los bytes de una imagen a quien puede leer la wiki; una oculta no sale, como si no existiera.
func (a *API) wikiImageGet(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	mime, data, err := a.wiki.Image(r.Context(), wc.p, who, id)
	if errors.Is(err, wiki.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	if err != nil {
		a.failWiki(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	// Ni cachés compartidas ni copia en el navegador: el permiso se mira cada vez.
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	disposition := a.wiki.Attachment(r.Context(), wc.p, id, mime)
	if disposition == "" {
		disposition = "inline"
	}
	h.Set("Content-Disposition", disposition)
	_, _ = w.Write(data)
}

const badWikiImage = "El cuerpo es JSON con `content_base64`: una imagen de hasta 4 MB."

func (a *API) wikiImageUpload(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	// Antes de recibir nada: quien no puede editar no sube.
	access, err := a.wiki.Access(r.Context(), wc.p, who)
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		a.failWiki(w, err)
		return
	}
	if !subidas.OnlyType(r, "application/json") {
		w.Header().Set("Connection", "close")
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el cuerpo con Content-Type: application/json.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	pic, name, good := a.wikiPicture(w, r)
	if !good {
		return
	}
	wc, who, good = a.wikiNow(w, r, c, wc) // recibir y preparar pudo tardar
	if !good {
		return
	}
	id, err := a.wiki.AddImage(r.Context(), wc.p, who, name, pic)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiImageCreated(w, r, wc, who, id)
}

// wikiPicture recibe el cuerpo con ritmo y plazo, toma un hueco y recodifica la imagen. Con falso ya contestó.
func (a *API) wikiPicture(w http.ResponseWriter, r *http.Request) (gallery.Picture, string, bool) {
	var none gallery.Picture
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, maxWikiImageBody))
	if err != nil {
		w.Header().Set("Connection", "close")
		var tooLarge *http.MaxBytesError
		var busy *tope.MemoryError
		if errors.As(err, &busy) {
			failMemory(w, err)
		} else if errors.As(err, &tooLarge) {
			failTooBig(w, badWikiImage, "image_body", tooLarge.Limit)
		} else {
			fail(w, http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		}
		return none, "", false
	}
	defer got.Close()
	release, free := wikiUploads.Acquire(r.Context())
	if !free {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		return none, "", false
	}
	defer release()
	var in wikiImageIn
	if !decodeFrom(w, r, got, &in, bodyRules{strict: true}) {
		return none, "", false
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "content_base64 no es base64 válido.")
		return none, "", false
	}
	pic, err := gallery.PreparePicture(r.Context(), data)
	if err != nil {
		var upload gallery.UploadError
		var bad imaging.Error
		var mem *tope.MemoryError
		switch {
		case errors.Is(err, imaging.ErrBusy):
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		case errors.As(err, &upload):
			fail(w, http.StatusUnprocessableEntity, "invalid", upload.Error())
		case errors.As(err, &bad):
			fail(w, http.StatusUnprocessableEntity, "invalid", bad.Error())
		case errors.As(err, &mem):
			failMemory(w, err)
		default:
			a.failWiki(w, err)
		}
		return none, "", false
	}
	name := in.Name
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return pic, name, true
}

// wikiImageCreated contesta 201 con la imagen como quedó guardada (su nombre se limpia al guardar).
func (a *API) wikiImageCreated(w http.ResponseWriter, r *http.Request, wc wikiCtx, who wiki.Who, id uuid.UUID) {
	out := a.wikiImageView(wc, wiki.Image{ID: id, Name: "imagen"})
	if list, err := a.wiki.Images(r.Context(), wc.p, who); err == nil {
		for _, i := range list {
			if i.ID == id {
				out = a.wikiImageView(wc, i)
				break
			}
		}
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) wikiImageDelete(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	// Una imagen no va a la papelera: borrarla no tiene vuelta, y eso es de personas, también para la que subió el agente.
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar una imagen de la wiki no se deshace y lo hace una persona. Un agente puede pedírselo a quien responde por él.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	if err := a.wiki.DeleteImage(r.Context(), wc.p, who, id, c.ip); err != nil {
		if errors.Is(err, wiki.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
			return
		}
		a.failWiki(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
