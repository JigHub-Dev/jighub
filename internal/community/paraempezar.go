package community

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// «Para empezar» (docs/COMUNIDAD-WEB.md): issues abiertas de proyectos públicos que llevan una de las dos
// etiquetas del juego por defecto (labels.FirstChange para personas, labels.AgentReady para agentes).

// starterScan acota cuántas issues candidatas se leen (las más recientes); es de sobra para una sola pantalla de entrada.
const starterScan = 1000

// starterLanguages es cuántos lenguajes ofrece el filtro.
const starterLanguages = 12

// StarterQuery es lo que pide la pantalla «Para empezar».
type StarterQuery struct {
	Label    string // labels.FirstChange o labels.AgentReady
	Language string // un lenguaje de project_facets; vacío no filtra
	// Project: solo las de ese proyecto, sea o no público. Quien llama comprueba antes que puede leerlo.
	Project *uuid.UUID
	// AlsoLabel: otra etiqueta que también vale (busca_ayuda.go mira las dos a la vez). Vacía: solo Label.
	AlsoLabel string
	// Among, si no es nil, deja solo esos proyectos (siempre con la regla de Project: sin él, los públicos).
	Among []uuid.UUID
	// Readable: además de los públicos, estos proyectos, que quien llama ya comprobó que se pueden leer (lo interno
	// de la instalación). Solo cuando quien mira lo pide: de fábrica la lista es la pública.
	Readable []uuid.UUID
	Viewer   *uuid.UUID // raíz de quien mira (Root), para no mostrarle lo de cuentas que bloqueó; nil sin cuenta
	Limit    int
	Offset   int
	// countOnly: quien llama solo cuenta las tareas por proyecto; no se leen comentarios, etiquetas ni lenguajes de cada una.
	countOnly bool
}

// StarterIssue es una issue lista para que alguien nuevo la tome.
type StarterIssue struct {
	OrgSlug, ProjectSlug string
	Number               int32
	Title                string
	CreatedAt            time.Time
	Comments             int
	Labels               []labels.Label // solo nombre y color
	Languages            []string       // los del proyecto

	projectID uuid.UUID
}

// StarterResult es una página de «Para empezar».
type StarterResult struct {
	Items []StarterIssue
	Total int
	// Languages son los lenguajes de los proyectos que tienen issues en esta pestaña, con cuántas issues suman (sin contar el
	// filtro de lenguaje, para que se pueda cambiar de uno a otro).
	Languages []FacetOption
}

// Starters lista las issues abiertas «para empezar» que quien mira puede tomar. Quedan fuera las asignadas, las que alguien
// apartó (apartar.go), las bloqueadas,
// las que una propuesta abierta dice cerrar («cierra #N»), las que tienen la descripción oculta por moderación y las de
// cuentas desactivadas, bloqueadas en el proyecto o su organización, o bloqueadas por quien mira.
func (s *Service) Starters(ctx context.Context, q StarterQuery) (StarterResult, error) {
	var out StarterResult
	viewer := uuid.Nil
	if q.Viewer != nil {
		viewer = *q.Viewer
	}
	detail := `'{}'::text[], 0, '{}'::text[], '{}'::text[]`
	if !q.countOnly {
		detail = `coalesce(f.languages, '{}'),
		       (SELECT count(*) FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
		          AND c.role = 'comment' AND c.thread_id IS NULL AND c.deleted_at IS NULL)::int,
		       array(SELECT l.name FROM label_applications la JOIN labels l ON l.id = la.label_id
		             WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) ORDER BY lower(l.name), l.id),
		       array(SELECT l.color FROM label_applications la JOIN labels l ON l.id = la.label_id
		             WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) ORDER BY lower(l.name), l.id)`
	}
	// `subject_key = (SELECT i.number::text)` y no `= i.number::text`: la conversión no es «leakproof» y con RLS impediría usar el
	// índice. El EXISTS de la etiqueta lleva `OFFSET 0` para que se mire por cada issue: convertido en join, recorría las issues
	// del proyecto una vez por etiqueta puesta. El NOT EXISTS de moderación sí se deja unir.
	// Con proyectos dados (las tarjetas de una página) se entra a las issues por ellos: filtrando solo por p.id, la base
	// recorría las de toda la instalación.
	among := `$6::uuid[] IS NULL`
	if q.Among != nil {
		among = `i.project_id = ANY($6) AND p.id = ANY($6)`
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT i.project_id, o.slug, p.slug, i.number, i.title, i.created_at,
		       `+detail+`
		FROM issues i
		JOIN projects p ON p.id = i.project_id
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN project_facets f ON f.project_id = p.id
		LEFT JOIN users a ON a.id = i.author_id
		WHERE i.state = 'open' AND NOT i.locked
		  AND (p.id = $4 OR ($4::uuid IS NULL AND (p.visibility = 'public' OR p.id = ANY($7)))) AND `+openProject+` AND p.jigd_doubt_ms IS NULL AND p.archived_at IS NULL AND NOT p.issues_off
		  AND `+among+`
		  AND EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
		              WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND (lower(l.name) = lower($1) OR lower(l.name) = lower($5)) OFFSET 0)
		  AND NOT EXISTS (SELECT 1 FROM issue_assignees x WHERE x.issue_id = i.id)
		  AND NOT `+claimedNow+`
		  AND NOT EXISTS (SELECT 1 FROM conv_comments d JOIN conv_moderation m ON m.comment_id = d.id AND m.kind = 'hidden'
		                  WHERE d.project_id = i.project_id AND d.subject_kind = 'issue' AND d.subject_key = i.number::text AND d.role = 'description')
		  AND (a.id IS NULL OR (a.disabled_at IS NULL
		       AND NOT EXISTS (SELECT 1 FROM users r WHERE r.id = a.responsible_user_id AND r.disabled_at IS NOT NULL)
		       AND NOT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = p.id AND (b.user_id = a.id OR b.user_id = a.responsible_user_id)
		                         AND (b.expires_at IS NULL OR b.expires_at > now()))
		       AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND (ob.user_id = a.id OR ob.user_id = a.responsible_user_id))
		       AND NOT EXISTS (SELECT 1 FROM user_blocks ub WHERE ub.blocker_id = $2 AND (ub.blocked_id = a.id OR ub.blocked_id = a.responsible_user_id))))
		ORDER BY i.created_at DESC, o.slug, p.slug, i.number DESC
		LIMIT $3`, q.Label, viewer, starterScan, q.Project, q.AlsoLabel, q.Among, q.Readable)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var all []StarterIssue
	for rows.Next() {
		var it StarterIssue
		var names, colors []string
		if err := rows.Scan(&it.projectID, &it.OrgSlug, &it.ProjectSlug, &it.Number, &it.Title, &it.CreatedAt,
			&it.Languages, &it.Comments, &names, &colors); err != nil {
			return out, err
		}
		for i, n := range names {
			if i < len(colors) {
				it.Labels = append(it.Labels, labels.Label{Name: n, Color: colors[i]})
			}
		}
		all = append(all, it)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	taken, err := s.proposedIssues(ctx, all)
	if err != nil {
		return out, err
	}

	byLang := map[string]int{}
	var matching []StarterIssue
	for _, it := range all {
		if taken[issueKey{it.projectID, int(it.Number)}] {
			continue
		}
		inLang := q.Language == ""
		for _, l := range it.Languages {
			byLang[l]++
			inLang = inLang || l == q.Language
		}
		if inLang {
			matching = append(matching, it)
		}
	}
	for l, n := range byLang {
		out.Languages = append(out.Languages, FacetOption{Value: l, N: n})
	}
	sort.Slice(out.Languages, func(i, j int) bool {
		if out.Languages[i].N != out.Languages[j].N {
			return out.Languages[i].N > out.Languages[j].N
		}
		return out.Languages[i].Value < out.Languages[j].Value
	})
	if len(out.Languages) > starterLanguages {
		out.Languages = out.Languages[:starterLanguages]
	}
	out.Total = len(matching)
	if q.Offset >= 0 && q.Offset < len(matching) {
		matching = matching[q.Offset:]
		if q.Limit > 0 && q.Limit < len(matching) {
			matching = matching[:q.Limit]
		}
		out.Items = matching
	}
	return out, nil
}

type issueKey struct {
	project uuid.UUID
	number  int
}

// proposedIssues son las issues que alguna propuesta abierta de su proyecto dice cerrar, en su título o su descripción
// (la misma lectura de «cierra #N» que usan los lands).
func (s *Service) proposedIssues(ctx context.Context, candidates []StarterIssue) (map[issueKey]bool, error) {
	out := map[issueKey]bool{}
	type slugs struct{ org, project string }
	known := map[uuid.UUID]slugs{}
	var ids []uuid.UUID
	for _, it := range candidates {
		if _, ok := known[it.projectID]; !ok {
			known[it.projectID] = slugs{it.OrgSlug, it.ProjectSlug}
			ids = append(ids, it.projectID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT pr.project_id, pr.title || E'\n' || coalesce(d.body, '')
		FROM proposals pr
		LEFT JOIN conv_comments d ON d.project_id = pr.project_id AND d.subject_kind = 'proposal' AND d.subject_key = pr.number::text
		     AND d.role = 'description' AND d.deleted_at IS NULL
		WHERE pr.state = 'open' AND pr.project_id = ANY($1)
		  -- Sin un «#N» no se cierra nada: el texto de las demás no hace falta traerlo.
		  AND pr.title || E'\n' || coalesce(d.body, '') ~ '#[0-9]'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		for _, m := range issues.Mentions(text, known[id].project, known[id].org) {
			if m.Fixes && m.Project == "" {
				out[issueKey{id, m.Number}] = true
			}
		}
	}
	return out, rows.Err()
}
