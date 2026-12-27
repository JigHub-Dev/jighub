package accounts

// El historial de las reglas de un proyecto (docs/diseno/reglas-de-organizacion.md): quién las cambió, qué frenaron y quién se
// las saltó, sacado de la auditoría. Junta lo del proyecto (congelaciones, revisión y vistos buenos, marcadores protegidos) y lo
// que su organización puso para todos. Las zonas protegidas viven en `jig.toml`: su historial es el del archivo.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// MaxRuleHistory es cuántos hechos se miran, los más recientes.
const MaxRuleHistory = 500

// RuleEvent es un hecho sobre una regla.
type RuleEvent struct {
	ID     int64
	At     time.Time
	Action string
	Result string
	// Actor es la cuenta; vacío si lo hizo el propio jighub o la cuenta ya no existe.
	Actor string
	// FromOrg: es de la organización y vale para todos sus proyectos.
	FromOrg bool
	Detail  map[string]any
}

var projectRuleActions = []string{
	audit.FreezeCreated, audit.FreezeEnded, audit.FreezePass, audit.FreezeEntered, audit.FreezeBlocked, audit.FreezeSkipped,
	audit.FreezePassRequested, audit.FreezePassRejected,
	audit.ProjectRulesChanged, audit.ProjectTokensCut, audit.ProposalReviewSettings, audit.MarkersProtected, audit.MarkerRefused,
}

var orgRuleActions = []string{audit.OrgRulesChanged, audit.OrgTokensCut, audit.FreezeCreated, audit.FreezeEnded}

// RuleHistory son los hechos sobre las reglas de p, el más reciente primero. Quién puede verlos lo decide quien llama.
func (s *Service) RuleHistory(ctx context.Context, org store.Organization, p store.Project) ([]RuleEvent, error) {
	// Una dirección vieja puede ser de otra organización: se mira en mantenimiento y la consulta filtra por sus ids.
	ctx = rls.Maintenance(ctx, "historial de reglas: atribuye la auditoría por el identificador del proyecto") // idioma: no, registro
	// De qué proyecto es cada línea lo dice jighub_audit_proyecto_de: nunca solo el nombre, que otro pudo tener antes.
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.at, a.action, a.result, COALESCE(u.handle, ''), a.resource_kind = 'org', a.detail
FROM audit_events a LEFT JOIN users u ON u.id = a.actor_id
WHERE a.org_id = $1 AND (
    a.resource_kind = 'project' AND a.action = ANY($2::text[])
      AND jighub_audit_proyecto_de(a.org_id, a.at, a.project_id, a.resource_kind, a.resource_id, a.detail) = $3
  OR a.resource_kind = 'org' AND a.action = ANY($4::text[]) AND a.resource_id IN ($5, $1::text))
ORDER BY a.at DESC, a.id DESC LIMIT $6`, p.OrgID, projectRuleActions, p.ID, orgRuleActions, org.Slug, MaxRuleHistory)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RuleEvent, error) {
		var e RuleEvent
		var detail []byte
		if err := r.Scan(&e.ID, &e.At, &e.Action, &e.Result, &e.Actor, &e.FromOrg, &detail); err != nil {
			return e, err
		}
		_ = json.Unmarshal(detail, &e.Detail) // un detalle que no se lea no quita el hecho de la lista
		return e, nil
	})
}
