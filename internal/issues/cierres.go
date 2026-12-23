package issues

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Cierre es un issue abierto que el texto de lo que se va a unir pide cerrar.
type Cierre struct {
	ProjectID uuid.UUID
	Project   string // slug de otro proyecto; vacío: el mismo
	Number    int
	Title     string
	May       bool // quien une puede cerrarlo
}

// Ref es como se escribe el issue: `#3` u `otro#3`.
func (c Cierre) Ref() string { return c.Project + "#" + strconv.Itoa(c.Number) }

// maxCierres: cada `fixes` cuesta consultas y la lista se pinta también para quien no tiene cuenta; los que pasan quedan solo
// enlazados.
const maxCierres = 50

// Cierres son los `fixes` de text (título y descripción de la propuesta), para que quien une confirme cuáles se cierran. De otro proyecto solo salen los que merger lee.
func (s *Service) Cierres(ctx context.Context, p conv.Project, merger store.User, text string) ([]Cierre, error) {
	var out []Cierre
	asked := 0
	old, err := s.formerNames(ctx, p, text)
	if err != nil {
		return nil, err
	}
	seen := map[Cierre]bool{} // por proyecto y número: un nombre de antes y el de ahora son el mismo issue
	for _, m := range Mentions(text, p.Slug, p.OrgSlug, old) {
		if !m.Fixes {
			continue
		}
		if asked++; asked > maxCierres {
			break
		}
		tp, ok, err := s.targetProject(ctx, p, m.Project)
		if err != nil {
			return nil, err
		}
		if !ok || tp.ID != p.ID && !s.userReads(ctx, merger.ID, p.ID, tp.ID) {
			continue
		}
		if k := (Cierre{ProjectID: tp.ID, Number: m.Number}); seen[k] {
			continue
		} else {
			seen[k] = true
		}
		if off, err := s.issuesOff(ctx, tp.ID); err != nil {
			return nil, err
		} else if off {
			continue
		}
		row, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: tp.ID, Number: int32(m.Number)})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		if row.State != "open" {
			continue
		}
		may, err := s.mayCloseAs(ctx, merger, tp.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, Cierre{ProjectID: tp.ID, Project: m.Project, Number: m.Number, Title: row.Title, May: may})
	}
	return out, nil
}
