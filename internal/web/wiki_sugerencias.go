package web

// Las sugerencias a la wiki (internal/wiki/sugerencias.go): quien no la edita propone, quien mantiene acepta o rechaza. Quién
// puede qué lo decide el servicio; aquí se arman las pantallas y se reciben los formularios.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/store"
	"jighub/internal/wiki"
)

func (s *Server) registerWikiSuggestions(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/wiki/-/sugerencias", s.project(s.wikiSuggestions))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/sugerir", s.project(s.wikiSuggestForm))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/sugerir", s.project(s.wikiSuggestPost))
	p.HandleFunc("GET /{org}/{proj}/wiki/-/sugerencias/{n}", s.project(s.wikiSuggestionShow))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/sugerencias/{n}/aceptar", s.project(s.wikiSuggestionAccept))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/sugerencias/{n}/rechazar", s.project(s.wikiSuggestionReject))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/sugerencias/{n}/retirar", s.project(s.wikiSuggestionWithdraw))
	p.HandleFunc("POST /{org}/{proj}/wiki/-/ajustes-sugerencias", s.project(s.wikiSuggestSettings))
}

type wikiSuggestionsVM struct {
	Page      Page
	Base      string
	Rows      []wiki.Suggestion
	Maintains bool
	Suggest   bool
}

type wikiSuggestVM struct {
	Page      Page
	Base      string
	Slug      string // vacía: página nueva
	PageTitle string
	Rev       int32
	Title     string
	Body      string
	Note      string
	Problem   string
	Preview   string
}

type wikiSuggestionVM struct {
	Page      Page
	Base      string
	S         wiki.Suggestion
	Maintains bool
	Lines     []DiffLine
	Added     int
	Removed   int
	HTML      string
}

// wikiSuggestionErasable dice si quien mira puede retirar la sugerencia o borrar su texto.
func wikiSuggestionErasable(vm wikiSuggestionVM) bool {
	switch vm.S.State {
	case wiki.SuggestionOpen:
		return vm.S.Mine
	case wiki.SuggestionRejected:
		return (vm.S.Mine || vm.Maintains) && (vm.S.Body != "" || vm.S.Withheld)
	}
	return false
}

// wikiMaySuggest dice si se le ofrece sugerir a quien mira.
func (s *Server) wikiMaySuggest(ctx context.Context, ref ProjectRef, u *store.User, access wiki.Access) bool {
	return u != nil && !access.Edit && s.wiki.CanSuggest(ctx, ref.Project, wikiWho(u)) == nil
}

func (s *Server) wikiSuggestionFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, wiki.ErrNoSuggestion) {
		s.notFound(w, r)
		return
	}
	if errors.Is(err, wiki.ErrSuggestLogin) && r.Method == http.MethodGet {
		s.toLogin(w, r)
		return
	}
	s.wikiFail(w, r, err)
}

func (s *Server) wikiSuggestions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	if u == nil {
		s.toLogin(w, r)
		return
	}
	vm := wikiSuggestionsVM{Base: wikiBase(ref)}
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err == nil {
		vm.Maintains, err = s.wiki.Maintains(ctx, ref.Project, who)
	}
	if err == nil {
		vm.Rows, err = s.wiki.Suggestions(ctx, ref.Project, who, "")
	}
	if err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	vm.Suggest = s.wikiMaySuggest(ctx, ref, u, access)
	vm.Page = s.wikiPage(w, r, ref, u, "Sugerencias a la wiki", Crumb{Label: "Sugerencias"})
	s.render(w, r, http.StatusOK, wikiSuggestionsView(vm))
}

func (s *Server) wikiSuggestPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, status int, vm wikiSuggestVM) {
	vm.Base = wikiBase(ref)
	vm.Page = s.wikiPage(w, r, ref, u, "Sugerir un cambio", Crumb{Label: "Sugerir"})
	s.render(w, r, status, wikiSuggestView(vm))
}

func (s *Server) wikiSuggestForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	if u == nil {
		s.toLogin(w, r)
		return
	}
	slug := r.URL.Query().Get("pagina")
	err := s.wiki.CanSuggest(ctx, ref.Project, who)
	if errors.Is(err, wiki.ErrCanEdit) { // quien edita no sugiere: va a editar
		to := wikiBase(ref) + "/nueva"
		if _, moved, gerr := s.wiki.Get(ctx, ref.Project, who, slug); slug != "" && gerr == nil {
			if moved != "" {
				slug = moved
			}
			to = wikiBase(ref) + "/" + slug + "/editar"
		}
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	if err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	var vm wikiSuggestVM
	if slug != "" {
		doc, moved, err := s.wiki.Get(ctx, ref.Project, who, slug)
		if err == nil && moved != "" {
			doc, _, err = s.wiki.Get(ctx, ref.Project, who, moved)
		}
		if err != nil {
			s.wikiSuggestionFail(w, r, err)
			return
		}
		vm = wikiSuggestVM{Slug: doc.Slug, PageTitle: doc.Title, Rev: doc.Rev, Title: doc.Title, Body: doc.Body}
	}
	s.wikiSuggestPage(w, r, ref, u, http.StatusOK, vm)
}

func (s *Server) wikiSuggestPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	d := wikiDraft(r)
	vm := wikiSuggestVM{Slug: r.PostFormValue("pagina"), Rev: formRev(r, "base"), Title: d.Title, Body: d.Body, Note: d.Note}
	vm.PageTitle = vm.Title
	who, ok := s.wikiSigned(r)
	if !ok {
		vm.Problem = wikiSessionGone
		s.wikiSuggestPage(w, r, ref, u, http.StatusUnauthorized, vm)
		return
	}
	if err := s.wiki.CanSuggest(ctx, ref.Project, who); err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	if vm.Slug != "" {
		if doc, _, err := s.wiki.Get(ctx, ref.Project, who, vm.Slug); err == nil && doc.Title != "" {
			vm.PageTitle = doc.Title
		}
	}
	if r.PostFormValue("accion") == "vista" {
		if len(vm.Body) > wiki.MaxBody || !utf8.ValidString(vm.Body) {
			vm.Problem = wiki.ErrTooLong.Msg
			s.wikiSuggestPage(w, r, ref, u, http.StatusUnprocessableEntity, vm)
			return
		}
		html, err := s.wikiRender(ctx, ref, who, strings.ReplaceAll(vm.Body, "\r\n", "\n"), "vp-", false)
		if err != nil {
			s.wikiSuggestionFail(w, r, err)
			return
		}
		vm.Preview = html
		s.wikiSuggestPage(w, r, ref, u, http.StatusOK, vm)
		return
	}
	n, err := s.wiki.Suggest(ctx, ref.Project, who, vm.Slug, vm.Rev, d)
	if err != nil {
		status, msg, ok := wikiProblem(w, err)
		if !ok {
			s.logErr(r, err)
		}
		vm.Problem = msg
		s.wikiSuggestPage(w, r, ref, u, status, vm)
		return
	}
	s.avisoSet(w, "ok", "Sugerencia enviada. Quien mantiene el proyecto la mirará.")
	http.Redirect(w, r, wikiSuggestionHref(wikiBase(ref), n), http.StatusSeeOther)
}

// wikiSuggestionNumber lee el número de la dirección.
func wikiSuggestionNumber(r *http.Request) (int32, bool) {
	n, err := strconv.ParseInt(r.PathValue("n"), 10, 32)
	return int32(n), err == nil && n > 0
}

func (s *Server) wikiSuggestionShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	if u == nil {
		s.toLogin(w, r)
		return
	}
	n, ok := wikiSuggestionNumber(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	v, err := s.wiki.Suggestion(ctx, ref.Project, who, n)
	if err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	vm := wikiSuggestionVM{Base: wikiBase(ref), S: v}
	if vm.Maintains, err = s.wiki.Maintains(ctx, ref.Project, who); err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	if ref.Project.ArchivedAt.Valid {
		vm.Maintains = false
	}
	if v.Body != "" {
		vm.Lines, vm.Added, vm.Removed, _ = diffOf(ctx, v.Current, v.Body)
		if vm.HTML, err = s.wikiRender(ctx, ref, who, v.Body, "sug-", false); err != nil {
			s.wikiSuggestionFail(w, r, err)
			return
		}
	}
	title := "Sugerencia " + strconv.Itoa(int(n))
	vm.Page = s.wikiPage(w, r, ref, u, title, Crumb{Label: "Sugerencias", Href: vm.Base + "/-/sugerencias"}, Crumb{Label: title})
	s.render(w, r, http.StatusOK, wikiSuggestionView(vm))
}

// wikiSuggestionPost es lo común a resolver y retirar: formulario, sesión y número.
func (s *Server) wikiSuggestionPost(w http.ResponseWriter, r *http.Request, u *store.User) (wiki.Who, int32, bool) {
	if !s.formOrFail(w, r) {
		return wiki.Who{}, 0, false
	}
	n, ok := wikiSuggestionNumber(r)
	if !ok {
		s.notFound(w, r)
		return wiki.Who{}, 0, false
	}
	who, signed := s.wikiSigned(r)
	if u == nil || !signed {
		s.toLogin(w, r)
		return wiki.Who{}, 0, false
	}
	return who, n, true
}

func (s *Server) wikiSuggestionAccept(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	who, n, ok := s.wikiSuggestionPost(w, r, u)
	if !ok {
		return
	}
	to, err := s.wiki.Accept(r.Context(), ref.Project, who, n, formRev(r, "base"), r.PostFormValue("reemplazar") == "1")
	if err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Sugerencia aceptada: ya es la versión de la página.")
	http.Redirect(w, r, wikiBase(ref)+"/"+to, http.StatusSeeOther)
}

func (s *Server) wikiSuggestionReject(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	who, n, ok := s.wikiSuggestionPost(w, r, u)
	if !ok {
		return
	}
	if err := s.wiki.Reject(r.Context(), ref.Project, who, n, r.PostFormValue("motivo")); err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Sugerencia rechazada.")
	http.Redirect(w, r, wikiBase(ref)+"/-/sugerencias", http.StatusSeeOther)
}

func (s *Server) wikiSuggestionWithdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	who, n, ok := s.wikiSuggestionPost(w, r, u)
	if !ok {
		return
	}
	if err := s.wiki.Withdraw(r.Context(), ref.Project, who, n); err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Texto borrado.")
	http.Redirect(w, r, wikiSuggestionHref(wikiBase(ref), n), http.StatusSeeOther)
}

func (s *Server) wikiSuggestSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	who, ok := s.wikiSigned(r)
	if u == nil || !ok {
		s.toLogin(w, r)
		return
	}
	if err := s.wiki.SetSuggestions(r.Context(), ref.Project, who, r.PostFormValue("sugerencias") == "1", clientIP(r)); err != nil {
		s.wikiSuggestionFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", "Guardado.")
	http.Redirect(w, r, wikiBase(ref), http.StatusSeeOther)
}
