package community

// Qué es del proyecto quien escribe (docs/COMUNIDAD-WEB.md, «Con quién hablas»): la palabra que acompaña a su nombre en un
// issue, una propuesta, una discusión o un comentario, para que quien mantiene sepa con quién habla. Solo dice lo que quien
// mira puede saber por otro camino: el puesto en la organización, si sale en su lista de miembros; los accesos sueltos al
// proyecto, solo a quien los administra. Lo que no se puede contar no deja hueco: se sigue con la relación siguiente.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Relation es la relación de una cuenta con un proyecto. Cada comentario lleva una como mucho, la primera que valga.
type Relation string

// Las relaciones, de la que más dice a la que menos.
const (
	RelNone        Relation = ""
	RelMaintains   Relation = "maintains"
	RelMember      Relation = "member"
	RelContributor Relation = "contributor"
	RelFirstTime   Relation = "first_time"
)

// Label es la palabra que se ve junto al nombre.
func (r Relation) Label() string { return r.LabelIn(enEspanol) }

// LabelIn es Label en el idioma de ctx.
func (r Relation) LabelIn(ctx context.Context) string {
	switch r {
	case RelMaintains:
		return textos.ComunidadDominioRelMantiene.T(ctx)
	case RelMember:
		return textos.ComunidadDominioRelMiembro.T(ctx)
	case RelContributor:
		return textos.ComunidadDominioRelColaborado.T(ctx)
	case RelFirstTime:
		return textos.ComunidadDominioRelPrimera.T(ctx)
	}
	return ""
}

// Explain dice en una frase qué significa la palabra.
func (r Relation) Explain() string { return r.ExplainIn(enEspanol) }

// ExplainIn es Explain en el idioma de ctx.
func (r Relation) ExplainIn(ctx context.Context) string {
	switch r {
	case RelMaintains:
		return textos.ComunidadDominioRelMantieneDetalle.T(ctx)
	case RelMember:
		return textos.ComunidadDominioRelMiembroDetalle.T(ctx)
	case RelContributor:
		return textos.ComunidadDominioRelColaboradoDetalle.T(ctx)
	case RelFirstTime:
		return textos.ComunidadDominioRelPrimeraDetalle.T(ctx)
	}
	return ""
}

// maxRelationAuthors acota las cuentas de una página; a las que pasen no se les pone nada.
const maxRelationAuthors = 100

// Relations son las de quienes firman en una página. El valor nil vale y no dice nada de nadie.
type Relations struct {
	kind, key string // el sujeto de la página
	held      map[uuid.UUID]Relation
	first     map[uuid.UUID]firstWrite // solo de quienes no tienen otra
}

// firstWrite es lo primero que una cuenta escribió o propuso en el proyecto.
type firstWrite struct {
	kind, key string
	at        time.Time
}

// Comment es la relación que va junto a un comentario de la página, escrito en at.
func (r *Relations) Comment(author *uuid.UUID, at time.Time) Relation {
	if r == nil || author == nil {
		return RelNone
	}
	if held := r.held[*author]; held != RelNone {
		return held
	}
	if f, ok := r.first[*author]; ok && f.kind == r.kind && f.key == r.key && !at.After(f.at) {
		return RelFirstTime
	}
	return RelNone
}

// Opened es la relación que va junto a quien abrió el issue, la propuesta o la discusión de la página.
func (r *Relations) Opened(author *uuid.UUID) Relation {
	if r == nil || author == nil {
		return RelNone
	}
	if held := r.held[*author]; held != RelNone {
		return held
	}
	// Quien la abrió no escribió nada en ella antes de abrirla: si lo primero suyo está aquí, es esto.
	if f, ok := r.first[*author]; ok && f.kind == r.kind && f.key == r.key {
		return RelFirstTime
	}
	return RelNone
}

// heldRelation es la relación por el puesto, con solo lo que quien mira puede saber: orgSeen, el rol en la organización;
// accessSeen, los accesos sueltos al proyecto. En un proyecto privado el rol de la organización no cuenta, salvo el de dueño.
func heldRelation(orgRole authz.Role, projectRoles []string, private, orgSeen, accessSeen bool) Relation {
	best := authz.RoleNone
	if orgSeen && (!private || orgRole == authz.RoleOwner) {
		best = authz.MaxRole(best, orgRole)
	}
	if accessSeen {
		for _, r := range projectRoles {
			best = authz.MaxRole(best, authz.Role(r))
		}
	}
	switch {
	case best.AtLeast(authz.RoleMaintainer):
		return RelMaintains
	case best.AtLeast(authz.RoleReader):
		return RelMember
	}
	return RelNone
}

// rolesOfAuthors: el puesto de cada cuenta ($3) en la organización ($1) y sus accesos al proyecto ($2). Las desactivadas no salen.
const rolesOfAuthors = `
	SELECT u.id, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id, coalesce(m.role, '')::text, coalesce(m.concealed, false),
	       ARRAY(SELECT pr.role FROM project_roles_live pr WHERE pr.project_id = $2 AND pr.user_id = u.id
	             UNION SELECT pr.role FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
	             WHERE pr.project_id = $2 AND tm.user_id = u.id)::text[]
	  FROM users u LEFT JOIN org_members m ON m.org_id = $1 AND m.user_id = u.id
	 WHERE u.id = ANY($3) AND u.disabled_at IS NULL`

// contributorsOf: cuáles de las cuentas ($1) tienen en el proyecto ($2, de la organización $3) una propuesta unida o un cambio
// en el tronco que no se revirtió. Como mineSet (stats.go), junta los @N que podrían ser suyos por cada prueba de
// change_authors y solo a esos les pregunta a la vista: una prueba nueva en la vista tiene que añadirse también aquí.
const contributorsOf = `
	SELECT u.id FROM unnest($1::uuid[]) AS u(id)
	 WHERE EXISTS (SELECT 1 FROM proposals pr WHERE pr.project_id = $2 AND pr.author_id = u.id AND pr.state = 'merged')
	    OR EXISTS (
		SELECT 1 FROM (
			SELECT c.tx FROM change_authorship c WHERE c.project_id = $2 AND c.trunk = '' AND c.author_id = u.id
			UNION ALL SELECT n.tx FROM jig_name_links l JOIN trunk_index n ON n.project_id = $2
				AND (lower(split_part(n.agent, '/', 1)) = l.name OR lower(coalesce(n.human, '')) = l.name)
				WHERE l.org_id = $3 AND l.user_id = u.id
			UNION ALL SELECT ia.tx FROM identities i JOIN imported_authors ia ON ia.email = lower(i.email)
				WHERE i.user_id = u.id AND i.email_verified AND ia.project_id = $2
		) k
		JOIN change_authors ca ON ca.project_id = $2 AND ca.tx = k.tx AND ca.author_id = u.id
		WHERE NOT EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = $2 AND r.kind = 'revert' AND r.of_tx = k.tx))`

// firstWritesOf: lo primero que cada cuenta ($1) escribió o propuso en el proyecto ($2). Las discusiones ocultas no cuentan:
// quien no modera no las ve. Tampoco lo de una sección apagada ($3 discusiones encendidas, $4 issues encendidos): nadie lo ve.
const firstWritesOf = `
	WITH hidden AS (SELECT number::text AS key FROM discussions WHERE project_id = $2 AND hidden),
	w AS (
		SELECT c.author_id AS id, c.subject_kind AS kind, c.subject_key AS key, c.created_at AS at FROM conv_comments c
		 WHERE c.project_id = $2 AND c.author_id = ANY($1) AND c.role = 'comment' AND c.pending_by IS NULL
		   AND c.subject_kind IN ('land', 'issue', 'proposal', 'discussion')
		   AND NOT (c.subject_kind = 'discussion' AND c.subject_key IN (SELECT key FROM hidden))
		   AND ($3::boolean OR c.subject_kind <> 'discussion') AND ($4::boolean OR c.subject_kind <> 'issue')
		UNION ALL SELECT author_id, 'issue', number::text, created_at FROM issues WHERE project_id = $2 AND author_id = ANY($1) AND $4
		UNION ALL SELECT author_id, 'proposal', number::text, created_at FROM proposals WHERE project_id = $2 AND author_id = ANY($1)
		UNION ALL SELECT author_id, 'discussion', number::text, created_at FROM discussions
			WHERE project_id = $2 AND author_id = ANY($1) AND NOT hidden AND $3
		UNION ALL SELECT reviewer_id, 'land', tx::text, created_at FROM land_reviews WHERE project_id = $2 AND reviewer_id = ANY($1)
	)
	SELECT DISTINCT ON (id) id, kind, key, at FROM w ORDER BY id, at, kind, key`

// RelationsOf calcula, para viewer, las relaciones de las cuentas authors que firman en la página del sujeto (kind, key) del
// proyecto p, que viewer ya puede leer. Son tres consultas como mucho, haya los comentarios que haya.
func (s *Service) RelationsOf(ctx context.Context, viewer authz.Actor, p store.Project, kind, key string, authors []uuid.UUID) (*Relations, error) {
	out := &Relations{kind: kind, key: key, held: map[uuid.UUID]Relation{}, first: map[uuid.UUID]firstWrite{}}
	seen := map[uuid.UUID]bool{uuid.Nil: true}
	var ids []uuid.UUID
	for _, id := range authors {
		if !seen[id] && len(ids) < maxRelationAuthors {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	// Quien es de la organización ve a sus miembros; quien administra el proyecto ve sus accesos.
	anon := viewer.IsAnonymous()
	private := p.Visibility == authz.VisPrivate || p.JigdDoubtMs != nil
	type standing struct {
		id           uuid.UUID
		kind         string
		hidden       bool
		agentPublic  bool
		responsible  *uuid.UUID
		orgRole      string
		projectRoles []string
		concealed    bool // pidió no salir en la página de la organización
	}
	var org store.Organization
	var seesOrg, seesAccess bool
	var standings []standing
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { org, err = s.q.GetOrg(ctx, p.OrgID); return err },
		func(ctx context.Context) error {
			seesOrg = !anon && s.authorizer().Can(ctx, viewer, authz.OrgRead, authz.OrgRes(p.OrgID))
			return nil
		},
		func(ctx context.Context) error {
			seesAccess = !anon && s.authorizer().Can(ctx, viewer, authz.ProjectSettings, authz.ProjectRes(p))
			return nil
		},
		func(ctx context.Context) error {
			rows, err := db.Joined{Pool: s.pool}.Query(ctx, rolesOfAuthors, p.OrgID, p.ID, ids)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var st standing
				if err := rows.Scan(&st.id, &st.kind, &st.hidden, &st.agentPublic, &st.responsible, &st.orgRole, &st.concealed, &st.projectRoles); err != nil {
					return err
				}
				standings = append(standings, st)
			}
			return rows.Err()
		},
	); err != nil {
		return nil, err
	}
	for _, st := range standings {
		self := !anon && st.id == viewer.ID
		orgSeen := self || seesOrg
		// Fuera de la organización, su lista de miembros solo la enseña una pública, y solo de quien se deja listar.
		if !orgSeen && st.orgRole != "" && !org.Private && !st.concealed {
			if st.kind == "agent" {
				orgSeen = s.AgentListed(ctx, st.agentPublic, st.responsible)
			} else {
				orgSeen = !st.hidden
			}
		}
		if rel := heldRelation(authz.Role(st.orgRole), st.projectRoles, private, orgSeen, self || seesAccess); rel != RelNone {
			out.held[st.id] = rel
		}
	}

	rest := without(ids, out.held)
	if len(rest) == 0 {
		return out, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, contributorsOf, rest, p.ID, p.OrgID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		out.held[id] = RelContributor
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if rest = without(rest, out.held); len(rest) == 0 {
		return out, nil
	}
	rows, err = db.Joined{Pool: s.pool}.Query(ctx, firstWritesOf, rest, p.ID, p.DiscussionsOn, !p.IssuesOff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var f firstWrite
		if err := rows.Scan(&id, &f.kind, &f.key, &f.at); err != nil {
			return nil, err
		}
		out.first[id] = f
	}
	return out, rows.Err()
}

// without son las cuentas de ids que todavía no tienen relación.
func without(ids []uuid.UUID, held map[uuid.UUID]Relation) []uuid.UUID {
	var out []uuid.UUID
	for _, id := range ids {
		if held[id] == RelNone {
			out = append(out, id)
		}
	}
	return out
}
