package congelacion

// Lo que entra saltándose una ventana (docs/diseno/VENTANAS-DE-CONGELACION.md). jighub no siempre puede frenar: el socket local
// de jig, un jig que no aplica las ventanas o un permiso entregado justo antes dejan entrar. El vigilante pregunta
// aquí por cada cambio nuevo de cada tronco y, si entró con una ventana en vigor y sin ningún pase abierto, queda en la auditoría
// y en «Avisos» de quien mantiene el proyecto. Con un pase abierto queda solo en la auditoría.

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Skipped es la ventana que un cambio se saltó.
type Skipped struct {
	Window uuid.UUID
	Trunk  string
	Reason string
	Ends   time.Time
	// Passes son las cuentas con un pase abierto en ese momento: con alguna, puede que entrara con él.
	Passes []string
}

// SkippedAt es la ventana de principal que regía en el proyecto en at; false si ninguna.
func (s *Service) SkippedAt(ctx context.Context, projectID uuid.UUID, at time.Time) (Skipped, bool, error) {
	return s.skippedOn(ctx, projectID, Principal, at)
}

// OtherTrunksSince es desde cuándo rige la más antigua de las ventanas en vigor que alcanzan a un tronco que no es principal
// (las de todo el proyecto y las de otro tronco); false si no hay ninguna, y entonces el vigilante no mira esos troncos.
func (s *Service) OtherTrunksSince(ctx context.Context, projectID uuid.UUID) (time.Time, bool, error) {
	now := s.Now()
	var since *time.Time
	// idioma: no (etiqueta interna de la base)
	err := s.db().QueryRow(rls.Maintenance(ctx, "saber si hay que mirar los demás troncos por una congelación"), `SELECT min(starts_at) FROM freeze_windows
WHERE project_id = $1 AND trunk <> $3 AND cancelled_at IS NULL AND starts_at <= $2 AND ends_at > $2`, projectID, now, Principal).Scan(&since)
	if err != nil || since == nil {
		return time.Time{}, false, err
	}
	return *since, true, nil
}

// skippedOn es la ventana que regía en at sobre ese tronco.
func (s *Service) skippedOn(ctx context.Context, projectID uuid.UUID, trunk string, at time.Time) (Skipped, bool, error) {
	var w Skipped
	// idioma: no (etiqueta interna de la base)
	err := s.db().QueryRow(rls.Maintenance(ctx, "saber si un cambio entró durante una congelación"), `SELECT w.id, w.trunk, w.reason, w.ends_at,
  ARRAY(SELECT DISTINCT u.handle FROM freeze_passes f JOIN users u ON u.id = f.user_id
        WHERE f.window_id = w.id AND f.created_at <= $2 AND f.expires_at > $2 ORDER BY u.handle)::text[]
FROM freeze_windows w
WHERE w.project_id = $1 AND w.trunk IN ('', $3) AND w.starts_at <= $2 AND w.ends_at > $2 AND w.created_at <= $2
  AND (w.cancelled_at IS NULL OR w.cancelled_at > $2)
ORDER BY w.ends_at DESC LIMIT 1`, projectID, at, trunk).Scan(&w.Window, &w.Trunk, &w.Reason, &w.Ends, &w.Passes)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, false, nil
	}
	return w, err == nil, err
}

// Landed lo llama el vigilante con cada cambio nuevo del tronco principal. No devuelve error: un aviso que falla no para el
// vigilante, se anota en el registro.
func (s *Service) Landed(ctx context.Context, p store.Project, tx uint64, agent string, at time.Time) {
	s.LandedOn(ctx, p, Principal, tx, agent, at)
}

// LandedOn es Landed para cualquier tronco.
func (s *Service) LandedOn(ctx context.Context, p store.Project, trunk string, tx uint64, agent string, at time.Time) {
	if err := s.landed(ctx, p, trunk, tx, agent, at); err != nil {
		slog.WarnContext(ctx, "congelación: no se pudo comprobar o avisar de un cambio", "proyecto", p.JigdProject, "tronco", trunk, "tx", tx, "error", err) // idioma: no (registro)
	}
}

func (s *Service) landed(ctx context.Context, p store.Project, trunk string, tx uint64, agent string, at time.Time) error {
	w, found, err := s.skippedOn(ctx, p.ID, trunk, at)
	if err != nil || !found {
		return err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	detail := map[string]any{"ventana": w.Window.String(), "tx": tx, "agente": agent, "motivo_ventana": w.Reason, "pases": w.Passes} // idioma: no (auditoría)
	if trunk != Principal {
		detail["tronco"] = trunk // idioma: no (auditoría)
	}
	s.audit(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.FreezeSkipped, ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail})
	if len(w.Passes) > 0 {
		return nil
	}
	ids, err := notify.Maintainers(ctx, store.New(s.db()), s.az, p)
	if err != nil {
		return err
	}
	n := strconv.FormatUint(tx, 10)
	body := func(ctx context.Context) string {
		return textos.EntregaELoEntro.T(ctx, strings.Join(strings.Fields(agent), " "), textos.EntregaACuando(ctx, at)) +
			textos.EntregaEDuraHasta.T(ctx, textos.EntregaACuando(ctx, w.Ends), strings.TrimRight(w.Reason, ". "))
	}
	if trunk != Principal { // la ficha /cambio es la de principal: se lleva a la página del tronco, sin @N de principal
		return s.tell(ctx, p, ids, notify.KindRuleSkipped, "congelacion-saltada "+trunk+"@"+n, func(ctx context.Context) string { return textos.EntregaEEntroEnTronco.T(ctx, n, trunk) }, body, // idioma: no (clave del aviso)
			"/troncos?tronco="+url.QueryEscape(trunk), nil)
	}
	row := int64(tx)
	return s.tell(ctx, p, ids, notify.KindRuleSkipped, "congelacion-saltada @"+n, func(ctx context.Context) string { return textos.EntregaEEntroDurante.T(ctx, n) }, body, "/cambio/"+n, &row) // idioma: no (clave del aviso)
}
