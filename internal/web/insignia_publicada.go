package web

// Las insignias que solo se sirven si una persona las publica (internal/analysis/insignias.go):
// GET /{org}/{proj}/insignia/cobertura.svg y …/propuestas.svg, y …/verde.svg en un proyecto que no se ve sin cuenta.
// En un proyecto público basta que estén publicadas. En los demás, además, una sesión con permiso o `?clave=` con la clave de
// insignias. Cualquier otra cosa es el mismo 404 vacío que un proyecto que no existe.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/web/vistas/vcomunidad"
)

const (
	badgeCobertura  = "cobertura"
	badgePropuestas = "propuestas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/insignia/cobertura.svg", s.coverageBadge)
		p.HandleFunc("GET /{org}/{proj}/insignia/propuestas.svg", s.proposalsBadge)
		const b = "/{org}/{proj}/ajustes/insignias"
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.badgePublish)))
		p.HandleFunc("POST "+b+"/clave", s.project(s.writer(authz.ProjectSettings, s.badgeKeyNew)))
		p.HandleFunc("POST "+b+"/clave/quitar", s.project(s.writer(authz.ProjectSettings, s.badgeKeyRemove)))
	})
	vbase.AuditText(audit.BadgePublished, textos.EntregaEAudInsigniaPublicada)
	vbase.AuditText(audit.BadgeUnpublished, textos.EntregaEAudInsigniaRetirada)
	vbase.AuditText(audit.BadgeKeyCreated, textos.EntregaEAudClaveInsignias)
	vbase.AuditText(audit.BadgeKeyRemoved, textos.EntregaEAudClaveAnulada)
}

// publishedBadge es badgeAccess para las publicadas a mano: sin publicar no hay insignia para nadie; publicada, la ve quien
// lee el proyecto sin cuenta, quien trae la clave o quien tiene may en él. Con falso ya contestó.
func (s *Server) publishedBadge(w http.ResponseWriter, r *http.Request, badge string, may authz.Action) (p store.Project, estilo, cache string, ok bool) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	ctx := r.Context()
	p, found := s.badgeProject(r)
	if !found {
		if org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org")); err == nil && s.movedProject(w, r, org, actorOf(nil)) {
			return p, "", "", false
		}
		badgeNotFound(w)
		return p, "", "", false
	}
	cache = s.badgeGrant(r, p, badge, may)
	if cache == "" {
		badgeNotFound(w)
		return p, "", "", false
	}
	switch estilo = r.URL.Query().Get("estilo"); estilo {
	case "", "plano":
		estilo = "plano"
	case "plano-cuadrado":
	default:
		http.Error(w, textos.EntregaEEstiloDesconocido.T(ctx), http.StatusBadRequest)
		return p, "", "", false
	}
	return p, estilo, cache, true
}

// badgeGrant dice cómo se sirve la insignia a esta petición: la caché que le toca, o vacío si no se sirve.
func (s *Server) badgeGrant(r *http.Request, p store.Project, badge string, may authz.Action) string {
	ctx := r.Context()
	if s.analysis == nil {
		return ""
	}
	shown, err := s.analysis.BadgeShown(ctx, p.ID, badge)
	if err != nil {
		s.logErr(r, err)
	}
	if err != nil || !shown {
		return ""
	}
	if s.canView(ctx, p, nil) {
		return badgeCachePublic
	}
	if key := r.URL.Query().Get("clave"); key != "" {
		good, err := s.analysis.BadgeKeyOK(ctx, p.ID, key)
		if err != nil {
			s.logErr(r, err)
		}
		// La clave hace de visibilidad y de nada más: un proyecto cerrado, en duda o fuera de una instalación que no admite
		// nada público tampoco se ve con ella.
		open := p
		open.Visibility = authz.VisPublic
		if good && s.canView(ctx, open, nil) {
			return badgeCachePrivate
		}
	}
	if u, in := s.currentUser(r); in && s.can(ctx, &u, may, vbase.ProjectRef{Project: p}) {
		return badgeCachePrivate
	}
	return ""
}

func (s *Server) coverageBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, cache, ok := s.publishedBadge(w, r, analysis.BadgeCoverage, authz.ProjectLand)
	if !ok {
		return
	}
	b, status := Badge{Kind: badgeCobertura, Label: textos.EntregaEInsCobertura.T(r.Context()), Value: textos.EntregaFInsSinDatos.T(r.Context())}, http.StatusOK
	covered, total, err := s.analysis.CoverageTotals(r.Context(), p.ID)
	switch {
	case err != nil:
		s.logErr(r, err)
		b.Kind, status = badgeSinDatos, http.StatusServiceUnavailable
	case total > 0:
		b.Value = vcodigo.AnalysisPercent(idioma.Con(r.Context(), "es"), covered, total) // la insignia solo está en español
	default:
		b.Kind = badgeSinDatos
	}
	writeBadgeCached(w, r, RenderBadge(b, estilo), status, cache)
}

func (s *Server) proposalsBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, cache, ok := s.publishedBadge(w, r, analysis.BadgeProposals, authz.ProjectRead)
	if !ok {
		return
	}
	b, status := Badge{Kind: badgePropuestas, Label: textos.EntregaEInsPropuestas.T(r.Context()), Value: textos.EntregaEInsNingunaAbierta.T(r.Context())}, http.StatusOK
	rows, err := s.q.CountProposals(r.Context(), p.ID)
	if err != nil {
		s.logErr(r, err)
		b.Kind, b.Value, status = badgeSinDatos, textos.EntregaFInsSinDatos.T(r.Context()), http.StatusServiceUnavailable
	}
	for _, x := range rows {
		if x.State == "open" && x.N > 0 {
			b.Value = textos.EntregaEInsAbiertas.T(r.Context(), int(x.N))
		}
	}
	writeBadgeCached(w, r, RenderBadge(b, estilo), status, cache)
}

// ---- ajustes ----

var manualBadgeTitles = []struct {
	Key   string
	Title idioma.Texto
}{
	{analysis.BadgeCoverage, textos.EntregaEInsTituloCobertura},
	{analysis.BadgeProposals, textos.EntregaEInsTituloAbiertas},
	{analysis.BadgeGreen, textos.EntregaEInsTituloTronco},
}

func (s *Server) manualBadges(ctx context.Context, ref vbase.ProjectRef, public bool) vbase.ManualBadgesVM {
	vm := vbase.ManualBadgesVM{Base: ref.Base(), Public: public}
	if s.analysis == nil {
		return vm
	}
	got, err := s.analysis.Publication(ctx, ref.Project.ID)
	if err != nil {
		slog.ErrorContext(ctx, "insignias: no se pudo leer lo publicado", "proyecto", ref.Project.Slug, "error", err)
		return vm
	}
	if !got.KeyAt.IsZero() {
		vm.KeyAt = got.KeyAt.Local().Format("2006-01-02")
	}
	for _, x := range manualBadgeTitles {
		if public && x.Key == analysis.BadgeGreen { // en un proyecto público ya se sirve sola
			continue
		}
		sh, _ := community.PublishedShield(s.abs(ref.Base()), ref.Project.Name, x.Key, "")
		vm.Rows = append(vm.Rows, vbase.ManualBadgeRow{Key: x.Key, Title: x.Title.T(ctx), Markdown: sh.Markdown, Published: got.Has(x.Key)})
	}
	return vm
}

// badgeSettingsDone vuelve a los ajustes diciendo qué pasó.
func (s *Server) badgeSettingsDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, err error, done string) {
	var agent *analysis.AgentError
	switch {
	case err == nil:
		s.finish(w, r, ref.Base()+"/ajustes", nil, done)
	case errors.As(err, &agent):
		s.fail(w, r, http.StatusForbidden, textos.EntregaENoSeCambio.T(r.Context()), agent.In(r.Context()))
	case errors.Is(err, analysis.ErrBadge):
		s.fail(w, r, http.StatusUnprocessableEntity, textos.EntregaENoSeCambio.T(r.Context()), idioma.Mensaje(r.Context(), err))
	case errors.Is(err, analysis.ErrNotFound):
		s.finish(w, r, ref.Base()+"/ajustes", nil, textos.EntregaEYaNoHabiaClave.T(r.Context()))
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaENoSeGuardo.T(r.Context()), textos.EntregaEFalloNuestro.T(r.Context()))
	}
}

func (s *Server) badgePublish(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	on, done := r.PostFormValue("publicar") == "1", textos.EntregaEInsRetirada.T(r.Context())
	if on {
		done = textos.EntregaEInsPublicadaOk.T(r.Context())
	}
	s.badgeSettingsDone(w, r, ref, s.analysis.SetBadge(r.Context(), ref.Project, r.PostFormValue("insignia"), on, authz.ActorOf(u), clientIP(r)), done)
}

func (s *Server) badgeKeyRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.badgeSettingsDone(w, r, ref, s.analysis.RemoveBadgeKey(r.Context(), ref.Project, authz.ActorOf(u), clientIP(r)), textos.EntregaEClaveAnulada.T(r.Context()))
}

func (s *Server) badgeKeyNew(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	key, err := s.analysis.NewBadgeKey(r.Context(), ref.Project, authz.ActorOf(u), clientIP(r))
	if err != nil {
		s.badgeSettingsDone(w, r, ref, err, "")
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, &u, "general", textos.EntregaEClaveDeInsignias.T(r.Context()))
	if !ok {
		return
	}
	vm := vcomunidad.BadgeKeyVM{PS: base, Key: key}
	got, err := s.analysis.Publication(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
	}
	for _, x := range got.Badges {
		if sh, ok := community.PublishedShield(s.abs(ref.Base()), ref.Project.Name, x, key); ok {
			vm.Snippets = append(vm.Snippets, vbase.BadgeSnippet{ID: "insc-" + sh.Key, Title: sh.Title, Markdown: sh.Markdown})
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	s.render(w, r, http.StatusOK, vcomunidad.BadgeKeyView(vm))
}
