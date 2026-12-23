package web

// Traspaso con aceptación (docs/diseno/traspaso-de-proyecto.md): quien tiene el proyecto lo pide en Ajustes; la persona, o una
// dueña de la organización que lo recibe, lo ve en Organizaciones y lo acepta o lo rechaza. La regla está en
// internal/accounts/traspaso_peticiones.go.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/ajustes/traspasar/pedir", s.project(s.transferAsk))
		p.HandleFunc("POST /{org}/{proj}/ajustes/traspasar/anular", s.project(s.transferAskCancel))
		g.HandleFunc("GET /orgs/{org}/peticiones-de-traspaso/{id}", s.acct(s.transferIncomingPage))
		g.HandleFunc("POST /orgs/{org}/peticiones-de-traspaso/{id}", s.acct(s.transferIncomingPost))
	})
	for k, v := range map[string]string{
		audit.ProjectTransferRequested: "Pidió traspasar un proyecto",
		audit.ProjectTransferCancelled: "Anuló la petición de traspaso de un proyecto",
		audit.ProjectTransferRejected:  "Rechazó recibir un proyecto",
	} {
		auditLabels[k] = v
	}
}

// IncomingTransferVM es la pantalla de una petición para quien la contesta.
type IncomingTransferVM struct {
	Page
	T accounts.IncomingTransfer
}

// Keeps dice cuántas personas conservan acceso, y si quien lo pide es una. No nombra a las demás.
func (vm IncomingTransferVM) Keeps() string {
	n, role := vm.T.Kept, vm.T.RequesterRole
	switch {
	case n == 0:
		return "Nadie conserva un acceso dado persona a persona."
	case n == 1 && role != "":
		return "@" + vm.T.RequestedBy + ", que lo pide, conserva su acceso como " + role.Label() + "."
	case n == 1:
		return "Una persona conserva el acceso que tiene dado persona a persona."
	}
	out := strconv.Itoa(n) + " personas conservan el acceso que tienen dado persona a persona."
	if role != "" {
		out += " Una es @" + vm.T.RequestedBy + ", que lo pide, como " + role.Label() + "."
	}
	return out
}

// Losses son las líneas de lo que se borra o deja de tener acceso: cuántos, sin nombres.
func (vm IncomingTransferVM) Losses() []string {
	out := []string{"El acceso de quien lo tenía por ser de " + vm.T.Origin + "."}
	count := func(k int, one, many string) {
		switch {
		case k == 1:
			out = append(out, one)
		case k > 1:
			out = append(out, strconv.Itoa(k)+" "+many)
		}
	}
	n := vm.T.Losses
	count(vm.T.Teams, "El acceso de un equipo.", "accesos de equipos.")
	count(int(n.Agents), "El acceso de un agente de "+vm.T.Origin+".", "accesos de agentes de "+vm.T.Origin+".")
	count(vm.T.Secrets, "Un secreto de tareas.", "secretos de tareas.")
	count(int(n.Runners), "La asignación de un runner.", "asignaciones de runners.")
	count(int(n.CiPolicies), "Una política de identidad de CI.", "políticas de identidad de CI.")
	count(int(n.Webhooks), "Un webhook del proyecto.", "webhooks del proyecto.")
	count(int(n.Mirrors), "Un envío a git y su credencial.", "envíos a git y sus credenciales.")
	count(int(n.DeployKeys), "Una llave SSH del proyecto.", "llaves SSH del proyecto.")
	count(int(n.Automations), "Una automatización.", "automatizaciones.")
	count(int(n.Sites), "El sitio web publicado, que se apaga.", "sitios web publicados, que se apagan.")
	count(int(n.BoardCards), "La tarjeta de un issue en un tablero de "+vm.T.Origin+".", "tarjetas de sus issues en tableros de "+vm.T.Origin+".")
	return out
}

func transferRequestURL(dest string, id uuid.UUID) string {
	return "/orgs/" + dest + "/peticiones-de-traspaso/" + id.String()
}

// transferDest es el destino del aviso de una petición: el que se publica y con el que después se cierra.
func transferDest(id uuid.UUID) string { return "traspaso:" + id.String() }

// incomingTransfers son las peticiones que la persona puede contestar.
func (s *Server) incomingTransfers(ctx context.Context, user uuid.UUID) ([]store.ListIncomingTransferRequestsRow, error) {
	return s.q.ListIncomingTransferRequests(rls.Maintenance(ctx, "traspaso: las peticiones que puede contestar quien mira, de todas las organizaciones"), user)
}

// evTransferAsked avisa a las dueñas del destino. Si la organización tiene bloqueada a quien pide, a nadie; el bloqueo entre
// personas lo mira evAccess.
func (s *Server) evTransferAsked(ctx context.Context, by store.User, ref ProjectRef, dest store.Organization, id uuid.UUID) {
	if _, err := s.q.GetOrgBlockOf(rls.WithOrg(ctx, dest.ID), store.GetOrgBlockOfParams{OrgID: dest.ID, Roots: []uuid.UUID{by.ID}}); err == nil {
		return
	}
	owners, err := s.q.ListTransferNotified(rls.Maintenance(ctx, "traspaso: las dueñas del destino, para avisarlas"), []uuid.UUID{dest.ID})
	if err != nil {
		slog.WarnContext(ctx, "traspaso: no se pudo avisar de la petición", "error", err)
		return
	}
	for _, handle := range owners {
		s.evAccess(ctx, by, handle, ref.Org.ID, transferDest(id), notify.Event{
			Title: "Te piden recibir un proyecto en @" + dest.Slug, Href: transferRequestURL(dest.Slug, id), Mail: notify.CatInvite,
			Body: "@" + by.Handle + " quiere pasar " + ref.Org.Slug + "/" + ref.Project.Slug + " a @" + dest.Slug + ". Se acepta o se rechaza; vence en 7 días."})
	}
}

// closeTransferNotice quita de pendientes el aviso de una petición que ya se contestó o se anuló.
func (s *Server) closeTransferNotice(ctx context.Context, dest, id uuid.UUID) {
	err := s.q.ResolveTransferRequestNotices(rls.Maintenance(ctx, "traspaso: cerrar el aviso de una petición ya atendida"), store.ResolveTransferRequestNoticesParams{
		OrgID: dest, Kind: string(notify.KindAccess), Subject: "acceso " + transferDest(id),
	})
	if err != nil {
		slog.WarnContext(ctx, "traspaso: no se pudo cerrar el aviso de la petición", "error", err)
	}
}

func (s *Server) transferAsk(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) || !s.requireConfirmed(w, r, *u) {
		return
	}
	back := ref.Base() + "/ajustes/traspasar"
	req, dest, err := s.accounts.RequestTransfer(r.Context(), c, ref.Project, formVal(r, "destino"), formVal(r, "confirmar"))
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.evTransferAsked(r.Context(), *u, ref, dest, req.ID)
	s.finish(w, r, back, nil, "Petición enviada a @"+dest.Slug+". Vence en 7 días.")
}

func (s *Server) transferAskCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(formVal(r, "id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	row, err := s.accounts.CancelTransferRequest(r.Context(), c, ref.Project, id)
	if err == nil {
		s.closeTransferNotice(r.Context(), row.DestOrgID, id)
	}
	s.finish(w, r, ref.Base()+"/ajustes/traspasar", err, "Petición anulada.")
}

// transferGone responde igual a una petición que no está, a una ajena y a una organización que no existe.
func (s *Server) transferGone(w http.ResponseWriter, r *http.Request) {
	s.finish(w, r, "/orgs", &accounts.Error{Kind: accounts.KindNotFound, Msg: accounts.TransferRequestGone}, "")
}

func (s *Server) transferIncomingPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, idErr := uuid.Parse(r.PathValue("id"))
	if idErr != nil {
		s.notFound(w, r)
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.transferGone(w, r)
		return
	}
	t, err := s.accounts.ReadIncomingTransfer(r.Context(), c, org, id)
	if accounts.KindOf(err) == accounts.KindNotFound {
		s.transferGone(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "traspaso: no se pudo leer la petición", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cargar la petición", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, incomingTransferPage(IncomingTransferVM{
		Page: s.pageFor(w, r, u, "Petición de traspaso", "orgs", Crumb{Label: "Organizaciones", Href: "/orgs"}, Crumb{Label: "Petición de traspaso"}), T: t}))
}

func (s *Server) transferIncomingPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	id, idErr := uuid.Parse(r.PathValue("id"))
	answer := formVal(r, "respuesta")
	if idErr != nil || (answer != "aceptar" && answer != "rechazar") {
		s.notFound(w, r)
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.transferGone(w, r)
		return
	}
	back := transferRequestURL(org.Slug, id)
	if answer == "rechazar" {
		t, err := s.accounts.RejectTransfer(r.Context(), c, org, id)
		if err == nil {
			s.closeTransferNotice(r.Context(), org.ID, id)
			s.evAccess(r.Context(), u, t.RequestedBy, org.ID, "traspaso-rechazado:"+id.String(), notify.Event{
				Title: "Rechazaron el traspaso de " + t.Origin + "/" + t.Slug, Href: "/" + t.Origin + "/" + t.Slug,
				Body: "@" + u.Handle + " no aceptó que pase a @" + org.Slug + ". El proyecto sigue como estaba."})
			back = "/orgs"
		}
		s.finish(w, r, back, err, "Petición rechazada. El proyecto sigue donde estaba.")
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	kept, err := strconv.Atoi(formVal(r, "accesos"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	p, t, err := s.accounts.AcceptTransfer(r.Context(), c, org, id, accounts.SeenTransfer{Visibility: formVal(r, "visibilidad"), Kept: kept})
	if err != nil {
		var ae *accounts.Error
		if errors.As(err, &ae) && ae.Kind == accounts.KindNotFound {
			back = "/orgs"
		}
		s.finish(w, r, back, err, "")
		return
	}
	s.closeTransferNotice(r.Context(), org.ID, id)
	s.cache.drop("")
	msg := "«" + p.Slug + "» ahora es de " + org.Slug + "."
	if t.Visibility == authz.VisInternal {
		msg += " Era interno y quedó privado."
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, ProjectRef{Org: org, Project: p}.Base(), http.StatusSeeOther)
}
