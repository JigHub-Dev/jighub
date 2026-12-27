package deps

// Las dependencias como estaban en un @N (docs/diseno/DEPENDENCIAS.md): los archivos se leen de jig y se analizan al pedirlo,
// sin guardar nada. Sirve para el SBOM de un @N pasado o de una versión publicada. Como el resto del paquete, no decide
// permisos.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/deps/lockfile"
	"jighub/internal/deps/sbom"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes de una lectura a un @N.
const (
	// MaxSnapshotBytes es lo que se lee entre todos los archivos.
	MaxSnapshotBytes = 32 << 20
	maxSnapshotFound = 5000 // archivos candidatos que se miran
	maxSnapshotDirs  = 500  // carpetas que se recorren en un tronco aparte, que no tiene índice de rutas
)

// Lister lee y lista un @N (jigd.Client).
type Lister interface {
	Reader
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
}

// Snapshot son las dependencias de un @N.
type Snapshot struct {
	Tx       uint64
	Trunk    string     // vacío: principal
	Files    []LockFile // los archivos mirados; con Error si no se entendió
	Packages []lockfile.Package
	Omitted  int  // archivos o paquetes fuera de los topes
	Partial  bool // no se recorrió todo el árbol
}

// Note dice qué le falta a la lista; vacía, no falta nada que se sepa.
func (s Snapshot) Note() string {
	var parts []string
	var broken []string
	truncated := false
	for _, f := range s.Files {
		if f.Error != "" {
			broken = append(broken, f.Path)
		}
		truncated = truncated || f.Truncated
	}
	if len(broken) > 0 {
		parts = append(parts, "no se leyeron "+strings.Join(broken[:min(len(broken), 10)], ", ")) // idioma: no
		if len(broken) > 10 {
			parts = append(parts, fmt.Sprintf("y %d archivos más", len(broken)-10)) // idioma: no
		}
	}
	if truncated {
		parts = append(parts, "algún archivo se leyó solo en parte") // idioma: no
	}
	if s.Omitted > 0 {
		parts = append(parts, fmt.Sprintf("%d archivos o paquetes quedan fuera de los topes", s.Omitted)) // idioma: no
	}
	if s.Partial {
		parts = append(parts, "no se recorrieron todas las carpetas") // idioma: no
	}
	if len(parts) == 0 {
		return ""
	}
	return "Lista incompleta: " + strings.Join(parts, "; ") + "." // idioma: no
}

// WriteSBOM escribe el SBOM de la lectura. name identifica al proyecto («organización/proyecto»).
func (s Snapshot) WriteSBOM(w io.Writer, name, format string, created time.Time) error {
	if format != SPDX && format != CycloneDX {
		return ErrFormat
	}
	doc := sbom.Doc{Project: name, Tx: s.Tx, Created: created, Packages: s.Packages, Note: s.Note()}
	if format == SPDX {
		return sbom.SPDX(w, doc)
	}
	return sbom.CycloneDX(w, doc)
}

type candidateFile struct {
	found
	size int64
}

// Snapshot lee las dependencias que había en el @tx de un tronco (vacío o «principal»: el principal). ErrNoChange: ese @N no
// está en el índice.
func (s *Service) Snapshot(ctx context.Context, read Lister, p store.Project, trunk string, tx uint64) (Snapshot, error) {
	if trunk == jigd.Principal {
		trunk = ""
	}
	out := Snapshot{Tx: tx, Trunk: trunk}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || tx == 0 {
		return out, ErrNoChange
	}
	var list []candidateFile
	var err error
	if trunk == "" {
		list, out.Partial, err = s.indexedFiles(ctx, p, tx)
	} else {
		ctx = jigd.WithTrunk(ctx, trunk)
		list, out.Partial, err = treeFiles(ctx, read, p, tx)
	}
	if err != nil {
		return out, err
	}
	paths := make([]string, len(list))
	size := map[string]int64{}
	all := make([]found, len(list))
	for i, f := range list {
		paths[i], all[i], size[f.path] = f.path, f.found, f.size
	}
	all, omitted := orderLockfiles(all, paths)
	out.Omitted = len(omitted)
	held, budget, edges := int64(0), MaxPackages, MaxEdges
	for _, f := range all {
		file := LockFile{Path: f.path, Tx: uint64(f.tx)}
		if size[f.path] > lockfile.MaxBytes {
			file.Error = textos.CodigoAnalisisArchivoGrande.En(idioma.ES)
			out.Files = append(out.Files, file)
			continue
		}
		if held+size[f.path] > MaxSnapshotBytes {
			out.Omitted++
			continue
		}
		data, _, err := read.ReadFile(ctx, p.JigdProject, uint64(f.tx), f.path, lockfile.MaxBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			file.Error = textos.CodigoAnalisisArchivoGrande.En(idioma.ES)
			out.Files = append(out.Files, file)
			continue
		case jigd.IsNotFound(err):
			continue
		case jigd.IsUnsupportedFile(err):
			file.Error = textos.CodigoAnalisisArchivoEnlace.En(idioma.ES)
			out.Files = append(out.Files, file)
			continue
		case err != nil:
			return out, fmt.Errorf("dependencias de %s: %s en @%d: %w", p.Slug, f.path, f.tx, err) // idioma: no
		}
		held += int64(len(data))
		parsed, err := lockfile.Parse(ctx, f.path, data)
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			file.Error = clip(textos.CodigoAnalisisNoSeLeyo.En(idioma.ES)+err.Error(), 200)
			out.Files = append(out.Files, file)
			continue
		}
		got, used, truncated := rows(parsed, f.tx, nil, budget, edges)
		budget, edges = budget-len(got), edges-used
		file.Ecosystem, file.Packages, file.Truncated = parsed.Ecosystem, len(got), truncated || parsed.Truncated
		file.KnowsDirect, file.KnowsDev = says(f.path, data)
		out.Files = append(out.Files, file)
		for _, r := range got {
			out.Packages = append(out.Packages, lockfile.Package{Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version,
				Direct: r.Direct, Dev: r.Dev, Requires: r.Requires, License: r.License})
		}
	}
	return out, nil
}

// indexedFiles son los archivos de dependencias que había en el @tx del principal, según el índice de rutas.
func (s *Service) indexedFiles(ctx context.Context, p store.Project, tx uint64) ([]candidateFile, bool, error) {
	st, err := s.Q.GetIndexState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && tx > uint64(st.TouchTip) {
		return nil, false, ErrNoChange
	}
	if err != nil {
		return nil, false, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT path, tx, size FROM (
			SELECT DISTINCT ON (path) path, tx, op, size FROM path_touch
			WHERE project_id = $1 AND tx <= $2 AND path ~ $3
			ORDER BY path, tx DESC) t
		WHERE op <> 'delete' ORDER BY path LIMIT $4`, p.ID, int64(tx), lockfile.Pattern, maxSnapshotFound+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []candidateFile
	seen := 0
	for rows.Next() {
		var f candidateFile
		if err := rows.Scan(&f.path, &f.tx, &f.size); err != nil {
			return nil, false, err
		}
		seen++
		if len(f.path) <= maxPath && lockfile.Recognizes(f.path) {
			out = append(out, f)
		}
	}
	return out, seen > maxSnapshotFound, rows.Err()
}

// treeFiles recorre el árbol del @tx: un tronco aparte no tiene índice de rutas.
func treeFiles(ctx context.Context, read Lister, p store.Project, tx uint64) ([]candidateFile, bool, error) {
	var out []candidateFile
	dirs := []string{""}
	for i := 0; i < len(dirs); i++ {
		if i >= maxSnapshotDirs || len(out) >= maxSnapshotFound {
			return out, true, nil
		}
		tree, err := read.Tree(ctx, p.JigdProject, tx, dirs[i])
		if err != nil {
			if i == 0 && jigd.IsNotFound(err) {
				return nil, false, ErrNoChange
			}
			return nil, false, err
		}
		for _, e := range tree.Entries {
			switch {
			case len(e.Path) > maxPath:
			case e.Kind == "dir":
				if !lockfile.Ignored(e.Path+"/x") && len(dirs) <= maxSnapshotDirs {
					dirs = append(dirs, e.Path)
				}
			case e.Kind == "file" && lockfile.Recognizes(e.Path):
				out = append(out, candidateFile{found: found{path: e.Path, tx: int64(tx)}, size: e.Size})
			}
		}
	}
	return out, false, nil
}

// orderLockfiles quita los manifiestos que sobran, ordena como el cálculo del tronco y corta en el tope.
func orderLockfiles(out []found, paths []string) (read, omitted []found) {
	keep := map[string]bool{}
	for _, p := range lockfile.Shadow(paths) {
		keep[p] = true
	}
	out = slices.DeleteFunc(out, func(f found) bool { return !keep[f.path] })
	sortLockfiles(out)
	n := min(len(out), MaxLockfiles)
	return out[:n], out[n:]
}
