package usos

// Qué definiciones toca un cambio, comparando cada archivo antes y después: las quitadas, las movidas, las que cambian de firma
// y las que cambian por dentro. No compara líneas del diff, sino el texto de cada definición, así que moverla dentro de su
// archivo (o dentro de su paquete en Go) no la marca. TouchedDefs es para «a quién afecta fuera»: solo lo público y sin lo
// añadido, que nadie usa todavía. AllDefs es para revisar el cambio (internal/resumenrev): todo, también lo privado y lo nuevo.

import (
	"go/token"
	"path"
	"slices"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/symbols"
)

// Edited es un archivo de un cambio; Old o New son nil si no estaba antes o no queda después.
type Edited struct {
	Path     string
	Old, New []byte
}

// Qué le pasó a una definición, de más a menos grave.
const (
	TouchRemoved   = "quitada"
	TouchMoved     = "movida"
	TouchSignature = "firma"
	TouchBody      = "cambiada"
	TouchAdded     = "añadida" // solo en AllDefs // idioma: no
)

// Touched es una definición de antes del cambio que ya no es igual, o (en AllDefs) una nueva.
type Touched struct {
	Name    string
	Kind    string
	Scope   string
	Path    string
	Line    int // en la versión de antes; 0 en una añadida
	Sig     string
	NewSig  string
	MovedTo string // en AllDefs, también si sigue en su paquete Go pero en otro archivo
	What    string
	NewLine int // en la versión de después; 0 si ya no está
	Public  bool
}

// maxExtents acota las definiciones de un cambio cuyo final se calcula; pasado, se dan por cambiadas.
const maxExtents = 200

// Topes de las definiciones que se comparan: comparar es el producto de las de antes por las de después.
const (
	maxPieces  = 3000 // por archivo
	maxSameKey = 32   // con la misma clave en un archivo
)

type piece struct {
	sym    symbols.Symbol
	path   string
	chunk  string // hasta la siguiente definición: si no cambia, la definición tampoco
	extent func(line int) int
	lines  []string
}

func (p *piece) key() string { return p.sym.Scope + "\x00" + p.sym.Name }

// body es el texto de la definición entera.
func (p *piece) body(n *int) string {
	if *n >= maxExtents {
		return p.chunk
	}
	*n++
	end := min(max(p.extent(p.sym.Line), p.sym.Line), len(p.lines))
	return strings.TrimSpace(strings.Join(p.lines[p.sym.Line-1:end], "\n"))
}

// pieces parte un archivo por sus definiciones.
func pieces(file string, src []byte) []*piece {
	if src == nil || symbols.Skip(file, src) != "" {
		return nil
	}
	lines := strings.Split(symbols.Normalize(src), "\n")
	lang := symbols.LangOf(file)
	syms := symbols.Extract(lang, src)
	syms = syms[:min(len(syms), maxPieces)]
	out := make([]*piece, 0, len(syms))
	extent := symbols.Extender(lang, src)
	// Los trozos se recuerdan por sus líneas: miles de nombres en una misma línea comparten uno, no una copia cada uno.
	chunks := map[[2]int]string{}
	for i, sy := range syms {
		if sy.Line < 1 || sy.Line > len(lines) {
			continue
		}
		end := len(lines)
		for _, next := range syms[i+1:] {
			if next.Line > sy.Line {
				end = next.Line - 1
				break
			}
		}
		span := [2]int{sy.Line, end}
		chunk, seen := chunks[span]
		if !seen {
			// Los comentarios y líneas en blanco del final son de la que viene.
			for end > sy.Line {
				t := strings.TrimSpace(lines[end-1])
				if t != "" && !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "/*") && !strings.HasPrefix(t, "*") {
					break
				}
				end--
			}
			chunk = strings.TrimSpace(strings.Join(lines[sy.Line-1:end], "\n"))
			chunks[span] = chunk
		}
		out = append(out, &piece{sym: sy, path: file, chunk: chunk, extent: extent, lines: lines})
	}
	return out
}

// public descarta lo que seguro que nadie puede usar desde fuera; el resto lo decide después el origen.
func public(file, name, scope string) bool {
	switch familyOf(file) {
	case famGo:
		return token.IsExported(name) && !strings.HasSuffix(file, "_test.go")
	case famPython:
		return !strings.HasPrefix(name, "_") || scope != ""
	case famJS, famRust:
		return true
	}
	if x := families[familyOf(file)]; x != nil {
		return x.public(file, name, scope)
	}
	return false
}

// kin es con qué otros archivos puede intercambiar definiciones uno: su familia o, si no tiene, su lenguaje.
func kin(file string) string {
	if f := familyOf(file); f != "" {
		return f
	}
	return symbols.LangOf(file)
}

// TouchedDefs son las definiciones que el cambio quita, mueve o cambia, lo más grave y lo de fuera de clases delante.
func TouchedDefs(files []Edited) (out []Touched) {
	defer ajeno.Red("usos.tocado", func(error) { out = nil })
	return touchedDefsHere(files)
}

func touchedDefsHere(files []Edited) []Touched {
	touched, _ := compareDefs(files, false)
	return touched
}

// AllDefs son todas las definiciones que el cambio toca, públicas o no, de cualquier lenguaje que se entienda, y las que añade.
// Una privada solo se da por movida si llegó igual a otro archivo: los nombres se repiten demasiado.
func AllDefs(files []Edited) (touched, added []Touched) {
	defer ajeno.Red("usos.tocado", func(error) { touched, added = nil, nil })
	return compareDefs(files, true)
}

func compareDefs(files []Edited, all bool) (out, added []Touched) {
	after := map[string][]*piece{} // por archivo
	before := map[string][]*piece{}
	for _, f := range files {
		if familyOf(f.Path) == "" && (!all || symbols.LangOf(f.Path) == "") {
			continue
		}
		before[f.Path], after[f.Path] = pieces(f.Path, f.Old), pieces(f.Path, f.New)
	}
	had := map[string]bool{} // «archivo\x00clave» que ya estaba antes: no puede ser el destino de un traslado
	for file, list := range before {
		for _, p := range list {
			had[file+"\x00"+p.key()] = true
		}
	}
	arrived := map[string][]*piece{} // lo nuevo de cada archivo, por clave
	for _, f := range files {
		for _, p := range after[f.Path] {
			if !had[f.Path+"\x00"+p.key()] {
				arrived[p.key()] = append(arrived[p.key()], p)
			}
		}
	}
	consumed := map[*piece]bool{} // las que llegan de otro archivo: no son nuevas
	extents := 0
	for _, f := range files {
		byKey := map[string][]*piece{} // las de después, por clave
		for _, p := range after[f.Path] {
			if k := p.key(); len(byKey[k]) < maxSameKey {
				byKey[k] = append(byKey[k], p)
			}
		}
		for _, old := range before[f.Path] {
			pub := public(f.Path, old.sym.Name, old.sym.Scope)
			if !all && !pub {
				continue
			}
			same := byKey[old.key()]
			t := Touched{Name: old.sym.Name, Kind: old.sym.Kind, Scope: old.sym.Scope, Path: f.Path, Line: old.sym.Line, Sig: old.sym.Sig, Public: pub}
			if len(same) == 0 {
				from := arrived[old.key()]
				for _, p := range from[:min(len(from), maxSameKey)] {
					if kin(p.path) != kin(f.Path) {
						continue
					}
					if familyOf(f.Path) == famGo && path.Dir(p.path) == path.Dir(f.Path) {
						same = append(same, p) // sigue en su paquete: se compara como si no se hubiera movido
						consumed[p] = true
					} else if t.MovedTo == "" && (pub || p.chunk == old.chunk) {
						t.MovedTo, t.NewLine = p.path, p.sym.Line
						consumed[p] = true
					}
				}
			}
			switch {
			case len(same) > 0:
				if slices.ContainsFunc(same, func(p *piece) bool { return p.chunk == old.chunk }) {
					continue
				}
				body := old.body(&extents)
				if slices.ContainsFunc(same, func(p *piece) bool { return p.body(&extents) == body }) {
					continue
				}
				t.What, t.MovedTo = TouchBody, ""
				now := same[0]
				if i := slices.IndexFunc(same, func(p *piece) bool { return p.sym.Sig == old.sym.Sig }); i >= 0 {
					now = same[i]
				} else {
					t.What, t.NewSig = TouchSignature, now.sym.Sig
				}
				t.NewLine = now.sym.Line
				if all && now.path != f.Path {
					t.MovedTo = now.path
				}
			case t.MovedTo != "":
				t.What = TouchMoved
			default:
				t.What = TouchRemoved
			}
			out = append(out, t)
		}
	}
	if all {
		for _, f := range files {
			extra := map[string]int{} // cuántas más hay de cada clave: una sobrecarga nueva también cuenta
			sigs := map[string]bool{}
			for _, p := range after[f.Path] {
				extra[p.key()]++
			}
			for _, p := range before[f.Path] {
				extra[p.key()]--
				sigs[p.key()+"\x00"+p.sym.Sig] = true
			}
			for _, p := range after[f.Path] {
				k := p.key()
				if consumed[p] {
					continue
				}
				if had[f.Path+"\x00"+k] {
					if extra[k] <= 0 || sigs[k+"\x00"+p.sym.Sig] {
						continue
					}
					extra[k]--
				}
				added = append(added, Touched{Name: p.sym.Name, Kind: p.sym.Kind, Scope: p.sym.Scope, Path: f.Path, Sig: p.sym.Sig,
					NewLine: p.sym.Line, What: TouchAdded, Public: public(f.Path, p.sym.Name, p.sym.Scope)})
			}
		}
	}
	rank := map[string]int{TouchRemoved: 0, TouchMoved: 1, TouchSignature: 2, TouchBody: 3}
	slices.SortStableFunc(out, func(a, b Touched) int {
		if r := rank[a.What] - rank[b.What]; r != 0 {
			return r
		}
		switch {
		case a.Scope == "" && b.Scope != "":
			return -1
		case a.Scope != "" && b.Scope == "":
			return 1
		}
		return 0
	})
	return out, added
}
