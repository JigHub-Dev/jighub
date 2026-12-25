package web

// Lo que se lee de un @N ya entrado no cambia: el resumen de un cambio, el contexto de su diff y los manifiestos lo piden a jig
// una vez. Las zonas y la política sí cambian y se preguntan cada vez. Quién puede leerlo lo decide quien llama, en cada
// petición, antes de llegar aquí.

import (
	"context"
	"errors"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// lecturasFijas es jd para un proyecto, recordando lo que cuelga de un @N. Lo que no sea de ese proyecto, de la punta o de otro
// tronco (su nombre se puede volver a usar) se pide siempre.
type lecturasFijas struct {
	*jigd.Client
	s *Server
	p store.Project
}

func (s *Server) fijas(p store.Project) lecturasFijas { return lecturasFijas{Client: s.jd, s: s, p: p} }

func (l lecturasFijas) clave(ctx context.Context, project string, tx uint64) (string, bool) {
	if tx == 0 || project != l.p.JigdProject || jigd.TrunkOf(ctx) != "" || l.p.JigdDoubtMs != nil || l.p.JigdUnlinkedName != nil {
		return "", false
	}
	return "fijo:" + l.s.llave(ctx, l.p) + ":" + strconv.FormatUint(tx, 10) + ":", true
}

type contenidoFijo struct {
	Data []byte `json:"-"`
	info jigd.CatInfo
	err  error // que no está, que no es un archivo o que pesa demasiado: tampoco cambia
}

// Degraded hace que lo grande se entregue sin guardarlo, para que no eche de la memoria lo demás.
func (c contenidoFijo) Degraded() bool { return len(c.Data) > memoFileMax }

func (l lecturasFijas) ReadFile(ctx context.Context, project string, tx uint64, path string, max int64) ([]byte, jigd.CatInfo, error) {
	key, ok := l.clave(ctx, project, tx)
	if !ok {
		return l.Client.ReadFile(ctx, project, tx, path, max)
	}
	c, err := memo(l.s.cache, key+"cat:"+strconv.FormatInt(max, 10)+":"+path, forever, func() (contenidoFijo, error) {
		lctx, stop := cargaCompartida(ctx)
		defer stop()
		b, info, err := l.Client.ReadFile(lctx, project, tx, path, max)
		var big *jigd.ContentTooLarge
		if err != nil && !jigd.IsNotFound(err) && !jigd.IsUnsupportedFile(err) && !errors.As(err, &big) {
			return contenidoFijo{}, err
		}
		return contenidoFijo{Data: b, info: info, err: err}, nil
	})
	if err != nil {
		return nil, jigd.CatInfo{}, err
	}
	return c.Data, c.info, c.err
}

// cargaCompartida es el contexto de una carga que otras peticiones pueden estar esperando: que se vaya quien la empezó no la
// corta.
func cargaCompartida(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

func (l lecturasFijas) DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error) {
	key, ok := l.clave(ctx, project, tx)
	if !ok {
		return l.Client.DiffStat(ctx, project, tx)
	}
	return memo(l.s.cache, key+"stat", forever, func() (jigd.Diff, error) {
		lctx, stop := cargaCompartida(ctx)
		defer stop()
		return l.Client.DiffStat(lctx, project, tx)
	})
}

func (l lecturasFijas) DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error) {
	key, ok := l.clave(ctx, project, to) // to 0 es hasta la punta
	if !ok || !stat {
		return l.Client.DiffRange(ctx, project, from, to, path, stat)
	}
	return memo(l.s.cache, key+"range:"+strconv.FormatUint(from, 10)+":"+path, forever, func() (jigd.Diff, error) {
		lctx, stop := cargaCompartida(ctx)
		defer stop()
		return l.Client.DiffRange(lctx, project, from, to, path, stat)
	})
}
