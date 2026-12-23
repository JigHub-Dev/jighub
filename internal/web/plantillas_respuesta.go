package web

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/replies"
	"jighub/internal/store"
)

// Plantillas de respuesta de un proyecto (/{org}/{proj}/ajustes/plantillas-de-respuesta) y de una organización
// (/orgs/{org}/plantillas-de-respuesta): la misma pantalla. Las ve quien es de ahí; las escribe quien ajusta el proyecto o un
// dueño de la organización. Se usan desde el selector del cuadro de comentario (respuestas_guardadas.go).

const replyTemplatesPath = "/plantillas-de-respuesta"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}"+replyTemplatesPath, s.acct(s.orgReplyTemplates))
		g.HandleFunc("POST /orgs/{org}"+replyTemplatesPath, s.acct(s.orgReplyTemplateCreate))
		g.HandleFunc("POST /orgs/{org}"+replyTemplatesPath+"/{id}", s.acct(s.orgReplyTemplateEdit))
		g.HandleFunc("POST /orgs/{org}"+replyTemplatesPath+"/{id}/borrar", s.acct(s.orgReplyTemplateDelete))
		p.HandleFunc("GET /{org}/{proj}/ajustes"+replyTemplatesPath, s.project(s.projReplyTemplates))
		p.HandleFunc("POST /{org}/{proj}/ajustes"+replyTemplatesPath, s.project(s.projReplyTemplateCreate))
		p.HandleFunc("POST /{org}/{proj}/ajustes"+replyTemplatesPath+"/{id}", s.project(s.projReplyTemplateEdit))
		p.HandleFunc("POST /{org}/{proj}/ajustes"+replyTemplatesPath+"/{id}/borrar", s.project(s.projReplyTemplateDelete))
	})
}

// ReplyTemplatesVM es la pantalla de plantillas de un proyecto o de una organización.
type ReplyTemplatesVM struct {
	Page
	Of        string // el nombre del proyecto o de la organización
	Org       bool
	Base      string // la dirección de la pantalla, sin barra final
	CanManage bool
	Rows      []ReplyRow
	Max       int
	MaxTitle  int
	MaxBody   int
	NewTitle  string
	NewBody   string
	NewError  string
	EditError map[string]string
}

// replyTemplatesAt es de dónde son las plantillas de una petición y quién la hace.
type replyTemplatesAt struct {
	scope replies.Scope
	vm    ReplyTemplatesVM
	actor authz.Actor
	org   uuid.UUID
}

func (s *Server) projReplyTemplatesAt(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, write bool) (replyTemplatesAt, bool) {
	var at replyTemplatesAt
	if u == nil {
		s.toLogin(w, r)
		return at, false
	}
	at.actor = authz.ActorOf(*u)
	res := authz.ProjectRes(ref.Project)
	manage := s.authz.Can(r.Context(), at.actor, authz.ProjectSettings, res)
	if !manage && !s.authz.Member(r.Context(), at.actor, res) {
		s.notFound(w, r)
		return at, false
	}
	if write && !manage {
		s.fail(w, r, http.StatusForbidden, "Las plantillas del proyecto las escriben sus mantenedores", "Pídele el rol de mantenedor a quien es dueño del proyecto.")
		return at, false
	}
	at.org = ref.Org.ID
	at.scope = replies.Scope{Org: ref.Project.OrgID, Project: &ref.Project.ID}
	name := ref.Org.Slug + "/" + ref.Project.Slug
	at.vm = ReplyTemplatesVM{Page: s.pageFor(w, r, *u, "Plantillas de respuesta · "+name, "ajustes",
		Crumb{Label: ref.Project.Name, Href: ref.Base()}, Crumb{Label: "Plantillas de respuesta"}),
		Of: name, Base: ref.Base() + "/ajustes" + replyTemplatesPath, CanManage: manage}
	return at, true
}

func (s *Server) orgReplyTemplatesAt(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, write bool) (replyTemplatesAt, bool) {
	var at replyTemplatesAt
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return at, false
	}
	if role == authz.RoleNone {
		s.notFound(w, r)
		return at, false
	}
	manage := s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID))
	if write && !manage {
		s.fail(w, r, http.StatusForbidden, "Las plantillas de la organización las escriben sus dueños", "Pídesela a quien es dueño de la organización.")
		return at, false
	}
	at.actor, at.org = c.Actor, org.ID
	at.scope = replies.Scope{Org: org.ID}
	at.vm = ReplyTemplatesVM{Page: s.pageFor(w, r, u, "Plantillas de respuesta · "+org.Name, "orgs",
		Crumb{Label: "Organizaciones", Href: "/orgs"}, Crumb{Label: org.Name, Href: "/orgs/" + org.Slug}, Crumb{Label: "Plantillas de respuesta"}),
		Of: org.Name, Org: true, Base: "/orgs/" + org.Slug + replyTemplatesPath, CanManage: manage}
	return at, true
}

func (s *Server) renderReplyTemplates(w http.ResponseWriter, r *http.Request, at replyTemplatesAt, status int, edit func(*ReplyTemplatesVM)) {
	list, err := replies.New(s.q).ListScope(r.Context(), at.scope)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las plantillas", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := at.vm
	vm.Max, vm.MaxTitle, vm.MaxBody = replies.MaxShared, replies.MaxTitle, replies.MaxBody
	for _, x := range list {
		vm.Rows = append(vm.Rows, replyRow(replies.Reply{ID: x.ID, Title: x.Title, Body: x.Body}))
	}
	if edit != nil {
		edit(&vm)
	}
	noStore(w)
	s.render(w, r, status, replyTemplatesPage(vm))
}

func replyTemplateMessage(err error) string {
	switch {
	case errors.Is(err, replies.ErrTitle), errors.Is(err, replies.ErrBody), errors.Is(err, replies.ErrSharedTaken),
		errors.Is(err, replies.ErrSharedLimit), errors.Is(err, replies.ErrSharedNotFound):
		return err.Error()
	}
	return ""
}

func (s *Server) auditReplyTemplate(r *http.Request, at replyTemplatesAt, action, id string) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &at.org, Action: action, ResourceKind: "reply_template", ResourceID: id, IP: clientIP(r)}.By(at.actor))
}

func (s *Server) replyTemplateCreate(w http.ResponseWriter, r *http.Request, at replyTemplatesAt) {
	if !s.formOrFail(w, r) {
		return
	}
	title, body := r.PostFormValue("titulo"), r.PostFormValue("texto")
	x, err := replies.New(s.q).CreateShared(r.Context(), at.scope, title, body)
	switch msg := replyTemplateMessage(err); {
	case err == nil:
		s.auditReplyTemplate(r, at, audit.ReplyTemplateCreated, x.ID.String())
		s.finish(w, r, at.vm.Base, nil, "Plantilla guardada.")
	case msg != "":
		s.renderReplyTemplates(w, r, at, http.StatusUnprocessableEntity, func(vm *ReplyTemplatesVM) {
			vm.NewTitle, vm.NewBody, vm.NewError = title, body, msg
		})
	default:
		s.finish(w, r, at.vm.Base, err, "")
	}
}

func (s *Server) replyTemplateEdit(w http.ResponseWriter, r *http.Request, at replyTemplatesAt) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	title, body := r.PostFormValue("titulo"), r.PostFormValue("texto")
	_, err = replies.New(s.q).UpdateShared(r.Context(), at.scope, id, title, body)
	switch msg := replyTemplateMessage(err); {
	case err == nil:
		s.auditReplyTemplate(r, at, audit.ReplyTemplateChanged, id.String())
		s.finish(w, r, at.vm.Base, nil, "Plantilla guardada.")
	case errors.Is(err, replies.ErrSharedNotFound):
		s.avisoSet(w, "aviso", "Esa plantilla ya no existe.")
		http.Redirect(w, r, at.vm.Base, http.StatusSeeOther)
	case msg != "":
		s.renderReplyTemplates(w, r, at, http.StatusUnprocessableEntity, func(vm *ReplyTemplatesVM) {
			vm.EditError = map[string]string{id.String(): msg}
			for i := range vm.Rows { // lo escrito se queda en el formulario de esa fila
				if vm.Rows[i].ID == id.String() {
					vm.Rows[i].Title, vm.Rows[i].Body = title, body
				}
			}
		})
	default:
		s.finish(w, r, at.vm.Base, err, "")
	}
}

func (s *Server) replyTemplateDelete(w http.ResponseWriter, r *http.Request, at replyTemplatesAt) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	switch err = replies.New(s.q).DeleteShared(r.Context(), s.pool, at.actor, at.scope, id); {
	case err == nil:
		s.auditReplyTemplate(r, at, audit.ReplyTemplateDeleted, id.String())
		s.finish(w, r, at.vm.Base, nil, "Plantilla borrada.")
	case errors.Is(err, replies.ErrSharedNotFound):
		s.avisoSet(w, "aviso", "Esa plantilla ya no existe.")
		http.Redirect(w, r, at.vm.Base, http.StatusSeeOther)
	default:
		s.finish(w, r, at.vm.Base, err, "")
	}
}

func (s *Server) projReplyTemplates(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if at, ok := s.projReplyTemplatesAt(w, r, ref, u, false); ok {
		s.renderReplyTemplates(w, r, at, http.StatusOK, nil)
	}
}

func (s *Server) projReplyTemplateCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if at, ok := s.projReplyTemplatesAt(w, r, ref, u, true); ok {
		s.replyTemplateCreate(w, r, at)
	}
}

func (s *Server) projReplyTemplateEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if at, ok := s.projReplyTemplatesAt(w, r, ref, u, true); ok {
		s.replyTemplateEdit(w, r, at)
	}
}

func (s *Server) projReplyTemplateDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if at, ok := s.projReplyTemplatesAt(w, r, ref, u, true); ok {
		s.replyTemplateDelete(w, r, at)
	}
}

func (s *Server) orgReplyTemplates(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if at, ok := s.orgReplyTemplatesAt(w, r, u, c, false); ok {
		s.renderReplyTemplates(w, r, at, http.StatusOK, nil)
	}
}

func (s *Server) orgReplyTemplateCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if at, ok := s.orgReplyTemplatesAt(w, r, u, c, true); ok {
		s.replyTemplateCreate(w, r, at)
	}
}

func (s *Server) orgReplyTemplateEdit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if at, ok := s.orgReplyTemplatesAt(w, r, u, c, true); ok {
		s.replyTemplateEdit(w, r, at)
	}
}

func (s *Server) orgReplyTemplateDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if at, ok := s.orgReplyTemplatesAt(w, r, u, c, true); ok {
		s.replyTemplateDelete(w, r, at)
	}
}
