package congelacion

// Congelar toda la organización (docs/diseno/VENTANAS-DE-CONGELACION.md). No es una clase aparte de ventana: es la misma en
// cada proyecto, unidas por org_freeze, así que la puerta, los pases, jig y la repetición semanal no saben de la organización.
// Un proyecto no la puede quitar (solo endurece), y CoverNew se la pone al proyecto que nazca o llegue mientras dura.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// MaxOrgLive son las congelaciones de organización sin acabar que caben a la vez.
const MaxOrgLive = 10

// orgPushNow es a cuántos proyectos se les pasa a jig en la misma petición; a los demás, la pasada de la cola.
const orgPushNow = 20

// OrgWindow es una congelación de toda la organización.
type OrgWindow struct {
	ID            uuid.UUID
	Trunk         string // "" es cada proyecto entero
	Starts        time.Time
	Ends          time.Time
	Reason        string
	Weekly        bool
	CreatedBy     string
	ExemptHandles []string
	Projects      int // en cuántos proyectos está puesta
}

// Active dice si rige en t.
func (w OrgWindow) Active(t time.Time) bool { return !t.Before(w.Starts) && t.Before(w.Ends) }

const onlyOwners = "La congelación de toda la organización la pone y la quita un dueño: con su sesión en la web, o con un token suyo que lleve org.freeze marcado y sin recortar a proyectos."

// ManagesOrg dice si actor pone y quita las de la organización: un dueño, con su sesión o con un token suyo que lleve
// org.freeze. Un token recortado a unos proyectos no congela la organización entera.
func (s *Service) ManagesOrg(ctx context.Context, actor authz.Actor, orgID uuid.UUID) bool {
	if !actor.IsHuman() {
		return false
	}
	if actor.Token == nil {
		return s.az.Can(ctx, actor, authz.OrgSettings, authz.OrgRes(orgID))
	}
	return !actor.Token.ProjectBounded(orgID) && s.az.Can(ctx, actor, authz.OrgFreeze, authz.OrgRes(orgID))
}

// orgExempt resuelve quién podrá abrir un pase: personas de la organización. El pase pide además poder entrar cambios en el
// proyecto donde se abre.
func (s *Service) orgExempt(ctx context.Context, orgID uuid.UUID, in []string) ([]uuid.UUID, []string, error) {
	q := store.New(s.db())
	ids, handles := []uuid.UUID{}, []string{}
	for _, raw := range in {
		h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if h == "" || slices.Contains(handles, h) {
			continue
		}
		if len(handles) == MaxExempt {
			return nil, nil, refuse(accounts.KindInvalid, "Una ventana admite hasta %d personas que puedan saltársela.", MaxExempt)
		}
		u, err := q.GetUserByHandleLower(ctx, h)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		a := authz.ActorOf(u)
		member := false
		if err == nil && a.IsHuman() && !a.Disabled {
			role, rerr := s.az.OrgRole(ctx, a, orgID)
			if rerr != nil {
				return nil, nil, rerr
			}
			member = role.Valid()
		}
		if !member {
			shown := []rune(h)
			if len(shown) > 40 {
				shown = shown[:40]
			}
			return nil, nil, refuse(accounts.KindInvalid, "@%s no puede quedar como excepción: tiene que ser una persona de la organización.", string(shown))
		}
		ids, handles = append(ids, u.ID), append(handles, h)
	}
	return ids, handles, nil
}

// CreateOrg pone la ventana en todos los proyectos sin archivar de la organización.
func (s *Service) CreateOrg(ctx context.Context, c accounts.Caller, org store.Organization, in Input) (OrgWindow, error) {
	if !s.ManagesOrg(ctx, c.Actor, org.ID) {
		return OrgWindow{}, refuse(accounts.KindForbidden, onlyOwners)
	}
	ctx = rls.WithOrg(ctx, org.ID)
	reason, err := cleanReason(in.Reason)
	if err != nil {
		return OrgWindow{}, err
	}
	now, starts, ends, err := s.span(in)
	if err != nil {
		return OrgWindow{}, err
	}
	trunk := strings.TrimSpace(in.Trunk)
	if trunk != "" && trunk != Principal {
		return OrgWindow{}, refuse(accounts.KindInvalid, "En toda la organización se congela cada proyecto entero o solo su tronco principal.")
	}
	ids, handles, err := s.orgExempt(ctx, org.ID, in.Exempt)
	if err != nil {
		return OrgWindow{}, err
	}
	w := OrgWindow{ID: uuid.New(), Trunk: trunk, Starts: starts, Ends: ends, Reason: reason, Weekly: in.Weekly, CreatedBy: c.Actor.Handle, ExemptHandles: handles}
	type placed struct{ Project, Window uuid.UUID }
	var put []placed
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "freeze-org:"+org.ID.String()); err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT org_freeze) FROM freeze_windows
WHERE org_id = $1 AND org_freeze_org = $1 AND cancelled_at IS NULL AND ends_at > $2`, org.ID, now).Scan(&live); err != nil {
			return err
		}
		if live >= MaxOrgLive {
			return refuse(accounts.KindConflict, "La organización ya tiene %d congelaciones sin acabar, que son el máximo. Quita alguna.", MaxOrgLive)
		}
		rows, err := tx.Query(ctx, `INSERT INTO freeze_windows (project_id, trunk, starts_at, ends_at, reason, exempt, created_by, repeat_weekly, org_freeze, org_freeze_org)
SELECT id, $2, $3, $4, $5, $6, $7, $8, $9, $1 FROM projects WHERE org_id = $1 AND archived_at IS NULL
RETURNING project_id, id`, org.ID, w.Trunk, w.Starts, w.Ends, w.Reason, ids, c.Actor.ID, w.Weekly, w.ID)
		if err != nil {
			return err
		}
		if put, err = pgx.CollectRows(rows, pgx.RowToStructByPos[placed]); err != nil {
			return err
		}
		if len(put) == 0 {
			return refuse(accounts.KindConflict, "La organización no tiene ningún proyecto que congelar.")
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &org.ID, Action: audit.FreezeCreated, ResourceKind: "org",
			ResourceID: org.Slug, IP: c.IP, Detail: map[string]any{"ventana": w.ID.String(), "tronco": w.Trunk, "desde": w.Starts,
				"hasta": w.Ends, "motivo": w.Reason, "excepciones": handles, "semanal": w.Weekly, "proyectos": len(put)}}.By(c.Actor))
	})
	if err != nil {
		return OrgWindow{}, err
	}
	w.Projects = len(put)
	for _, p := range put {
		s.changed(ctx, p.Project, Window{ID: p.Window, Trunk: w.Trunk, Starts: w.Starts, Ends: w.Ends, Reason: w.Reason}, c.Actor.Handle, false)
	}
	for i, p := range put {
		if i == orgPushNow {
			break
		}
		s.push(ctx, p.Project, p.Window)
	}
	return w, nil
}

// ListOrg son las congelaciones de la organización sin quitar que no han acabado, la que antes empieza primero.
func (s *Service) ListOrg(ctx context.Context, orgID uuid.UUID) ([]OrgWindow, error) {
	ctx = rls.WithOrg(ctx, orgID)
	rows, err := s.db().Query(ctx, `SELECT DISTINCT ON (w.org_freeze) w.org_freeze, w.trunk, w.starts_at, w.ends_at, w.reason, w.repeat_weekly, COALESCE(u.handle, ''),
  ARRAY(SELECT e.handle FROM users e WHERE e.id = ANY(w.exempt) ORDER BY e.handle)::text[], count(*) OVER (PARTITION BY w.org_freeze)
FROM freeze_windows w LEFT JOIN users u ON u.id = w.created_by
WHERE w.org_id = $1 AND w.org_freeze_org = $1 AND w.org_freeze IS NOT NULL AND w.cancelled_at IS NULL AND w.ends_at > $2
ORDER BY w.org_freeze, w.starts_at`, orgID, s.Now())
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrgWindow, error) {
		var w OrgWindow
		err := r.Scan(&w.ID, &w.Trunk, &w.Starts, &w.Ends, &w.Reason, &w.Weekly, &w.CreatedBy, &w.ExemptHandles, &w.Projects)
		return w, err
	})
	slices.SortFunc(out, func(a, b OrgWindow) int {
		if n := a.Starts.Compare(b.Starts); n != 0 {
			return n
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return out, err
}

// EndOrg quita la congelación de todos los proyectos a la vez.
func (s *Service) EndOrg(ctx context.Context, c accounts.Caller, org store.Organization, id uuid.UUID) error {
	if !s.ManagesOrg(ctx, c.Actor, org.ID) {
		return refuse(accounts.KindForbidden, onlyOwners)
	}
	ctx = rls.WithOrg(ctx, org.ID)
	now := s.Now().UTC()
	type gone struct {
		Project, Window uuid.UUID
		Trunk           string
		Starts, Ends    time.Time
		Reason          string
	}
	var out []gone
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "freeze-org:"+org.ID.String()); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE freeze_windows SET cancelled_at = $3, cancelled_by = $4, jig_removing = true
WHERE org_freeze = $1 AND org_id = $2 AND org_freeze_org = $2 AND cancelled_at IS NULL AND ends_at > $3
RETURNING project_id, id, trunk, starts_at, ends_at, reason`,
			id, org.ID, now, c.Actor.ID)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[gone]); err != nil {
			return err
		}
		if len(out) == 0 {
			return refuse(accounts.KindNotFound, "Esa congelación no existe, ya acabó o ya la quitaron.")
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &org.ID, Action: audit.FreezeEnded, ResourceKind: "org",
			ResourceID: org.Slug, IP: c.IP, Detail: map[string]any{"ventana": id.String(), "proyectos": len(out)}}.By(c.Actor))
	})
	if err != nil {
		return err
	}
	for _, p := range out {
		s.changed(ctx, p.Project, Window{ID: p.Window, Trunk: p.Trunk, Starts: p.Starts, Ends: p.Ends, Reason: p.Reason}, c.Actor.Handle, true)
	}
	for i, p := range out {
		if i == orgPushNow {
			break
		}
		s.push(ctx, p.Project, p.Window)
	}
	return nil
}

// CoverNew pone las congelaciones de organización vivas en los proyectos que aún no las tienen: los creados, desarchivados o
// traspasados a ella después de ponerlas.
func (s *Service) CoverNew(ctx context.Context) error {
	ctx = rls.Maintenance(ctx, "cubrir los proyectos nuevos con la congelación de su organización")
	_, err := s.db().Exec(ctx, `INSERT INTO freeze_windows (project_id, trunk, starts_at, ends_at, reason, exempt, created_by, repeat_weekly, org_freeze, org_freeze_org)
SELECT p.id, w.trunk, w.starts_at, w.ends_at, w.reason, w.exempt, w.created_by, w.repeat_weekly, w.org_freeze, w.org_freeze_org
FROM (SELECT DISTINCT ON (org_freeze) * FROM freeze_windows
      WHERE org_freeze IS NOT NULL AND org_freeze_org = org_id AND cancelled_at IS NULL AND ends_at > $1
      ORDER BY org_freeze, starts_at) w
JOIN projects p ON p.org_id = w.org_freeze_org AND p.archived_at IS NULL
WHERE NOT EXISTS (SELECT 1 FROM freeze_windows x WHERE x.org_freeze = w.org_freeze AND x.project_id = p.id
                  AND (x.cancelled_at IS NOT NULL OR x.ends_at > $1))
ON CONFLICT DO NOTHING`, s.Now().UTC())
	if err != nil {
		return fmt.Errorf("congelaciones de organización: %w", err)
	}
	return nil
}
