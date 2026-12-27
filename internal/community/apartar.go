package community

// Apartar una tarea para empezar («me encargo»): quien llega dice que la lleva, para que dos no
// hagan lo mismo. No asigna, no da permisos y no promete nada. Apagado de origen en cada proyecto. Caduca sola, sin barrido:
// deja de contar cuando pasan los días del proyecto sin un comentario de quien la lleva (o de sus agentes) y sin una propuesta
// abierta suya que diga cerrarla. La asignación de quien mantiene y la cola de agentes mandan sobre ella.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los de fábrica y los mayores que se admiten. ClaimsEverywhere cuenta las de una persona y sus agentes en toda la instalación.
const (
	ClaimDaysDefault      = 7
	ClaimDaysMax          = 60
	ClaimPerPersonDefault = 2
	ClaimPerPersonMax     = 20
	ClaimsEverywhere      = 10
)

// Códigos de los rechazos (GateCode).
const (
	CodeClaimsOff    = "claims_off"
	CodeNotClaimable = "not_claimable"
	CodeClaimed      = "already_claimed"
	CodeClaimLimit   = "claim_limit"
	CodeClaimExpired = "claim_expired"
	CodeClaimRemoved = "claim_removed"
)

// ErrNoClaim: no hay nada apartado que soltar o quitar.
var ErrNoClaim = userError{textos.ComunidadDominioSinTareaApartada}

// ClaimSettings es lo que un proyecto permite apartar.
type ClaimSettings struct {
	Enabled   bool
	Days      int // días sin avance antes de caducar
	PerPerson int // a la vez por persona (con sus agentes) en este proyecto
}

// TaskClaim es una tarea apartada que sigue en pie.
type TaskClaim struct {
	IssueID, ProjectID, OrgID uuid.UUID
	Number                    int
	Title                     string
	OrgSlug, ProjectSlug      string
	UserID, OwnerID           uuid.UUID
	Handle, Kind              string // vacíos para quien tiene un bloqueo personal con quien la lleva
	Responsible               string // quien responde por el agente: persona u organización
	ResponsibleUser           *uuid.UUID
	Since, Seen, Until        time.Time
	InProposal                bool // ya tiene una propuesta abierta: no caduca mientras siga
}

// Las condiciones para que una fila siga contando, sin mirar el plazo. Piden los alias c (issue_claims), i (issues),
// p (projects) y s (project_interaction).
const claimStanding = `c.removed_at IS NULL AND i.state = 'open' AND s.claims_enabled
	AND p.visibility = 'public' AND p.quarantined_at IS NULL AND p.archived_at IS NULL AND NOT p.issues_off
	AND NOT EXISTS (SELECT 1 FROM issue_assignees x WHERE x.issue_id = c.issue_id)
	AND NOT EXISTS (SELECT 1 FROM issue_queue x WHERE x.issue_id = c.issue_id)
	AND NOT EXISTS (SELECT 1 FROM users x WHERE (x.id = c.user_id OR x.id = c.owner_id) AND x.disabled_at IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM project_blocks x WHERE x.project_id = c.project_id AND (x.user_id = c.user_id OR x.user_id = c.owner_id)
		AND (x.expires_at IS NULL OR x.expires_at > now()))
	AND NOT EXISTS (SELECT 1 FROM org_blocks x WHERE x.org_id = p.org_id AND (x.user_id = c.user_id OR x.user_id = c.owner_id))`

// El último avance: cuando la apartó o el último comentario de quien la lleva o de sus agentes.
const claimSeen = `greatest(c.claimed_at, (SELECT max(m.created_at) FROM conv_comments m JOIN users w ON w.id = m.author_id
	WHERE m.project_id = c.project_id AND m.subject_kind = 'issue' AND m.subject_key = (SELECT i.number::text) AND m.role = 'comment'
	  AND m.deleted_at IS NULL AND (w.id = c.user_id OR w.id = c.owner_id OR w.responsible_user_id = c.owner_id)))`

// claimedNow es la condición SQL «alguien la tiene apartada y en plazo», para listas que ya usan los alias i y p.
const claimedNow = `EXISTS (SELECT 1 FROM issue_claims c JOIN project_interaction s ON s.project_id = c.project_id
	WHERE c.issue_id = i.id AND ` + claimStanding + ` AND ` + claimSeen + ` + make_interval(days => s.claims_days) > now())`

type claimDB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// claimOwner es a quien se le cuentan las de u: la persona u organización que responde por el agente, o la propia cuenta.
func claimOwner(u store.User) uuid.UUID {
	if u.Kind == "agent" {
		if u.ResponsibleUserID != nil {
			return *u.ResponsibleUserID
		}
		if u.ResponsibleOrgID != nil {
			return *u.ResponsibleOrgID
		}
	}
	return u.ID
}

// ClaimSettingsOf son los ajustes del proyecto; apagado si nadie los puso.
func (s *Service) ClaimSettingsOf(ctx context.Context, projectID uuid.UUID) (ClaimSettings, error) {
	out := ClaimSettings{Days: ClaimDaysDefault, PerPerson: ClaimPerPersonDefault}
	err := s.pool.QueryRow(ctx, `SELECT claims_enabled, claims_days, claims_max FROM project_interaction WHERE project_id = $1`, projectID).
		Scan(&out.Enabled, &out.Days, &out.PerPerson)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return out, err
}

// SetClaimSettings guarda los ajustes. Quien llama ya comprobó que mantiene el proyecto. Apagar no borra nada: lo apartado deja
// de contar y de verse.
func (s *Service) SetClaimSettings(ctx context.Context, p store.Project, by store.User, in ClaimSettings) error {
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioApartarPersonas}
	}
	if in.Days < 1 || in.Days > ClaimDaysMax {
		return userData(func(ctx context.Context) string { return textos.ComunidadDominioApartarDias.T(ctx, ClaimDaysMax) })
	}
	if in.PerPerson < 1 || in.PerPerson > ClaimPerPersonMax {
		return userData(func(ctx context.Context) string {
			return textos.ComunidadDominioApartarALaVez.T(ctx, ClaimPerPersonMax)
		})
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO project_interaction (project_id, claims_enabled, claims_days, claims_max, updated_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (project_id) DO UPDATE SET claims_enabled = EXCLUDED.claims_enabled, claims_days = EXCLUDED.claims_days,
			claims_max = EXCLUDED.claims_max, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		p.ID, in.Enabled, in.Days, in.PerPerson, by.ID)
	return err
}

// claimsWhere son las apartadas en pie que cumplen where (sus parámetros empiezan en $1). Las que pasaron el plazo solo quedan
// si tienen una propuesta abierta.
func (s *Service) claimsWhere(ctx context.Context, db claimDB, where string, args ...any) ([]TaskClaim, error) {
	rows, err := db.Query(ctx, `SELECT c.issue_id, c.project_id, p.org_id, i.number, i.title, o.slug, p.slug, c.user_id, c.owner_id,
			u.handle, u.kind, coalesce(r.handle, ro.slug, ''), u.responsible_user_id, c.claimed_at, `+claimSeen+`, s.claims_days
		FROM issue_claims c
		JOIN issues i ON i.id = c.issue_id
		JOIN projects p ON p.id = c.project_id
		JOIN organizations o ON o.id = p.org_id
		JOIN project_interaction s ON s.project_id = c.project_id
		JOIN users u ON u.id = c.user_id
		LEFT JOIN users r ON r.id = u.responsible_user_id
		LEFT JOIN organizations ro ON ro.id = u.responsible_org_id
		WHERE `+claimStanding+` AND (`+where+`)
		ORDER BY c.claimed_at, o.slug, p.slug, i.number
		LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []TaskClaim
	for rows.Next() {
		var c TaskClaim
		var days int
		if err := rows.Scan(&c.IssueID, &c.ProjectID, &c.OrgID, &c.Number, &c.Title, &c.OrgSlug, &c.ProjectSlug, &c.UserID, &c.OwnerID,
			&c.Handle, &c.Kind, &c.Responsible, &c.ResponsibleUser, &c.Since, &c.Seen, &days); err != nil {
			return nil, err
		}
		c.Until = c.Seen.AddDate(0, 0, days)
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	now := time.Now()
	out := make([]TaskClaim, 0, len(all))
	for _, c := range all {
		family, _, err := s.claimProposals(ctx, db, c.ProjectID, c.OrgSlug, c.ProjectSlug, c.Number, c.UserID, c.OwnerID)
		if err != nil {
			return nil, err
		}
		c.InProposal = family
		if c.InProposal || now.Before(c.Until) {
			out = append(out, c)
		}
	}
	return out, nil
}

// claimProposals dice si hay propuestas abiertas que digan cerrar el issue: de la cuenta y los suyos (family) o de otros.
func (s *Service) claimProposals(ctx context.Context, db claimDB, projectID uuid.UUID, orgSlug, projectSlug string, number int, user, owner uuid.UUID) (family, others bool, err error) {
	rows, err := db.Query(ctx, `SELECT pr.title || E'\n' || coalesce(d.body, ''),
			EXISTS (SELECT 1 FROM users w WHERE w.id = pr.author_id AND (w.id = $2 OR w.id = $3 OR w.responsible_user_id = $3))
		FROM proposals pr
		LEFT JOIN conv_comments d ON d.project_id = pr.project_id AND d.subject_kind = 'proposal' AND d.subject_key = pr.number::text
		     AND d.role = 'description' AND d.deleted_at IS NULL
		WHERE pr.state = 'open' AND pr.project_id = $1 AND (pr.title || ' ' || coalesce(d.body, '')) LIKE '%#' || $4::text || '%'`,
		projectID, user, owner, strconv.Itoa(number))
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		var mine bool
		if err := rows.Scan(&text, &mine); err != nil {
			return false, false, err
		}
		for _, m := range issues.Mentions(text, projectSlug, orgSlug) {
			if m.Fixes && m.Project == "" && m.Number == number {
				family, others = family || mine, others || !mine
			}
		}
	}
	return family, others, rows.Err()
}

// ClaimOf es quién tiene apartado el issue; nil si nadie.
func (s *Service) ClaimOf(ctx context.Context, p store.Project, number int) (*TaskClaim, error) {
	list, err := s.claimsWhere(ctx, s.pool, `c.project_id = $1 AND i.number = $2`, p.ID, number)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ProjectClaims son las tareas apartadas de un proyecto que quien llama puede leer.
func (s *Service) ProjectClaims(ctx context.Context, p store.Project) ([]TaskClaim, error) {
	return s.claimsWhere(ctx, s.pool, `c.project_id = $1`, p.ID)
}

// ClaimsBy son las de u y sus agentes en toda la instalación; si u es un agente, las de quien responde por él. Quien llama deja
// fuera los proyectos que la credencial no lee.
func (s *Service) ClaimsBy(ctx context.Context, u store.User) ([]TaskClaim, error) {
	ctx = rls.Maintenance(ctx, "apartar: las tareas de una persona están en proyectos de varias organizaciones") // idioma: no
	return s.claimsWhere(ctx, s.pool, `c.owner_id = $1`, claimOwner(u))
}

// VeilClaims quita el nombre donde no toca: con un bloqueo personal entre quien mira y quien la lleva no se dice quién es, y el
// responsable que oculta su perfil no se nombra. Las cuentas y los bloqueos de toda la lista se leen de una vez.
func (s *Service) VeilClaims(ctx context.Context, actor authz.Actor, viewer *store.User, list []TaskClaim) error {
	var ids []uuid.UUID
	for _, c := range list {
		if viewer != nil {
			ids = append(ids, c.UserID)
		}
		if c.ResponsibleUser != nil {
			ids = append(ids, *c.ResponsibleUser)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := s.q.UsersByIDs(ctx, ids)
	if err != nil {
		return err
	}
	users := make(map[uuid.UUID]store.User, len(found))
	for _, u := range found {
		users[u.ID] = u
	}
	blocked := map[uuid.UUID]bool{} // por la raíz de quien la lleva
	if viewer != nil {
		var roots []uuid.UUID
		for _, c := range list {
			holder, ok := users[c.UserID]
			if !ok {
				return pgx.ErrNoRows
			}
			roots = append(roots, Root(holder))
		}
		others, err := s.q.BlockedAmong(ctx, store.BlockedAmongParams{Root: Root(*viewer), Others: roots})
		if err != nil {
			return err
		}
		for _, id := range others {
			blocked[id] = true
		}
	}
	for i := range list {
		c := &list[i]
		if viewer != nil && blocked[Root(users[c.UserID])] {
			c.Handle, c.Responsible = "", ""
			continue
		}
		if c.ResponsibleUser != nil {
			resp, ok := users[*c.ResponsibleUser]
			if !ok {
				return pgx.ErrNoRows
			}
			if !s.CanSeeProfile(ctx, actor, resp) {
				c.Responsible = ""
			}
		}
	}
	return nil
}

// claimRules son las puertas del proyecto y de la cuenta, antes de mirar el issue. member: la credencial es del proyecto, y los
// límites de interacción no le tocan.
func (s *Service) claimRules(ctx context.Context, p store.Project, u store.User, member bool, cfg ClaimSettings) error {
	if !cfg.Enabled {
		return gateErr(CodeClaimsOff, textos.ComunidadDominioApartarApagado)
	}
	if p.Visibility != "public" || p.ArchivedAt.Valid || p.QuarantinedAt.Valid || p.IssuesOff {
		return gateErr(CodeNotClaimable, textos.ComunidadDominioApartarPublicos)
	}
	if u.DisabledAt.Valid {
		return gateErr(CodeNotClaimable, textos.ComunidadDominioCuentaDesactivada)
	}
	if u.Kind == "agent" {
		if u.ResponsibleUserID == nil && u.ResponsibleOrgID == nil {
			return gateErr(CodeNotClaimable, textos.ComunidadDominioApartarAgenteSinResponsable)
		}
		if u.ResponsibleUserID != nil {
			resp, err := s.q.GetUser(ctx, *u.ResponsibleUserID)
			if err != nil {
				return err
			}
			if resp.DisabledAt.Valid {
				return gateErr(CodeNotClaimable, textos.ComunidadDominioResponsableDesactivado)
			}
		}
	}
	blocked, err := s.BlockedInProject(ctx, p.ID, u)
	if err != nil {
		return err
	}
	if blocked {
		return gateErr(CodeBlockedInProject, textos.ComunidadDominioParticipacionLimitada)
	}
	// Apartar es para proponer un cambio y contarlo en el issue: hace falta poder las dos cosas.
	if err := s.GateAs(ctx, p, u, ActComment, member); err != nil {
		return err
	}
	return s.GateAs(ctx, p, u, ActPropose, member)
}

// claimIssue comprueba que el issue se pueda apartar y devuelve su id. db puede ser una transacción: lock bloquea la fila.
func (s *Service) claimIssue(ctx context.Context, db claimDB, p store.Project, orgSlug string, u store.User, number int, lock bool) (uuid.UUID, error) {
	q := `SELECT i.id, i.state, i.locked, i.author_id,
			EXISTS (SELECT 1 FROM issue_assignees x WHERE x.issue_id = i.id),
			EXISTS (SELECT 1 FROM issue_queue x WHERE x.issue_id = i.id),
			EXISTS (SELECT 1 FROM conv_comments d JOIN conv_moderation m ON m.comment_id = d.id AND m.kind = 'hidden'
			        WHERE d.project_id = i.project_id AND d.subject_kind = 'issue' AND d.subject_key = i.number::text AND d.role = 'description'),
			array(SELECT lower(l.name) FROM label_applications la JOIN labels l ON l.id = la.label_id
			      WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text))
		FROM issues i WHERE i.project_id = $1 AND i.number = $2`
	if lock {
		q += ` FOR UPDATE OF i`
	}
	rows, err := db.Query(ctx, q, p.ID, number)
	if err != nil {
		return uuid.Nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return uuid.Nil, err
		}
		return uuid.Nil, ErrNotFound
	}
	var id uuid.UUID
	var state string
	var locked, assigned, queued, hidden bool
	var author *uuid.UUID
	var names []string
	if err := rows.Scan(&id, &state, &locked, &author, &assigned, &queued, &hidden, &names); err != nil {
		return uuid.Nil, err
	}
	rows.Close()
	no := func(msg idioma.Texto) (uuid.UUID, error) { return uuid.Nil, gateErr(CodeNotClaimable, msg) }
	noData := func(say func(context.Context) string) (uuid.UUID, error) {
		return uuid.Nil, gateData(CodeNotClaimable, say)
	}
	ready := slices.Contains(names, strings.ToLower(labels.AgentReady))
	switch {
	case state != "open":
		return no(textos.ComunidadDominioIssueCerrado)
	case locked || hidden:
		return no(textos.ComunidadDominioIssueBloqueadoOOculto)
	case assigned:
		return no(textos.ComunidadDominioIssueConResponsable)
	case queued:
		return no(textos.ComunidadDominioIssueEnCola)
	case u.Kind == "agent" && !ready:
		return noData(func(ctx context.Context) string {
			return textos.ComunidadDominioSoloAgentesMarcadas.T(ctx, labels.AgentReady)
		})
	case !ready && !slices.Contains(names, strings.ToLower(labels.FirstChange)):
		return noData(func(ctx context.Context) string {
			return textos.ComunidadDominioSoloMarcadas.T(ctx, labels.FirstChange, labels.AgentReady)
		})
	}
	if author != nil {
		a, err := s.q.GetUser(ctx, *author)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, err
		}
		if err == nil {
			blocked, err := s.Blocked(ctx, u, a)
			if err != nil {
				return uuid.Nil, err
			}
			if blocked {
				return no(textos.ComunidadDominioNoApartarTarea)
			}
		}
	}
	_, others, err := s.claimProposals(ctx, db, p.ID, orgSlug, p.Slug, number, u.ID, claimOwner(u))
	if err != nil {
		return uuid.Nil, err
	}
	if others {
		return no(textos.ComunidadDominioYaHayPropuesta)
	}
	return id, nil
}

// claimRoom mira lo que ya hay: la fila del issue y los topes. Devuelve la apartada propia si ya la tiene.
func (s *Service) claimRoom(ctx context.Context, db claimDB, p store.Project, u store.User, issue uuid.UUID, cfg ClaimSettings) (*TaskClaim, error) {
	owner := claimOwner(u)
	cur, err := s.claimsWhere(ctx, db, `c.issue_id = $1`, issue)
	if err != nil {
		return nil, err
	}
	if len(cur) > 0 {
		if cur[0].OwnerID == owner {
			return &cur[0], nil
		}
		return nil, gateErr(CodeClaimed, textos.ComunidadDominioTareaDeOtra)
	}
	rows, err := db.Query(ctx, `SELECT c.owner_id, c.removed_at IS NOT NULL, `+claimSeen+` + make_interval(days => s.claims_days) <= now()
		FROM issue_claims c JOIN issues i ON i.id = c.issue_id JOIN project_interaction s ON s.project_id = c.project_id
		WHERE c.issue_id = $1`, issue)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if rows.Next() {
		var had uuid.UUID
		var removed, expired bool
		if err := rows.Scan(&had, &removed, &expired); err != nil {
			return nil, err
		}
		if had == owner && removed {
			return nil, gateErr(CodeClaimRemoved, textos.ComunidadDominioTareaQuitada)
		}
		if had == owner && expired {
			return nil, gateErr(CodeClaimExpired, textos.ComunidadDominioTareaCaducada)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mine, err := s.claimsWhere(ctx, db, `c.owner_id = $1 AND c.issue_id <> $2`, owner, issue)
	if err != nil {
		return nil, err
	}
	here := 0
	for _, c := range mine {
		if c.ProjectID == p.ID {
			here++
		}
	}
	if here >= cfg.PerPerson {
		return nil, gateData(CodeClaimLimit, func(ctx context.Context) string { return textos.ComunidadDominioTopeDelProyecto.T(ctx, cfg.PerPerson) })
	}
	if len(mine) >= ClaimsEverywhere {
		n := len(mine)
		return nil, gateData(CodeClaimLimit, func(ctx context.Context) string { return textos.ComunidadDominioTopeEnTotal.T(ctx, n) })
	}
	return nil, nil
}

// CanClaim dice si u podría apartar ahora el issue; el error explica por qué no.
func (s *Service) CanClaim(ctx context.Context, p store.Project, orgSlug string, u store.User, member bool, number int) error {
	cfg, err := s.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		return err
	}
	if err := s.claimRules(ctx, p, u, member, cfg); err != nil {
		return err
	}
	id, err := s.claimIssue(ctx, s.pool, p, orgSlug, u, number, false)
	if err != nil {
		return err
	}
	all := rls.Maintenance(ctx, "apartar: el tope cuenta las tareas de una persona en todos los proyectos") // idioma: no
	_, err = s.claimRoom(all, s.pool, p, u, id, cfg)
	return err
}

// ClaimTask aparta el issue para u. created es false si ya la tenía. Avisa a quien mantiene. Los permisos de la credencial los
// comprobó quien llama.
func (s *Service) ClaimTask(ctx context.Context, p store.Project, orgSlug string, u store.User, member bool, number int) (claim TaskClaim, created bool, err error) {
	cfg, err := s.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		return claim, false, err
	}
	if err := s.claimRules(ctx, p, u, member, cfg); err != nil {
		return claim, false, err
	}
	all := rls.Maintenance(ctx, "apartar: el tope cuenta las tareas de una persona en todos los proyectos") // idioma: no
	tx, err := s.pool.Begin(all)
	if err != nil {
		return claim, false, err
	}
	defer func() { _ = tx.Rollback(all) }()
	owner := claimOwner(u)
	// Un cierre por responsable: así el tope es exacto aunque sus agentes pidan a la vez.
	if _, err := tx.Exec(all, `SELECT pg_advisory_xact_lock(hashtextextended('apartar:' || $1::text, 0))`, owner.String()); err != nil {
		return claim, false, err
	}
	id, err := s.claimIssue(all, tx, p, orgSlug, u, number, true)
	if err != nil {
		return claim, false, err
	}
	have, err := s.claimRoom(all, tx, p, u, id, cfg)
	if err != nil {
		return claim, false, err
	}
	if have != nil {
		return *have, false, nil
	}
	if _, err := tx.Exec(all, `INSERT INTO issue_claims (issue_id, project_id, user_id, owner_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT (issue_id) DO UPDATE SET user_id = EXCLUDED.user_id, owner_id = EXCLUDED.owner_id, claimed_at = now(), removed_at = NULL`,
		id, p.ID, u.ID, owner); err != nil {
		return claim, false, err
	}
	list, err := s.claimsWhere(all, tx, `c.issue_id = $1`, id)
	if err != nil {
		return claim, false, err
	}
	if len(list) == 0 {
		return claim, false, gateErr(CodeNotClaimable, textos.ComunidadDominioIssueNoApartableAhora)
	}
	if err := tx.Commit(all); err != nil {
		return claim, false, err
	}
	if err := s.claimNotice(ctx, p, list[0]); err != nil {
		slog.WarnContext(ctx, "apartar: no se pudo avisar a quien mantiene", "proyecto", p.Slug, "issue", number, "error", err)
	}
	return list[0], true, nil
}

// ReleaseClaim: la suelta quien la apartó, o la persona que responde por su agente. Un agente no suelta la de su persona.
func (s *Service) ReleaseClaim(ctx context.Context, p store.Project, u store.User, number int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM issue_claims c USING issues i
		WHERE i.id = c.issue_id AND c.project_id = $1 AND i.number = $2 AND c.removed_at IS NULL AND (c.user_id = $3 OR c.owner_id = $3)`,
		p.ID, number, u.ID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoClaim
	}
	return err
}

// RemoveClaim la quita quien mantiene (una persona; el permiso lo comprobó quien llama). Quien la tenía no la vuelve a apartar
// mientras nadie más lo haga.
func (s *Service) RemoveClaim(ctx context.Context, p store.Project, by store.User, number int) error {
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioQuitarTareaPersonas}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE issue_claims c SET removed_at = now() FROM issues i
		WHERE i.id = c.issue_id AND c.project_id = $1 AND i.number = $2 AND c.removed_at IS NULL`, p.ID, number)
	if err == nil && tag.RowsAffected() == 0 {
		return userError{textos.ComunidadDominioNadieTareaApartada}
	}
	return err
}

// claimSubject agrupa los avisos: por persona y proyecto hay uno solo abierto, que va en los resúmenes.
const claimSubject = "apartadas"

func (s *Service) claimNotice(ctx context.Context, p store.Project, c TaskClaim) error {
	people, err := s.q.ListProjectOwnModerators(ctx, store.ListProjectOwnModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		return err
	}
	full := c.OrgSlug + "/" + c.ProjectSlug
	href := fmt.Sprintf("/%s/issues/%d", full, c.Number)
	raw, err := json.Marshal(map[string]any{"por": c.Handle})
	if err != nil {
		return err
	}
	for _, m := range people {
		if m == c.UserID || m == c.OwnerID {
			continue
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: m, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			continue
		}
		lang := ctx // el aviso va en el idioma de quien lo recibe
		if to, err := s.q.GetUser(ctx, m); err == nil {
			lang = idioma.Con(ctx, to.Language)
		}
		title := textos.ComunidadDominioAvisoApartada.T(lang, full, c.Handle, c.Number)
		tag, err := s.pool.Exec(ctx, `UPDATE notifications SET count = count + 1, title = $3, href = $4, detail = $5, updated_at = now(),
				state = CASE WHEN state = 'vista' THEN 'nueva' ELSE state END, emailed_at = NULL
			WHERE id = (SELECT n.id FROM notifications n WHERE n.user_id = $1 AND n.project_id = $2 AND n.kind = '`+string(notify.KindClaim)+`'
				AND n.subject = '`+claimSubject+`' AND n.state <> 'hecha' ORDER BY n.id DESC LIMIT 1)`, m, p.ID, title, href, raw)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			continue
		}
		pid := p.ID
		if _, err := s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: m, ProjectID: &pid, Kind: string(notify.KindClaim),
			Urgency: string(notify.Summary), Subject: claimSubject, Title: title, Href: href, Detail: raw}); err != nil {
			return err
		}
	}
	return nil
}
