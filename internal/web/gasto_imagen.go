package web

// Imagen para el README con solo el total de tokens del periodo elegido. Apagada por omisión; la enciende y la apaga una
// persona dueña del proyecto desde la web (project.visibility; no hay API, así que un token de agente no puede). Encendida,
// se sirve como las demás insignias: solo de un proyecto que un anónimo puede leer.
// GET /{org}/{proj}/gasto.svg · POST /{org}/{proj}/gasto/imagen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

const badgeGasto = "gasto"

// usageBadgeMarkdown es lo que se pega en el README.
func usageBadgeMarkdown(ctx context.Context, baseURL string, ref vbase.ProjectRef) string {
	base := strings.TrimRight(baseURL, "/") + ref.Base()
	return "[![" + textos.EnjambreParteImagenAlt.T(ctx, ref.Project.Name) + "](" + base + "/gasto.svg)](" + base + "/gasto)"
}

// usageBadge sirve la imagen. Apagada, de un proyecto que no se ve en público o que no existe: el mismo 404.
func (s *Server) usageBadge(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	ctx := r.Context()
	none := func() {
		h.Set("Cache-Control", "public, max-age=10")
		http.Error(w, textos.EnjambreParteNoEncontrado.T(ctx), http.StatusNotFound)
	}
	p, ok := s.badgeProject(r)
	if !ok || !s.canView(ctx, p, nil) {
		none()
		return
	}
	days, err := s.q.GetUsageBadge(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		none()
		return
	}
	var t store.TokenUsageTotalsRow
	if err == nil {
		since, until := tokenUsageRange(time.Now(), int(days))
		t, err = s.q.TokenUsageTotals(ctx, store.TokenUsageTotalsParams{ProjectID: p.ID, Since: since, Until: until})
	}
	if err != nil {
		s.logErr(r, err)
		h.Set("Cache-Control", "no-store")
		http.Error(w, textos.EnjambreParteNoDisponible.T(ctx), http.StatusServiceUnavailable)
		return
	}
	body := RenderBadge(Badge{Kind: badgeGasto, Label: textos.EnjambreParteInsigniaDias.T(ctx, int(days)),
		Value: vadmin.TokenSum(t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens)}, "plano")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Type", "image/svg+xml; charset=utf-8")
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// usageBadgeSave enciende la imagen con un periodo o, con dias=0, la apaga.
func (s *Server) usageBadgeSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	days, err := strconv.Atoi(r.PostFormValue("dias"))
	if err != nil || days != 0 && !slices.Contains(vadmin.TokenUsagePeriods, days) {
		http.Error(w, textos.EnjambrePartePeriodoDesconocido.T(ctx), http.StatusBadRequest)
		return
	}
	action := audit.TokenUsageBadgeOn
	if days == 0 {
		action = audit.TokenUsageBadgeOff
		_, err = s.q.DeleteUsageBadge(ctx, ref.Project.ID)
	} else {
		err = s.q.SetUsageBadge(ctx, store.SetUsageBadgeParams{ProjectID: ref.Project.ID, Days: int32(days)})
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoGuardamosImagen.T(ctx), textos.EnjambreParteFalloBase.T(ctx))
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Project.OrgID, Action: action, ResourceKind: "project", ResourceID: ref.Project.Slug,
		Detail: map[string]any{"días": days}, IP: clientIP(r)}.By(authz.ActorOf(u))) // idioma: no (clave del detalle)
	http.Redirect(w, r, ref.Base()+"/gasto", http.StatusSeeOther)
}
