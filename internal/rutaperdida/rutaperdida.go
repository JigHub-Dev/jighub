// Package rutaperdida dice qué fue de una ruta que no está en un @N: si un cambio la quitó o la movió, si se creó después o
// qué archivos se llaman igual. Lee el índice de rutas, que es el de principal; en otro tronco, el `log` de jig (inlog.go).
// Quien llama ya comprobó que el proyecto se ve y, en principal, puso su organización en ctx y el índice al día. Solo mira
// cambios que entraron: lo retenido sin entrar no sale.
package rutaperdida

import (
	"context"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// maxHops son los movimientos seguidos que se siguen: cada uno le cuesta un diff a jig.
	maxHops = 3
	// MaxSimilar son los archivos parecidos que se proponen.
	MaxSimilar = 5
	// maxSimilarRead es lo que se lee del índice para elegirlos.
	maxSimilarRead = 40
	// maxTouches es cuánta historia de la ruta se mira para saber cuándo se creó.
	maxTouches = 500
)

// Found es lo que se sabe de la ruta.
type Found struct {
	// RemovedIn es el cambio, hasta el @N mirado, que la quitó o la movió: la última versión está en el anterior.
	RemovedIn uint64
	// MovedTo es dónde está en el @N mirado lo que había en la ruta.
	MovedTo string
	// Folder dice que lo quitado o movido era una carpeta.
	Folder bool
	// AddedIn es el primer cambio posterior al @N mirado que la puso.
	AddedIn uint64
	// Similar son archivos de ese @N que se llaman igual, o igual con otra extensión.
	Similar []string
}

// Empty dice que no se sabe nada de ella.
func (f Found) Empty() bool {
	return f.RemovedIn == 0 && f.AddedIn == 0 && len(f.Similar) == 0
}

// Index es lo que se lee del índice de rutas.
type Index interface {
	LatestTouch(ctx context.Context, arg store.LatestTouchParams) (store.LatestTouchRow, error)
	FileHistory(ctx context.Context, arg store.FileHistoryParams) ([]store.FileHistoryRow, error)
	PathsByNamePrefix(ctx context.Context, arg store.PathsByNamePrefixParams) ([]string, error)
}

// Source es de dónde se saca.
type Source struct {
	Q Index
	// DB es la base, para las carpetas; nil: no se miran.
	DB interface {
		Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	}
	// Diff es el resumen de archivos de un @N, con sus renombres.
	Diff func(ctx context.Context, tx uint64) (jigd.Diff, error)
	// Log, si no es nil, es el `log` de jig del tronco de ctx y manda sobre Q y DB: así se mira un tronco que no es principal.
	Log func(ctx context.Context, q jigd.LogQuery) (jigd.LogPage, error)
}

// Find busca qué fue de ruta en @tx. Es un añadido a un «no está»: lo que no se pueda leer se queda sin decir.
func Find(ctx context.Context, src Source, project uuid.UUID, ruta string, tx uint64) Found {
	var out Found
	if ruta == "" || tx == 0 || tx > math.MaxInt64 {
		return out
	}
	if src.Log != nil {
		return src.inLog(ctx, ruta, tx)
	}
	last, err := src.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: project, Path: ruta, Tx: int64(tx)})
	switch {
	case err == nil && last.Op == "delete":
		out.RemovedIn = uint64(last.Tx)
		out.MovedTo = follow(ctx, src, project, ruta, out.RemovedIn, tx)
	case err == nil: // el índice la da por viva: no hay nada que contar
		return out
	default:
		src.folder(ctx, &out, project, ruta, tx)
		if out.RemovedIn == 0 {
			out.AddedIn = addedAfter(ctx, src, project, ruta, tx)
		}
	}
	if out.MovedTo == "" {
		out.Similar = similar(ctx, src, project, ruta, tx)
	}
	return out
}

// moved es adónde llevó el cambio at lo que había en ruta; vacío si la borró.
func (src Source) moved(ctx context.Context, ruta string, at uint64) string {
	if src.Diff == nil {
		return ""
	}
	files := []autoria.DeletedFile{{Path: ruta, Tx: at}}
	autoria.MarkMoved(ctx, files, src.Diff)
	return files[0].MovedTo
}

// follow sigue los movimientos desde el que quitó ruta hasta donde esté en @tx.
func follow(ctx context.Context, src Source, project uuid.UUID, ruta string, at, tx uint64) string {
	for range maxHops {
		to := src.moved(ctx, ruta, at)
		if to == "" {
			return ""
		}
		t, err := src.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: project, Path: to, Tx: int64(tx)})
		if err != nil {
			return ""
		}
		if t.Op != "delete" {
			return to
		}
		ruta, at = to, uint64(t.Tx)
	}
	return ""
}

// folder mira si la ruta era una carpeta cuyo contenido se quitó.
func (src Source) folder(ctx context.Context, out *Found, project uuid.UUID, ruta string, tx uint64) {
	if src.DB == nil {
		return
	}
	files, _, err := autoria.DeletedFiles(ctx, src.DB, project, ruta, "", int64(tx), 0, 1)
	if err != nil || len(files) == 0 {
		return
	}
	rest, inside := strings.CutPrefix(files[0].Path, ruta+"/")
	if !inside {
		return
	}
	out.Folder, out.RemovedIn = true, files[0].Tx
	// Si lo último que había se movió conservando su sitio dentro, la carpeta entera cambió de nombre.
	if dir, same := strings.CutSuffix(src.moved(ctx, files[0].Path, files[0].Tx), "/"+rest); same {
		out.MovedTo = dir
	}
}

// addedAfter es el primer cambio posterior a @tx que creó la ruta; 0 si no lo hubo.
func addedAfter(ctx context.Context, src Source, project uuid.UUID, ruta string, tx uint64) uint64 {
	hist, err := src.Q.FileHistory(ctx, store.FileHistoryParams{ProjectID: project, Path: ruta, Tx: math.MaxInt64, Limit: maxTouches})
	if err != nil {
		return 0
	}
	var first uint64
	for _, h := range hist { // del más nuevo al más viejo
		if h.Op == "add" && uint64(h.Tx) > tx {
			first = uint64(h.Tx)
		}
	}
	return first
}

// similar son los archivos de @tx con el mismo nombre (sin mirar mayúsculas) y, después, con otra extensión.
func similar(ctx context.Context, src Source, project uuid.UUID, ruta string, tx uint64) []string {
	name := strings.ToLower(path.Base(ruta))
	stem := strings.TrimSuffix(name, path.Ext(name))
	if stem == "" { // «.env»: todo el nombre es extensión
		stem = name
	}
	found, err := src.Q.PathsByNamePrefix(ctx, store.PathsByNamePrefixParams{
		ProjectID: project, Low: stem, High: stem + "\U0010FFFF", Tx: int64(tx), Lim: maxSimilarRead,
	})
	if err != nil {
		return nil
	}
	var same, other []string
	for _, p := range found {
		base := strings.ToLower(path.Base(p))
		switch {
		case p == ruta:
		case base == name:
			same = append(same, p)
		case base == stem || strings.HasPrefix(base, stem+"."):
			other = append(other, p)
		}
	}
	same = append(same, other...)
	return same[:min(len(same), MaxSimilar)]
}

// Explain es lo que se sabe, en una o dos frases; vacío si nada. Las rutas salen entre comillas y con lo que no se ve escapado:
// las escribe quien sube el código y las puede leer un agente.
func (f Found) Explain() string { return f.ExplainIn(textos.ProyectoBaseBEnEspanol) }

// ExplainIn es Explain en el idioma de ctx.
func (f Found) ExplainIn(ctx context.Context) string {
	at := func(n uint64) string { return "@" + strconv.FormatUint(n, 10) }
	var out []string
	switch {
	case f.MovedTo != "" && f.Folder:
		out = append(out, textos.ProyectoBaseBCarpetaMovida.T(ctx, at(f.RemovedIn), strconv.Quote(f.MovedTo)))
	case f.MovedTo != "":
		out = append(out, textos.ProyectoBaseBRutaMovida.T(ctx, at(f.RemovedIn), strconv.Quote(f.MovedTo)))
	case f.RemovedIn > 0 && f.Folder:
		out = append(out, textos.ProyectoBaseBCarpetaQuitada.T(ctx, at(f.RemovedIn), at(f.RemovedIn-1)))
	case f.RemovedIn > 0:
		out = append(out, textos.ProyectoBaseBRutaBorrada.T(ctx, at(f.RemovedIn), at(f.RemovedIn-1)))
	case f.AddedIn > 0:
		out = append(out, textos.ProyectoBaseBRutaCreada.T(ctx, at(f.AddedIn)))
	}
	if len(f.Similar) > 0 {
		names := make([]string, len(f.Similar))
		for i, p := range f.Similar {
			names[i] = strconv.Quote(p)
		}
		out = append(out, textos.ProyectoBaseBRutaParecida.T(ctx, strings.Join(names, ", ")))
	}
	return strings.Join(out, " ")
}
