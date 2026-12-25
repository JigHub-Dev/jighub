package web

// Las pantallas de la wiki del proyecto (internal/wiki, docs/diseno/WIKI.md). Quién puede qué lo decide el servicio: aquí se
// arma cada página, se recibe lo escrito y, si algo no se puede guardar, se devuelve el formulario con lo que se escribió.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
	"jighub/internal/wiki"
)

func init() {
	vbase.AuditLabels[audit.WikiPageDelete] = "Borró una página de la wiki"
	vbase.AuditLabels[audit.WikiPageRestore] = "Restauró una página borrada de la wiki"
	vbase.AuditLabels[audit.WikiImageDelete] = "Borró una imagen de la wiki"
	vbase.AuditLabels[audit.WikiSettings] = "Cambió los ajustes de la wiki"
}

// wikiBodyLimit deja pasar una página de 256 KiB codificada en un formulario (hasta tres bytes por byte), con su título.
const wikiBodyLimit = 1 << 20

// isWikiPath: «/organización/proyecto/wiki…».
func isWikiPath(path string) bool {
	p := strings.Split(path, "/")
	return len(p) >= 4 && p[3] == "wiki"
}

// isWikiImages: la subida de una imagen, «/organización/proyecto/wiki/-/imagenes».
func isWikiImages(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 6 && p[3] == "wiki" && p[4] == "-" && p[5] == "imagenes"
}

func (s *Server) registerWiki(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/wiki", s.textGate(s.project(s.wikiIndex)))
	p.HandleFunc("GET /{org}/{proj}/wiki.atom", s.project(s.wikiAtom)) // wiki_feed.go
	p.HandleFunc("POST /{org}/{proj}/wiki", s.project(s.wikiCreate))
	p.HandleFunc("GET /{org}/{proj}/wiki/nueva", s.project(s.wikiNew))
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}", s.project(s.wikiShow))
	p.HandleFunc("POST /{org}/{proj}/wiki/{slug}", s.project(s.wikiSave))
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}/editar", s.project(s.wikiEdit))
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}/enlazan", s.project(s.wikiBacklinks))
	p.HandleFunc("POST /{org}/{proj}/wiki/{slug}/actualizar-enlaces", s.project(s.wikiRelink)) // wiki_actualizar.go
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}/historia", s.project(s.wikiHistory))
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}/version/{rev}", s.project(s.wikiVersion))
	p.HandleFunc("GET /{org}/{proj}/wiki/{slug}/comparar", s.project(s.wikiCompare))
	p.HandleFunc("POST /{org}/{proj}/wiki/{slug}/volver", s.project(s.wikiRestore))
	p.HandleFunc("POST /{org}/{proj}/wiki/{slug}/borrar", s.project(s.wikiDelete))
	p.HandleFunc("POST /{org}/{proj}/wiki/{slug}/fijar", s.project(s.wikiPin)) // wiki_fijar.go
	// «-» no es la dirección de ninguna página (md.WikiSlug nunca empieza por guion).
	p.HandleFunc("GET /{org}/{proj}/wiki/-/imagenes", s.project(s.wikiImages))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/imagenes", s.project(s.wikiImageUpload))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/imagen/{id}", s.project(s.wikiImage))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/imagen/{id}/borrar", s.project(s.wikiImageDelete))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/ajustes", s.project(s.wikiSettings))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/p/{number}", s.project(s.wikiByNumber))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/borradas", s.project(s.wikiTrash))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/enlaces", s.project(s.wikiLinks))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/cambios", s.project(s.wikiChanges))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/borradas/{id}/restaurar", s.project(s.wikiUndelete))
	s.registerWikiSuggestions(p) // wiki_sugerencias.go
}

// ---------- quién, errores y render ----------

func wikiWho(u *store.User) wiki.Who {
	if u == nil {
		return wiki.Who{Actor: authz.Anonymous()}
	}
	return wiki.Who{User: *u, Actor: authz.ActorOf(*u)}
}

func wikiBase(ref vbase.ProjectRef) string { return ref.Base() + "/wiki" }

// wikiProblem traduce un rechazo al código y el texto que se enseñan; ok false: fue un fallo nuestro.
func wikiProblem(w http.ResponseWriter, err error) (status int, msg string, ok bool) {
	var we *wiki.Error
	var ae *accounts.Error
	var full *quota.Exceeded
	switch {
	case errors.As(err, &we):
		return we.Status, we.Msg, true
	case errors.As(err, &ae):
		tope.SetRetryAfter(w.Header(), ae.Retry)
		return accounts.HTTPStatus(err), ae.Msg, true
	case errors.As(err, &full):
		return http.StatusPaymentRequired, full.Error(), true
	case errors.Is(err, md.ErrUnreadable):
		return http.StatusUnprocessableEntity, md.ErrUnreadable.Error(), true
	case errors.Is(err, md.ErrUnavailable):
		w.Header().Set("Retry-After", "5")
		return http.StatusServiceUnavailable, md.ErrUnavailable.Error(), true
	}
	return http.StatusServiceUnavailable, "Falló la base de datos. Vuelve a intentarlo en unos segundos.", false
}

func (s *Server) wikiFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, wiki.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if errors.Is(err, wiki.ErrLogin) && r.Method == http.MethodGet {
		s.toLogin(w, r)
		return
	}
	status, msg, ok := wikiProblem(w, err)
	if !ok {
		s.logErr(r, err)
	}
	s.fail(w, r, status, "No se puede", msg)
}

// wikiRender pinta el texto de una página; create hace que un enlace a la que falta lleve a escribirla.
func (s *Server) wikiRender(ctx context.Context, ref vbase.ProjectRef, who wiki.Who, body, prefix string, create bool) (string, error) {
	slugs, err := s.wiki.Slugs(ctx, ref.Project, who)
	if err != nil {
		return "", err
	}
	return s.wikiPaint(ctx, ref, slugs, body, prefix, create), nil
}

// wikiPaint es wikiRender con las direcciones ya leídas, para quien pinta varios textos en la misma página.
func (s *Server) wikiPaint(ctx context.Context, ref vbase.ProjectRef, slugs []string, body, prefix string, create bool) string {
	res := s.conv.NewResolver(ctx, convProject(ref), body)
	// Si no se pudo formatear, md devuelve el texto tal cual con su aviso: se enseña eso.
	html, _ := md.RenderRichWith([]byte(body), res, md.RichOptions{Ctx: ctx, IDPrefix: prefix, Wiki: &md.WikiLinks{Base: wikiBase(ref), Slugs: slugs, New: create}})
	return html
}

func (s *Server) wikiPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, title string, crumbs ...vbase.Crumb) vbase.Page {
	all := append([]vbase.Crumb{{Label: "Wiki", Href: wikiBase(ref)}}, crumbs...)
	return s.lite(w, r, ref, u, "wiki", title, all...)
}

// ---------- índice y lectura ----------

func (s *Server) wikiIndex(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	vm := vtrabajo.WikiIndexVM{Base: wikiBase(ref), Query: strings.TrimSpace(r.URL.Query().Get("q"))}
	if s.announceFeeds(ctx) {
		vm.Feed = wikiFeedHref(ref)
	}
	if utf8.RuneCountInString(vm.Query) > 100 || !utf8.ValidString(vm.Query) {
		vm.Query = ""
	}
	var err error
	if vm.Access, err = s.wiki.Access(ctx, ref.Project, who); err == nil {
		vm.MaintainersOnly, err = s.wiki.MaintainersOnly(ctx, ref.Project.ID)
	}
	if err == nil {
		if vm.Query != "" {
			vm.Hits, err = s.wiki.Search(ctx, ref.Project, who, vm.Query)
		} else {
			vm.Pages, err = s.wiki.List(ctx, ref.Project, who)
		}
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	if u != nil && vm.Access.Why != nil {
		vm.Why = vm.Access.Why.Error()
	}
	if u != nil {
		if vm.SuggestionsOn, err = s.wiki.SuggestionsOn(ctx, ref.Project.ID); err == nil {
			vm.OpenSuggestions, err = s.wiki.OpenSuggestions(ctx, ref.Project, who)
		}
		if err != nil {
			s.wikiFail(w, r, err)
			return
		}
		vm.Suggest = vm.SuggestionsOn && s.wikiMaySuggest(ctx, ref, u, vm.Access)
	}
	vm.Page = s.wikiPage(w, r, ref, u, "Wiki")
	if vm.Query == "" {
		vm.Page.Meta = s.metaWikiIndex(ref, u, vm.Pages) // al compartir el enlace (seo_compartir.go)
	}
	s.render(w, r, http.StatusOK, vtrabajo.WikiIndexView(vm))
}

func (s *Server) wikiShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who, slug := r.Context(), wikiWho(u), r.PathValue("slug")
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	doc, moved, err := s.wiki.Get(ctx, ref.Project, who, slug)
	switch {
	case errors.Is(err, wiki.ErrNotFound) && access.Edit && md.WikiSlug(slug) == slug && slug != "":
		vm := vtrabajo.WikiMissingVM{Base: wikiBase(ref), NewHref: wikiBase(ref) + "/nueva?titulo=" + url.QueryEscape(strings.ReplaceAll(slug, "-", " "))}
		vm.Page = s.wikiPage(w, r, ref, u, "Página sin escribir", vbase.Crumb{Label: slug})
		s.render(w, r, http.StatusNotFound, vtrabajo.WikiMissingView(vm))
		return
	case err != nil:
		s.wikiFail(w, r, err)
		return
	case moved != "":
		http.Redirect(w, r, wikiBase(ref)+"/"+moved, http.StatusFound)
		return
	}
	slugs, err := s.wiki.Slugs(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	html := s.wikiPaint(ctx, ref, slugs, doc.Body, "wiki-", access.Edit)
	vm := vtrabajo.WikiShowVM{Base: wikiBase(ref), Doc: doc, HTML: html, Index: wikiIndexOf(html), Access: access, LoggedIn: u != nil}
	vm.Saved = s.savedLater(ctx, ref, u, conv.SavedWikiPage, doc.Slug)
	vm.Menu = s.wikiExtraOf(ctx, ref, who, slugs, slug, "wiki-menu-", wikiMenuSlugs)
	vm.Footer = s.wikiExtraOf(ctx, ref, who, slugs, slug, "wiki-pie-", wikiFooterSlugs)
	vm.Suggest = !doc.Hidden && s.wikiMaySuggest(ctx, ref, u, access)
	vm.Page = s.wikiPage(w, r, ref, u, doc.Title, vbase.Crumb{Label: doc.Title})
	vm.Page.Meta = s.metaWiki(ref, u, doc) // al compartir el enlace (seo_compartir.go)
	s.render(w, r, http.StatusOK, vtrabajo.WikiShowView(vm))
}

func (s *Server) wikiByNumber(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	n, err := strconv.ParseInt(r.PathValue("number"), 10, 32)
	if err != nil {
		s.notFound(w, r)
		return
	}
	slug, err := s.wiki.SlugOf(r.Context(), ref.Project, wikiWho(u), int32(n))
	if errors.Is(err, wiki.ErrNotFound) {
		s.avisoSet(w, "info", "Esa página de la wiki se borró.")
		http.Redirect(w, r, wikiBase(ref), http.StatusSeeOther)
		return
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	http.Redirect(w, r, wikiBase(ref)+"/"+slug, http.StatusFound)
}

// ---------- escribir ----------

func (s *Server) wikiEditPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, status int, vm vtrabajo.WikiEditVM) {
	vm.Base = wikiBase(ref)
	vm.Action = vm.Base
	title, crumbs := "Página nueva", []vbase.Crumb{{Label: "Página nueva"}}
	if vm.Slug != "" {
		vm.Action = vm.Base + "/" + vm.Slug
		title, crumbs = "Editar "+vm.Title, []vbase.Crumb{{Label: vm.Title, Href: vm.Action}, {Label: "Editar"}}
	}
	vm.Page = s.wikiPage(w, r, ref, u, title, crumbs...)
	s.render(w, r, status, vtrabajo.WikiEditView(vm))
}

func (s *Server) wikiNew(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	title := strings.TrimSpace(r.URL.Query().Get("titulo"))
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > wiki.MaxTitle {
		title = ""
	}
	if slug := md.WikiSlug(title); slug != "" { // ya existe (o existió con ese nombre): se abre en vez de duplicarla
		_, moved, err := s.wiki.Get(ctx, ref.Project, who, slug)
		if err == nil {
			if moved == "" {
				moved = slug
			}
			http.Redirect(w, r, wikiBase(ref)+"/"+moved, http.StatusFound)
			return
		}
	}
	s.wikiEditPage(w, r, ref, u, http.StatusOK, vtrabajo.WikiEditVM{Title: title})
}

func (s *Server) wikiEdit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	doc, moved, err := s.wiki.Get(ctx, ref.Project, who, r.PathValue("slug"))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	if moved != "" {
		http.Redirect(w, r, wikiBase(ref)+"/"+moved+"/editar", http.StatusFound)
		return
	}
	s.wikiEditPage(w, r, ref, u, http.StatusOK, vtrabajo.WikiEditVM{Slug: doc.Slug, PageID: doc.ID, Title: doc.Title, TitleBase: doc.Title, Body: doc.Body, Rev: doc.Rev})
}

// wikiForm lee un formulario de la wiki; el cuerpo ya viene acotado (bodyLimit).
func (s *Server) wikiForm(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			s.fail(w, r, http.StatusRequestEntityTooLarge, "Es demasiado grande para enviarlo", "Vuelve atrás y divide la página en varias.")
			return false
		}
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return false
	}
	return true
}

func formRev(r *http.Request, k string) int32 {
	n, err := strconv.ParseInt(r.PostFormValue(k), 10, 32)
	if err != nil || n < 0 {
		return 0
	}
	return int32(n)
}

// wikiSeen es la página que dice el formulario que se tenía delante; lo que falte no coincide con ninguna.
func wikiSeen(r *http.Request) wiki.Seen {
	id, _ := uuid.Parse(r.PostFormValue("pagina"))
	return wiki.Seen{Page: id, Rev: formRev(r, "base"), Title: r.PostFormValue("titulo_base")}
}

// wikiDraft es lo escrito en el formulario, tal cual: el servicio lo comprueba.
func wikiDraft(r *http.Request) wiki.Draft {
	return wiki.Draft{Title: r.PostFormValue("titulo"), Body: r.PostFormValue("texto"), Note: r.PostFormValue("motivo")}
}

// wikiPreview devuelve el formulario con la vista previa. Pinta solo para quien puede editar.
func (s *Server) wikiPreview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, vm vtrabajo.WikiEditVM) {
	ctx, who := r.Context(), wikiWho(u)
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	if len(vm.Body) > wiki.MaxBody || !utf8.ValidString(vm.Body) {
		vm.Problem = wiki.ErrTooLong.Msg
		s.wikiEditPage(w, r, ref, u, http.StatusUnprocessableEntity, vm)
		return
	}
	if vm.Preview, err = s.wikiRender(ctx, ref, who, strings.ReplaceAll(vm.Body, "\r\n", "\n"), "vp-", false); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.wikiEditPage(w, r, ref, u, http.StatusOK, vm)
}

// wikiRefused devuelve el formulario con lo escrito y el porqué.
func (s *Server) wikiRefused(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, err error, vm vtrabajo.WikiEditVM) {
	status, msg, ok := wikiProblem(w, err)
	if !ok {
		s.logErr(r, err)
	}
	vm.Problem = msg
	s.wikiEditPage(w, r, ref, u, status, vm)
}

// wikiSigned vuelve a leer la sesión después de recibir el cuerpo: pudo cerrarse mientras llegaba.
func (s *Server) wikiSigned(r *http.Request) (wiki.Who, bool) {
	now, logged := s.currentUser(r)
	if !logged {
		return wiki.Who{}, false
	}
	return wikiWho(&now), true
}

const wikiSessionGone = "Tu sesión se cerró. No se guardó nada: entra en otra pestaña y vuelve a enviar este formulario."

func (s *Server) wikiCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	d := wikiDraft(r)
	vm := vtrabajo.WikiEditVM{Title: d.Title, Body: d.Body, Note: d.Note}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		vm.Problem = wikiSessionGone
		s.wikiEditPage(w, r, ref, u, http.StatusUnauthorized, vm)
		return
	}
	if r.PostFormValue("accion") == "vista" {
		s.wikiPreview(w, r, ref, u, vm)
		return
	}
	slug, err := s.wiki.Create(r.Context(), ref.Project, who, d)
	if err != nil {
		s.wikiRefused(w, r, ref, u, err, vm)
		return
	}
	s.avisoSet(w, "ok", "Página creada.")
	http.Redirect(w, r, wikiBase(ref)+"/"+slug, http.StatusSeeOther)
}

func (s *Server) wikiSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	ctx, slug := r.Context(), r.PathValue("slug")
	if md.WikiSlug(slug) != slug || slug == "" {
		s.notFound(w, r)
		return
	}
	d, seen := wikiDraft(r), wikiSeen(r)
	vm := vtrabajo.WikiEditVM{Slug: slug, PageID: seen.Page, Title: d.Title, TitleBase: seen.Title, Body: d.Body, Note: d.Note, Rev: seen.Rev}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		vm.Problem = wikiSessionGone
		s.wikiEditPage(w, r, ref, u, http.StatusUnauthorized, vm)
		return
	}
	if r.PostFormValue("accion") == "vista" {
		s.wikiPreview(w, r, ref, u, vm)
		return
	}
	// Tras un choque, quien revisó el cambio ajeno marca la casilla con la versión que vio: se guarda encima de esa y de ninguna otra.
	if reviewed := formRev(r, "revisada"); reviewed > 0 {
		seen.Rev = reviewed
	}
	to, err := s.wiki.Save(ctx, ref.Project, who, slug, seen, d)
	if errors.Is(err, wiki.ErrStale) || errors.Is(err, wiki.ErrNotFound) {
		s.wikiConflict(w, r, ref, u, who, vm, err)
		return
	}
	if err != nil {
		s.wikiRefused(w, r, ref, u, err, vm)
		return
	}
	msg := "Página guardada."
	if to != slug {
		msg = "Página guardada con dirección nueva; la anterior sigue llevando aquí. En «Qué enlaza aquí» puedes actualizar los enlaces de otras páginas."
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, wikiBase(ref)+"/"+to, http.StatusSeeOther)
}

// wikiConflict enseña, sin guardar nada, lo que hay ahora frente a lo que se escribió.
func (s *Server) wikiConflict(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, who wiki.Who, vm vtrabajo.WikiEditVM, cause error) {
	ctx := r.Context()
	// Se busca la página que la persona editaba, esté donde esté: la dirección enviada puede ser ya de otra.
	var doc wiki.Page
	slug, err := s.wiki.SlugOfID(ctx, ref.Project, who, vm.PageID)
	if err == nil {
		var moved string
		doc, moved, err = s.wiki.Get(ctx, ref.Project, who, slug)
		if err == nil && moved != "" {
			doc, _, err = s.wiki.Get(ctx, ref.Project, who, moved)
		}
	}
	if errors.Is(err, wiki.ErrNotFound) {
		vm.Slug, vm.PageID, vm.Rev = "", uuid.Nil, 0 // se borró u ocultó: el formulario queda para crearla de nuevo, con lo escrito
		vm.Problem = "La página se borró u ocultó mientras la editabas. No se guardó nada; tu texto sigue aquí."
		s.wikiEditPage(w, r, ref, u, http.StatusConflict, vm)
		return
	}
	if err != nil {
		s.wikiRefused(w, r, ref, u, err, vm)
		return
	}
	_, msg, _ := wikiProblem(w, cause)
	if doc.Slug != vm.Slug {
		msg = "Otra persona cambió el nombre de esta página mientras la editabas. No se guardó nada."
	}
	vm.Slug, vm.Problem, vm.Theirs = doc.Slug, msg, &doc
	// Sin esto, «guardar encima» devolvería el nombre viejo y desharía el que puso la otra persona sin decirlo.
	if vm.Title == vm.TitleBase {
		vm.Title = doc.Title
	}
	vm.TitleBase = doc.Title
	vm.Lines, vm.Added, vm.Removed, _ = diffOf(ctx, doc.Body, vbase.ToLF(vm.Body))
	s.wikiEditPage(w, r, ref, u, http.StatusConflict, vm)
}

func (s *Server) wikiDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	slug := r.PathValue("slug")
	if md.WikiSlug(slug) != slug || slug == "" {
		s.notFound(w, r)
		return
	}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if r.PostFormValue("confirmo") != "si" {
		s.avisoSet(w, "aviso", "Marca la casilla para borrar la página.")
		http.Redirect(w, r, wikiBase(ref)+"/"+slug+"/editar", http.StatusSeeOther)
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		s.toLogin(w, r)
		return
	}
	if err := s.wiki.Delete(r.Context(), ref.Project, who, slug, wikiSeen(r), clientIP(r)); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Página borrada. Se puede restaurar desde «Borradas», en la wiki.")
	http.Redirect(w, r, wikiBase(ref), http.StatusSeeOther)
}

// ---------- historia ----------

func (s *Server) wikiHistory(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who, slug := r.Context(), wikiWho(u), r.PathValue("slug")
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("antes"), 10, 32)
	doc, versions, next, err := s.wiki.History(ctx, ref.Project, who, slug, int32(max(before, 0)))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiHistoryVM{Base: wikiBase(ref), Doc: doc, Versions: versions, Next: next, Access: access, LoggedIn: u != nil}
	vm.Page = s.wikiPage(w, r, ref, u, "Historia de "+doc.Title, vbase.Crumb{Label: doc.Title, Href: vm.Base + "/" + doc.Slug}, vbase.Crumb{Label: "Historia"})
	s.render(w, r, http.StatusOK, vtrabajo.WikiHistoryView(vm))
}

func (s *Server) wikiVersion(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	rev, err := strconv.ParseInt(r.PathValue("rev"), 10, 32)
	if err != nil {
		s.notFound(w, r)
		return
	}
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	doc, v, err := s.wiki.Version(ctx, ref.Project, who, r.PathValue("slug"), int32(rev))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiVersionVM{Base: wikiBase(ref), Doc: doc, Version: v, Access: access}
	if v.Kept {
		if vm.HTML, err = s.wikiRender(ctx, ref, who, v.Body, "wiki-", false); err != nil {
			s.wikiFail(w, r, err)
			return
		}
	}
	vm.Page = s.wikiPage(w, r, ref, u, "Versión de "+doc.Title, vbase.Crumb{Label: doc.Title, Href: vm.Base + "/" + doc.Slug},
		vbase.Crumb{Label: "Historia", Href: vm.Base + "/" + doc.Slug + "/historia"}, vbase.Crumb{Label: "Versión"})
	s.render(w, r, http.StatusOK, vtrabajo.WikiVersionView(vm))
}

func (s *Server) wikiCompare(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who, slug := r.Context(), wikiWho(u), r.PathValue("slug")
	q := r.URL.Query()
	// Sin «a», la vigente; sin «de», la anterior a «a».
	number := func(k string) (int32, bool) {
		if q.Get(k) == "" {
			return 0, true
		}
		n, err := strconv.ParseInt(q.Get(k), 10, 32)
		return int32(n), err == nil && n > 0
	}
	from, ok1 := number("de")
	to, ok2 := number("a")
	if !ok1 || !ok2 {
		s.notFound(w, r)
		return
	}
	if from > 0 && to > 0 {
		from, to = min(from, to), max(from, to) // siempre de la más vieja a la más nueva
	}
	c, err := s.wiki.Compare(ctx, ref.Project, who, slug, from, to)
	if err != nil && !errors.Is(err, wiki.ErrGone) {
		s.wikiFail(w, r, err)
		return
	}
	doc := c.Page
	vm := vtrabajo.WikiCompareVM{Base: wikiBase(ref), Doc: doc, From: c.From, To: c.To, Missing: err != nil}
	if !vm.Missing {
		vm.Lines, vm.Added, vm.Removed, _ = diffOf(ctx, c.From.Body, c.To.Body)
	}
	vm.Page = s.wikiPage(w, r, ref, u, "Comparar versiones de "+doc.Title, vbase.Crumb{Label: doc.Title, Href: vm.Base + "/" + doc.Slug},
		vbase.Crumb{Label: "Historia", Href: vm.Base + "/" + doc.Slug + "/historia"}, vbase.Crumb{Label: "Comparar"})
	s.render(w, r, http.StatusOK, vtrabajo.WikiCompareView(vm))
}

func (s *Server) wikiRestore(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	slug := r.PathValue("slug")
	if md.WikiSlug(slug) != slug || slug == "" {
		s.notFound(w, r)
		return
	}
	who, ok := s.wikiSigned(r)
	if u == nil || !ok {
		s.toLogin(w, r)
		return
	}
	if err := s.wiki.Restore(r.Context(), ref.Project, who, slug, wikiSeen(r), formRev(r, "rev")); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Se guardó una versión nueva con ese texto.")
	http.Redirect(w, r, wikiBase(ref)+"/"+slug, http.StatusSeeOther)
}

// ---------- ajuste e imágenes ----------

func (s *Server) wikiSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	who, ok := s.wikiSigned(r)
	if u == nil || !ok {
		s.toLogin(w, r)
		return
	}
	if err := s.wiki.SetMaintainersOnly(r.Context(), ref.Project, who, r.PostFormValue("solo") == "1", clientIP(r)); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Guardado.")
	http.Redirect(w, r, wikiBase(ref), http.StatusSeeOther)
}

func (s *Server) wikiImages(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	list, err := s.wiki.Images(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiImagesVM{Base: wikiBase(ref), Upload: access.Edit}
	if s.canModerate(ctx, u, ref) {
		if vm.Hidden, err = s.wiki.HiddenImages(ctx, ref.Project, who); err != nil {
			s.wikiFail(w, r, err)
			return
		}
	}
	for _, i := range list {
		mine := u != nil && i.ByID != nil && *i.ByID == u.ID
		vm.Images = append(vm.Images, vtrabajo.WikiImageRow{Image: i, Src: vm.Base + "/" + wiki.ImagePath(i.ID),
			Snippet: i.Markdown(), Delete: !ref.Project.ArchivedAt.Valid && (mine && access.Edit || access.Moderator), Hide: s.canModerate(ctx, u, ref), Report: !mine})
	}
	vm.Page = s.wikiPage(w, r, ref, u, "Imágenes de la wiki", vbase.Crumb{Label: "Imágenes"})
	s.render(w, r, http.StatusOK, vtrabajo.WikiImagesView(vm))
}

func (s *Server) wikiImageUpload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, to := r.Context(), wikiBase(ref)+"/-/imagenes"
	if u == nil {
		s.toLogin(w, r)
		return
	}
	// Antes de recibir nada: quien no puede editar no sube.
	access, err := s.wiki.Access(ctx, ref.Project, wikiWho(u))
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	done, ok := s.receiveImage(w, r, to, coverBodyLimit)
	if !ok {
		return
	}
	defer done()
	refuse := func(msg string) { s.finish(w, r, to, errString(msg), "") }
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			refuse(gallery.ErrTooBig.Error())
			return
		}
		refuse("No entendimos ese formulario. Recarga la página e inténtalo otra vez.")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	f, head, err := r.FormFile("imagen")
	if err != nil {
		refuse(gallery.ErrEmpty.Error())
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gallery.MaxUploadBytes+1))
	if err != nil {
		refuse(gallery.ErrBroken.Error())
		return
	}
	pic, err := gallery.PreparePicture(ctx, data)
	if err != nil {
		s.finish(w, r, to, imageError(err), "")
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		s.toLogin(w, r)
		return
	}
	name := head.Filename
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	if _, err := s.wiki.AddImage(ctx, ref.Project, who, name, pic); err != nil {
		status, msg, ok := wikiProblem(w, err)
		if !ok {
			s.logErr(r, err)
		}
		s.fail(w, r, status, "No se guardó la imagen", msg)
		return
	}
	s.finish(w, r, to, nil, "Imagen subida. Copia su línea en la página donde la quieras.")
}

func (s *Server) wikiImage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	mime, data, err := s.wiki.Image(r.Context(), ref.Project, wikiWho(u), id)
	if errors.Is(err, wiki.ErrNotFound) && s.canModerate(r.Context(), u, ref) { // quien modera sigue viendo la oculta
		mime, data, err = s.wiki.HiddenImage(r.Context(), ref.Project, wikiWho(u), id)
	}
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", `inline; filename="imagen"`)
	h.Set("Cache-Control", coverCache) // cada vista vuelve a pasar por el permiso
	h.Set("ETag", `"`+id.String()+`"`)
	if d := s.wiki.Attachment(r.Context(), ref.Project, id, mime); d != "" { // como un adjunto de issue: nunca para verlo
		h.Set("Content-Disposition", d)
		h.Set("Cache-Control", "private, no-store")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *Server) wikiImageDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	who, ok := s.wikiSigned(r)
	if u == nil || !ok {
		s.toLogin(w, r)
		return
	}
	if err := s.wiki.DeleteImage(r.Context(), ref.Project, who, id, clientIP(r)); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	s.finish(w, r, wikiBase(ref)+"/-/imagenes", nil, "Imagen borrada.")
}
