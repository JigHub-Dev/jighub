package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Ajustes → Autoría y la firma de la ficha de un cambio (docs/CUENTAS-Y-PERMISOS.md, «Autoría de los cambios»).

func init() {
	auditLabels[autoria.AuditNameLinked] = "Vinculó un nombre de jig a una cuenta"
	auditLabels[autoria.AuditNameUnlinked] = "Quitó el vínculo de un nombre de jig"
	auditLabels[autoria.AuditDisowned] = "Dijo que los cambios de un correo no son suyos"
	auditLabels[autoria.AuditRestored] = "Volvió a enlazar los cambios de un correo"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/autoria", s.acct(s.authorshipView))
		g.HandleFunc("POST /ajustes/autoria/nombres", s.acct(s.authorshipLink))
		g.HandleFunc("POST /ajustes/autoria/nombres/lote", s.acct(s.authorshipLinkMany))
		g.HandleFunc("POST /ajustes/autoria/nombres/quitar", s.acct(s.authorshipUnlink))
		g.HandleFunc("POST /ajustes/autoria/correos", s.acct(s.authorshipEmail))
	})
}

// CuentaFirma es una cuenta en la firma de un cambio. Handle vacío: no hay ninguna enlazada.
type CuentaFirma struct {
	Handle string
	Href   string // vacío si quien mira no puede abrir el perfil
	Agente bool
}

// AutoriaCambio es de qué cuentas es un @N.
type AutoriaCambio struct{ Autor, Unio CuentaFirma }

func (s *Server) autoriaDeCambio(ctx context.Context, ref ProjectRef, viewer *store.User, rec jigd.Record) AutoriaCambio {
	c, err := autoria.DeCambio(ctx, s.q, ref.Project.ID, rec.Tx)
	if err != nil {
		slog.Warn("no se pudo leer la autoría", "tx", rec.Tx, "error", err) // sin ella se enseña lo que declara jig
		return AutoriaCambio{}
	}
	return AutoriaCambio{Autor: s.cuentaFirma(ctx, viewer, c.Autor), Unio: s.cuentaFirma(ctx, viewer, c.Unio)}
}

func (s *Server) cuentaFirma(ctx context.Context, viewer *store.User, id *uuid.UUID) CuentaFirma {
	if id == nil {
		return CuentaFirma{}
	}
	u, err := s.q.GetUser(ctx, *id)
	if err != nil {
		return CuentaFirma{}
	}
	f := CuentaFirma{Handle: u.Handle, Agente: u.Kind == "agent"}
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

// mismoNombre dice si el nombre que declara jig ya es el de la cuenta, para no escribirlo dos veces.
func mismoNombre(agent string, c CuentaFirma) bool { return strings.EqualFold(agent, c.Handle) }

// AutoriaVM es la pantalla Ajustes → Autoría.
type AutoriaVM struct {
	Page
	autoria.Panel
	// Marcar es la lista que llega con todo marcado («sueltos» o «vinculados») y MarcarOrg su organización: «Marcar todos» es
	// un enlace que vuelve a pedir la pantalla, sin JavaScript.
	Marcar, MarcarOrg string
}

func (vm AutoriaVM) marcada(lista, org string) bool { return vm.Marcar == lista && vm.MarcarOrg == org }

// marcarHref es la pantalla con la lista de esa organización marcada o, si ya lo está, sin marcas.
func (vm AutoriaVM) marcarHref(lista, org string) string {
	ancla := "#" + lista + "-" + org
	if vm.marcada(lista, org) {
		return autoriaPath + ancla
	}
	return autoriaPath + "?marcar=" + lista + "&org=" + org + ancla
}

// proyectosDe nombra hasta tres proyectos y dice cuántos más hay.
func proyectosDe(slugs []string) string {
	if len(slugs) <= 3 {
		return strings.Join(slugs, ", ")
	}
	return strings.Join(slugs[:3], ", ") + " y " + strconv.Itoa(len(slugs)-3) + " más"
}

func (s *Server) autorias() *autoria.Service {
	return &autoria.Service{Pool: s.pool, Q: s.q, Authz: s.authz}
}

const autoriaPath = "/ajustes/autoria"

func (s *Server) authorshipView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	vm := AutoriaVM{Page: s.pageFor(w, r, u, "Autoría", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Autoría"})}
	var err error
	if vm.Panel, err = s.autorias().Panel(r.Context(), u); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu autoría", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	vm.Marcar, vm.MarcarOrg = r.URL.Query().Get("marcar"), r.URL.Query().Get("org")
	s.render(w, r, http.StatusOK, authorshipPage(vm))
}

func (s *Server) authorshipDone(w http.ResponseWriter, r *http.Request, err error, ok string) {
	var ae *autoria.Error
	if errors.As(err, &ae) {
		s.avisoSet(w, "peligro", ae.Msg)
		http.Redirect(w, r, autoriaPath, http.StatusSeeOther)
		return
	}
	s.finish(w, r, autoriaPath, err, ok)
}

func authorshipCaller(c accounts.Caller) autoria.Caller {
	return autoria.Caller{Actor: c.Actor, IP: c.IP}
}

func (s *Server) authorshipLink(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, err1 := uuid.Parse(r.PostFormValue("organizacion"))
	target, err2 := uuid.Parse(r.PostFormValue("cuenta"))
	if err1 != nil || err2 != nil {
		s.authorshipDone(w, r, &autoria.Error{Msg: "Elige la organización y la cuenta."}, "")
		return
	}
	err := s.autorias().Link(r.Context(), authorshipCaller(c), org, r.PostFormValue("nombre"), target)
	s.authorshipDone(w, r, err, "Nombre vinculado. Sus cambios ya cuentan en ese perfil.")
}

// authorshipLote lee un formulario con muchos nombres marcados: la organización y los `nombre`. ok falso: ya se contestó.
func (s *Server) authorshipLote(w http.ResponseWriter, r *http.Request) (org uuid.UUID, names []string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // miles de nombres de 64 letras
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return org, nil, false
	}
	org, err := uuid.Parse(r.PostForm.Get("organizacion"))
	if err != nil {
		s.authorshipDone(w, r, &autoria.Error{Msg: "Elige la organización."}, "")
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
		s.authorshipDone(w, r, &autoria.Error{Msg: "Elige la cuenta."}, "")
		return
	}
	n, err := s.autorias().LinkMany(r.Context(), authorshipCaller(c), org, names, target)
	s.authorshipDone(w, r, err, plural(n, "nombre vinculado. Sus cambios ya cuentan", "nombres vinculados. Sus cambios ya cuentan")+" en ese perfil.")
}

func (s *Server) authorshipUnlink(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, names, ok := s.authorshipLote(w, r)
	if !ok {
		return
	}
	n, err := s.autorias().Unlink(r.Context(), authorshipCaller(c), org, names)
	s.authorshipDone(w, r, err, plural(n, "vínculo quitado.", "vínculos quitados."))
}

func (s *Server) authorshipEmail(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	own := r.PostFormValue("mio") == "si"
	err := s.autorias().SetOwn(r.Context(), authorshipCaller(c), r.PostFormValue("correo"), own)
	msg := "Esos cambios ya no cuentan en tu perfil."
	if own {
		msg = "Esos cambios vuelven a contar en tu perfil."
	}
	s.authorshipDone(w, r, err, msg)
}
