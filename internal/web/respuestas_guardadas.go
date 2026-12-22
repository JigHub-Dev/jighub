package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/replies"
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

// RepliesPickerVM es el fragmento del selector del cuadro de comentario.
type RepliesPickerVM struct{ Rows []ReplyRow }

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

// repliesPicker devuelve el contenido del selector: lo pide el cuadro de comentario al abrirlo (hx-get). Solo lectura.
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
	vm := RepliesPickerVM{}
	for _, x := range list {
		vm.Rows = append(vm.Rows, replyRow(x))
	}
	noStore(w)
	s.render(w, r, http.StatusOK, repliesPickerList(vm))
}

func charsText(n, max int) string { return strconv.Itoa(n) + " de " + strconv.Itoa(max) }
