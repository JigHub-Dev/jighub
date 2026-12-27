package proposals

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/candado"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Unir y aprobar pruebas valen para la versión que se tenía delante y para ninguna otra: quien propone no puede colar otra entre
// que se revisa y se pulsa.

// ErrVersionChanged: se pidió unir, aprobar o reemplazar una versión que ya no es la actual. Paths son las rutas que cambian
// entre las dos.
type ErrVersionChanged struct {
	Number, Seen, Current int
	Paths                 []string
	Upload                bool // se subía una versión nueva que partía de Seen
}

func (e *ErrVersionChanged) Error() string { return e.said(idioma.Con(context.Background(), "es")) }

func (e *ErrVersionChanged) said(ctx context.Context) string {
	msg := textos.RevisionTroncoVersionNadaHecho.T(ctx, e.Number, e.Current, e.Seen)
	if e.Upload {
		msg = textos.RevisionTroncoVersionNadaSubido.T(ctx, e.Number, e.Current, e.Seen)
	}
	if n := len(e.Paths); n > 0 {
		shown := strings.Join(e.Paths[:min(n, 10)], ", ")
		if n > 10 {
			shown += textos.RevisionTroncoVersionYMas.T(ctx, n-10)
		}
		msg += textos.RevisionTroncoVersionEntreLasDos.T(ctx, shown)
	}
	if e.Upload {
		return msg + textos.RevisionTroncoVersionRehaz.T(ctx, e.Current)
	}
	return msg + textos.RevisionTroncoVersionMiraLaNueva.T(ctx)
}

// Unwrap la hace un fallo que se enseña tal cual (IsUserError).
func (e *ErrVersionChanged) Unwrap() error { return &Error{Msg: e.Error(), Dicho: e.said} }

// versionLock ordena lo que cambia la versión de una propuesta (AddRevision) con lo que actúa sobre una versión concreta (Merge).
// Es aparte del cerrojo del tronco corto, que una prueba en segundo plano puede tener minutos; quien toma los dos, primero aquel.
func (s *Service) versionLock(id uuid.UUID) *cerrojoPropuesta {
	return s.lockAs(candado.VersionDePropuesta(id), true)
}

func (s *Service) versionChanged(ctx context.Context, pr Proposal, seen int) error {
	return &ErrVersionChanged{Number: pr.Number, Seen: seen, Current: pr.Rev, Paths: s.pathsBetween(ctx, pr, seen, pr.Rev)}
}

// pathsBetween dice qué rutas no quedan igual en las versiones a y b. Es para explicar: si no se puede leer alguna, nada.
func (s *Service) pathsBetween(ctx context.Context, pr Proposal, a, b int) []string {
	read := func(rev int) (map[string]Change, bool) {
		at := pr
		at.Rev = rev
		changes, err := s.Files(ctx, at, 0) // por huella: explicar qué cambió no carga las dos versiones enteras
		if err != nil {
			return nil, false
		}
		out := map[string]Change{}
		for _, c := range changes {
			out[c.Path] = c
		}
		return out, true
	}
	old, okA := read(a)
	cur, okB := read(b)
	if !okA || !okB {
		return nil
	}
	var out []string
	for path, c := range cur {
		o, ok := old[path]
		if !ok || o.Op != c.Op || o.OldPath != c.OldPath || o.Executable != c.Executable || o.NewHash != c.NewHash {
			out = append(out, path)
		}
	}
	for path := range old {
		if _, ok := cur[path]; !ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}
