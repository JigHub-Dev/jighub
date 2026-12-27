package proposals

// Además de CODEOWNERS (sugeridos.go, que manda), a quién pedirle la revisión según la autoría: quien escribió, o responde por
// el agente que escribió, las líneas que la propuesta cambia. Solo cuenta lo probado (change_authors) o un nombre de jig que
// alguien vinculó a una cuenta. Solo sugiere.

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/blame"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxAuthorSuggestions son las cuentas que se sugieren por autoría como mucho.
	MaxAuthorSuggestions = 3

	authorFiles      = 10              // archivos cuya autoría se mira: un blame y un cat por cada uno, y solo si no está guardada
	authorNames      = 20              // nombres de jig sin autoría probada que se buscan en los vínculos
	authorCandidates = 12              // cuentas cuyos permisos y relación con la propuesta se comprueban
	authorWait       = 4 * time.Second // para todos los archivos juntos
)

// De qué líneas sale el porcentaje de una sugerencia.
const (
	AuthorChanged = "cambia" // las que la propuesta quita o reescribe
	AuthorAround  = "rodea"  // las que rodean lo que solo añade
	AuthorWhole   = "entero" // el archivo entero: no se sabe qué líneas toca
)

// SuggestedAuthor es una cuenta que escribió (o responde por el agente que escribió) parte de lo que la propuesta toca.
type SuggestedAuthor struct {
	User, Kind string
	Via        string // el agente por el que responde, si todo lo suyo lo escribió él
	Path       string // el archivo donde más líneas tiene
	Percent    int    // de las líneas miradas de ese archivo
	Files      int    // archivos de la propuesta donde tiene líneas
	Of         string // AuthorChanged, AuthorAround o AuthorWhole
}

// Why es el porqué en una frase, igual en la web, la API, MCP y jh.
func (a SuggestedAuthor) Why() string { return a.WhyIn(idioma.Con(context.Background(), "es")) }

// WhyIn es Why en el idioma de ctx.
func (a SuggestedAuthor) WhyIn(ctx context.Context) string {
	var b strings.Builder
	if a.Via != "" {
		b.WriteString(textos.RevisionTroncoAutorResponde.T(ctx, a.Via))
	}
	b.WriteString(textos.RevisionTroncoAutorEscribio.T(ctx, a.Percent))
	switch a.Of {
	case AuthorChanged:
		b.WriteString(textos.RevisionTroncoAutorLoCambiado.T(ctx))
	case AuthorAround:
		b.WriteString(textos.RevisionTroncoAutorLoQueRodea.T(ctx))
	}
	b.WriteString(a.Path)
	switch n := a.Files - 1; {
	case n == 1:
		b.WriteString(textos.RevisionTroncoAutorOtroArchivo.T(ctx))
	case n > 1:
		b.WriteString(textos.RevisionTroncoAutorOtrosArchivos.T(ctx, n))
	}
	return b.String()
}

// SuggestedAuthors son las sugerencias, quien más líneas tiene primero.
type SuggestedAuthors struct {
	Authors []SuggestedAuthor
	Partial bool // no se miraron todos los archivos
}

type authorFile struct {
	path, of string
	total    int
	byTx     map[uint64]int
}

// SuggestedAuthors dice a quién más pedírselo por autoría: sin quien la propuso ni responde por ese agente, sin quien puso algo
// en ella, sin quien ya la tiene pedida o la revisó y sin quien ya sale en owners. Quién puede verlo lo decide quien llama.
func (s *Service) SuggestedAuthors(ctx context.Context, p store.Project, pr Proposal, owners SuggestedOwners) (SuggestedAuthors, error) {
	var out SuggestedAuthors
	src, ok := s.jig.(blame.Source)
	if !ok || s.access == nil {
		return out, nil
	}
	files, partial, err := s.authorLines(ctx, src, p, pr)
	out.Partial = partial
	if err != nil || len(files) == 0 {
		return out, err
	}
	byAccount, err := s.linesByAccount(ctx, p, files)
	if err != nil || len(byAccount) == 0 {
		return out, err
	}

	skip := map[string]bool{}
	for _, o := range owners.Owners {
		skip[strings.ToLower(o.Owner)] = true
	}
	reqs, err := s.ReviewRequests(ctx, p, pr.Number)
	if err != nil {
		return out, err
	}
	for _, r := range reqs {
		skip[strings.ToLower(r.Handle)] = true
	}
	state, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return out, err
	}
	for _, v := range state.Standing {
		skip[strings.ToLower(v.Handle)] = true
	}

	ids := make([]uuid.UUID, 0, len(byAccount))
	for id := range byAccount {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return cmp.Or(cmp.Compare(sumLines(byAccount[b]), sumLines(byAccount[a])), cmp.Compare(a.String(), b.String()))
	})

	type found struct {
		user  store.User
		lines []int // por archivo
		via   string
		own   bool // también escribió con su cuenta
	}
	targets := map[uuid.UUID]*found{}
	for _, id := range ids[:min(len(ids), authorCandidates)] {
		u, via, ok, err := s.authorReviewer(ctx, p, pr, id)
		if err != nil {
			return out, err
		}
		if !ok || skip[strings.ToLower(u.Handle)] {
			continue
		}
		t := targets[u.ID]
		if t == nil {
			t = &found{user: u, lines: make([]int, len(files))}
			targets[u.ID] = t
		}
		if via == "" {
			t.own = true
		} else if t.via == "" {
			t.via = via
		}
		for i, n := range byAccount[id] {
			t.lines[i] += n
		}
	}

	list := make([]*found, 0, len(targets))
	for _, t := range targets {
		list = append(list, t)
	}
	slices.SortFunc(list, func(a, b *found) int {
		return cmp.Or(cmp.Compare(sumLines(b.lines), sumLines(a.lines)), cmp.Compare(a.user.Handle, b.user.Handle))
	})
	for _, t := range list[:min(len(list), MaxAuthorSuggestions)] {
		a := SuggestedAuthor{User: t.user.Handle, Kind: t.user.Kind}
		if !t.own {
			a.Via = t.via
		}
		best := -1
		for i, n := range t.lines {
			if n == 0 {
				continue
			}
			a.Files++
			if best < 0 || n > t.lines[best] {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		f := files[best]
		a.Path, a.Of, a.Percent = f.path, f.of, max(1, (t.lines[best]*100+f.total/2)/f.total)
		out.Authors = append(out.Authors, a)
	}
	return out, nil
}

func sumLines(per []int) (n int) {
	for _, x := range per {
		n += x
	}
	return n
}

// authorReviewer es a quién pedírselo por las líneas de la cuenta id: ella o, si es un agente sin acceso para unir, quien
// responde por él (entonces via es el agente). Nunca quien la propuso, responde por él o puso algo en ella.
func (s *Service) authorReviewer(ctx context.Context, p store.Project, pr Proposal, id uuid.UUID) (u store.User, via string, ok bool, err error) {
	u, err = s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, "", false, nil
	}
	if err != nil {
		return u, "", false, err
	}
	for {
		if u.ID == pr.Author.ID {
			return u, via, false, nil
		}
		own, related, err := s.ReviewRelation(ctx, p, u, pr)
		if err != nil || own || related {
			return u, via, false, err
		}
		if s.access.Can(ctx, authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(p)) {
			return u, via, true, nil
		}
		if u.Kind != "agent" || u.ResponsibleUserID == nil || via != "" {
			return u, via, false, nil
		}
		via = u.Handle
		u, err = s.q.GetUser(ctx, *u.ResponsibleUserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return u, via, false, nil
		}
		if err != nil {
			return u, via, false, err
		}
	}
}

// authorLines son las líneas de la base que la propuesta toca, contadas por el @N que las escribió, de sus archivos con más
// líneas quitadas. Los nuevos y los binarios no tienen a quién atribuir.
func (s *Service) authorLines(ctx context.Context, src blame.Source, p store.Project, pr Proposal) (out []authorFile, partial bool, err error) {
	all, err := s.Files(ctx, pr, pr.Rev)
	if err != nil {
		return nil, false, err
	}
	all = slices.DeleteFunc(all, func(c Change) bool { return c.Op == "add" || c.Binary || c.ModeOnly() })
	slices.SortStableFunc(all, func(a, b Change) int {
		return cmp.Or(cmp.Compare(b.Removed, a.Removed), cmp.Compare(b.Added, a.Added), cmp.Compare(a.Path, b.Path))
	})
	if len(all) > authorFiles {
		all, partial = all[:authorFiles], true
	}
	if len(all) == 0 {
		return nil, partial, nil
	}
	rev, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return nil, partial, err
	}
	wait, cancel := context.WithTimeout(ctx, authorWait)
	defer cancel()
	svc := &blame.Service{Q: s.q, JD: src}
	for _, c := range all {
		if wait.Err() != nil {
			return out, true, ctx.Err()
		}
		base := cmp.Or(c.OldPath, c.Path)
		lineTx, err := baseBlame(wait, svc, p, base, pr.BaseTx)
		switch {
		case errors.Is(err, blame.ErrNotComputable):
			continue
		case err != nil:
			if wait.Err() == nil {
				slog.Warn("sugerir revisores por autoría", "proyecto", p.Slug, "propuesta", pr.Number, "ruta", base, "error", err)
			}
			partial = true
			continue
		}
		var removed, around []int
		// En una cadena los números del diff son de la versión de abajo, no de la base de jig: se cuenta el archivo entero.
		if pr.Below == 0 {
			row, err := s.q.GetProposalFile(ctx, store.GetProposalFileParams{RevisionID: rev.ID, Path: c.Path})
			if err != nil {
				return out, partial, err
			}
			removed, around = baseLines(row.Diff)
		}
		f := authorFile{path: c.Path, of: AuthorChanged, byTx: map[uint64]int{}}
		picked := removed
		if len(picked) == 0 {
			f.of, picked = AuthorAround, around
		}
		if len(picked) == 0 {
			f.of = AuthorWhole
			for _, tx := range lineTx {
				f.total++
				f.byTx[tx]++
			}
		}
		for _, n := range picked {
			if n >= 1 && n <= len(lineTx) {
				f.total++
				f.byTx[lineTx[n-1]]++
			}
		}
		if f.total > 0 {
			out = append(out, f)
		}
	}
	return out, partial, nil
}

// baseBlame es el @N de cada línea del archivo tal como estaba en la base, con la caché de la vista de archivo.
func baseBlame(ctx context.Context, svc *blame.Service, p store.Project, path string, base uint64) ([]uint64, error) {
	vtx, err := svc.VersionFor(ctx, p, path, base)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // todavía sin indexar
		vtx = base
	case err != nil:
		return nil, err
	}
	res, found, err := svc.Cached(ctx, p, path, vtx)
	if err != nil || found {
		return res.LineTx, err
	}
	res, err = svc.Compute(ctx, p, path, vtx)
	if len(res.LineTx) > 0 { // calculada: que no se haya podido guardar no la quita
		return res.LineTx, nil
	}
	return nil, err
}

// baseLines son las líneas de la base (desde 1) que el diff de un archivo quita y, aparte, las de contexto.
func baseLines(diff string) (removed, around []int) {
	old, oldLeft, newLeft := 0, 0, 0
	for line := range strings.SplitSeq(diff, "\n") {
		if oldLeft <= 0 && newLeft <= 0 {
			if f := strings.Fields(line); len(f) >= 3 && f[0] == "@@" {
				from, n := hunkSide(f[1])
				_, m := hunkSide(f[2])
				old, oldLeft, newLeft = from, n, m
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "-"):
			removed = append(removed, old)
			old++
			oldLeft--
		case strings.HasPrefix(line, "+"):
			newLeft--
		case strings.HasPrefix(line, "\\"):
		default:
			around = append(around, old)
			old++
			oldLeft--
			newLeft--
		}
	}
	return removed, around
}

// hunkSide lee «-12,3» o «+12» de la cabecera de un tramo: la primera línea y cuántas (1 si no lo dice).
func hunkSide(s string) (from, n int) {
	a, b, has := strings.Cut(strings.TrimLeft(s, "+-"), ",")
	from, _ = strconv.Atoi(a)
	n = 1
	if has {
		n, _ = strconv.Atoi(b)
	}
	return from, n
}

// linesByAccount reparte las líneas entre las cuentas: por cada una, sus líneas en cada archivo. El @N con autoría probada es de
// su autor; el resto, de la cuenta vinculada a ese nombre de jig. Lo traído de git sin prueba no es de nadie.
func (s *Service) linesByAccount(ctx context.Context, p store.Project, files []authorFile) (map[uuid.UUID][]int, error) {
	weight := map[uint64]int{}
	for _, f := range files {
		for tx, n := range f.byTx {
			weight[tx] += n
		}
	}
	txs := make([]int64, 0, len(weight))
	for tx := range weight {
		txs = append(txs, int64(tx))
	}
	rows, err := s.q.ListChangeAuthorIDs(ctx, store.ListChangeAuthorIDsParams{ProjectID: p.ID, Column2: txs})
	if err != nil {
		return nil, err
	}
	account := map[uint64]uuid.UUID{}
	for _, r := range rows {
		if r.AuthorID != nil {
			account[uint64(r.Tx)] = *r.AuthorID
		}
	}
	txs = slices.DeleteFunc(txs, func(tx int64) bool { _, ok := account[uint64(tx)]; return ok })
	if len(txs) > 0 {
		if err := s.accountsByName(ctx, p, txs, weight, account); err != nil {
			return nil, err
		}
	}
	out := map[uuid.UUID][]int{}
	for i, f := range files {
		for tx, n := range f.byTx {
			id, ok := account[tx]
			if !ok {
				continue
			}
			if out[id] == nil {
				out[id] = make([]int, len(files))
			}
			out[id][i] += n
		}
	}
	return out, nil
}

// accountsByName pone en account las cuentas vinculadas a los nombres de jig de esos @N, los de más líneas primero.
func (s *Service) accountsByName(ctx context.Context, p store.Project, txs []int64, weight map[uint64]int, account map[uint64]uuid.UUID) error {
	rows, err := s.pool.Query(ctx, `SELECT tx, agent, coalesce(human, '') FROM trunk_index
WHERE project_id = $1 AND tx = ANY($2::bigint[]) AND kind <> 'import'`, p.ID, txs)
	if err != nil {
		return err
	}
	type name struct{ agent, human string }
	byName := map[name][]uint64{}
	lines := map[name]int{}
	var tx int64
	var n name
	if _, err := pgx.ForEachRow(rows, []any{&tx, &n.agent, &n.human}, func() error {
		byName[n] = append(byName[n], uint64(tx))
		lines[n] += weight[uint64(tx)]
		return nil
	}); err != nil {
		return err
	}
	names := make([]name, 0, len(byName))
	for k := range byName {
		names = append(names, k)
	}
	slices.SortFunc(names, func(a, b name) int {
		return cmp.Or(cmp.Compare(lines[b], lines[a]), cmp.Compare(a.agent, b.agent), cmp.Compare(a.human, b.human))
	})
	for _, k := range names[:min(len(names), authorNames)] {
		id, err := autoria.CuentaDeNombre(ctx, s.q, p.OrgID, k.agent, k.human)
		if err != nil {
			return err
		}
		if id == nil {
			continue
		}
		for _, t := range byName[k] {
			account[t] = *id
		}
	}
	return nil
}
