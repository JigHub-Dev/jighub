package boards

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Añadir de una vez los issues de un proyecto que cumplen una búsqueda (la misma sintaxis que su lista).

const (
	// MaxMatchAdd es cuántos entran por petición; repetirla sigue donde quedó, porque lo que ya está no cuenta.
	MaxMatchAdd  = 200
	maxMatchScan = 2000
)

// ErrMatchSearch es pedirlo sin búsqueda: «todo el proyecto» se dice (is:open).
var ErrMatchSearch = errors.New("escribe la búsqueda de los issues que quieres añadir, por ejemplo is:open o etiqueta:bug")

// Matched es en qué quedó: los añadidos, los que ya estaban (archivados incluidos) y los que no cupieron en esta petición.
type Matched struct {
	Added, Already, Remaining int
	Numbers                   []int // solo al simular (PlanMatching): los que entrarían
}

// AddMatching añade al tablero los issues de p que cumplen search, en el orden de la búsqueda, y aplica a cada uno la regla «al
// añadir». Lo archivado en el tablero se queda archivado. Quien llama comprueba antes que puede cambiar el tablero, leer el
// proyecto (que es de su organización) y que tiene los issues encendidos; me es lo que vale `yo`.
func (s *Service) AddMatching(ctx context.Context, b Board, p conv.Project, search, me string, actor conv.Actor) (Matched, error) {
	return s.matching(ctx, b, p, search, me, actor, false)
}

// PlanMatching es AddMatching sin añadir nada (`dry_run`): las mismas comprobaciones, y Numbers son los que entrarían.
func (s *Service) PlanMatching(ctx context.Context, b Board, p conv.Project, search, me string) (Matched, error) {
	return s.matching(ctx, b, p, search, me, conv.Actor{}, true)
}

func (s *Service) matching(ctx context.Context, b Board, p conv.Project, search, me string, actor conv.Actor, plan bool) (Matched, error) {
	var out Matched
	if err := s.open(b); err != nil {
		return out, err
	}
	if strings.TrimSpace(search) == "" {
		return out, ErrMatchSearch
	}
	q := issues.ParseQuery(search)
	if q.TooBig {
		return out, issues.ErrFilterTerms
	}
	list, err := s.issues.All(ctx, p, q.Resolve(me), maxMatchScan)
	if err != nil {
		return out, err
	}
	on, err := s.onBoard(ctx, b.ID, p.ID)
	if err != nil {
		return out, err
	}
	for _, i := range list {
		switch {
		case on[i.Number]:
			out.Already++
		case out.Added == MaxMatchAdd:
			out.Remaining++
		case plan:
			out.Added++
			out.Numbers = append(out.Numbers, i.Number)
		default:
			if _, err := s.AddIssue(ctx, b, p.ID, i.Number, actor); errors.Is(err, ErrAlready) {
				out.Already++
			} else if err != nil {
				return out, err
			} else {
				out.Added++
			}
		}
	}
	return out, nil
}

// onBoard son los números del proyecto que ya están en el tablero, archivados o no.
func (s *Service) onBoard(ctx context.Context, board, project uuid.UUID) (map[int]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT issue_number FROM board_items WHERE board_id = $1 AND project_id = $2 AND issue_number IS NOT NULL`, board, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}
