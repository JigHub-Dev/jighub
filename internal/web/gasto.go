package web

// Gasto de tokens de los agentes (docs/API.md «Gasto de tokens»): la página del proyecto y lo que sale junto a un @N. Las
// cifras solo se leen; se envían y se borran por la API, MCP y jh. Quién gastó, con qué modelo, lo de un @N y los presupuestos
// son de los miembros (isMember); los demás ven el total del periodo. También es de los miembros cuánto rindió (lo cruzado con
// los cambios entrados y revertidos, internal/estadisticas/rinde.go), que se descarga en CSV.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// tokenUsageRange es el periodo de days días hasta hoy, con margen por la hora local de quien envía.
func tokenUsageRange(now time.Time, days int) (since, until pgtype.Date) {
	now = now.UTC()
	return pgtype.Date{Time: now.AddDate(0, 0, 1-days), Valid: true}, pgtype.Date{Time: now.AddDate(0, 0, 2), Valid: true}
}

func (s *Server) tokenUsagePageShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "estadisticas", "Gasto de tokens", vbase.Crumb{Label: "Gasto de tokens"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vbase.TokenUsageVM{Page: pg, Days: 30, Member: s.isMember(ctx, ref.Project, u)}
	if n, err := strconv.Atoi(r.URL.Query().Get("dias")); err == nil {
		for _, d := range vadmin.TokenUsagePeriods {
			if d == n {
				vm.Days = n
			}
		}
	}
	now := time.Now()
	since, until := tokenUsageRange(now, vm.Days)
	if r.URL.Query().Get("format") == "csv" {
		if !vm.Member {
			s.fail(w, r, http.StatusForbidden, "Solo para miembros", "El gasto cruzado con los cambios lo descargan los miembros del proyecto.")
			return
		}
		y, err := estadisticas.CargarRinde(ctx, s.q, ref.Project.ID, since, until)
		if err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el gasto", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
			return
		}
		estadisticas.ServirRindeCSV(w, ref.Org.Slug+"-"+ref.Project.Slug+"-"+strconv.Itoa(vm.Days)+"d", y, now)
		return
	}
	t, err := s.q.TokenUsageTotals(ctx, store.TokenUsageTotalsParams{ProjectID: ref.Project.ID, Since: since, Until: until})
	vm.Total = t.InputTokens + t.OutputTokens + t.CacheReadTokens + t.CacheWriteTokens
	if err == nil && vm.Member {
		vm.Rows, err = s.q.TokenUsageSummary(ctx, store.TokenUsageSummaryParams{ProjectID: ref.Project.ID, Since: since, Until: until})
	}
	if err == nil && vm.Member {
		vm.Yield, err = estadisticas.CargarRinde(ctx, s.q, ref.Project.ID, since, until)
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el gasto", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	if u != nil && s.can(ctx, u, authz.ProjectVisibility, ref) {
		vm.CanImage, vm.Public, vm.Markdown = true, s.canView(ctx, ref.Project, nil), usageBadgeMarkdown(s.cfg.BaseURL, ref)
		if days, err := s.q.GetUsageBadge(ctx, ref.Project.ID); err == nil {
			vm.ImageDays = int(days)
		}
	}
	if vm.Member {
		if err := s.budgetsVM(ctx, ref, u, &vm); err != nil {
			s.logErr(r, err)
		}
	}
	s.render(w, r, http.StatusOK, vadmin.TokenSpendPage(vm))
}

// changeTokenUsage es el gasto anotado para un @N; si no se puede leer, la página del cambio sale sin él. Nombra a quien gastó:
// quien llama comprueba antes que mira un miembro.
func (s *Server) changeTokenUsage(r *http.Request, ref vbase.ProjectRef, tx uint64) []store.TokenUsageOfChangeRow {
	rows, err := s.q.TokenUsageOfChange(r.Context(), store.TokenUsageOfChangeParams{ProjectID: ref.Project.ID, ChangeTx: int64(tx)})
	if err != nil {
		s.logErr(r, err)
		return nil
	}
	return rows
}
