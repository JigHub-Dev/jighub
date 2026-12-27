package codesearch

import (
	"context"
	"errors"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/rls"
)

// Watched es lo que ve un pase de una búsqueda guardada (internal/searchwatch) en un proyecto.
type Watched struct {
	Files []FileResult
	Cut   bool // hay más coincidencias que el tope: lo hallado no es la lista entera
	Retry bool // no se miró entero por plazo, ocupación o un fallo: se vuelve a mirar
	Skip  bool // así no se puede mirar (sin enlace con jig o lista de archivos que no cabe)
	// Unindexed son los archivos cuyo texto no está en el índice: no se miraron.
	Unindexed int
}

// trunkIndexWall es lo que un pase espera por el índice de otro tronco; lo indexado se queda para el siguiente.
const trunkIndexWall = 10 * time.Second

// LookIn busca en un proyecto, ya autorizado, en el @N tx que tiene índice. Gasta como una búsqueda: quien llama entra con Enter
// y aparta su memoria.
func LookIn(ctx context.Context, db DB, jd TreeReader, t Target, tx uint64, m *Matcher, f Filters, maxLines int, limit time.Duration) (Watched, error) {
	return lookIn(ctx, db, jd, t, tx, false, m, f, maxLines, limit)
}

// LookBack es LookIn en un @N anterior, cuyo índice se completa aquí.
func LookBack(ctx context.Context, db DB, jd TreeReader, t Target, tx uint64, m *Matcher, f Filters, maxLines int, limit time.Duration) (Watched, error) {
	return lookIn(ctx, db, jd, t, tx, true, m, f, maxLines, limit)
}

func lookIn(ctx context.Context, db DB, jd TreeReader, t Target, tx uint64, index bool, m *Matcher, f Filters, maxLines int,
	limit time.Duration) (Watched, error) {
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return Watched{Skip: true}, nil
	}
	pctx := rls.WithOrg(ctx, p.OrgID)
	scope := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	trunk := jigd.TrunkOf(pctx)
	if trunk != "" {
		scope += "|" + trunk // el mismo @N de otro tronco es otro árbol
	}
	snap, release, err := Read(pctx, jd, p.ID, scope, p.JigdProject, tx)
	switch {
	case errors.Is(err, ErrListTooBig):
		return Watched{Skip: true}, nil
	case errors.Is(err, ErrListBusy):
		return Watched{Retry: true}, nil
	case err != nil:
		return Watched{}, err
	}
	defer release()
	// El índice de otro tronco o de un @N anterior no lo pone ningún trabajo: se completa aquí, y si no llega se vuelve luego.
	if trunk != "" || index {
		full, ok := jd.(Reader)
		if !ok {
			return Watched{Skip: true}, nil
		}
		ictx, cancel := context.WithTimeout(pctx, trunkIndexWall)
		pr, _ := (&Indexer{DB: db, Jigd: full}).Ensure(ictx, p.ID, p.JigdProject, snap)
		cancel()
		if !pr.Done() {
			return Watched{Retry: true}, nil
		}
	}
	files, _, err := Select(pctx, f, snap.Files)
	if errors.Is(err, ErrSlowFilter) {
		return Watched{Retry: true}, nil
	}
	if err != nil {
		return Watched{}, err
	}
	behind := false
	if f.ByAuthor() {
		if files, behind, err = byAuthor(pctx, db, p.ID, f, files); err != nil {
			return Watched{}, err
		}
	}
	r, err := Search(pctx, db, Request{Project: p.ID, Files: files, Matcher: m, MaxMatches: maxLines, Limit: limit, Has: f.Has, HasNot: f.HasNot,
		Second: SecondFor(jd, p.JigdProject, tx, trunk, f, len(snap.Files))})
	if err != nil {
		return Watched{}, err
	}
	return Watched{Files: r.Files, Cut: r.Cut && !r.Slow, Retry: behind || r.Slow || r.Broken > 0, Unindexed: r.Unindexed}, nil
}
