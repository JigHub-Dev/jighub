package labels

// Fusionar una etiqueta del proyecto en otra (docs/diseno/etiquetas-de-organizacion-y-fusion.md). No se deshace: quien llama
// repite el recuento de usos que vio, y si ya es otro no se hace nada. No escribe en la línea de tiempo ni emite eventos. Si la de
// destino es de un grupo exclusivo, lo que quede con dos del grupo las conserva (grupos_dobles.go).

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Errores de la fusión que la web y la API muestran tal cual.
var (
	ErrMergeSame      = errors.New("elige como destino una etiqueta distinta de la que fusionas")
	ErrMergeInherited = errors.New("las etiquetas de la organización las comparten todos sus proyectos: solo se fusionan las del proyecto")
	ErrMergeConfirm   = errors.New("el recuento de usos no es el que confirmaste: revisa la fusión otra vez")
	ErrMergePeople    = errors.New("fusionar etiquetas no se deshace y lo hace una persona: pídeselo a quien responde por ti, o borra la que sobra, que se puede recuperar")
)

// maxSearch es el largo que admite la búsqueda de un filtro guardado (CHECK de issue_filters).
const maxSearch = 500

// Merge es lo que una fusión mueve y actualiza.
type Merge struct {
	From, Into Label
	Issues     int
	Proposals  int
	Changes    int
	Discussed  int     // discusiones
	Other      int     // otros sujetos
	Already    int     // ya tenían las dos
	Doubles    Doubles // issues que quedan con dos del grupo exclusivo de la de destino
	Rules      int     // reglas de automatización del proyecto
	Webhooks   int     // webhooks del proyecto
	Filters    int     // filtros guardados que se reescriben
	LongFilter int     // filtros que con el nombre nuevo no caben y se quedan como estaban
	Reappears  bool    // vuelve a heredarse una de la organización con el nombre de la de origen
}

// Uses es cuántos sujetos llevan la de origen: el número que hay que repetir para confirmar.
func (m Merge) Uses() int { return m.Issues + m.Proposals + m.Changes + m.Discussed + m.Other }

// PlanMerge cuenta lo que haría la fusión, sin cambiar nada.
func (s *Service) PlanMerge(ctx context.Context, p conv.Project, from, into uuid.UUID) (Merge, error) {
	m, err := s.mergePair(ctx, p, from, into)
	if err != nil {
		return m, err
	}
	err = s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, _ *store.Queries) error {
		if err := count(ctx, tx, p, &m); err != nil {
			return err
		}
		_, err := rewriteRefs(ctx, tx, p, &m, false)
		return err
	})
	return m, err
}

// Merge pasa todo lo que lleva from a into y borra from. confirm son los usos que quien lo pide vio (Merge.Uses); si ya son
// otros devuelve ErrMergeConfirm con el recuento de ahora. El permiso (project.settings) lo comprueba quien llama. No
// tiene vuelta (reescribe filtros, reglas y webhooks), así que a un agente le devuelve ErrMergePeople por cualquier vía.
func (s *Service) Merge(ctx context.Context, p conv.Project, from, into uuid.UUID, confirm int, actor authz.Actor, ip string) (Merge, error) {
	if !actor.IsHuman() {
		return Merge{}, ErrMergePeople
	}
	m, err := s.mergePair(ctx, p, from, into)
	if err != nil {
		return m, err
	}
	err = s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		// Una fusión cada vez por proyecto: dos cruzadas (A en B y B en A) no se pisan.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('jighub:etiquetas:' || current_schema() || ':' || $1::uuid::text, 0))`, p.ID); err != nil {
			return err
		}
		// Con la de origen bloqueada nadie la pone mientras se cuenta y se mueve.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM labels WHERE id = $1 AND project_id = $2 FOR UPDATE`, from, p.ID).Scan(&one); err != nil {
			return gone(err)
		}
		if err := tx.QueryRow(ctx, `SELECT 1 FROM labels WHERE id = $1 FOR SHARE`, into).Scan(&one); err != nil {
			return gone(err)
		}
		if err := count(ctx, tx, p, &m); err != nil {
			return err
		}
		if confirm != m.Uses() {
			if _, err := rewriteRefs(ctx, tx, p, &m, false); err != nil {
				return err
			}
			return ErrMergeConfirm
		}
		if _, err := tx.Exec(ctx, `INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by, applied_at)
SELECT $2, project_id, subject_kind, subject_key, applied_by, applied_at FROM label_applications WHERE label_id = $1 AND project_id = $3
ON CONFLICT DO NOTHING`, from, into, p.ID); err != nil {
			return err
		}
		// Quien seguía la de origen en las discusiones sigue la que queda; si ya la seguía, se queda como estaba. Las filas de la
		// de origen se van con ella al borrarla.
		if _, err := tx.Exec(ctx, `INSERT INTO discussion_follows (project_id, user_id, label_id, created_at)
SELECT project_id, user_id, $2, created_at FROM discussion_follows WHERE label_id = $1 AND project_id = $3
ON CONFLICT DO NOTHING`, from, into, p.ID); err != nil {
			return err
		}
		// Las reglas «al etiquetar» vuelven a contar desde ahora: lo que se mueve no las dispara.
		if _, err := tx.Exec(ctx, `UPDATE automation_rules SET label_id = $2, since = CASE WHEN trigger = 'labeled' THEN now() ELSE since END
WHERE project_id = $3 AND label_id IN ($1, $2)`, from, into, p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE automation_rules SET add_label_id = $2 WHERE project_id = $3 AND add_label_id = $1`, from, into, p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE recurring_issues SET label_ids = array_replace(label_ids, $1::uuid, $2::uuid)
WHERE project_id = $3 AND $1::uuid = ANY(label_ids)`, from, into, p.ID); err != nil {
			return err
		}
		// Las tareas de un plan que se repite guardan sus etiquetas por identificador, dentro del JSON.
		if _, err := tx.Exec(ctx, `UPDATE recurring_issues SET plan = replace(plan::text, $1::uuid::text, $2::uuid::text)::jsonb
WHERE project_id = $3 AND strpos(plan::text, $1::uuid::text) > 0`, from, into, p.ID); err != nil {
			return err
		}
		alerts, err := rewriteRefs(ctx, tx, p, &m, true)
		if err != nil {
			return err
		}
		// Los filtros con etiquetas cumplen ahora otra cosa: la pasada siguiente lo anota sin avisar.
		if len(alerts) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE issue_filter_alerts SET seen = '{}', ready = false, too_broad = false, checked_at = created_at, round = round + 1
WHERE project_id = $1 AND filter_id = ANY($2::uuid[])`, p.ID, alerts); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE label_merges SET label_id = $2 WHERE label_id = $1 AND project_id = $3`, from, into, p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM label_merges WHERE project_id = $1 AND lower(old_name) = lower($2)`, p.ID, m.Into.Name); err != nil {
			return err
		}
		if !strings.EqualFold(m.From.Name, m.Into.Name) {
			if _, err := tx.Exec(ctx, `INSERT INTO label_merges (project_id, old_name, label_id) VALUES ($1, $2, $3)
ON CONFLICT (project_id, lower(old_name)) DO UPDATE SET label_id = EXCLUDED.label_id, merged_at = now()`, p.ID, m.From.Name, into); err != nil {
				return err
			}
		}
		if err := q.DeleteLabel(ctx, from); err != nil {
			return err
		}
		org := p.OrgID
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.LabelMerged, ResourceKind: "project", ResourceID: p.OrgSlug + "/" + p.Slug, IP: ip,
			Detail: map[string]any{"de": m.From.Name, "en": m.Into.Name, "issues": m.Issues, "propuestas": m.Proposals, "cambios": m.Changes, "discusiones": m.Discussed,
				"reglas": m.Rules, "webhooks": m.Webhooks, "filtros": m.Filters, "con_dos_del_grupo": m.Doubles.Issues}}.By(actor))
	})
	return m, err
}

func gone(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// mergePair comprueba las dos etiquetas: el origen es propio del proyecto y el destino, cualquiera de las que puede usar.
func (s *Service) mergePair(ctx context.Context, p conv.Project, from, into uuid.UUID) (Merge, error) {
	var m Merge
	if from == into {
		return m, ErrMergeSame
	}
	all, err := s.Effective(ctx, p)
	if err != nil {
		return m, err
	}
	for _, l := range all {
		switch l.ID {
		case from:
			m.From = l
		case into:
			m.Into = l
		}
	}
	if m.From.ID == uuid.Nil || m.Into.ID == uuid.Nil {
		return m, ErrNotFound
	}
	if m.From.Inherited {
		return m, ErrMergeInherited
	}
	org, err := s.q.ListOrgLabels(ctx, p.OrgID)
	if err != nil {
		return m, err
	}
	own, err := s.q.ProjectHasOwnLabels(ctx, p.ID)
	if err != nil {
		return m, err
	}
	m.Reappears = slices.ContainsFunc(org, func(l store.Label) bool {
		return strings.EqualFold(l.Name, m.From.Name) && !(own && IsFactory(l.Name))
	})
	return m, nil
}

func count(ctx context.Context, tx pgx.Tx, p conv.Project, m *Merge) error {
	m.Issues, m.Proposals, m.Changes, m.Discussed, m.Other, m.Already, m.Doubles = 0, 0, 0, 0, 0, 0, Doubles{}
	if Group(m.Into.Name) != "" {
		var err error
		if m.Doubles, err = doubled(ctx, tx, p, m.Into.Name, []uuid.UUID{m.From.ID, m.Into.ID}, false); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT a.subject_kind, count(*), count(b.label_id) FROM label_applications a
LEFT JOIN label_applications b ON b.label_id = $2 AND b.project_id = a.project_id AND b.subject_kind = a.subject_kind AND b.subject_key = a.subject_key
WHERE a.label_id = $1 AND a.project_id = $3 GROUP BY a.subject_kind`, m.From.ID, m.Into.ID, p.ID)
	if err != nil {
		return err
	}
	var kind string
	var n, both int
	_, err = pgx.ForEachRow(rows, []any{&kind, &n, &both}, func() error {
		switch kind {
		case "issue":
			m.Issues = n
		case "proposal":
			m.Proposals = n
		case "land":
			m.Changes = n
		case "discussion":
			m.Discussed = n
		default:
			m.Other += n
		}
		m.Already += both
		return nil
	})
	if err != nil {
		return err
	}
	return tx.QueryRow(ctx, `SELECT count(*) FROM automation_rules WHERE project_id = $1 AND (label_id = $2 OR add_label_id = $2)`, p.ID, m.From.ID).Scan(&m.Rules)
}

// rewriteRefs cuenta (y con write cambia) lo del proyecto que nombra la de origen: webhooks y filtros guardados. Devuelve los
// filtros que miran etiquetas, cuyos avisos hay que volver a anotar.
func rewriteRefs(ctx context.Context, tx pgx.Tx, p conv.Project, m *Merge, write bool) ([]uuid.UUID, error) {
	m.Webhooks, m.Filters, m.LongFilter = 0, 0, 0
	type hook struct {
		ID     uuid.UUID
		Labels []string
	}
	rows, err := tx.Query(ctx, `SELECT id, labels FROM webhooks WHERE project_id = $1 AND cardinality(labels) > 0 FOR UPDATE`, p.ID)
	if err != nil {
		return nil, err
	}
	hooks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hook])
	if err != nil {
		return nil, err
	}
	for _, h := range hooks {
		next, changed := renameInList(h.Labels, m.From.Name, m.Into.Name)
		if !changed {
			continue
		}
		m.Webhooks++
		if write {
			if _, err := tx.Exec(ctx, `UPDATE webhooks SET labels = $2 WHERE id = $1`, h.ID, next); err != nil {
				return nil, err
			}
		}
	}
	type filter struct {
		ID     uuid.UUID
		Search string
	}
	rows, err = tx.Query(ctx, `SELECT id, search FROM issue_filters WHERE project_id = $1 FOR UPDATE`, p.ID)
	if err != nil {
		return nil, err
	}
	filters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[filter])
	if err != nil {
		return nil, err
	}
	var alerts []uuid.UUID
	for _, f := range filters {
		next, byLabel, changed := RenameInSearch(f.Search, m.From.Name, m.Into.Name)
		if byLabel {
			alerts = append(alerts, f.ID)
		}
		if !changed {
			continue
		}
		if utf8.RuneCountInString(next) > maxSearch {
			m.LongFilter++
			continue
		}
		m.Filters++
		if write {
			if _, err := tx.Exec(ctx, `UPDATE issue_filters SET search = $2, updated_at = now() WHERE id = $1`, f.ID, next); err != nil {
				return nil, err
			}
		}
	}
	return alerts, nil
}

// renameInList cambia old por name en una lista de nombres, sin repetir (sin distinguir mayúsculas).
func renameInList(in []string, old, name string) ([]string, bool) {
	if !slices.ContainsFunc(in, func(v string) bool { return strings.EqualFold(v, old) }) {
		return in, false
	}
	out := []string{}
	for _, v := range in {
		if strings.EqualFold(v, old) {
			v = name
		}
		if !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, v) }) {
			out = append(out, v)
		}
	}
	return out, true
}

// RenameInSearch cambia el nombre de una etiqueta en los calificadores `etiqueta:`, `label:` y sus negaciones de una búsqueda
// (con comillas y varios valores con coma). byLabel dice si la búsqueda mira etiquetas y changed, si nombraba old.
func RenameInSearch(search, old, name string) (out string, byLabel, changed bool) {
	tokens := splitTokens(strings.NewReplacer("\r", " ", "\n", " ").Replace(search))
	for i, tok := range tokens {
		key, val, ok := strings.Cut(tok, ":")
		if !ok || val == "" {
			continue
		}
		switch strings.ToLower(key) {
		case "etiqueta", "label", "-etiqueta", "-label":
		default:
			continue
		}
		byLabel = true
		next, did := renameInList(splitValues(val), old, name)
		if !did {
			continue
		}
		for j, v := range next {
			if strings.ContainsAny(v, " \t,") {
				next[j] = `"` + v + `"`
			}
		}
		tokens[i], changed = key+":"+strings.Join(next, ","), true
	}
	if !changed {
		return search, byLabel, false
	}
	return strings.Join(tokens, " "), byLabel, true
}

// splitValues parte «a,"b, c"» en sus valores, sin comillas.
func splitValues(raw string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		if v := unquote(cur.String()); v != "" {
			out = append(out, v)
		}
		cur.Reset()
	}
	for _, r := range raw {
		if r == '"' {
			quoted = !quoted
		}
		if r == ',' && !quoted {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}
