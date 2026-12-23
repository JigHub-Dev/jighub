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
	"strconv"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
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
	auditLabels[audit.BadgePublished] = "Publicó una insignia"
	auditLabels[audit.BadgeUnpublished] = "Retiró una insignia publicada"
	auditLabels[audit.BadgeKeyCreated] = "Creó la clave de insignias"
	auditLabels[audit.BadgeKeyRemoved] = "Anuló la clave de insignias"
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
		http.Error(w, "estilo desconocido: usa plano o plano-cuadrado", http.StatusBadRequest)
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
	if u, in := s.currentUser(r); in && s.can(ctx, &u, may, ProjectRef{Project: p}) {
		return badgeCachePrivate
	}
	return ""
}

func (s *Server) coverageBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, cache, ok := s.publishedBadge(w, r, analysis.BadgeCoverage, authz.ProjectLand)
	if !ok {
		return
	}
	b, status := Badge{Kind: badgeCobertura, Label: "cobertura", Value: "sin datos"}, http.StatusOK
	covered, total, err := s.analysis.CoverageTotals(r.Context(), p.ID)
	switch {
	case err != nil:
		s.logErr(r, err)
		b.Kind, status = badgeSinDatos, http.StatusServiceUnavailable
	case total > 0:
		b.Value = analysisPercent(covered, total)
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
	b, status := Badge{Kind: badgePropuestas, Label: "propuestas", Value: "ninguna abierta"}, http.StatusOK
	rows, err := s.q.CountProposals(r.Context(), p.ID)
	if err != nil {
		s.logErr(r, err)
		b.Kind, b.Value, status = badgeSinDatos, "sin datos", http.StatusServiceUnavailable
	}
	for _, x := range rows {
		if x.State == "open" && x.N > 0 {
			b.Value = strconv.FormatInt(x.N, 10) + " abiertas"
			if x.N == 1 {
				b.Value = "1 abierta"
			}
		}
	}
	writeBadgeCached(w, r, RenderBadge(b, estilo), status, cache)
}

// ---- ajustes ----

// ManualBadgesVM son las insignias que se publican a mano, en los ajustes del proyecto.
type ManualBadgesVM struct {
	Base   string // ruta del proyecto
	Public bool
	KeyAt  string // cuándo se creó la clave; vacío, no hay
	Rows   []ManualBadgeRow
}

// ManualBadgeRow es una de ellas.
type ManualBadgeRow struct {
	Key, Title, Markdown string
	Published            bool
}

// BadgeKeyVM es la página que enseña la clave recién creada.
type BadgeKeyVM struct {
	PS       ProjectSettingsVM
	Key      string
	Snippets []BadgeSnippet
}

var manualBadgeTitles = []struct{ key, title string }{
	{analysis.BadgeCoverage, "Cobertura"},
	{analysis.BadgeProposals, "Propuestas abiertas"},
	{analysis.BadgeGreen, "Estado del tronco"},
}

func (s *Server) manualBadges(ctx context.Context, ref ProjectRef, public bool) ManualBadgesVM {
	vm := ManualBadgesVM{Base: ref.Base(), Public: public}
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
		if public && x.key == analysis.BadgeGreen { // en un proyecto público ya se sirve sola
			continue
		}
		sh, _ := community.PublishedShield(s.abs(ref.Base()), ref.Project.Name, x.key, "")
		vm.Rows = append(vm.Rows, ManualBadgeRow{Key: x.key, Title: x.title, Markdown: sh.Markdown, Published: got.Has(x.key)})
	}
	return vm
}

// badgeSettingsDone vuelve a los ajustes diciendo qué pasó.
func (s *Server) badgeSettingsDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, err error, done string) {
	var agent *analysis.AgentError
	switch {
	case err == nil:
		s.finish(w, r, ref.Base()+"/ajustes", nil, done)
	case errors.As(err, &agent):
		s.fail(w, r, http.StatusForbidden, "No se cambió", agent.Msg)
	case errors.Is(err, analysis.ErrBadge):
		s.fail(w, r, http.StatusUnprocessableEntity, "No se cambió", err.Error())
	case errors.Is(err, analysis.ErrNotFound):
		s.finish(w, r, ref.Base()+"/ajustes", nil, "Ya no había clave.")
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
	}
}

func (s *Server) badgePublish(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	on, done := r.PostFormValue("publicar") == "1", "Insignia retirada: ya no se sirve."
	if on {
		done = "Insignia publicada."
	}
	s.badgeSettingsDone(w, r, ref, s.analysis.SetBadge(r.Context(), ref.Project, r.PostFormValue("insignia"), on, authz.ActorOf(u), clientIP(r)), done)
}

func (s *Server) badgeKeyRemove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.badgeSettingsDone(w, r, ref, s.analysis.RemoveBadgeKey(r.Context(), ref.Project, authz.ActorOf(u), clientIP(r)), "Clave anulada.")
}

func (s *Server) badgeKeyNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	key, err := s.analysis.NewBadgeKey(r.Context(), ref.Project, authz.ActorOf(u), clientIP(r))
	if err != nil {
		s.badgeSettingsDone(w, r, ref, err, "")
		return
	}
	base, _, ok := s.settingsBase(w, r, ref, &u, "general", "Clave de insignias")
	if !ok {
		return
	}
	vm := BadgeKeyVM{PS: base, Key: key}
	got, err := s.analysis.Publication(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
	}
	for _, x := range got.Badges {
		if sh, ok := community.PublishedShield(s.abs(ref.Base()), ref.Project.Name, x, key); ok {
			vm.Snippets = append(vm.Snippets, BadgeSnippet{ID: "insc-" + sh.Key, Title: sh.Title, Markdown: sh.Markdown})
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	s.render(w, r, http.StatusOK, badgeKeyView(vm))
}
