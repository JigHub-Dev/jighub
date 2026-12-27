package udiff

// Deshacer o traer un archivo, o un solo tramo, desde el diff: se parte de lo que jig dice que cambió, se deja el tramo que se
// pide, se le da la vuelta si es para deshacer y el parche que sale se aplica como cualquier otro.

import (
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// ErrNoHunk es pedir el tramo de una línea que ese cambio no tocó.
var ErrNoHunk = idioma.NuevoError(textos.RevisionUnionSinTramo)

// ErrNoText es pedir el parche de algo que no llega con su texto entero (binario o demasiado grande).
var ErrNoText = idioma.NuevoError(textos.RevisionUnionSinTextoEntero)

// bodyHunks son las líneas del diff de un archivo desde su primer tramo, sin cabeceras.
func bodyHunks(diff string) []string {
	ls := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	for i, l := range ls {
		if strings.HasPrefix(l, "@@") {
			return ls[i:]
		}
	}
	return nil
}

// hunkRange lee «12,3» (o «12», que es una línea).
func hunkRange(s string) (start, n int) {
	a, b, comma := strings.Cut(s, ",")
	start, _ = strconv.Atoi(a)
	if !comma {
		return start, 1
	}
	n, _ = strconv.Atoi(b)
	return start, n
}

// Hunk deja de diff solo el tramo que contiene line: del lado de después o, con old, del de antes.
func Hunk(diff string, line int, old bool) (string, bool) {
	var out []string
	in := false
	for _, l := range bodyHunks(diff) {
		if strings.HasPrefix(l, "@@") {
			if in {
				break
			}
			f := strings.Fields(l)
			if len(f) < 3 || len(f[1]) < 2 || len(f[2]) < 2 {
				continue
			}
			side := f[2][1:]
			if old {
				side = f[1][1:]
			}
			start, n := hunkRange(side)
			in = line >= start && line < start+max(n, 1)
		}
		if in {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, "\n") + "\n", true
}

// Pick deja de files el archivo rel o, con line > 0, solo el tramo de rel que contiene esa línea (old: numerada como antes del
// cambio). Con un tramo suelto, lo que era un renombre queda como un cambio del archivo con su nombre de después.
func Pick(files []jigd.FileDiff, rel string, line int, old bool) ([]jigd.FileDiff, error) {
	var out []jigd.FileDiff
	for _, f := range files {
		if f.Path != rel {
			continue
		}
		if line > 0 && f.Op != "add" && f.Op != "delete" {
			one, ok := Hunk(f.Diff, line, old)
			if !ok {
				return nil, ErrNoHunk
			}
			f.Diff, f.OldPath, f.Op = one, "", "modify"
		}
		out = append(out, f)
	}
	if len(out) == 0 && line > 0 {
		return nil, ErrNoHunk
	}
	if len(out) == 0 {
		return Under(files, rel), nil // una carpeta
	}
	return out, nil
}

// Select es lo que se pide de un diff: rel lo deja en un archivo o una carpeta; line > 0, en el tramo de ese archivo que
// contiene la línea; reverse, al revés (para deshacerlo). Sin line ni reverse es el diff tal cual, con sus avisos.
func Select(files []jigd.FileDiff, rel string, line int, old, reverse bool) ([]jigd.FileDiff, error) {
	if line > 0 {
		var err error
		if files, err = Pick(files, rel, line, old); err != nil {
			return nil, err
		}
	} else {
		files = Under(files, rel)
	}
	if line == 0 && !reverse {
		return files, nil
	}
	if err := Whole(files); err != nil {
		return nil, err
	}
	if reverse {
		files = Reverse(files)
	}
	return files, nil
}

// Whole dice si cada archivo llega con lo que un parche necesita: ni binario ni recortado.
func Whole(files []jigd.FileDiff) error {
	for _, f := range files {
		if f.Binary || (f.Diff == "" && f.Note != "") {
			return ErrNoText
		}
	}
	return nil
}

// Reverse da la vuelta a lo que cambió: aplicar el resultado lo deshace.
func Reverse(files []jigd.FileDiff) []jigd.FileDiff {
	out := make([]jigd.FileDiff, len(files))
	for i, f := range files {
		switch f.Op {
		case "add":
			f.Op = "delete"
		case "delete":
			f.Op = "add"
		case "rename":
			if f.OldPath != "" {
				f.Path, f.OldPath = f.OldPath, f.Path
			}
		}
		f.Added, f.Removed = f.Removed, f.Added
		f.Diff = reverseHunks(f.Diff)
		out[i] = f
	}
	return out
}

// reverseHunks cambia «-» por «+» y los lados de cada cabecera. En cada racha de cambios, lo que ahora se quita va delante, como
// lo escribe git; el aviso «\ No newline» se queda con su línea.
func reverseHunks(diff string) string {
	body := bodyHunks(diff)
	if len(body) == 0 {
		return ""
	}
	out := make([]string, 0, len(body))
	var minus, plus []string
	last := &minus
	flush := func() {
		out = append(append(out, minus...), plus...)
		minus, plus = minus[:0], plus[:0]
		last = &minus
	}
	for _, l := range body {
		switch {
		case strings.HasPrefix(l, "@@"):
			flush()
			f := strings.SplitN(l, " ", 4)
			if len(f) >= 3 && len(f[1]) > 1 && len(f[2]) > 1 {
				f[1], f[2] = "-"+f[2][1:], "+"+f[1][1:]
			}
			out = append(out, strings.Join(f, " "))
		case strings.HasPrefix(l, "+"):
			minus = append(minus, "-"+l[1:])
			last = &minus
		case strings.HasPrefix(l, "-"):
			plus = append(plus, "+"+l[1:])
			last = &plus
		case strings.HasPrefix(l, `\`):
			if len(minus)+len(plus) > 0 {
				*last = append(*last, l)
			} else {
				out = append(out, l)
			}
		default:
			flush()
			out = append(out, l)
		}
	}
	flush()
	return strings.Join(out, "\n") + "\n"
}
