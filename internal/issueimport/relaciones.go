package issueimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Relaciones entre issues del origen (padre e hijos, «bloquea a»). Se leen al traer cada issue nuevo o cambiado y se
// anotan al final, cuando los dos lados ya están: un issue puede señalar a otro que aún no ha entrado. Solo entre issues
// del mismo repositorio, y siempre pidiendo al mismo servidor: de la respuesta se usan números, nunca direcciones.

const (
	// maxLinks son las relaciones que junta una importación, y maxLinkFails los fallos seguidos tras los que se dejan de pedir.
	maxLinks     = 100000
	maxLinkFails = 5
)

// originLink es una relación dicha con los números del origen: con parent, from cuelga de to; con duplicate, from es un
// duplicado de to; sin ninguno, from bloquea a to.
type originLink struct {
	parent    bool
	duplicate bool
	source    string
	from, to  int
}

// linkHint es lo que el listado dice de un issue para pedir o no sus relaciones.
type linkHint struct {
	children, blockers bool  // GitHub: el resumen dice que hay
	project            int64 // GitLab: el id del proyecto del issue
	duplicate          bool  // se cerró como duplicado de otro (GitHub y GitLab)
}

// issueLinks es lo que se ha leído de las relaciones de un issue.
type issueLinks struct {
	list    []originLink
	outside int  // apuntan a otro repositorio
	lost    bool // no se pudieron leer
	unknown int  // duplicados de los que no se sabe de cuál
	retry   bool // con un token se podrá saber: se vuelve a preguntar la próxima vez
}

// linker es el origen que sabe decir las relaciones de sus issues.
type linker interface {
	// hasLinks dice si vale la pena preguntar.
	hasLinks(Issue) bool
	links(context.Context, Issue) (issueLinks, error)
}

// childOf y blocks arman las dos relaciones.
func childOf(source string, child, parent int) originLink {
	return originLink{parent: true, source: source, from: child, to: parent}
}

func blocks(source string, blocker, blocked int) originLink {
	return originLink{source: source, from: blocker, to: blocked}
}

// ---- GitHub ----

func (g *GitHub) hasLinks(i Issue) bool {
	return i.rel.children || i.rel.blockers || i.rel.duplicate
}

func (g *GitHub) links(ctx context.Context, i Issue) (issueLinks, error) {
	var out issueLinks
	source, mine := g.repo.Source(), "/repos/"+strings.ToLower(g.repo.Full())
	read := func(rest string, add func(number int)) error {
		first := g.path("/issues/"+strconv.Itoa(i.Number)+rest, url.Values{"per_page": {"100"}})
		return g.each(ctx, first, g.Max.ThreadPages, func(raw json.RawMessage) error {
			var o struct {
				Number     int    `json:"number"`
				Repository string `json:"repository_url"`
			}
			if err := json.Unmarshal(raw, &o); err != nil {
				return g.unreadable(err)
			}
			if o.Repository != "" && !strings.HasSuffix(strings.ToLower(o.Repository), mine) {
				out.outside++
			} else if o.Number > 0 {
				add(o.Number)
			}
			return nil
		})
	}
	if i.rel.children {
		if err := read("/sub_issues", func(n int) { out.list = append(out.list, childOf(source, n, i.Number)) }); err != nil {
			return out, err
		}
	}
	if i.rel.blockers {
		if err := read("/dependencies/blocked_by", func(n int) { out.list = append(out.list, blocks(source, n, i.Number)) }); err != nil {
			return out, err
		}
	}
	if i.rel.duplicate {
		if err := g.duplicateOf(ctx, i, source, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// ---- GitLab ----

// hasLinks: GitLab no dice en el listado si un issue tiene enlaces, así que se pregunta por todos.
func (g *GitLab) hasLinks(Issue) bool { return true }

func (g *GitLab) links(ctx context.Context, i Issue) (issueLinks, error) {
	var out issueLinks
	source := g.project.Source()
	err := g.pages(ctx, "/issues/"+strconv.Itoa(i.Number)+"/links", url.Values{"per_page": {"100"}}, g.Max.ThreadPages, func(raw json.RawMessage) error {
		var o struct {
			IID     int    `json:"iid"`
			Project int64  `json:"project_id"`
			Type    string `json:"link_type"` // relates_to | blocks | is_blocked_by
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return g.unreadable(err)
		}
		if o.Type != "blocks" && o.Type != "is_blocked_by" { // «relacionado con» no tiene aquí dónde ir
			return nil
		}
		switch {
		case i.rel.project != 0 && o.Project != i.rel.project:
			out.outside++
		case o.IID <= 0:
		case o.Type == "blocks":
			out.list = append(out.list, blocks(source, i.Number, o.IID))
		default:
			out.list = append(out.list, blocks(source, o.IID, i.Number))
		}
		return nil
	})
	if err == nil && i.rel.duplicate {
		err = g.duplicateLink(ctx, i, source, &out)
	}
	return out, err
}

// duplicateNoteRE es la nota del sistema que dice de cuál es duplicado. Con «grupo/otro#5» delante de la almohadilla, el
// original está en otro proyecto y no entra.
var duplicateNoteRE = regexp.MustCompile(`^marked this issue as a duplicate of #([0-9]{1,9})$`)

// duplicateLink lee las notas de un issue cerrado como duplicado: el listado solo da un id que no sirve aquí.
func (g *GitLab) duplicateLink(ctx context.Context, i Issue, source string, out *issueLinks) error {
	original := 0
	q := url.Values{"order_by": {"created_at"}, "sort": {"asc"}, "per_page": {"100"}}
	err := g.pages(ctx, "/issues/"+strconv.Itoa(i.Number)+"/notes", q, g.Max.ThreadPages, func(raw json.RawMessage) error {
		var n glNote
		if err := json.Unmarshal(raw, &n); err != nil {
			return g.unreadable(err)
		}
		if found := duplicateNoteRE.FindStringSubmatch(strings.TrimSpace(n.Body)); n.System && found != nil {
			original, _ = strconv.Atoi(found[1]) // manda la última
		}
		return nil
	})
	if original > 0 && original != i.Number {
		out.list = append(out.list, originLink{duplicate: true, source: source, from: i.Number, to: original})
	}
	return err
}

// ---- Gitea y Forgejo ----

// hasLinks: como en GitLab, el listado no lo dice. No hay sub-issues, solo dependencias.
func (g *Gitea) hasLinks(Issue) bool { return true }

func (g *Gitea) links(ctx context.Context, i Issue) (issueLinks, error) {
	var out issueLinks
	source := g.project.Source()
	err := g.Unpaged(ctx, "/issues/"+strconv.Itoa(i.Number)+"/dependencies", func(raw json.RawMessage) error {
		var o struct {
			Number     int `json:"number"`
			Repository *struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return g.unreadable(err)
		}
		if o.Repository != nil && !strings.EqualFold(o.Repository.FullName, g.project.Path) {
			out.outside++
		} else if o.Number > 0 {
			out.list = append(out.list, blocks(source, o.Number, i.Number))
		}
		return nil
	})
	return out, err
}

// ---- juntarlas y anotarlas ----

// readLinks pide las relaciones de un issue. Si no se pueden leer, el issue entra igual y se dice al final; solo el cupo,
// el tope de descarga y la cancelación paran la importación.
func (x *run) readLinks(ctx context.Context, prov Provider, i Issue) (issueLinks, error) {
	l, ok := prov.(linker)
	if !ok || !l.hasLinks(i) {
		return issueLinks{}, nil
	}
	if x.linkFails >= maxLinkFails {
		x.linksLost++
		return issueLinks{lost: true}, nil
	}
	got, err := l.links(ctx, i)
	var rl *RateLimitError
	switch {
	case errors.As(err, &rl), errors.Is(err, ErrBudget), ctx.Err() != nil:
		return issueLinks{}, err
	case err != nil:
		x.linksLost++
		x.linkFails++
		got.lost = true
		return got, nil
	}
	x.linkFails = 0
	return got, nil
}

// keepLinks guarda las de un issue que ya entró.
func (x *run) keepLinks(l issueLinks) {
	x.linksOutside += l.outside
	x.dupUnknown += l.unknown
	for _, e := range l.list {
		if x.seenLinks[e] { // GitLab la dice desde los dos lados
			continue
		}
		if len(x.links) >= maxLinks {
			x.linksOver = true
			return
		}
		if x.seenLinks == nil {
			x.seenLinks = map[originLink]bool{}
		}
		x.seenLinks[e] = true
		x.links = append(x.links, e)
	}
}

// applyLinks pone las relaciones juntadas, con las reglas de siempre (issues.ImportRelation). still vuelve a mirar el
// permiso de quien importa.
func (m *Manager) applyLinks(ctx context.Context, x *run, p conv.Project, by string, still func(bool) error) error {
	missing, refused := 0, 0
	// number es el del proyecto para un issue del origen; false si no entró o se transfirió.
	number := func(source string, n int) (int, bool, error) {
		st, err := m.svc.ImportStateOf(ctx, p, source, n)
		return st.Number, st.Known && !st.Moved, err
	}
	for n, l := range x.links {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := still(n%recheckEvery == 0); err != nil {
			return err
		}
		from, okFrom, err := number(l.source, l.from)
		if err != nil {
			return err
		}
		to, okTo, err := number(l.source, l.to)
		if err != nil {
			return err
		}
		if !okFrom || !okTo {
			missing++
			continue
		}
		var added bool
		if l.duplicate {
			added, err = m.svc.ImportDuplicate(ctx, p, from, to)
		} else {
			added, err = m.svc.ImportRelation(ctx, p, l.parent, from, to, by)
		}
		switch {
		case added:
			x.update(func(r *Run) { r.Relations++ })
		case err == nil: // ya estaba
		case errors.Is(err, issues.ErrRelation), errors.Is(err, issues.ErrNotFound):
			missing++
		case errors.Is(err, issues.ErrHasParent), errors.Is(err, issues.ErrSelfRelation), errors.Is(err, issues.ErrParentCycle),
			errors.Is(err, issues.ErrBlockCycle), errors.Is(err, issues.ErrDepth):
			refused++
		default:
			return err
		}
	}
	x.links = nil
	if missing > 0 {
		x.omit(fmt.Sprintf("%d relaciones con issues que no están en este proyecto (cerrados que no se pidieron, pull requests o confidenciales)", missing))
	}
	if refused > 0 {
		x.omit(fmt.Sprintf("%d relaciones que aquí no valen: un ciclo, más de %d niveles o un issue que ya tiene otro padre", refused, issues.MaxDepth))
	}
	return nil
}

// linkOmissions dice lo que se quedó sin leer.
func (x *run) linkOmissions() {
	if x.linksOutside > 0 {
		x.omit(fmt.Sprintf("%d relaciones con issues de otros repositorios", x.linksOutside))
	}
	if x.dupUnknown > 0 {
		x.omit(fmt.Sprintf("el original de %d issues cerrados como duplicados, que quedan como «no se hará» (GitHub lo dice con un token o en un comentario «Duplicate of #N»)", x.dupUnknown))
	}
	if x.linksLost > 0 {
		x.omit(fmt.Sprintf("las relaciones de %d issues, que no se pudieron leer", x.linksLost))
	}
	if x.linksOver {
		x.omit(fmt.Sprintf("las relaciones a partir de la número %d", maxLinks+1))
	}
}
