package histlineas

// Los diffs que FollowMoves lee se guardan en la base: el de un @N no cambia nunca, así que una versión nueva del archivo solo pide
// los que falten, y un reinicio ninguno. De cada uno se guarda lo que el cálculo usa, comprimido.

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// maxSaved es lo que puede ocupar una entrada ya comprimida; la mayor se vuelve a pedir a jig.
const maxSaved = 256 << 10

// MaxSavedProject es lo que puede ocupar, comprimido, lo guardado de un proyecto. Al pasarlo se borra lo que hace más que no se
// usa hasta dejar libre un octavo, para no repasarlo en cada escritura. Variable para las pruebas.
var MaxSavedProject int64 = 64 << 20

// DiffStore es donde se guardan (store.Querier).
type DiffStore interface {
	GetMoveDiff(ctx context.Context, arg store.GetMoveDiffParams) (store.GetMoveDiffRow, error)
	TouchMoveDiff(ctx context.Context, arg store.TouchMoveDiffParams) error
	PutMoveDiff(ctx context.Context, arg store.PutMoveDiffParams) (int64, error)
	TrimMoveDiffs(ctx context.Context, arg store.TrimMoveDiffsParams) (int64, error)
}

type saved struct {
	MoveSource // Blame va directo a jig
	db         DiffStore
	project    uuid.UUID
	scope      string
}

// Saved es jd, pidiendo cada cambio de una vez (juntos.go), con los diffs de p guardados en db: sirve para un solo cálculo. Los
// permisos los comprueba quien llama, en cada petición; lo guardado va aparte por proyecto de jig y por lo que quien mira puede
// leer (claves tapadas). Solo se guarda en principal: el nombre de otro tronco se puede volver a usar, y entonces su @N es otro
// cambio.
func Saved(ctx context.Context, db DiffStore, jd *jigd.Client, p store.Project) MoveSource {
	src := &joined{wholeSource: jd}
	if jigd.TrunkOf(ctx) != "" {
		return src
	}
	return saved{MoveSource: src, db: db, project: p.ID, scope: scopeOf(ctx, jd, p)}
}

// SavedWalk es jd para Walk con la lista de archivos de cada cambio guardada como en Saved: en un cambio grande calcularla cuesta
// cientos de milisegundos y no cambia. Los diffs de archivo van directos a jig, que Walk enseña también las líneas puestas.
func SavedWalk(ctx context.Context, db DiffStore, jd *jigd.Client, p store.Project) Source {
	if s, ok := Saved(ctx, db, jd, p).(saved); ok {
		return savedWalk{Source: jd, saved: s}
	}
	return jd
}

type savedWalk struct {
	Source
	saved saved
}

// walkStat es la clave de la lista de Walk, que va entera: la de usedOfStat (”) está recortada. Ningún archivo se llama así.
const walkStat = "/"

func (w savedWalk) DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error) {
	return w.saved.load(ctx, tx, walkStat, func() ([]jigd.FileDiff, error) {
		d, err := w.Source.DiffStat(ctx, project, tx)
		return withRemovals(d), err
	})
}

// withRemovals son los archivos que perdieron líneas, en su orden: de los demás no pudo moverse nada.
func withRemovals(d jigd.Diff) (out []jigd.FileDiff) {
	for _, f := range d.Files {
		if f.Removed > 0 {
			out = append(out, jigd.FileDiff{Path: f.Path, Op: f.Op, Removed: f.Removed, Binary: f.Binary})
		}
	}
	return out
}

func (s saved) DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error) {
	n, ok := tx.(uint64)
	if !ok { // un rango: FollowMoves no los pide
		return s.MoveSource.DiffPath(ctx, project, tx, path)
	}
	return s.load(ctx, n, path, func() ([]jigd.FileDiff, error) {
		d, err := s.MoveSource.DiffPath(ctx, project, n, path)
		return usedOfFile(d, path), err
	})
}

func (s saved) DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error) {
	return s.load(ctx, tx, "", func() ([]jigd.FileDiff, error) { // "" no es la ruta de ningún archivo
		d, err := s.MoveSource.DiffStat(ctx, project, tx)
		return usedOfStat(d), err
	})
}

// load da lo guardado de (tx, path) o lo pide y lo guarda. Lo que no se pueda leer o escribir en la base solo se vuelve a pedir.
func (s saved) load(ctx context.Context, tx uint64, path string, ask func() ([]jigd.FileDiff, error)) (jigd.Diff, error) {
	row, err := s.db.GetMoveDiff(ctx, store.GetMoveDiffParams{ProjectID: s.project, Scope: s.scope, Tx: int64(tx), Path: path})
	if err == nil {
		var files []jigd.FileDiff
		if json.NewDecoder(flate.NewReader(bytes.NewReader(row.Data))).Decode(&files) == nil {
			if row.Stale { // el uso se apunta como mucho una vez al día por entrada
				_ = s.db.TouchMoveDiff(ctx, store.TouchMoveDiffParams{ProjectID: s.project, Scope: s.scope, Tx: int64(tx), Path: path})
			}
			return jigd.Diff{Files: files}, nil
		}
	}
	files, err := ask()
	if err != nil {
		return jigd.Diff{}, err
	}
	if data, ok := pack(files); ok {
		held, err := s.db.PutMoveDiff(ctx, store.PutMoveDiffParams{ProjectID: s.project, Scope: s.scope, Tx: int64(tx), Path: path, Data: data})
		if err == nil && held > MaxSavedProject {
			_, _ = s.db.TrimMoveDiffs(ctx, store.TrimMoveDiffsParams{ProjectID: s.project, Keep: MaxSavedProject - MaxSavedProject/8})
		}
	}
	return jigd.Diff{Files: files}, nil
}

// packers reutiliza los compresores: uno nuevo aparta más de 1 MiB, y la primera lectura de una versión guarda decenas de diffs.
var packers = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(nil, flate.BestSpeed) // solo falla con un nivel que no existe
	return w
}}

func pack(files []jigd.FileDiff) ([]byte, bool) {
	var out bytes.Buffer
	w := packers.Get().(*flate.Writer)
	defer packers.Put(w)
	w.Reset(&out)
	if json.NewEncoder(w).Encode(files) != nil || w.Close() != nil {
		return nil, false
	}
	return out.Bytes(), out.Len() <= maxSaved
}

// usedOfFile deja del diff de un archivo lo que se lee de él: cómo se llamaba y lo que había antes del cambio.
func usedOfFile(d jigd.Diff, path string) []jigd.FileDiff {
	f, found := fileOf(d, path)
	if !found {
		return nil
	}
	out := jigd.FileDiff{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Binary: f.Binary}
	if !f.Binary && len(f.Diff) <= maxDiff {
		out.Diff = oldSide(f.Diff)
	}
	return []jigd.FileDiff{out}
}

// oldSide quita de un diff unificado las cabeceras y las líneas puestas: la numeración del lado anterior no cambia.
func oldSide(diff string) string {
	var out strings.Builder
	inHunk := false
	for _, t := range strings.SplitAfter(diff, "\n") {
		if strings.HasPrefix(t, "@@ ") {
			inHunk = true
		}
		if inHunk && !strings.HasPrefix(t, "+") && !strings.HasPrefix(t, "\\") {
			out.WriteString(t)
		}
	}
	return out.String()
}

// usedOfStat son los archivos de un cambio de los que pudo salir algo, los borrados delante como en changed: se miran
// maxMoveSources como mucho, además del propio, y los binarios no (basta uno para saber que algo se quitó).
func usedOfStat(d jigd.Diff) []jigd.FileDiff {
	var gone, rest []jigd.FileDiff
	for _, f := range d.Files {
		if f.Removed == 0 {
			continue
		}
		slim := jigd.FileDiff{Path: f.Path, Op: f.Op, Removed: f.Removed, Binary: f.Binary}
		if f.Op == "delete" {
			gone = append(gone, slim)
		} else {
			rest = append(rest, slim)
		}
	}
	var out []jigd.FileDiff
	texts, binary := 0, false
	for _, f := range append(gone, rest...) {
		switch {
		case f.Binary && !binary:
			binary = true
		case !f.Binary && texts <= maxMoveSources:
			texts++
		default:
			continue
		}
		out = append(out, f)
	}
	return out
}
