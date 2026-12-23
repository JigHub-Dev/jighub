package debajo

// «Hay cambios debajo en las mismas líneas»: qué vigilar de una propuesta y en qué se resume lo que entró.

import "slices"

const (
	// MaxSignalFiles es cuántos archivos de una propuesta se vigilan.
	MaxSignalFiles = 200
	// MaxSignalDiff es el diff más grande del que se sacan líneas; de uno mayor se vigila el archivo entero.
	MaxSignalDiff = 512 << 10
	maxFileRanges = 50
	maxSignalList = 10
)

// Mine es un archivo de una versión: su diff está numerado contra la base.
type Mine struct {
	Path, OldPath, Op, Diff string
}

// WatchMine vigila desde since los archivos de una versión, por el nombre que tenían en la base. Con lines, las líneas viejas
// de cada diff; sin ellas (o sin diff), el archivo entero. Un archivo nuevo se vigila entero.
func WatchMine(since uint64, files []Mine, lines bool) *Watch {
	u := NewWatch(since)
	for _, f := range files[:min(len(files), MaxSignalFiles)] {
		path := f.Path
		if f.OldPath != "" {
			path = f.OldPath
		}
		u.Files = append(u.Files, path)
		if f.Path != path { // que alguien cree el destino también cuenta
			u.Files = append(u.Files, f.Path)
		}
		if !lines || f.Op == "add" || f.Diff == "" {
			continue
		}
		edits, whole := Edits(f.Diff)
		if !whole {
			continue
		}
		for _, r := range oldLines(edits) {
			u.AddRange(path, r, "")
		}
	}
	return u
}

// oldLines son los tramos de la base que toca una lista de cambios; lo que solo se añade cuenta como las dos líneas entre las
// que se mete. Con demasiados tramos, uno que los abarca todos.
func oldLines(edits []Edit) []Range {
	var out []Range
	for _, e := range edits {
		r := Range{From: e.At, To: e.At + e.Del - 1}
		if e.Del == 0 {
			r = Range{From: max(1, e.At-1), To: max(1, e.At)}
		}
		if n := len(out); n > 0 && r.From <= out[n-1].To+1 {
			out[n-1].To = max(out[n-1].To, r.To)
			continue
		}
		out = append(out, r)
	}
	if len(out) > maxFileRanges {
		return []Range{{From: out[0].From, To: out[len(out)-1].To}}
	}
	return out
}

// Signal es el resumen de lo que entró debajo de una propuesta.
type Signal struct {
	Since uint64
	// Changes son los cambios que tocaron sus archivos; Lines, los que tocaron o rozaron sus líneas.
	Changes, Lines int
	// Files son los archivos en que alguno tocó o rozó sus líneas.
	Files []string
}

// Summarize cuenta lo que entró.
func Summarize(x Under) Signal {
	out := Signal{Since: x.Since, Changes: x.Total}
	for _, c := range x.Changes {
		near := false
		for _, f := range c.Files {
			if f.Lines != LinesSame && f.Lines != LinesNear {
				continue
			}
			near = true
			if len(out.Files) < maxSignalList && !slices.Contains(out.Files, f.Path) {
				out.Files = append(out.Files, f.Path)
			}
		}
		if near {
			out.Lines++
		}
	}
	return out
}
