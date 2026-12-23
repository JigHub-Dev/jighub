package web

import (
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/replies"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Respuestas guardadas (docs/ISSUES.md, «Respuestas guardadas»): Ajustes → Respuestas administra los textos de la persona y el
// cuadro de comentario de issues y propuestas los ofrece en un selector que se pide al abrirlo (fragmento sin shell).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /ajustes/respuestas", s.acct(s.repliesView))
		g.HandleFunc("POST /ajustes/respuestas", s.acct(s.replyCreate))
		g.HandleFunc("GET /ajustes/respuestas/selector", s.acct(s.repliesPicker))
		g.HandleFunc("POST /ajustes/respuestas/{id}", s.acct(s.replyEdit))
		g.HandleFunc("POST /ajustes/respuestas/{id}/borrar", s.acct(s.replyDelete))
	})
}

// ReplyRow es una respuesta guardada en la pantalla.
type ReplyRow struct {
	ID      string
	Title   string
	Body    string
	Preview string // la primera línea, recortada
	Chars   int
}

// RepliesVM es Ajustes → Respuestas. Title y Body devuelven lo escrito cuando el formulario nuevo falló, para no perderlo.
type RepliesVM struct {
	Page
	Rows      []ReplyRow
	Max       int
	MaxTitle  int
	MaxBody   int
	Full      bool
	NewTitle  string
	NewBody   string
	NewError  string
	EditError map[string]string // id de la respuesta -> motivo del último intento fallido
}

// RepliesPickerVM es el fragmento del selector del cuadro de comentario: lo de la persona y, al comentar en un proyecto, sus
// plantillas y las de su organización, con las variables puestas.
type RepliesPickerVM struct {
	Rows         []ReplyRow
	Project, Org []ReplyRow
	// ProjectHref y OrgHref son dónde se ven y administran; vacíos si no hay nada que enseñar ahí.
	ProjectHref, OrgHref string
}

func replyRow(r replies.Reply) ReplyRow {
	first, _, _ := strings.Cut(r.Body, "\n")
	first = strings.TrimSpace(first)
	if utf8.RuneCountInString(first) > 70 {
		first = string([]rune(first)[:69]) + "…"
	}
	return ReplyRow{ID: r.ID.String(), Title: r.Title, Body: r.Body, Preview: first, Chars: utf8.RuneCountInString(r.Body)}
}

// canReplies decide con Can(); una sesión de persona siempre puede con lo suyo.
func (s *Server) canReplies(r *http.Request, u store.User) bool {
	return s.authz.Can(r.Context(), authz.ActorOf(u), authz.UserReplies, authz.UserRes(u.ID))
}

func replyMessage(err error) string {
	switch {
	case errors.Is(err, replies.ErrTitle), errors.Is(err, replies.ErrBody), errors.Is(err, replies.ErrTaken), errors.Is(err, replies.ErrLimit), errors.Is(err, replies.ErrNotFound):
		return err.Error()
	}
	return ""
}

func (s *Server) repliesVM(w http.ResponseWriter, r *http.Request, u store.User) (RepliesVM, bool) {
	vm := RepliesVM{
		Page: s.pageFor(w, r, u, "Respuestas guardadas", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Respuestas"}),
		Max:  replies.MaxPerUser, MaxTitle: replies.MaxTitle, MaxBody: replies.MaxBody,
	}
	list, err := replies.New(s.q).List(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus respuestas guardadas", err.Error())
		return vm, false
	}
	for _, x := range list {
		vm.Rows = append(vm.Rows, replyRow(x))
	}
	vm.Full = len(vm.Rows) >= replies.MaxPerUser
	return vm, true
}

func (s *Server) repliesView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.canReplies(r, u) {
		s.notFound(w, r)
		return
	}
	vm, ok := s.repliesVM(w, r, u)
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, repliesPage(vm))
}

// replyCreate: «Guardar respuesta». Si falla, vuelve a pintar la pantalla con lo escrito y el motivo junto al campo.
func (s *Server) replyCreate(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.canReplies(r, u) {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	title, body := r.PostFormValue("titulo"), r.PostFormValue("texto")
	_, err := replies.New(s.q).Create(r.Context(), u.ID, title, body)
	if err == nil {
		s.avisoSet(w, "ok", "Respuesta guardada.")
		http.Redirect(w, r, "/ajustes/respuestas", http.StatusSeeOther)
		return
	}
	msg := replyMessage(err)
	if msg == "" {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar la respuesta", err.Error())
		return
	}
	vm, ok := s.repliesVM(w, r, u)
	if !ok {
		return
	}
	vm.NewTitle, vm.NewBody, vm.NewError = title, body, msg
	noStore(w)
	s.render(w, r, http.StatusUnprocessableEntity, repliesPage(vm))
}

// replyEdit: «Guardar cambios» de una respuesta.
func (s *Server) replyEdit(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.canReplies(r, u) {
		s.notFound(w, r)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	title, body := r.PostFormValue("titulo"), r.PostFormValue("texto")
	_, err = replies.New(s.q).Update(r.Context(), u.ID, id, title, body)
	switch {
	case err == nil:
		s.avisoSet(w, "ok", "Respuesta guardada.")
		http.Redirect(w, r, "/ajustes/respuestas", http.StatusSeeOther)
	case errors.Is(err, replies.ErrNotFound):
		s.avisoSet(w, "aviso", "Esa respuesta ya no existe.")
		http.Redirect(w, r, "/ajustes/respuestas", http.StatusSeeOther)
	case replyMessage(err) != "":
		vm, ok := s.repliesVM(w, r, u)
		if !ok {
			return
		}
		vm.EditError = map[string]string{id.String(): replyMessage(err)}
		for i := range vm.Rows { // lo escrito se queda en el formulario de esa fila
			if vm.Rows[i].ID == id.String() {
				vm.Rows[i].Title, vm.Rows[i].Body = title, body
			}
		}
		noStore(w)
		s.render(w, r, http.StatusUnprocessableEntity, repliesPage(vm))
	default:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar la respuesta", err.Error())
	}
}

func (s *Server) replyDelete(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.canReplies(r, u) {
		s.notFound(w, r)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	switch err = replies.New(s.q).Delete(r.Context(), u.ID, id); {
	case err == nil:
		s.avisoSet(w, "ok", "Respuesta borrada.")
	case errors.Is(err, replies.ErrNotFound):
		s.avisoSet(w, "aviso", "Esa respuesta ya no existe.")
	default:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos borrar la respuesta", err.Error())
		return
	}
	http.Redirect(w, r, "/ajustes/respuestas", http.StatusSeeOther)
}

// repliesPicker devuelve el contenido del selector: lo pide el cuadro de comentario al abrirlo (hx-get). Solo lectura. Con
// ?en=org/proyecto trae también las plantillas compartidas y pone las variables ({autor}, {yo}, {proyecto}, {numero}); la isla
// del diff lo pide como JSON.
func (s *Server) repliesPicker(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.canReplies(r, u) {
		s.notFound(w, r)
		return
	}
	list, err := replies.New(s.q).List(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus respuestas guardadas", err.Error())
		return
	}
	q := r.URL.Query()
	vars := replies.Vars{Me: u.Handle, Author: q.Get("autor")}
	if n, err := strconv.ParseUint(q.Get("n"), 10, 32); err == nil && n > 0 {
		vars.Number = strconv.FormatUint(n, 10)
	}
	vm := RepliesPickerVM{}
	shared, err := s.pickerShared(r, u, q.Get("en"), &vars, &vm)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las plantillas del proyecto", err.Error())
		return
	}
	for _, x := range list {
		x.Body = replies.Fill(x.Body, vars)
		vm.Rows = append(vm.Rows, replyRow(x))
	}
	for _, x := range shared {
		row := replyRow(replies.Reply{ID: x.ID, Title: x.Title, Body: replies.Fill(x.Body, vars)})
		if x.Project {
			vm.Project = append(vm.Project, row)
		} else {
			vm.Org = append(vm.Org, row)
		}
	}
	noStore(w)
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusOK, pickerJSON(vm))
		return
	}
	s.render(w, r, http.StatusOK, repliesPickerList(vm))
}

// pickerShared lee las plantillas que u ve al comentar en «org/proyecto». La dirección del selector no lleva la organización:
// se fija aquí (rls.go). Un proyecto que no existe o que no ve no añade nada.
func (s *Server) pickerShared(r *http.Request, u store.User, en string, vars *replies.Vars, vm *RepliesPickerVM) ([]replies.Shared, error) {
	orgSlug, projSlug, found := strings.Cut(en, "/")
	if !found {
		return nil, nil
	}
	org, err := s.q.GetOrgBySlug(r.Context(), orgSlug)
	if err != nil {
		return nil, ignoreNoRows(err)
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: projSlug})
	if err != nil {
		return nil, ignoreNoRows(err)
	}
	actor := authz.ActorOf(u)
	if !s.authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return nil, nil
	}
	vars.Project = org.Slug + "/" + p.Slug
	list, err := replies.New(s.q).Visible(ctx, s.authz, actor, p)
	if err != nil {
		return nil, err
	}
	ref := ProjectRef{Org: org, Project: p}
	if s.authz.Member(ctx, actor, authz.ProjectRes(p)) {
		vm.ProjectHref = ref.Base() + "/ajustes/plantillas-de-respuesta"
	}
	if role, err := s.authz.OrgRole(ctx, actor, org.ID); err == nil && role != authz.RoleNone {
		vm.OrgHref = "/orgs/" + org.Slug + "/plantillas-de-respuesta"
	}
	return list, nil
}

func ignoreNoRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

type pickerReplyJSON struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Group string `json:"group"`
}

func pickerJSON(vm RepliesPickerVM) map[string][]pickerReplyJSON {
	out := []pickerReplyJSON{}
	for _, g := range []struct {
		name string
		rows []ReplyRow
	}{{"Tuyas", vm.Rows}, {"Del proyecto", vm.Project}, {"De la organización", vm.Org}} {
		for _, x := range g.rows {
			out = append(out, pickerReplyJSON{Title: x.Title, Text: x.Body, Group: g.name})
		}
	}
	return map[string][]pickerReplyJSON{"replies": out}
}

// replyPickerURL es de dónde pide un cuadro de comentario sus respuestas, con las variables de su conversación: el proyecto, el
// número con que acaba la dirección de la conversación y quién la abrió.
func replyPickerURL(projectBase, convBase, author string) string {
	q := url.Values{"en": {strings.TrimPrefix(projectBase, "/")}}
	if n := path.Base(convBase); n != "" {
		if _, err := strconv.ParseUint(n, 10, 32); err == nil {
			q.Set("n", n)
		}
	}
	if author != "" {
		q.Set("autor", author)
	}
	return "/ajustes/respuestas/selector?" + q.Encode()
}

func charsText(n, max int) string { return strconv.Itoa(n) + " de " + strconv.Itoa(max) }
