package usos

// Buscar una definición por su nombre en todos los proyectos a la vez (docs/diseno/SIMBOLOS.md): «¿dónde está definido X?»
// cuando no se sabe en qué proyecto. Solo consulta el índice de símbolos, en la punta indexada de cada uno: no lee archivos.
//
// Entran los proyectos que quien pregunta puede leer, también los públicos en los que no está: los mismos que la búsqueda de
// texto entre proyectos (codesearch.Targets).

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

const (
	maxSymbolsPerProject = 10  // de cada proyecto
	maxGlobalSymbols     = 100 // y en total antes de pedir que se siga
	// MinGlobalSymbol y MaxGlobalSymbol son las letras que admite el nombre que se busca: con una sola sale medio índice.
	MinGlobalSymbol = 2
	MaxGlobalSymbol = 100
)

// ErrSymbolText dice que el nombre buscado es demasiado corto o demasiado largo.
var ErrSymbolText = idioma.NuevoError(textos.CodigoBuscaSymbolText)

// SymbolQuery es qué nombre se busca y dónde.
type SymbolQuery struct {
	Text     string
	Contains bool // false: por prefijo
	Kinds    []string
	Langs    []string
	Range    codesearch.Range
}

// SymbolHit es una definición en un proyecto.
type SymbolHit struct {
	Org  string
	Slug string
	Tx   uint64 // el @N de ese proyecto que se miró
	Def  symbols.Def
}

// SymbolsFound es lo hallado. Todas sus cifras son de proyectos que quien pregunta puede leer.
type SymbolsFound struct {
	Hits       []SymbolHit // los nombres iguales al buscado delante, luego los que empiezan por él
	Unsearched []Skipped
	Searched   int
	More       bool // algún proyecto tenía más de los que se enseñan
	Next       string
	Stopped    string
	Index      []Pending
}

// Symbols busca el nombre en los proyectos de una tanda. Quien llama ya entró con codesearch.Enter. Errores propios:
// ErrSymbolText, codesearch.ErrBusy y codesearch.ErrQuota.
func (s Search) Symbols(ctx context.Context, actor authz.Actor, in SymbolQuery) (SymbolsFound, error) {
	var res SymbolsFound
	text := strings.TrimSpace(in.Text)
	if n := utf8.RuneCountInString(text); n < MinGlobalSymbol || n > MaxGlobalSymbol {
		return res, ErrSymbolText
	}
	done, err := codesearch.Turn(ctx)
	if err != nil {
		return res, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, codesearch.GlobalWall)
	defer cancel()

	targets, more, err := codesearch.Targets(wall, s.Authz, s.Q, actor, in.Range, codesearch.GlobalProjects)
	if err != nil {
		return res, err
	}
	svc := &symbols.Service{Q: s.Q}
	query := symbols.Query{Text: text, Contains: in.Contains, Kinds: in.Kinds, Langs: in.Langs, Limit: maxSymbolsPerProject + 1}
	last, examined, full := "", 0, false
	for _, t := range targets {
		p := t.Project
		// Del primero siempre se dice algo: si no, seguir desde aquí no avanzaría.
		if examined > 0 && (wall.Err() != nil || len(res.Hits) >= maxGlobalSymbols) {
			res.Stopped, res.Next, full = StopFiles, last, true
			if wall.Err() != nil {
				res.Stopped = StopTime
			}
			break
		}
		skip := func(why idioma.Texto) {
			res.Unsearched = append(res.Unsearched, skipped(t.Org, p.Slug, dice(why)))
			last, examined = t.Name(), examined+1
		}
		if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			skip(textos.CodigoBuscaNotLinked)
			continue
		}
		own := rls.WithOrg(wall, p.OrgID)
		st, err := s.Q.GetIndexState(own, p.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && st.TouchTip == 0:
			skip(textos.CodigoBuscaNotIndexed)
			continue
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			skip(textos.CodigoBuscaTookTooLong)
			continue
		case err != nil:
			return res, err
		}
		tx := uint64(st.TouchTip)
		defs, err := svc.Search(own, p, tx, query)
		var missing int
		if err == nil && len(defs) == 0 { // sin nada que enseñar, «no está» solo se puede decir con el índice completo
			missing, err = svc.MissingCount(own, p, tx)
		}
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			skip(textos.CodigoBuscaTookTooLong)
			continue
		case err != nil:
			return res, err
		}
		if missing > 0 {
			res.Index = append(res.Index, Pending{ID: p.ID, Tx: tx})
			skip(textos.CodigoBuscaMissingFiles)
			continue
		}
		if len(defs) > maxSymbolsPerProject {
			defs, res.More = defs[:maxSymbolsPerProject], true
		}
		for _, d := range defs {
			res.Hits = append(res.Hits, SymbolHit{Org: t.Org, Slug: p.Slug, Tx: tx, Def: d})
		}
		res.Searched++
		last, examined = t.Name(), examined+1
	}
	if more && !full {
		res.Next = last
	}
	rankSymbols(res.Hits, text)
	return res, nil
}

// rankSymbols ordena: el nombre igual, los que empiezan por el texto y los que lo llevan dentro; en cada grupo, los más cortos
// antes y luego por proyecto y archivo.
func rankSymbols(hits []SymbolHit, text string) {
	low := strings.ToLower(text)
	group := func(name string) int {
		switch n := strings.ToLower(name); {
		case name == text:
			return 0
		case n == low:
			return 1
		case strings.HasPrefix(n, low):
			return 2
		}
		return 3
	}
	slices.SortStableFunc(hits, func(a, b SymbolHit) int {
		return cmp.Or(
			cmp.Compare(group(a.Def.Name), group(b.Def.Name)),
			cmp.Compare(len(a.Def.Name), len(b.Def.Name)),
			cmp.Compare(a.Org, b.Org), cmp.Compare(a.Slug, b.Slug),
			cmp.Compare(a.Def.Path, b.Def.Path), cmp.Compare(a.Def.Line, b.Def.Line))
	})
}
