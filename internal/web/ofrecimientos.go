package web

// Ofrecerse a ayudar (internal/community/ofrecimientos.go). Nada de esta página da permisos ni roles: aceptar un ofrecimiento
// solo lo deja dicho, y el acceso se da después en los ajustes del proyecto.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ofrecimientos", s.project(s.helpOffersShow))
		p.HandleFunc("GET /{org}/{proj}/ofrecimientos/{id}", s.project(s.helpOfferOpen))
		p.HandleFunc("POST /{org}/{proj}/ofrecimientos", s.project(s.helpOfferSend))
		p.HandleFunc("POST /{org}/{proj}/ofrecimientos/retirar", s.project(s.helpOfferWithdraw))
		p.HandleFunc("POST /{org}/{proj}/ofrecimientos/buscar", s.project(s.helpOfferSwitch))
		p.HandleFunc("POST /{org}/{proj}/ofrecimientos/{id}/responder", s.project(s.helpOfferAnswer))
		p.HandleFunc("POST /{org}/{proj}/ofrecimientos/{id}/mostrar", s.project(s.writer(authz.ProjectSettings, s.helpOfferRestore)))
	})
	vbase.AuditLabels["moderation.help_offer.hide"] = textos.ComunidadGenteAuditOfrecimientoOculto.En(idioma.ES)
	vbase.AuditLabels["moderation.help_offer.show"] = textos.ComunidadGenteAuditOfrecimientoVisible.En(idioma.ES)
	vbase.AuditLabels["project.help.wanted"] = textos.ComunidadGenteAuditBuscaAyuda.En(idioma.ES)
	vbase.AuditLabels["project.help.offer"] = textos.ComunidadGenteAuditSeOfrecio.En(idioma.ES)
	vbase.AuditLabels["project.help.withdraw"] = textos.ComunidadGenteAuditRetiroOferta.En(idioma.ES)
	vbase.AuditLabels["project.help.reply"] = textos.ComunidadGenteAuditContestoOferta.En(idioma.ES)
	vbase.AuditLabels["project.help.accept"] = textos.ComunidadGenteAuditAceptoOferta.En(idioma.ES)
	vbase.AuditLabels["project.help.reject"] = textos.ComunidadGenteAuditRechazoOferta.En(idioma.ES)
}

func (s *Server) helpOffersShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	vm := vbase.HelpOffersVM{Ref: ref, Archived: ref.Project.ArchivedAt.Valid, Page: vbase.Page{Title: textos.ComunidadGenteOfrecerseTitulo.T(ctx, ref.Project.Name), User: u, Proj: &ref,
		Crumbs: []vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: textos.ComunidadGenteOfrecerseAyudar.T(ctx)}}}}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r)
	vm.CanList = s.can(ctx, u, authz.ProjectSettings, ref)
	vm.CanDecide = vm.CanList && u.Kind != "agent"
	var err error
	vm.Wanted, err = s.com.AsksForHelp(ctx, ref.Project)
	if err == nil {
		vm.Mine, err = s.com.MyHelpOffer(ctx, ref.Project, *u)
	}
	if err == nil && vm.CanList {
		vm.Offers, err = s.com.HelpOffers(ctx, ref.Project, *u)
	}
	if !vm.CanDecide { // lo oculto solo lo ve quien puede moderar
		vm.Offers = slices.DeleteFunc(vm.Offers, func(o community.HelpOffer) bool { return o.Hidden })
	}
	if err != nil {
		slog.Warn("comunidad: no se pudieron leer los ofrecimientos", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteOfertasNoLeidas.T(ctx), textos.ComunidadGenteReintentaMomento.T(ctx))
		return
	}
	vm.CanOffer = vm.Wanted && !vm.Archived && !vm.CanList && (vm.Mine == nil || !vm.Mine.Open()) && s.can(ctx, u, authz.ProjectComment, ref)
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.HelpOffersPage(vm))
}

// helpOfferOpen es la dirección de un ofrecimiento (la que lleva un reporte): solo para quien lo hizo o quien mantiene.
func (s *Server) helpOfferOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	o, err := s.com.HelpOfferByID(ctx, ref.Project, id)
	if err != nil || o.UserID != u.ID && o.RootID != u.ID && !s.can(ctx, u, authz.ProjectSettings, ref) {
		s.notFound(w, r)
		return
	}
	noStore(w)
	http.Redirect(w, r, ref.Base()+"/ofrecimientos#of-"+id.String(), http.StatusSeeOther)
}

func (s *Server) helpOfferSend(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	back := ref.Base() + "/ofrecimientos"
	if !s.can(ctx, u, authz.ProjectComment, ref) {
		s.finish(w, r, back, errString(textos.ComunidadGenteOfertaCuentaNo.T(ctx)), "")
		return
	}
	r, stop := s.gated(w, r, ref, *u, community.ActComment)
	if stop {
		return
	}
	issue := 0
	if raw := formVal(r, "issue"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			s.finish(w, r, back, errString(textos.ComunidadGenteOfertaTareaNumero.T(ctx)), "")
			return
		}
		issue = n
	}
	_, err := s.com.OfferHelp(r.Context(), ref.Project, *u, community.HelpOfferInput{Area: formVal(r, "area"), Issue: issue, Text: formVal(r, "texto")})
	if err == nil {
		s.helpOfferAct(r.Context(), ref, u, "project.help.offer")
	}
	s.finish(w, r, back, comErr(err), textos.ComunidadGenteOfertaEnviada.T(r.Context()))
}

func (s *Server) helpOfferWithdraw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	err := s.com.WithdrawHelp(r.Context(), ref.Project, *u)
	if err == nil {
		s.helpOfferAct(r.Context(), ref, u, "project.help.withdraw")
	}
	s.finish(w, r, ref.Base()+"/ofrecimientos", comErr(err), textos.ComunidadGenteOfertaRetirada.T(r.Context()))
}

func (s *Server) helpOfferSwitch(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	back := ref.Base() + "/ofrecimientos"
	if !s.can(ctx, u, authz.ProjectSettings, ref) {
		s.finish(w, r, back, errString(textos.ComunidadGenteOfertaLoCambia.T(ctx)), "")
		return
	}
	on := formVal(r, "activo") == "si"
	err := s.com.SetAsksForHelp(ctx, ref.Project, *u, on)
	done := textos.ComunidadGenteOfertaYaNoBusca.T(ctx)
	if on {
		done = textos.ComunidadGenteOfertaBusca.T(ctx)
	}
	if err == nil {
		s.helpOfferAct(ctx, ref, u, "project.help.wanted")
	}
	s.finish(w, r, back, comErr(err), done)
}

func (s *Server) helpOfferAnswer(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	back := ref.Base() + "/ofrecimientos"
	if !s.can(ctx, u, authz.ProjectSettings, ref) {
		s.finish(w, r, back, errString(textos.ComunidadGenteOfertaLoContesta.T(ctx)), "")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	decision := formVal(r, "decision")
	action, done := "project.help.reply", textos.ComunidadGenteOfertaRespuesta.T(ctx)
	switch decision {
	case community.HelpAccept:
		action, done = "project.help.accept", textos.ComunidadGenteOfertaAceptada.T(ctx)
	case community.HelpReject:
		action, done = "project.help.reject", textos.ComunidadGenteOfertaRechazada.T(ctx)
	}
	_, err = s.com.ReplyHelp(ctx, ref.Project, *u, id, formVal(r, "texto"), decision)
	if err == nil {
		s.helpOfferAct(ctx, ref, u, action)
	}
	s.finish(w, r, back, comErr(err), done)
}

// helpOfferRestore vuelve a enseñar un ofrecimiento oculto.
func (s *Server) helpOfferRestore(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	changed, err := s.com.SetHelpOfferHidden(ctx, ref.Project, id, u.ID, false)
	if errors.Is(err, community.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if changed {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.help_offer.show", ResourceKind: "help-offer", ResourceID: id.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, ref.Base()+"/ofrecimientos", comErr(err), textos.ComunidadGenteOfertaRestaurada.T(ctx))
}

// hideReportedHelpOffer oculta el ofrecimiento de un reporte.
func (s *Server) hideReportedHelpOffer(ctx context.Context, rep store.Report, by store.User, record hideRecord) (string, error) {
	id, err := uuid.Parse(rep.TargetID)
	if err != nil || rep.ProjectID == nil {
		return "", errString(textos.ComunidadGenteOfertaNoHay.T(ctx))
	}
	p, err := s.q.GetProjectByID(ctx, *rep.ProjectID)
	if err != nil {
		return "", err
	}
	changed, err := s.com.SetHelpOfferHidden(ctx, p, id, by.ID, true)
	if errors.Is(err, community.ErrNotFound) {
		return "", errString(textos.ComunidadGenteOfertaYaNoExiste.T(ctx))
	}
	if err != nil {
		return "", err
	}
	if changed {
		record("moderation.help_offer.hide", "help-offer", id.String(), map[string]any{"motivo": rep.Reason})
	}
	return textos.ComunidadGenteOfertaQuedoOculta.T(ctx), nil
}

func (s *Server) helpOfferAct(ctx context.Context, ref vbase.ProjectRef, u *store.User, action string) {
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String()}.By(actorOf(u)))
}
