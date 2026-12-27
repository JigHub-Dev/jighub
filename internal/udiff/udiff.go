// Package udiff hace y aplica diffs unificados de texto. jighub lo usa para las propuestas: calcula el diff de cada archivo que
// sube alguien (en el mismo formato que da jigd, que lee la isla del diff), y aplica un parche con tolerancia de desplazamiento
// para unir una propuesta sobre un tronco que avanzó. No intenta ser `patch`: lo que no encaja se rechaza, nunca se adivina.
package udiff

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"jighub/internal/blame"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Context es el número de líneas de contexto de cada tramo.
const Context = 3

// Topes de una comparación: más allá, los textos no se comparan línea a línea y quien llama lo dice.
const (
	// MaxLines es el tope de líneas de cada lado.
	MaxLines = 100_000
	// maxTime es el tope de tiempo de una comparación (el de trabajo lo pone blame.Match).
	maxTime = 2 * time.Second
)

// Result es el diff de un archivo.
type Result struct {
	Text    string // vacío si no hay diferencias (o si Skipped o Busy)
	Added   int
	Removed int
	// Skipped: los textos difieren pero no se compararon línea a línea porque pasan de los topes.
	Skipped bool
	// Busy: no se compararon porque no quedó hueco (hay demasiadas comparaciones a la vez); más tarde sí se podrá.
	Busy bool
}

// Compared dice si Text es el diff de verdad.
func (r Result) Compared() bool { return !r.Skipped && !r.Busy }

// tooLong dice si un texto pasa de MaxLines, sin partirlo.
func tooLong(s string) bool { return strings.Count(s, "\n") > MaxLines }

// lines parte un texto en líneas sin su salto; eol dice si terminaba en salto de línea.
func lines(s string) (ls []string, eol bool) {
	if s == "" {
		return nil, true
	}
	eol = strings.HasSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n"), eol
}

type op struct {
	kind byte // ' ', '+', '-'
	text string
	o, n int // número de línea (desde 1) en el lado viejo y en el nuevo; 0 si no existe en ese lado
}

// markedLines parte un texto en líneas y marca con «\x00» la última si le falta el salto final: así «x» sin salto y «x\n» son
// líneas distintas y el cambio de salto final sale en el diff.
func markedLines(s string) []string {
	ls, eol := lines(s)
	if !eol && len(ls) > 0 {
		ls[len(ls)-1] += "\x00"
	}
	return ls
}

// Make calcula el diff unificado de old a new (sin las cabeceras ---/+++, que la isla no usa). Contexto de 3 líneas.
// Toma un hueco de tope.Compare y respeta el contexto: ver Result.Skipped y Result.Busy.
func Make(ctx context.Context, oldText, newText string) Result {
	if oldText == newText {
		return Result{}
	}
	if tooLong(oldText) || tooLong(newText) {
		return Result{Skipped: true}
	}
	release, ok := tope.Compare.Acquire(ctx)
	if !ok {
		return Result{Skipped: ctx.Err() != nil, Busy: ctx.Err() == nil}
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, maxTime)
	defer cancel()
	a, b := markedLines(oldText), markedLines(newText)
	ids := map[string]int32{}
	toIDs := func(ls []string) []int32 {
		out := make([]int32, len(ls))
		for i, l := range ls {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids) + 1)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	match, err := blame.Match(ctx, toIDs(a), toIDs(b))
	if err != nil {
		return Result{Skipped: true}
	}
	// stops[j] es la línea vieja de la primera coincidencia desde la línea nueva j (o len(a)), calculado de una pasada hacia
	// atrás: buscarla hacia delante por cada línea nueva es cuadrático.
	stops := make([]int, len(b)+1)
	stops[len(b)] = len(a)
	for j := len(b) - 1; j >= 0; j-- {
		if match[j] >= 0 {
			stops[j] = match[j]
		} else {
			stops[j] = stops[j+1]
		}
	}
	var ops []op
	ai := 0
	for j := range b {
		if i := match[j]; i >= 0 {
			for ; ai < i; ai++ {
				ops = append(ops, op{kind: '-', text: a[ai], o: ai + 1})
			}
			ops = append(ops, op{kind: ' ', text: b[j], o: ai + 1, n: j + 1})
			ai++
		} else {
			// Primero se borra lo viejo que este tramo reemplaza (hasta la siguiente coincidencia) y luego se añade lo nuevo.
			for stop := stops[j]; ai < stop; ai++ {
				ops = append(ops, op{kind: '-', text: a[ai], o: ai + 1})
			}
			ops = append(ops, op{kind: '+', text: b[j], n: j + 1})
		}
	}
	for ; ai < len(a); ai++ {
		ops = append(ops, op{kind: '-', text: a[ai], o: ai + 1})
	}
	var res Result
	var sb strings.Builder
	i := 0
	for i < len(ops) {
		// Busca el siguiente cambio.
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i >= len(ops) {
			break
		}
		start := max(0, i-Context)
		end := i
		// Extiende el tramo mientras haya otro cambio a menos de 2*Context líneas.
		for {
			j := end
			for j < len(ops) && ops[j].kind != ' ' {
				j++
			}
			end = j
			k := j
			for k < len(ops) && ops[k].kind == ' ' {
				k++
			}
			if k < len(ops) && k-j <= 2*Context {
				end = k
				continue
			}
			break
		}
		stop := min(len(ops), end+Context)
		hunk := ops[start:stop]
		oStart, nStart, oLen, nLen := 0, 0, 0, 0
		for _, h := range hunk {
			if h.kind != '+' {
				if oStart == 0 {
					oStart = h.o
				}
				oLen++
			}
			if h.kind != '-' {
				if nStart == 0 {
					nStart = h.n
				}
				nLen++
			}
		}
		if oStart == 0 { // el tramo no tiene líneas viejas: se ancla donde terminaría la anterior
			oStart = anchor(ops, start, true)
		}
		if nStart == 0 {
			nStart = anchor(ops, start, false)
		}
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", rng(oStart, oLen), rng(nStart, nLen))
		for _, h := range hunk {
			sb.WriteByte(h.kind)
			text, noEOL := strings.CutSuffix(h.text, "\x00")
			sb.WriteString(text)
			sb.WriteByte('\n')
			if noEOL {
				sb.WriteString("\\ No newline at end of file\n") // idioma: no (formato del parche)
			}
			switch h.kind {
			case '+':
				res.Added++
			case '-':
				res.Removed++
			}
		}
		i = stop
	}
	res.Text = sb.String()
	return res
}

func anchor(ops []op, at int, old bool) int {
	for i := at - 1; i >= 0; i-- {
		if old && ops[i].o > 0 {
			return ops[i].o + 1
		}
		if !old && ops[i].n > 0 {
			return ops[i].n + 1
		}
	}
	return 1
}

// rng escribe «inicio,largo» como git: un tramo vacío se ancla en la línea anterior («0,0»).
func rng(start, n int) string {
	if n == 0 {
		return strconv.Itoa(max(0, start-1)) + ",0"
	}
	if n == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(n)
}

// ---------- aplicar ----------

type hunk struct {
	oStart int
	body   []string // con su primer carácter ' ', '+', '-'
	noEOLO bool     // el lado viejo termina sin salto de línea
	noEOLN bool
}

// fallo es un error de este paquete: Error() va en español, que es lo que leen la API y el registro, y Mensaje lo dice en el
// idioma de quien mira.
type fallo struct {
	es    string
	causa error
	dicho func(context.Context) string
}

func (f *fallo) Error() string { return f.es }

func (f *fallo) Unwrap() error { return f.causa }

func decir(causa error, dicho func(context.Context) string) error {
	return &fallo{es: dicho(idioma.Con(context.Background(), "es")), causa: causa, dicho: dicho}
}

func di(causa error, t idioma.Texto) error { return decir(causa, t.T) }

func di1[A any](causa error, t idioma.Con1[A], a A) error {
	return decir(causa, func(ctx context.Context) string { return t.T(ctx, a) })
}

func di2[A, B any](causa error, t idioma.Con2[A, B], a A, b B) error {
	return decir(causa, func(ctx context.Context) string { return t.T(ctx, a, b) })
}

// Mensaje es lo que la web enseña de err en el idioma de ctx. En español es err.Error().
func Mensaje(ctx context.Context, err error) string {
	if idioma.Actual(ctx) == idioma.ES {
		return err.Error()
	}
	var f *fallo
	if errors.As(err, &f) {
		return f.dicho(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// ErrNoApply dice que un tramo no encaja en el texto base.
var ErrNoApply = errors.New("el parche no encaja") // idioma: no (se dice envuelto, con ParcheNoEncajaCaro o ParcheTramoNoCoincide)

// Apply aplica los tramos de un diff unificado de un solo archivo sobre base. Cada tramo se busca en su sitio o, si el texto se
// movió, en el desplazamiento más cercano (hasta 200 líneas) donde coincida todo su contexto; si no hay ninguno, devuelve ErrNoApply.
func Apply(base, patch string) (string, error) { return apply(base, patch, false) }

// ApplyAnchored es Apply para un diff hecho con Make que se pone sobre una versión más nueva del archivo. Un tramo sin contexto
// delante o detrás tocaba el principio o el final, y ahí tiene que seguir encajando: si otro añadió en la misma punta, choca
// (como en `jig sync`) en vez de elegir el orden. No vale para parches ajenos, que pueden venir sin contexto en medio.
func ApplyAnchored(base, patch string) (string, error) { return apply(base, patch, true) }

func apply(base, patch string, anchored bool) (string, error) {
	hunks, err := parseHunks(patch)
	if err != nil {
		return "", err
	}
	src, eol := lines(base)
	out := make([]string, 0, len(src)+16)
	pos := 0 // siguiente línea de src sin copiar
	shift := 0
	work := maxApplyWork
	for hi, h := range hunks {
		var oldSide []string
		for _, l := range h.body {
			if l[0] != '+' {
				oldSide = append(oldSide, l[1:])
			}
		}
		want := h.oStart - 1
		if len(oldSide) == 0 {
			want = h.oStart // un tramo solo de adiciones se ancla tras la línea indicada
		}
		want += shift
		at := find(src, oldSide, want, pos, &work)
		if anchored && len(h.body) > 0 {
			if h.body[len(h.body)-1][0] != ' ' {
				end := len(src) - len(oldSide)
				at = find(src, oldSide, end, max(end, pos), &work)
			}
			if at > 0 && h.body[0][0] != ' ' && h.oStart <= 1 {
				at = -1
			}
		}
		if work < 0 {
			return "", di(ErrNoApply, textos.RevisionTroncoParcheNoEncajaCaro)
		}
		if at < 0 {
			return "", di2(ErrNoApply, textos.RevisionTroncoParcheTramoNoCoincide, hi+1, h.oStart)
		}
		out = append(out, src[pos:at]...)
		for _, l := range h.body {
			if l[0] != '-' {
				out = append(out, l[1:])
			}
		}
		pos = at + len(oldSide)
		shift = at - (h.oStart - 1)
		if len(oldSide) == 0 {
			shift = at - h.oStart
		}
		if h.noEOLN {
			eol = false
		} else if h.noEOLO {
			eol = true
		}
	}
	out = append(out, src[pos:]...)
	if len(out) == 0 {
		return "", nil
	}
	s := strings.Join(out, "\n")
	if eol {
		s += "\n"
	}
	return s, nil
}

// maxApplyWork acota las líneas que compara Apply buscando el sitio de los tramos: cada tramo se prueba en 401 desplazamientos.
const maxApplyWork = 20_000_000

// find busca side en src a partir de min, lo más cerca de want, gastando de work una unidad por línea comparada.
func find(src, side []string, want, min int, work *int) int {
	if want < min {
		want = min
	}
	if len(side) == 0 {
		if want > len(src) {
			return -1
		}
		return want
	}
	// Un parche ajeno puede pedir una línea enorme: at+len(side) desbordaría.
	want = max(want, 0)
	if want > len(src) {
		want = len(src)
	}
	ok := func(at int) bool {
		if at < min || at > len(src)-len(side) || *work < 0 {
			return false
		}
		for i, l := range side {
			*work--
			if src[at+i] != l {
				return false
			}
		}
		return true
	}
	for d := 0; d <= 200; d++ {
		if ok(want + d) {
			return want + d
		}
		if d > 0 && ok(want-d) {
			return want - d
		}
	}
	return -1
}

func parseHunks(patch string) ([]hunk, error) {
	var hs []hunk
	var cur *hunk
	for _, t := range strings.Split(strings.TrimSuffix(patch, "\n"), "\n") {
		if strings.HasPrefix(t, "@@") {
			f := strings.Fields(t)
			if len(f) < 3 || !strings.HasPrefix(f[1], "-") {
				return nil, di1(nil, textos.RevisionTroncoParcheCabeceraIlegible, t)
			}
			o, _, _ := strings.Cut(strings.TrimPrefix(f[1], "-"), ",")
			n, err := strconv.Atoi(o)
			if err != nil {
				return nil, di1(nil, textos.RevisionTroncoParcheCabeceraIlegible, t)
			}
			hs = append(hs, hunk{oStart: n})
			cur = &hs[len(hs)-1]
			continue
		}
		if cur == nil {
			continue // cabeceras ---/+++ y metadatos antes del primer tramo
		}
		if t == "" {
			t = " " // algunas herramientas recortan el espacio de una línea de contexto vacía
		}
		switch t[0] {
		case ' ', '+', '-':
			cur.body = append(cur.body, t)
		case '\\':
			if len(cur.body) > 0 {
				switch cur.body[len(cur.body)-1][0] {
				case '-':
					cur.noEOLO = true
				case '+':
					cur.noEOLN = true
				default:
					cur.noEOLO, cur.noEOLN = true, true
				}
			}
		default:
			return nil, di1(nil, textos.RevisionTroncoParcheLineaInesperada, t)
		}
	}
	if len(hs) == 0 {
		return nil, di(nil, textos.RevisionTroncoParcheSinTramos)
	}
	return hs, nil
}

// ---------- parche de varios archivos ----------

// FilePatch es el parche de un archivo dentro de uno de varios.
type FilePatch struct {
	Path    string // ruta nueva (o la borrada)
	OldPath string // distinta de Path si es un renombre
	Op      string // add | modify | delete | rename
	Binary  bool
	Mode    string // modo nuevo si lo trae («100755»)
	Hunks   string // los tramos, listos para Apply
}

// ParsePatch separa un parche de varios archivos (formato `git diff` o `diff -u`) y valida las rutas. Rechaza rutas absolutas,
// con «..» o dentro de «.jig».
func ParsePatch(patch string) ([]FilePatch, error) {
	patch = strings.ReplaceAll(patch, "\r\n", "\n")
	ls := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	var out []FilePatch
	var cur *FilePatch
	var body []string
	gitStyle := false
	var oldHdr, newHdr string
	flush := func() error {
		if cur == nil {
			return nil
		}
		cur.Hunks = strings.Join(body, "\n")
		if cur.Hunks != "" {
			cur.Hunks += "\n"
		}
		if oldHdr != "" || newHdr != "" {
			switch {
			case oldHdr == "/dev/null":
				cur.Op, cur.Path = "add", clean(newHdr, gitStyle)
			case newHdr == "/dev/null":
				cur.Op, cur.Path = "delete", clean(oldHdr, gitStyle)
			default:
				cur.Path, cur.OldPath = clean(newHdr, gitStyle), clean(oldHdr, gitStyle)
				if cur.OldPath != cur.Path {
					cur.Op = "rename"
				} else {
					cur.OldPath = ""
					if cur.Op == "" {
						cur.Op = "modify"
					}
				}
			}
		}
		if cur.Op == "" {
			cur.Op = "modify"
		}
		if cur.Path == "" {
			return di(nil, textos.RevisionTroncoParcheSinRuta)
		}
		if err := ValidPath(cur.Path); err != nil {
			return err
		}
		if cur.OldPath != "" {
			if err := ValidPath(cur.OldPath); err != nil {
				return err
			}
		}
		if cur.Hunks == "" && !cur.Binary && cur.Op != "rename" && cur.Op != "delete" && cur.Mode == "" && cur.Op != "add" {
			return di1(nil, textos.RevisionTroncoParcheArchivoSinTramos, cur.Path)
		}
		out = append(out, *cur)
		cur, body, oldHdr, newHdr = nil, nil, "", ""
		return nil
	}
	inHunk := false
	oldLeft, newLeft := 0, 0 // líneas que aún anuncia la cabecera del tramo
	for i, t := range ls {
		// Cumplido lo que anuncia la cabecera, la firma de `git format-patch` y las cabeceras del archivo siguiente (dos `diff -u`
		// seguidos) ya no son del tramo, aunque empiecen como una línea borrada. Se mira lo que sigue: una cabecera que cuente de
		// menos no recorta nada en silencio.
		if inHunk && oldLeft <= 0 && newLeft <= 0 {
			next := ""
			if i+1 < len(ls) {
				next = ls[i+1]
			}
			switch {
			case t == "-- " && (next == "" || !strings.ContainsRune(" +-@\\", rune(next[0]))),
				strings.HasPrefix(t, "--- ") && strings.HasPrefix(next, "+++ ") && i+2 < len(ls) && strings.HasPrefix(ls[i+2], "@@"):
				inHunk = false
			}
		}
		switch {
		case strings.HasPrefix(t, "diff --git "):
			if err := flush(); err != nil {
				return nil, err
			}
			gitStyle, inHunk = true, false
			cur = &FilePatch{}
			if f := strings.Fields(strings.TrimPrefix(t, "diff --git ")); len(f) == 2 {
				cur.Path = clean(f[1], true)
				oldHdr, newHdr = f[0], f[1]
			}
		case !inHunk && strings.HasPrefix(t, "--- "):
			if cur == nil || len(body) > 0 {
				if err := flush(); err != nil {
					return nil, err
				}
				cur = &FilePatch{}
			}
			oldHdr = hdr(t[4:])
		case !inHunk && strings.HasPrefix(t, "+++ "):
			if cur == nil {
				cur = &FilePatch{}
			}
			newHdr = hdr(t[4:])
		case cur != nil && !inHunk && strings.HasPrefix(t, "new file mode"):
			cur.Op = "add"
			cur.Mode = strings.TrimSpace(strings.TrimPrefix(t, "new file mode"))
		case cur != nil && !inHunk && strings.HasPrefix(t, "deleted file mode"):
			cur.Op = "delete"
		case cur != nil && !inHunk && strings.HasPrefix(t, "new mode"):
			cur.Mode = strings.TrimSpace(strings.TrimPrefix(t, "new mode"))
		case cur != nil && !inHunk && strings.HasPrefix(t, "rename from "):
			cur.OldPath, cur.Op = strings.TrimPrefix(t, "rename from "), "rename"
		case cur != nil && !inHunk && strings.HasPrefix(t, "rename to "):
			cur.Path, cur.Op = strings.TrimPrefix(t, "rename to "), "rename"
			oldHdr, newHdr = cur.OldPath, cur.Path
			if gitStyle {
				oldHdr, newHdr = "a/"+cur.OldPath, "b/"+cur.Path
			}
		case cur != nil && (strings.HasPrefix(t, "Binary files ") || strings.HasPrefix(t, "GIT binary patch")):
			cur.Binary = true
		case strings.HasPrefix(t, "@@"):
			if cur == nil {
				return nil, di(nil, textos.RevisionTroncoParcheTramoSinArchivo)
			}
			inHunk = true
			oldLeft, newLeft = hunkLens(t)
			body = append(body, t)
		case inHunk:
			if len(t) > 0 && (t[0] == ' ' || t[0] == '+' || t[0] == '-' || t[0] == '\\') || t == "" {
				body = append(body, t)
				if t == "" || t[0] == ' ' || t[0] == '-' {
					oldLeft--
				}
				if t == "" || t[0] == ' ' || t[0] == '+' {
					newLeft--
				}
			} else {
				// Fin del archivo: otra cabecera (index, similarity…) o texto ajeno.
				inHunk = false
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, di(nil, textos.RevisionTroncoParcheSinArchivos)
	}
	return out, nil
}

// hunkLens son las líneas viejas y nuevas que anuncia «@@ -a,b +c,d @@»; sin «,» es una.
func hunkLens(h string) (oldLen, newLen int) {
	f := strings.Fields(h)
	if len(f) < 3 {
		return 0, 0
	}
	length := func(s string) int {
		_, l, found := strings.Cut(s, ",")
		if !found {
			return 1
		}
		n, _ := strconv.Atoi(l)
		return n
	}
	return length(f[1]), length(f[2])
}

func hdr(s string) string {
	s, _, _ = strings.Cut(s, "\t") // diff -u pone la fecha tras un tabulador
	return strings.TrimSpace(s)
}

func clean(p string, git bool) string {
	if p == "/dev/null" || p == "" {
		return ""
	}
	if git || strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
			p = p[2:]
		}
	}
	return p
}

// HiddenRune dice si r no se ve o cambia el orden en que se lee un nombre (Unicode Cc y Cf: U+200B, U+202E…).
func HiddenRune(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// ErrHiddenRune es una ruta con caracteres de control o de formato (Unicode Cc y Cf: U+200B, U+202E…): no se ven o cambian
// el orden en que se lee el nombre, y dos rutas distintas parecerían la misma.
var ErrHiddenRune = errors.New("la ruta lleva caracteres de control o invisibles") // idioma: no (se dice envuelto, con RutaInvisible)

// MaxPath es el largo máximo de una ruta: se guarda en la base con cada versión que la toca.
const MaxPath = 1024

// ValidPath comprueba que una ruta que se va a escribir es relativa, limpia, sin caracteres invisibles y no toca la carpeta
// interna de jig. Todo lo que escribe rutas pasa por aquí.
func ValidPath(p string) error {
	switch {
	case p == "":
		return di(nil, textos.RevisionTroncoRutaVacia)
	case len(p) > MaxPath: // sin repetirla en el mensaje
		return di1(nil, textos.RevisionTroncoRutaDemasiadoLarga, MaxPath)
	case strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0):
		return di1(nil, textos.RevisionTroncoRutaNoPermitida, p)
	case strings.ContainsFunc(p, HiddenRune):
		return di1(ErrHiddenRune, textos.RevisionTroncoRutaInvisible, p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return di1(nil, textos.RevisionTroncoRutaNoPermitida, p)
		}
	}
	for _, part := range strings.Split(p, "/") {
		if n := CanonicalName(part); n == ".jig" || n == ".git" {
			return di1(nil, textos.RevisionTroncoRutaReservada, p)
		}
	}
	return nil
}

// windowsShort son los nombres cortos que Windows da a `.git`, `.jig` y `jig.toml`: abrirlos es abrir el original.
var windowsShort = regexp.MustCompile(`^(git|jig)~[0-9]+(\.tom)?$`)

// FoldPath es la forma en que dos rutas se consideran la misma en un disco que no distingue mayúsculas (macOS, Windows). Pasa
// a mayúsculas con las reglas completas y luego a minúsculas: así «ſ» es «s» y «ß» es «ss». Los ignorables no cuentan.
func FoldPath(p string) string {
	return norm.NFC.String(strings.ToLower(cases.Upper(language.Und).String(norm.NFC.String(visible(p)))))
}

// visible quita los caracteres ignorables.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if ignorable(r) {
			return -1
		}
		return r
	}, s)
}

// ignorable son los caracteres que algún sistema de archivos salta al comparar nombres (la misma lista que is_ignorable de jig,
// jig-types/src/path.rs).
func ignorable(r rune) bool {
	switch {
	case r == 0x00AD, r == 0x034F, r == 0x061C, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFEFF, r == 0xFFA0:
		return true
	case r >= 0x180B && r <= 0x180F, r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2060 && r <= 0x206F,
		r >= 0xFE00 && r <= 0xFE0F, r >= 0x1D173 && r <= 0x1D17A, r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return false
}

// CanonicalName es el nombre de un tramo como lo entendería el disco de quien lo baje: sin caracteres ignorables, sin mayúsculas, sin los puntos y
// espacios del final (Windows los quita) ni lo que sigue a «:» (un flujo alternativo de NTFS), y con los nombres cortos
// traducidos.
func CanonicalName(seg string) string {
	n := strings.ToLower(visible(seg))
	if i := strings.IndexByte(n, ':'); i >= 0 {
		n = n[:i]
	}
	n = strings.TrimRight(n, ". ")
	if m := windowsShort.FindStringSubmatch(n); m != nil {
		if m[2] != "" {
			return "jig.toml"
		}
		return "." + m[1]
	}
	return n
}
