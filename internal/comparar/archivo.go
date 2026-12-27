package comparar

// El diff de un archivo entre los dos lados: se leen solo sus dos versiones, con tope de bytes, y lo que parece una clave sale
// tapado. El diff se hace sobre los textos ya tapados: así no hay forma de recuperar la clave por las líneas.

import (
	"context"
	"strings"
	"unicode/utf8"

	"jighub/internal/celdas"
	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

const (
	// MaxSide es lo que puede pesar cada versión para compararla línea a línea.
	MaxSide = 1 << 20
	// MaxDiffFiles y MaxDiffBytes topan los diffs que van juntos en una respuesta; el resto se pide de uno en uno.
	MaxDiffFiles = 60
	MaxDiffBytes = 8 << 20
)

// Las notas de un archivo sin diff. Las dos primeras las reconoce la isla del diff.
const (
	NoteBinary   = "archivo binario"                                                               // idioma: no (la API la da en español; NoteIn)
	NoteTooBig   = "archivo demasiado grande para mostrar su diff"                                 // idioma: no (la API la da en español; NoteIn)
	NoteMode     = "Solo cambió el permiso de ejecución."                                          // idioma: no (la API la da en español; NoteIn)
	NoteLink     = "Enlace simbólico: cambia a dónde apunta."                                      // idioma: no (la API la da en español; NoteIn)
	NoteEOL      = "Solo cambian los finales de línea."                                            // idioma: no (la API la da en español; NoteIn)
	NoteKeyOnly  = "Solo cambia algo que parece una clave, que aquí va tapada."                    // idioma: no (la API la da en español; NoteIn)
	NoteTooMany  = "Lleva demasiadas cosas que parecen claves: no se enseña nada de este archivo." // idioma: no (la API la da en español; NoteIn)
	NoteNotAsked = "Sin el diff en esta respuesta: pídelo con su ruta."                            // idioma: no (la API la da en español; NoteIn)
	NoteBusy     = "Hay demasiadas comparaciones a la vez: vuelve a pedirlo en unos segundos."     // idioma: no (la API la da en español; NoteIn)
	NoteUncomp   = "Cambia demasiado para compararlo línea a línea."                               // idioma: no (la API la da en español; NoteIn)
)

// notes son las notas en los dos idiomas.
var notes = map[string]idioma.Texto{
	NoteBinary:   textos.RevisionAgentesNotaBinario,
	NoteTooBig:   textos.RevisionAgentesNotaGrande,
	NoteMode:     textos.RevisionAgentesNotaPermiso,
	NoteLink:     textos.RevisionAgentesNotaEnlace,
	NoteEOL:      textos.RevisionAgentesNotaFinales,
	NoteKeyOnly:  textos.RevisionAgentesNotaSoloClave,
	NoteTooMany:  textos.RevisionAgentesNotaDemasiadasClaves,
	NoteNotAsked: textos.RevisionAgentesNotaSinPedir,
	NoteBusy:     textos.RevisionAgentesNotaOcupado,
	NoteUncomp:   textos.RevisionAgentesNotaCambiaDemasiado,
}

// NoteIn es la nota en el idioma de ctx. Las constantes van en español, que es lo que leen la API y jh.
func NoteIn(ctx context.Context, note string) string {
	if t, ok := notes[note]; ok {
		return t.T(ctx)
	}
	return note
}

// ErrNoFile: la ruta no está en ninguno de los dos lados.
var ErrNoFile = negativa(textos.RevisionAgentesArchivoNoEsta.T)

// FileDiff es el diff de un archivo, mirando desde Head.
type FileDiff struct {
	OldPath        string // en OpRename
	Path           string
	Op             string // "" si es igual en los dos
	Diff           string
	Added, Removed int
	Binary         bool
	Note           string
}

type version struct {
	exists, exec, link, big bool
	hash                    string
	size                    int64
	data                    []byte
}

// read lee una versión; lo que no es un archivo cuenta como que no está.
func read(ctx context.Context, jc Jig, s Side, path string, limit int64) (version, error) {
	var v version
	ctx = s.on(ctx)
	info, err := jc.Cat(ctx, s.Project.JigdProject, s.Tx, path)
	if jigd.IsNotFound(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if info.Kind == "dir" {
		return v, nil
	}
	v = version{exists: true, exec: info.Executable, link: info.Kind == "symlink" || info.Target != "", hash: info.Hash, size: info.Size}
	switch {
	case v.link:
		v.data = []byte(info.Target)
	case info.Size > limit:
		v.big = true
	default:
		b, _, err := jc.ReadFile(ctx, s.Project.JigdProject, s.Tx, path, limit)
		if err != nil {
			return version{}, err
		}
		v.data = b
	}
	return v, nil
}

// both lee las dos versiones; old es la ruta en Base, que solo difiere de path en un movido.
func both(ctx context.Context, jc Jig, p Pair, old, path string, limit int64) (a, b version, err error) {
	if a, err = read(ctx, jc, p.Base, old, limit); err != nil {
		return a, b, err
	}
	if b, err = read(ctx, jc, p.Head, path, limit); err != nil {
		return a, b, err
	}
	if !a.exists && !b.exists {
		return a, b, ErrNoFile
	}
	return a, b, nil
}

// masked es el texto con los saltos como «\n» y las claves tapadas; ok false: no se enseña nada.
func masked(data []byte) (raw, out string, ok bool) {
	raw = strings.ReplaceAll(string(data), "\r\n", "\n")
	out, ok = claves.RedactFile(raw)
	return raw, out, ok
}

// DiffFile compara una ruta. read son los bytes que leyó, para el tope de quien pide varias.
func DiffFile(ctx context.Context, jc Jig, p Pair, path string) (FileDiff, int, error) {
	return DiffMoved(ctx, jc, p, path, path)
}

// DiffMoved compara lo que en Base está en old con lo que en Head está en path.
func DiffMoved(ctx context.Context, jc Jig, p Pair, old, path string) (out FileDiff, readBytes int, err error) {
	a, b, err := both(ctx, jc, p, old, path, MaxSide)
	if err != nil {
		return out, 0, err
	}
	out.Path, readBytes = path, len(a.data)+len(b.data)
	switch {
	case !a.exists:
		out.Op = OpAdd
	case !b.exists:
		out.Op = OpDelete
	case old != path:
		out.Op, out.OldPath = OpRename, old
	case a.hash == b.hash && a.exec == b.exec && a.link == b.link:
		return out, readBytes, nil
	default:
		out.Op = OpModify
	}
	changed := a.exists && b.exists
	switch {
	case changed && a.hash == b.hash && a.link == b.link && a.exec != b.exec:
		out.Note = NoteMode
		return out, readBytes, nil
	case a.big || b.big:
		out.Note = NoteTooBig
		return out, readBytes, nil
	case claves.Binary(a.data) || claves.Binary(b.data) || !utf8.Valid(a.data) || !utf8.Valid(b.data):
		out.Binary, out.Note = true, NoteBinary
		return out, readBytes, nil
	}
	rawA, textA, okA := masked(a.data)
	rawB, textB, okB := masked(b.data)
	if !okA || !okB {
		out.Note = NoteTooMany
		return out, readBytes, nil
	}
	if textA == textB && changed {
		if rawA == rawB {
			out.Note = NoteEOL
		} else {
			out.Note = NoteKeyOnly
		}
		return out, readBytes, nil
	}
	d := udiff.Make(ctx, textA, textB)
	out.Diff, out.Added, out.Removed = d.Text, d.Added, d.Removed
	switch {
	case d.Busy:
		out.Note = NoteBusy
	case d.Skipped:
		out.Note = NoteUncomp
	case a.link || b.link:
		out.Note = NoteLink
	}
	return out, readBytes, nil
}

// Diffs arma el diff de los primeros archivos de la lista, hasta los topes. Lo que queda va con NoteNotAsked.
func Diffs(ctx context.Context, jc Jig, p Pair, files []Change) ([]FileDiff, error) {
	out := make([]FileDiff, len(files))
	used := 0
	for i, c := range files {
		out[i] = FileDiff{Path: c.Path, Op: c.Op, Note: NoteNotAsked}
		if c.Op == OpRename && !c.Edited { // el contenido es el mismo: no hay nada que leer
			out[i] = FileDiff{Path: c.Path, OldPath: c.OldPath, Op: c.Op}
			continue
		}
		if i >= MaxDiffFiles || used >= MaxDiffBytes || c.BaseSize > MaxDiffBytes || ctx.Err() != nil {
			continue
		}
		old := c.Path
		if c.Edited {
			out[i].OldPath, old = c.OldPath, c.OldPath
		}
		d, n, err := DiffMoved(ctx, jc, p, old, c.Path)
		if err != nil {
			return nil, err
		}
		used += n
		if d.Op != "" {
			out[i] = d
		}
	}
	return out, ctx.Err()
}

// Cells compara por filas, celdas o bloques un .csv, .tsv, .ipynb o .md. Con una clave en cualquiera de los lados dice por qué no.
func Cells(ctx context.Context, jc Jig, p Pair, path string) (celdas.Result, error) {
	return CellsMoved(ctx, jc, p, path, path)
}

// CellsMoved es Cells cuando en Base el archivo está en old.
func CellsMoved(ctx context.Context, jc Jig, p Pair, old, path string) (celdas.Result, error) {
	res := celdas.Result{Kind: celdas.KindOf(path)}
	a, b, err := both(ctx, jc, p, old, path, celdas.Limit(path))
	if err != nil {
		return res, err
	}
	switch {
	case a.link || b.link:
		res.Why = textos.RevisionCompararCompararNoCorriente.En(idioma.ES)
		return res, nil
	case a.big || b.big:
		res.Why = textos.RevisionAgentesCeldasGrande.En(idioma.ES)
		return res, nil
	case a.exists && b.exists && a.hash == b.hash:
		res.Why = textos.RevisionCompararCompararMismoContenido.En(idioma.ES)
		return res, nil
	}
	for _, v := range []version{a, b} {
		if raw, text, ok := masked(v.data); !ok || raw != text {
			res.Why = textos.RevisionAgentesCeldasClave.En(idioma.ES)
			return res, nil
		}
	}
	// nil es «no existe»: uno vacío que sí existe tiene que llegar como vacío.
	side := func(v version) []byte {
		if v.exists && v.data == nil {
			return []byte{}
		}
		return v.data
	}
	return celdas.Compare(ctx, old, path, side(a), side(b)), nil
}
