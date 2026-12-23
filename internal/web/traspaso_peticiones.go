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
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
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
		vbase.AuditLabels[k] = v
	}
}

// transferDest es el destino del aviso de una petición: el que se publica y con el que después se cierra.
func transferDest(id uuid.UUID) string { return "traspaso:" + id.String() }

// incomingTransfers son las peticiones que la persona puede contestar.
func (s *Server) incomingTransfers(ctx context.Context, user uuid.UUID) ([]store.ListIncomingTransferRequestsRow, error) {
	return s.q.ListIncomingTransferRequests(rls.Maintenance(ctx, "traspaso: las peticiones que puede contestar quien mira, de todas las organizaciones"), user)
}

// evTransferAsked avisa a las dueñas del destino. Si la organización tiene bloqueada a quien pide, a nadie; el bloqueo entre
// personas lo mira evAccess.
func (s *Server) evTransferAsked(ctx context.Context, by store.User, ref vbase.ProjectRef, dest store.Organization, id uuid.UUID) {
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
			Title: "Te piden recibir un proyecto en @" + dest.Slug, Href: vcuentas.TransferRequestURL(dest.Slug, id), Mail: notify.CatInvite,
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

func (s *Server) transferAsk(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) || !s.requireConfirmed(w, r, *u) {
		return
	}
	back := ref.Base() + "/ajustes/traspasar"
	req, dest, err := s.accounts.RequestTransfer(r.Context(), c, ref.Project, formVal(r, "destino"), formVal(r, "confirmar"), allowedSecrets(r)...)
	if s.claveStop(w, r, ref, u, err, "Pedir el traspaso", back) {
		return
	}
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.evTransferAsked(r.Context(), *u, ref, dest, req.ID)
	s.finish(w, r, back, nil, "Petición enviada a @"+dest.Slug+". Vence en 7 días.")
}

func (s *Server) transferAskCancel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	s.render(w, r, http.StatusOK, vcuentas.IncomingTransferPage(vcuentas.IncomingTransferVM{
		Page: s.pageFor(w, r, u, "Petición de traspaso", "orgs", vbase.Crumb{Label: "Organizaciones", Href: "/orgs"}, vbase.Crumb{Label: "Petición de traspaso"}), T: t}))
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
	back := vcuentas.TransferRequestURL(org.Slug, id)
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
	http.Redirect(w, r, vbase.ProjectRef{Org: org, Project: p}.Base(), http.StatusSeeOther)
}
