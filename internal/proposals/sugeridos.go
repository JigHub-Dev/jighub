package proposals

// A quién pedirle la revisión de una propuesta: los responsables de CODEOWNERS de las rutas que toca (lo que hace GitHub al
// abrir un PR). El archivo se lee de la base de la versión, no de lo propuesto: una propuesta no elige quién la revisa. Solo
// sugiere; no pide nada ni cambia lo que hace falta para unir.

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// ownersLimit es lo que se lee de CODEOWNERS, como en la página de un cambio.
const ownersLimit = 256 << 10

// Por qué no se le puede pedir a un responsable sugerido (vacío: se le puede pedir).
const (
	OwnerIsAuthor  = "autor"
	OwnerAsked     = "pedida"
	OwnerReviewed  = "revisó" // idioma: no (código de estado)
	OwnerNoAccount = "sin-cuenta"
)

// SuggestedOwner es un responsable de CODEOWNERS (persona u «org/equipo», con su nombre de hoy) y lo que la propuesta toca suyo.
type SuggestedOwner struct {
	Owner  string
	Team   bool
	Paths  []string
	Status string
}

// SuggestedOwners son las sugerencias, quien más rutas tiene primero.
type SuggestedOwners struct {
	Owners  []SuggestedOwner
	HasFile bool
	Unread  string // por qué CODEOWNERS no se leyó entero: no se sugiere a nadie
	Unowned int    // rutas sin responsable
	Partial bool   // la propuesta pasa de los topes: las sugerencias salen de una parte
}

// SuggestedOwners dice a quién pedírselo. Quién puede verlo lo decide quien llama (el mismo que puede pedir revisión).
func (s *Service) SuggestedOwners(ctx context.Context, p store.Project, pr Proposal) (SuggestedOwners, error) {
	var out SuggestedOwners
	b, info, err := s.jig.ReadFile(ctx, p.JigdProject, pr.BaseTx, "CODEOWNERS", ownersLimit)
	switch {
	case jigd.IsNotFound(err):
		return out, nil
	case err != nil:
		return out, err
	}
	out.HasFile = true
	if info.Size > ownersLimit || int64(len(b)) < info.Size {
		out.Unread = "pesa demasiado o llegó incompleto" // idioma: no (solo la API y MCP)
		return out, nil
	}
	file := codeowners.Parse(string(b))
	if file.Cut {
		out.Unread = file.CutWhy
		return out, nil
	}
	files, err := s.Files(ctx, pr, pr.Rev)
	if err != nil {
		return out, err
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			paths = append(paths, f.OldPath)
		}
	}
	groups, unowned, partial := file.Suggest(paths)
	out.Unowned, out.Partial = len(unowned), partial

	asked := map[string]bool{}
	reqs, err := s.ReviewRequests(ctx, p, pr.Number)
	if err != nil {
		return out, err
	}
	for _, r := range reqs {
		asked[strings.ToLower(r.Handle)] = !r.Answered
	}
	state, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return out, err
	}
	for _, v := range state.Standing {
		if _, pending := asked[strings.ToLower(v.Handle)]; !pending {
			asked[strings.ToLower(v.Handle)] = false
		}
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return out, err
	}
	oldSlugs, err := antes.OrgSlugs(ctx, s.q, org.ID, org.Slug)
	if err != nil {
		return out, err
	}
	at := map[string]int{}
	for _, g := range groups {
		o := SuggestedOwner{Owner: g.Owner}
		if slug, team, ok := strings.Cut(g.Owner, "/"); ok {
			o.Team = true
			if slices.Contains(oldSlugs, strings.ToLower(slug)) {
				o.Owner = org.Slug + "/" + team
			}
		} else {
			u, err := antes.User(ctx, s.q, g.Owner) // también con su nombre de antes
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				o.Status = OwnerNoAccount
			case err != nil:
				return out, err
			default:
				o.Owner = u.Handle
				pending, known := asked[strings.ToLower(u.Handle)]
				switch {
				case u.ID == pr.Author.ID:
					o.Status = OwnerIsAuthor
				case pending:
					o.Status = OwnerAsked
				case known:
					o.Status = OwnerReviewed
				}
			}
		}
		key := strings.ToLower(o.Owner)
		i, seen := at[key]
		if !seen {
			i = len(out.Owners)
			at[key] = i
			out.Owners = append(out.Owners, o)
		}
		for _, path := range g.Paths {
			if !slices.Contains(out.Owners[i].Paths, path) {
				out.Owners[i].Paths = append(out.Owners[i].Paths, path)
			}
		}
	}
	sort.SliceStable(out.Owners, func(i, j int) bool {
		a, b := out.Owners[i], out.Owners[j]
		if len(a.Paths) != len(b.Paths) {
			return len(a.Paths) > len(b.Paths)
		}
		return strings.ToLower(a.Owner) < strings.ToLower(b.Owner)
	})
	return out, nil
}
