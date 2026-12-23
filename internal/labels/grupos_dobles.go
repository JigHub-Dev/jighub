package labels

// Renombrar o fusionar una etiqueta puede dejar issues con dos de un grupo exclusivo (grupos.go). No se les quita ninguna: se
// perderían cientos sin vuelta. La exclusión se aplica la próxima vez que alguien ponga una del grupo en ese issue (Apply), y
// aquí solo se cuentan y se dice con qué búsqueda verlos.

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// maxOtherValues es cuántas «las demás del grupo» caben en la búsqueda: admite 20 etiquetas (issues.MaxValues) y una es la
// renombrada.
const maxOtherValues = 19

// Doubles son los issues que llevan dos etiquetas de un grupo exclusivo después de renombrar o fusionar.
type Doubles struct {
	Issues    int    // en este proyecto
	Elsewhere int    // en los demás proyectos de la organización (etiqueta de la organización)
	Query     string // búsqueda de issues que los lista en este proyecto; vacía si Issues es 0
	Partial   bool   // el grupo tiene más valores de los que admite una búsqueda: lista los de los más usados
}

// Doubled cuenta los issues que llevan la etiqueta id y además otra de su grupo. Con wide, si la etiqueta es de la organización,
// cuenta también los de sus demás proyectos. El permiso lo comprueba quien llama.
func (s *Service) Doubled(ctx context.Context, p conv.Project, id uuid.UUID, wide bool) (Doubles, error) {
	var d Doubles
	l, err := s.own(ctx, p, id)
	if err != nil || Group(l.Name) == "" {
		return d, err
	}
	err = s.conv.Tx(ctx, func(ctx context.Context, tx pgx.Tx, _ *store.Queries) error {
		var err error
		d, err = doubled(ctx, tx, p, l.Name, []uuid.UUID{l.ID}, wide && l.ProjectID == nil)
		return err
	})
	return d, err
}

// doubled cuenta los issues que llevan alguna de marked y además otra, fuera de ellas, del grupo de name.
func doubled(ctx context.Context, tx pgx.Tx, p conv.Project, name string, marked []uuid.UUID, wide bool) (Doubles, error) {
	var d Doubles
	rows, err := tx.Query(ctx, `SELECT DISTINCT a.project_id, a.subject_key, o.name FROM label_applications a
JOIN label_applications b ON b.project_id = a.project_id AND b.subject_kind = a.subject_kind AND b.subject_key = a.subject_key
JOIN labels o ON o.id = b.label_id
WHERE a.label_id = ANY($1::uuid[]) AND a.subject_kind = 'issue' AND ($2 OR a.project_id = $3) AND NOT b.label_id = ANY($1::uuid[])`,
		marked, wide, p.ID)
	if err != nil {
		return d, err
	}
	type issue struct {
		project uuid.UUID
		key     string
	}
	var at issue
	var other string
	seen := map[issue]bool{}
	others := map[string]int{} // en este proyecto: en cuántos issues acompaña cada una
	_, err = pgx.ForEachRow(rows, []any{&at.project, &at.key, &other}, func() error {
		if !SameGroup(name, other) {
			return nil
		}
		if at.project == p.ID {
			others[other]++
		}
		if !seen[at] {
			seen[at] = true
			if at.project == p.ID {
				d.Issues++
			} else {
				d.Elsewhere++
			}
		}
		return nil
	})
	if err != nil || d.Issues == 0 {
		return d, err
	}
	values := slices.SortedFunc(maps.Keys(others), func(a, b string) int { return cmp.Or(others[b]-others[a], strings.Compare(a, b)) })
	if len(values) > maxOtherValues {
		values, d.Partial = values[:maxOtherValues], true
	}
	// Los nombres no llevan comillas ni comas (Input.clean): basta con entrecomillar los que tienen espacios.
	quoted := func(v string) string {
		if strings.ContainsAny(v, " \t") {
			return strconv.Quote(v)
		}
		return v
	}
	for i, v := range values {
		values[i] = quoted(v)
	}
	d.Query = "etiqueta:" + quoted(name) + " etiqueta:" + strings.Join(values, ",")
	return d, nil
}
