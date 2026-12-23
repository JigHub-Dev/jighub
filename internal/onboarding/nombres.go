package onboarding

// jig guarda cada ruta en Unicode NFC (jig-types, RelPath::new) y lee las de git como UTF-8, con U+FFFD donde no lo es (jig-git,
// read_path). Dos entradas de una misma carpeta de git que quedan iguales así son una sola para jig: la segunda pisa a la primera
// sin decir nada. Se mira en el clon antes de que jig lo vea (Analyze) y, si pasa, no se trae y se dice cuáles son. Mayúsculas y
// minúsculas no se miran aquí: esas jig las rechaza diciéndolo.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/gitsandbox"
)

// CodeNames es el fallo de un repositorio con dos nombres que jig juntaría.
const CodeNames = "nombres"

const (
	clashShown = 3    // cuántos pares se nombran
	treeBatch  = 5000 // árboles que se piden a cada `cat-file`
)

var errEnoughNames = errors.New("ya hay bastante")

// jigName es el nombre tal como lo guarda jig.
func jigName(raw []byte) string { return norm.NFC.String(lossyUTF8(raw)) }

// lossyUTF8 cambia lo que no es UTF-8 como String::from_utf8_lossy de Rust: un U+FFFD por cada trozo no válido. Ni
// strings.ToValidUTF8 ni recorrer el texto con range cuentan igual.
func lossyUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var s strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			n = invalidLen(b)
			s.WriteRune(utf8.RuneError)
		} else {
			s.Write(b[:n])
		}
		b = b[n:]
	}
	return s.String()
}

// invalidLen son los bytes del principio de b que cuentan como un solo trozo no válido: el primero y las continuaciones que
// todavía podían formar un carácter.
func invalidLen(b []byte) int {
	lo, hi, need := byte(0x80), byte(0xBF), 0
	switch c := b[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		need, lo = 2, 0xA0
	case c == 0xED:
		need, hi = 2, 0x9F
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		need, lo = 3, 0x90
	case c == 0xF4:
		need, hi = 3, 0x8F
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	}
	n := 1
	for n <= need && n < len(b) && b[n] >= lo && b[n] <= hi {
		n++
		lo, hi = 0x80, 0xBF
	}
	return n
}

type treeRef struct{ sha, dir string }

// clash son dos entradas de una carpeta que para jig son la misma.
type clash struct {
	treeRef
	a, b []byte
}

// treeClashes añade a found los pares del árbol t, hasta clashShown. data es el objeto tal cual y idLen lo que mide un id en él.
func treeClashes(data []byte, idLen int, t treeRef, found []clash) ([]clash, error) {
	var names [][]byte
	ascii := true
	for len(data) > 0 {
		sp, nul := bytes.IndexByte(data, ' '), bytes.IndexByte(data, 0)
		if sp < 0 || nul < sp || len(data) < nul+1+idLen {
			return found, errors.New("árbol de git mal formado")
		}
		name := data[sp+1 : nul]
		ascii = ascii && !slices.ContainsFunc(name, func(c byte) bool { return c >= utf8.RuneSelf })
		names = append(names, name)
		data = data[nul+1+idLen:]
	}
	if ascii { // NFC no cambia el ASCII. Basta un nombre que no lo sea para mirarlos todos: U+212A se vuelve «K»
		return found, nil
	}
	first := make(map[string][]byte, len(names))
	for _, name := range names {
		if len(found) >= clashShown {
			break
		}
		key := jigName(name)
		if had, ok := first[key]; ok {
			found = append(found, clash{t, bytes.Clone(had), bytes.Clone(name)})
		} else {
			first[key] = name
		}
	}
	return found, nil
}

// readTrees lee esos árboles de un solo `cat-file` y añade a found lo que encuentre.
func readTrees(ctx context.Context, repo string, trees []treeRef, found []clash) ([]clash, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var in strings.Builder
	for _, t := range trees {
		in.WriteString(t.sha + "\n")
	}
	cmd := gitsandbox.Command(ctx, repo, "cat-file", "--batch")
	cmd.Env = readEnv()
	cmd.Stdin = strings.NewReader(in.String())
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return found, err
	}
	if err := cmd.Start(); err != nil {
		return found, err
	}
	err = func() error {
		r := bufio.NewReader(out)
		var data []byte
		for _, t := range trees {
			head, err := r.ReadString('\n')
			if err != nil {
				return fmt.Errorf("git cat-file: %w", err)
			}
			f := strings.Fields(head)
			if len(f) != 3 || f[1] != "tree" {
				return fmt.Errorf("git cat-file: se esperaba un árbol: %q", strings.TrimSpace(head))
			}
			n, err := strconv.Atoi(f[2])
			if err != nil {
				return fmt.Errorf("git cat-file: %w", err)
			}
			if n > maxPathBytes {
				return tooComplex()
			}
			data = slices.Grow(data[:0], n+1)[:n+1] // el objeto y el salto de línea que lo sigue
			if _, err := io.ReadFull(r, data); err != nil {
				return fmt.Errorf("git cat-file: %w", err)
			}
			if found, err = treeClashes(data[:n], len(f[0])/2, t, found); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		cancel()
		_ = cmd.Wait()
		return found, err
	}
	if err := cmd.Wait(); err != nil {
		return found, fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return found, nil
}

// findClashes mira cada árbol distinto de las confirmaciones que elige revs, una sola vez y por tandas: en memoria no están ni la
// historia ni los archivos.
func findClashes(ctx context.Context, repo string, revs ...string) ([]clash, error) {
	var found []clash
	var trees []treeRef
	flush := func() (err error) {
		found, err = readTrees(ctx, repo, trees, found)
		trees = trees[:0]
		if err == nil && len(found) >= clashShown {
			err = errEnoughNames
		}
		return err
	}
	args := append([]string{"rev-list", "--objects", "--filter=blob:none"}, revs...)
	err := gitStream(ctx, repo, '\n', func(line string) error {
		sha, dir, isTree := strings.Cut(line, " ") // una confirmación va sola; un árbol, con su ruta (vacía en la raíz)
		if !isTree {
			return nil
		}
		if trees = append(trees, treeRef{sha, dir}); len(trees) < treeBatch {
			return nil
		}
		return flush()
	}, append(args, "--")...)
	if err == nil && len(trees) > 0 {
		err = flush()
	}
	if errors.Is(err, errEnoughNames) {
		err = nil
	}
	return found, err
}

// firstWith es la primera confirmación de primer padre de rev que trae ese árbol, abreviada; vacío si no se pudo saber.
func firstWith(ctx context.Context, repo, rev string, t treeRef) string {
	args := []string{"log", "--first-parent", "--reverse"}
	if t.dir == "" { // --find-object no ve el árbol raíz
		args = append(args, "--format=%H %T")
	} else {
		args = append(args, "--diff-merges=first-parent", "--root", "-t", "--format=%H", "--find-object="+t.sha)
	}
	var sha string
	_ = gitStream(ctx, repo, '\n', func(line string) error {
		commit, tree, _ := strings.Cut(line, " ")
		if commit == "" || t.dir == "" && tree != t.sha {
			return nil
		}
		sha = short(commit)
		return errEnoughNames
	}, append(args, rev, "--")...)
	return sha
}

// checkNames falla si jig juntaría dos nombres de lo que se va a traer: la punta de rev y, con history, cada confirmación de
// primer padre de rev (una rama, o «desde..hasta»), que es lo que jig escribe como @N.
func checkNames(ctx context.Context, repo, rev string, history bool) error {
	tip := rev
	if _, to, isRange := strings.Cut(rev, ".."); isRange {
		tip = to
	}
	found, err := findClashes(ctx, repo, "--no-walk", tip)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return namesFailure(found, history, "")
	}
	if !history {
		return nil
	}
	if found, err = findClashes(ctx, repo, "--first-parent", rev); err != nil || len(found) == 0 {
		return err
	}
	since := firstWith(ctx, repo, rev, found[0].treeRef)
	if since == "" {
		since = "una anterior"
	}
	return namesFailure(found[:1], history, since)
}

// escapedName escribe un nombre de modo que dos escrituras del mismo no se vean iguales: lo que no es ASCII, por su código.
func escapedName(name []byte) string {
	var s strings.Builder
	for len(name) > 0 && s.Len() < 600 {
		r, n := utf8.DecodeRune(name)
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&s, "[byte %02X]", name[0])
		case r >= 0x20 && r < 0x7f:
			s.WriteRune(r)
		default:
			fmt.Fprintf(&s, "[U+%04X]", r)
		}
		name = name[n:]
	}
	if len(name) > 0 {
		s.WriteString("…")
	}
	return s.String()
}

// namesFailure es lo que se le dice a la persona. since: la confirmación desde la que están, si ya no están en la punta.
func namesFailure(found []clash, history bool, since string) *Failure {
	pairs := make([]string, len(found))
	for i, c := range found {
		where := "en la carpeta raíz"
		if c.dir != "" {
			where = "en la carpeta «" + jigName([]byte(c.dir)) + "»"
		}
		pairs[i] = fmt.Sprintf("%s, «%s» y «%s» (los dos se ven como «%s»)", where, escapedName(c.a), escapedName(c.b), jigName(c.a))
	}
	msg := "No se trae: jig guarda como uno solo dos nombres que aquí son distintos, y uno de los dos se perdería: " +
		strings.Join(pairs, "; ") + ". [U+…] es el código Unicode de un carácter. "
	switch {
	case since != "":
		msg += "Ya no están en la punta, pero sí en la historia (desde la confirmación " + since + "): renombrar en una confirmación " +
			"nueva no basta. Reescribe la historia en el origen, o importa sin historia."
	case history:
		msg += "Renombra uno de los dos en el repositorio de origen y vuelve a importar. Si ya estaban juntos en confirmaciones " +
			"anteriores, importa además sin historia."
	default:
		msg += "Renombra uno de los dos en el repositorio de origen y vuelve a importar."
	}
	return &Failure{Code: CodeNames, Permanent: true, Msg: msg}
}
