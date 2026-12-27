package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Ajustes → Autoría y la firma de la ficha de un cambio (docs/CUENTAS-Y-PERMISOS.md, «Autoría de los cambios»).

func init() {
	vbase.AuditLabels[autoria.AuditNameLinked] = "Vinculó un nombre de jig a una cuenta"        // idioma: no (etiquetas de auditoría, en vbase)
	vbase.AuditLabels[autoria.AuditNameUnlinked] = "Quitó el vínculo de un nombre de jig"       // idioma: no (etiquetas de auditoría, en vbase)
	vbase.AuditLabels[autoria.AuditDisowned] = "Dijo que los cambios de un correo no son suyos" // idioma: no (etiquetas de auditoría, en vbase)
	vbase.AuditLabels[autoria.AuditRestored] = "Volvió a enlazar los cambios de un correo"      // idioma: no (etiquetas de auditoría, en vbase)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/autoria", s.acct(s.authorshipView))
		g.HandleFunc("POST /ajustes/autoria/nombres", s.acct(s.authorshipLink))
		g.HandleFunc("POST /ajustes/autoria/nombres/lote", s.acct(s.authorshipLinkMany))
		g.HandleFunc("POST /ajustes/autoria/nombres/quitar", s.acct(s.authorshipUnlink))
		g.HandleFunc("POST /ajustes/autoria/correos", s.acct(s.authorshipEmail))
	})
}

func (s *Server) autoriaDeCambio(ctx context.Context, ref vbase.ProjectRef, viewer *store.User, rec jigd.Record) vbase.AutoriaCambio {
	c, err := autoria.DeCambio(ctx, s.q, ref.Project.ID, rec.Tx)
	if err != nil {
		slog.Warn("no se pudo leer la autoría", "tx", rec.Tx, "error", err) // sin ella se enseña lo que declara jig
		return vbase.AutoriaCambio{}
	}
	return vbase.AutoriaCambio{Autor: s.cuentaFirma(ctx, viewer, c.Autor), Unio: s.cuentaFirma(ctx, viewer, c.Unio)}
}

func (s *Server) cuentaFirma(ctx context.Context, viewer *store.User, id *uuid.UUID) vbase.CuentaFirma {
	if id == nil {
		return vbase.CuentaFirma{}
	}
	u, err := s.q.GetUser(ctx, *id)
	if err != nil {
		return vbase.CuentaFirma{}
	}
	f := vbase.CuentaFirma{Handle: u.Handle, Agente: u.Kind == "agent"}
	if s.canSeeProfile(ctx, viewer, u) {
		f.Href = "/u/" + u.Handle
	}
	return f
}

// registrarAutoria anota de quién es el @N que jighub acaba de entrar. El cambio ya está en el tronco: un fallo aquí no lo
// deshace ni se le puede pedir a la persona que repita, así que queda en el registro del servidor.
func (s *Server) registrarAutoria(ctx context.Context, project uuid.UUID, tx uint64, author, merger uuid.UUID) {
	if err := autoria.Registrar(context.WithoutCancel(ctx), s.q, project, tx, author, merger); err != nil {
		slog.Error("no se pudo registrar la autoría", "tx", tx, "error", err)
	}
}

func (s *Server) autorias() *autoria.Service {
	return &autoria.Service{Pool: s.pool, Q: s.q, Authz: s.authz}
}

func (s *Server) authorshipView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	vm := vcodigo.AutoriaVM{Page: s.pageFor(w, r, u, textos.RevisionAgentesAutoriaTitulo.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.RevisionAgentesAutoriaAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.RevisionAgentesAutoriaTitulo.T(r.Context())})}
	var err error
	if vm.Panel, err = s.autorias().Panel(r.Context(), u); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesAutoriaNoLeimos.T(r.Context()), textos.RevisionAgentesAtascoFalloNuestro.T(r.Context()))
		return
	}
	vm.Marcar, vm.MarcarOrg = r.URL.Query().Get("marcar"), r.URL.Query().Get("org")
	s.render(w, r, http.StatusOK, vcodigo.AuthorshipPage(vm))
}

func (s *Server) authorshipDone(w http.ResponseWriter, r *http.Request, err error, ok string) {
	var ae *autoria.Error
	if errors.As(err, &ae) {
		s.avisoSet(w, "peligro", ae.In(r.Context()))
		http.Redirect(w, r, vcodigo.AutoriaPath, http.StatusSeeOther)
		return
	}
	s.finish(w, r, vcodigo.AutoriaPath, err, ok)
}

func authorshipCaller(c accounts.Caller) autoria.Caller {
	return autoria.Caller{Actor: c.Actor, IP: c.IP}
}

func (s *Server) authorshipLink(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, err1 := uuid.Parse(r.PostFormValue("organizacion"))
	target, err2 := uuid.Parse(r.PostFormValue("cuenta"))
	if err1 != nil || err2 != nil {
		s.authorshipDone(w, r, &autoria.Error{Msg: textos.RevisionAgentesAutoriaEligeAmbas.T(r.Context())}, "")
		return
	}
	err := s.autorias().Link(r.Context(), authorshipCaller(c), org, r.PostFormValue("nombre"), target)
	s.authorshipDone(w, r, err, textos.RevisionAgentesAutoriaVinculado.T(r.Context()))
}

// authorshipLote lee un formulario con muchos nombres marcados: la organización y los `nombre`. ok falso: ya se contestó.
func (s *Server) authorshipLote(w http.ResponseWriter, r *http.Request) (org uuid.UUID, names []string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // miles de nombres de 64 letras
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.RevisionAgentesAutoriaFormulario.T(r.Context()), textos.RevisionAgentesAutoriaRecarga.T(r.Context()))
		return org, nil, false
	}
	org, err := uuid.Parse(r.PostForm.Get("organizacion"))
	if err != nil {
		s.authorshipDone(w, r, &autoria.Error{Msg: textos.RevisionAgentesAutoriaEligeOrg.T(r.Context())}, "")
		return org, nil, false
	}
	return org, r.PostForm["nombre"], true
}

func (s *Server) authorshipLinkMany(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, names, ok := s.authorshipLote(w, r)
	if !ok {
		return
	}
	target, err := uuid.Parse(r.PostForm.Get("cuenta"))
	if err != nil {
		s.authorshipDone(w, r, &autoria.Error{Msg: textos.RevisionAgentesAutoriaEligeCuenta.T(r.Context())}, "")
		return
	}
	n, err := s.autorias().LinkMany(r.Context(), authorshipCaller(c), org, names, target)
	s.authorshipDone(w, r, err, textos.RevisionAgentesAutoriaVinculados.T(r.Context(), n))
}

func (s *Server) authorshipUnlink(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, names, ok := s.authorshipLote(w, r)
	if !ok {
		return
	}
	n, err := s.autorias().Unlink(r.Context(), authorshipCaller(c), org, names)
	s.authorshipDone(w, r, err, textos.RevisionAgentesAutoriaQuitados.T(r.Context(), n))
}

func (s *Server) authorshipEmail(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	own := r.PostFormValue("mio") == "si"
	err := s.autorias().SetOwn(r.Context(), authorshipCaller(c), r.PostFormValue("correo"), own)
	msg := textos.RevisionAgentesAutoriaYaNo.T(r.Context())
	if own {
		msg = textos.RevisionAgentesAutoriaVuelven.T(r.Context())
	}
	s.authorshipDone(w, r, err, msg)
}
