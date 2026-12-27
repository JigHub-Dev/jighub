package codesearch

// Buscar archivos por nombre en todos los proyectos que alguien puede leer («¿dónde hay un Dockerfile?»). La lista de
// proyectos, el permiso y los topes son los de la búsqueda de texto entre proyectos; aquí no hace falta índice, porque solo se
// miran las listas de archivos, en la punta.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// globalNamed es cuántos archivos se dan por proyecto; con proyecto: salen hasta MaxNamed.
const globalNamed = 10

// ProjectFiles son los archivos de un proyecto que cumplen.
type ProjectFiles struct {
	Target
	Tx    uint64
	Files []File
	Total int // cuántos cumplen, contando los que no van en Files
}

// FilesAcross es lo hallado en una tanda de proyectos.
type FilesAcross struct {
	Hits       []ProjectFiles
	Unsearched []Unsearched
	Searched   int
	Next       string // para seguir: el «organización/nombre» del último dado por mirado; "" si no quedan
	Stopped    string // por qué no se llegó a todos los de la tanda (Stop…); "" si se llegó
}

// FilesEverywhere busca por nombre en los proyectos que actor puede leer. Admite las palabras y filtros de ParseNames, y org: y
// proyecto:. Quien llama ya entró con Enter y apartó la memoria de una búsqueda.
func FilesEverywhere(ctx context.Context, az *authz.Authorizer, q store.Querier, jd TreeReader, actor authz.Actor, raw, after string) (FilesAcross, error) {
	if len(raw) > 2*MaxPattern {
		return FilesAcross{}, NuevoQueryError(textos.CodigoBuscaQueryLong.T, idioma.Texto{})
	}
	rest, rng := SplitRange(strings.TrimSpace(raw))
	if len(after) <= maxAfter {
		rng.After = after
	}
	nq, err := ParseNames(rest)
	if err != nil {
		return FilesAcross{}, err
	}
	targets, more, err := Targets(ctx, az, q, actor, rng, GlobalProjects)
	if err != nil {
		return FilesAcross{}, err
	}
	each := globalNamed
	if rng.Project != "" {
		each = MaxNamed
	}
	wall, cancel := context.WithDeadline(ctx, time.Now().Add(GlobalWall))
	defer cancel()
	res := FilesAcross{}
	last := ""
	for i, t := range targets {
		if i > 0 && (wall.Err() != nil || timeLeft(ctx) <= 0 || workSpent(ctx)) {
			res.Stopped, res.Next = StopTime, last
			return res, nil
		}
		hits, why, err := namesOne(wall, jd, t, nq, each)
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case errors.Is(err, ErrQuota), errors.Is(err, ErrBusy):
			if i == 0 {
				return res, err
			}
			res.Stopped, res.Next = StopBusy, last
			if errors.Is(err, ErrQuota) {
				res.Stopped = StopQuota
			}
			return res, nil
		case err != nil && (errors.Is(err, ErrSlowFilter) || wall.Err() != nil):
			if i > 0 { // otra tanda le da el plazo entero
				res.Stopped, res.Next = StopTime, last
				return res, nil
			}
			why = textos.CodigoBuscaSlowOwnPage
		case err != nil:
			slog.Warn("búsqueda de archivos entre proyectos: no se pudo leer", "proyecto", t.Name(), "error", err)
			why = textos.CodigoBuscaUnreadable
		}
		last = t.Name()
		if why != (idioma.Texto{}) {
			res.Unsearched = append(res.Unsearched, unsearched(t, why))
			continue
		}
		res.Searched++
		if hits.Total > 0 {
			res.Hits = append(res.Hits, *hits)
		}
	}
	if more {
		res.Next = last
	}
	return res, nil
}

// namesOne busca en un proyecto ya autorizado, en su punta. why dice por qué no se miró.
func namesOne(ctx context.Context, jd TreeReader, t Target, nq NameQuery, limit int) (*ProjectFiles, idioma.Texto, error) {
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto
		return nil, textos.CodigoBuscaNotLinked, nil
	}
	pctx := rls.WithOrg(ctx, p.OrgID)
	root, err := jd.Tree(pctx, p.JigdProject, 0, "")
	if err != nil {
		return nil, idioma.Texto{}, err
	}
	if root.Tx == 0 {
		return &ProjectFiles{Target: t}, idioma.Texto{}, nil
	}
	snap, release, err := Read(pctx, jd, p.ID, jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs), p.JigdProject, root.Tx)
	switch {
	case errors.Is(err, ErrListTooBig):
		return nil, textos.CodigoBuscaListNoFit, nil
	case errors.Is(err, ErrListBusy):
		return nil, textos.CodigoBuscaServerBusy, nil
	case err != nil:
		return nil, idioma.Texto{}, err
	}
	defer release()
	hits, total, err := Named(pctx, snap.Files, nq, limit)
	if err != nil {
		return nil, idioma.Texto{}, err
	}
	return &ProjectFiles{Target: t, Tx: snap.Tx, Files: hits, Total: total}, idioma.Texto{}, nil
}
