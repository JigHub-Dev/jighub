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
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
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
		audit.ProjectTransferRequested: textos.CuentasEmpresaPeticionAuditPidio.En(idioma.ES),
		audit.ProjectTransferCancelled: textos.CuentasEmpresaPeticionAuditAnulo.En(idioma.ES),
		audit.ProjectTransferRejected:  textos.CuentasEmpresaPeticionAuditRechazo.En(idioma.ES),
	} {
		vbase.AuditLabels[k] = v
	}
}

// transferDest es el destino del aviso de una petición: el que se publica y con el que después se cierra.
func transferDest(id uuid.UUID) string { return "traspaso:" + id.String() }

// incomingTransfers son las peticiones que la persona puede contestar.
func (s *Server) incomingTransfers(ctx context.Context, user uuid.UUID) ([]store.ListIncomingTransferRequestsRow, error) {
	return s.q.ListIncomingTransferRequests(rls.Maintenance(ctx, "traspaso: las peticiones que puede contestar quien mira, de todas las organizaciones"), user) // idioma: no
}

// evTransferAsked avisa a las dueñas del destino. Si la organización tiene bloqueada a quien pide, a nadie; el bloqueo entre
// personas lo mira evAccess.
func (s *Server) evTransferAsked(ctx context.Context, by store.User, ref vbase.ProjectRef, dest store.Organization, id uuid.UUID) {
	if _, err := s.q.GetOrgBlockOf(rls.WithOrg(ctx, dest.ID), store.GetOrgBlockOfParams{OrgID: dest.ID, Roots: []uuid.UUID{by.ID}}); err == nil {
		return
	}
	owners, err := s.q.ListTransferNotified(rls.Maintenance(ctx, "traspaso: las dueñas del destino, para avisarlas"), []uuid.UUID{dest.ID}) // idioma: no
	if err != nil {
		slog.WarnContext(ctx, "traspaso: no se pudo avisar de la petición", "error", err)
		return
	}
	// El aviso se guarda en la base: se escribe en español y se traducirá al pintarlo.
	stored := idioma.Con(ctx, string(idioma.ES))
	for _, handle := range owners {
		s.evAccess(ctx, by, handle, ref.Org.ID, transferDest(id), notify.Event{
			Title: textos.CuentasEmpresaPeticionTePiden.T(stored, dest.Slug), Href: vcuentas.TransferRequestURL(dest.Slug, id), Mail: notify.CatInvite,
			Body: textos.CuentasEmpresaPeticionQuierePasar.T(stored, by.Handle, ref.Org.Slug+"/"+ref.Project.Slug, dest.Slug)})
	}
}

// closeTransferNotice quita de pendientes el aviso de una petición que ya se contestó o se anuló.
func (s *Server) closeTransferNotice(ctx context.Context, dest, id uuid.UUID) {
	err := s.q.ResolveTransferRequestNotices(rls.Maintenance(ctx, "traspaso: cerrar el aviso de una petición ya atendida"), store.ResolveTransferRequestNoticesParams{ // idioma: no
		OrgID: dest, Kind: string(notify.KindAccess), Subject: "acceso " + transferDest(id), // idioma: no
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
	if s.claveStop(w, r, ref, u, err, textos.CuentasEmpresaPeticionPedir.T(r.Context()), back) {
		return
	}
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.evTransferAsked(r.Context(), *u, ref, dest, req.ID)
	s.finish(w, r, back, nil, textos.CuentasEmpresaPeticionEnviada.T(r.Context(), dest.Slug))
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
	s.finish(w, r, ref.Base()+"/ajustes/traspasar", err, textos.CuentasEmpresaPeticionAnulada.T(r.Context()))
}

// transferGone responde igual a una petición que no está, a una ajena y a una organización que no existe.
func (s *Server) transferGone(w http.ResponseWriter, r *http.Request) {
	s.finish(w, r, "/orgs", accounts.TransferGone(), "")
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
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaPeticionNoCargada.T(r.Context()), textos.CuentasEmpresaTraspasoFalloLog.T(r.Context()))
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.IncomingTransferPage(vcuentas.IncomingTransferVM{
		Page: s.pageFor(w, r, u, textos.CuentasEmpresaPeticionTitulo.T(r.Context()), "orgs", vbase.Crumb{Label: textos.ComunOrganizaciones.T(r.Context()), Href: "/orgs"}, vbase.Crumb{Label: textos.CuentasEmpresaPeticionTitulo.T(r.Context())}), T: t}))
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
			stored := idioma.Con(r.Context(), string(idioma.ES)) // se guarda en la base
			s.evAccess(r.Context(), u, t.RequestedBy, org.ID, "traspaso-rechazado:"+id.String(), notify.Event{
				Title: textos.CuentasEmpresaPeticionRechazaron.T(stored, t.Origin+"/"+t.Slug), Href: "/" + t.Origin + "/" + t.Slug,
				Body: textos.CuentasEmpresaPeticionNoAcepto.T(stored, u.Handle, org.Slug)})
			back = "/orgs"
		}
		s.finish(w, r, back, err, textos.CuentasEmpresaPeticionRechazada.T(r.Context()))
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
	msg := textos.CuentasEmpresaTraspasoAhoraEs.T(r.Context(), p.Slug, org.Slug)
	if t.Visibility == authz.VisInternal {
		msg += " " + textos.CuentasEmpresaTraspasoEraInterno.T(r.Context())
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, vbase.ProjectRef{Org: org, Project: p}.Base(), http.StatusSeeOther)
}
