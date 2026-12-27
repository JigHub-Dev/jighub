package fuentes

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

var (
	// ErrSimbolo es que la función o el tipo pedido no está en el archivo (o no se entiende su lenguaje).
	ErrSimbolo = errors.New("fuentes: ese símbolo no está en el archivo")
	// ErrLineas es un tramo mal puesto o que el archivo no tiene.
	ErrLineas = errors.New("fuentes: el archivo no tiene esas líneas")
)

// resolve convierte la pregunta en la consulta: el @N que se mira, las líneas de la función y los nombres de antes. Lo que
// jigd conteste de un archivo que no está sale tal cual.
func (s *Service) resolve(ctx context.Context, p Peticion) (Consulta, error) {
	trunk := p.Trunk
	if trunk == jigd.Principal {
		trunk = ""
	}
	ctx = jigd.WithTrunk(rls.WithOrg(ctx, p.Project.OrgID), trunk)
	project := p.Project.JigdProject
	info, err := s.JD.Cat(ctx, project, p.Tx, p.Path)
	if err != nil {
		return Consulta{}, err
	}
	if info.Kind == "dir" {
		return Consulta{}, &jigd.Error{Code: "NotFound", Op: "cat"}
	}
	c := Consulta{Project: p.Project, Org: p.Org, Slug: p.Slug, Viewer: p.Viewer,
		Objetivo: Objetivo{Path: p.Path, Symbol: p.Symbol, Trunk: trunk, Tx: info.Tx}}
	if p.Symbol != "" || p.From != 0 || p.To != 0 {
		data, _, err := s.JD.ReadFile(ctx, project, info.Tx, p.Path, histlineas.MaxFile+1)
		if err != nil {
			return Consulta{}, err
		}
		if p.Symbol != "" {
			syms, err := s.fileSymbols(ctx, p.Project, trunk, p.Path, info.Tx, data)
			if err != nil {
				return Consulta{}, err
			}
			c.Objetivo.From, c.Objetivo.To, err = symbolLines(symbols.LangOf(p.Path), data, syms, p.Symbol)
			if err != nil {
				return Consulta{}, err
			}
		} else {
			if c.Objetivo.From, c.Objetivo.To, err = lineRange(p.From, p.To, histlineas.CountLines(data)); err != nil {
				return Consulta{}, err
			}
			// Sin símbolos se responde igual, solo sin lo que nombra a la función.
			if syms, err := s.fileSymbols(ctx, p.Project, trunk, p.Path, info.Tx, data); err == nil {
				c.Dentro = enclosing(symbols.LangOf(p.Path), data, syms, c.Objetivo.From, c.Objetivo.To)
			}
		}
	}
	// Sin autoría (binario, muy grande) se busca solo por el nombre de ahora.
	if br, _, err := s.JD.BlameVersion(ctx, project, p.Path, info.Tx); err == nil {
		c.Former = br.RenamedFrom
	}
	return c, nil
}

// fileSymbols son los símbolos del archivo en @tx: del índice si ya está, y si no (u otro tronco) leídos del contenido.
func (s *Service) fileSymbols(ctx context.Context, p store.Project, trunk, path string, tx uint64, data []byte) ([]symbols.Symbol, error) {
	if s.Symbols == nil {
		return nil, ErrSimbolo
	}
	if trunk == "" && s.Q != nil && s.Symbols.Q != nil { // el índice es el de principal
		if lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: path, Tx: int64(tx)}); err == nil && lt.Op != "delete" {
			fs, err := s.Symbols.InFile(ctx, p, path, uint64(lt.Tx))
			if err != nil {
				return nil, err
			}
			if fs.Indexed && fs.Skip == "" {
				return fs.Symbols, nil
			}
		}
	}
	if len(data) > symbols.MaxBytes {
		return nil, nil
	}
	return symbols.Extract(symbols.LangOf(path), data), nil
}

const (
	maxEnclosing = 3  // nombres que salen
	maxLooked    = 40 // definiciones que se miran, de la más cercana hacia arriba
)

// enclosing son los nombres de las definiciones que tocan From..To, la más cercana primero.
func enclosing(lang string, data []byte, syms []symbols.Symbol, from, to int) []string {
	var before []symbols.Symbol
	for _, sy := range syms {
		if sy.Line <= to {
			before = append(before, sy)
		}
	}
	slices.SortStableFunc(before, func(a, b symbols.Symbol) int { return cmp.Compare(b.Line, a.Line) })
	before = before[:min(len(before), maxLooked)]
	end := symbols.Extender(lang, data)
	var out []string
	for _, sy := range before {
		if len(out) == maxEnclosing {
			break
		}
		if (sy.Line >= from || end(sy.Line) >= from) && !slices.Contains(out, sy.Name) {
			out = append(out, sy.Name)
		}
	}
	return out
}

// symbolLines son las líneas del primer símbolo que se llame name («fillBlame» o «Server.fillBlame»).
func symbolLines(lang string, data []byte, syms []symbols.Symbol, name string) (int, int, error) {
	for _, sy := range syms {
		if sy.Name == name || sy.Scope != "" && sy.Scope+"."+sy.Name == name {
			return sy.Line, max(sy.Line, symbols.Extent(lang, data, sy.Line)), nil
		}
	}
	return 0, 0, ErrSimbolo
}

// lineRange valida el tramo en un archivo de n líneas: sin `to` es una sola y lo que pase del final se recorta.
func lineRange(from, to, n int) (int, int, error) {
	if to == 0 {
		to = from
	}
	if from < 1 || to < from || from > n {
		return 0, 0, ErrLineas
	}
	return from, min(to, n), nil
}
