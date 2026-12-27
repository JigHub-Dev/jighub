package migrate

// Los archivos adjuntos de las versiones. Se guardan como los que sube una persona (releases.Service.AddAttachment): con sus
// topes por archivo, por versión y en número, el nombre saneado, la suma calculada y contando en el espacio del dueño. Lo que no
// entra queda dicho en las notas de la migración, una por versión, y en el resumen de la pieza.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/trunks"
)

const (
	// maxFiles y maxFileBytes son lo más que una migración pide y guarda en adjuntos, contando los que ya estaban.
	maxFiles           = 2000
	maxFileBytes int64 = 5 << 30
	// filesTime es lo que puede durar traerlos en un intento: el trabajo de la cola tiene su propio plazo.
	filesTime = 2 * time.Hour
	// maxNamed son los adjuntos sin traer que se nombran en la nota de una versión; del resto se dice cuántos son.
	maxNamed = 10
)

// listFiles decodifica la lista de adjuntos de una versión hasta los que jighub admite en una: el resto solo se cuenta.
func listFiles[T any](data []byte, file func(T) ReleaseFile) (list []ReleaseFile, over int, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	t, err := dec.Token()
	if err != nil || t == nil {
		return nil, 0, err
	}
	if t != json.Delim('[') {
		return nil, 0, errors.New("se esperaba una lista") // idioma: no (nota guardada de la migración)
	}
	for dec.More() {
		if len(list) >= releases.MaxAttachmentCount {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, 0, err
			}
			over++
			continue
		}
		var x T
		if err := dec.Decode(&x); err != nil {
			return nil, 0, err
		}
		list = append(list, file(x))
	}
	return list, over, nil
}

// errCut es un archivo que no mide lo que el origen declara: cortado o distinto. No se guarda.
var errCut = errors.New("llegó incompleto o no mide lo que declara el origen") // idioma: no (nota guardada de la migración)

// exact lee justo left bytes: si el origen manda más o menos, o la lectura falla, devuelve errCut y lo recuerda. Con open no
// hay tamaño declarado y solo cuenta que la lectura falle. broken: falló la lectura (se cortó), no el tamaño que declara.
type exact struct {
	r      io.Reader
	left   int64
	open   bool
	broken bool
	err    error
}

func (e *exact) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	e.left -= int64(n)
	eof := errors.Is(err, io.EOF)
	if !e.open && (e.left < 0 || eof && e.left > 0) || err != nil && !eof {
		e.err, e.broken = errCut, err != nil && !eof
		return n, errCut
	}
	return n, err
}

// files lleva la cuenta de los adjuntos de la pieza de versiones.
type files struct {
	r       *runner
	who     trunks.Actor
	fetch   FileFetcher // nil: el origen no los sabe traer
	start   time.Time
	bytes   int64 // lo que ocupan los de las versiones miradas
	asked   int
	brought int
	left    int
	sums    int   // los «.sha256» del origen que jighub ya da con su propia suma
	full    error // se llenó el espacio del dueño: no se piden más
}

func (r *runner) newFiles(who trunks.Actor) *files {
	f, _ := r.prov.(FileFetcher)
	return &files{r: r, who: who, fetch: f, start: time.Now()}
}

// ours dice si la versión que ya está (publicada o borrador) es la que esta misma migración (u otra del mismo origen) creó:
// sus notas enlazan a la de origen. A una versión hecha aquí no se le añade nada.
func ours(have releases.Release, from Release) bool {
	return from.URL != "" && strings.Contains(have.NotesMD, "]("+from.URL+")")
}

// bring trae los adjuntos de from que todavía no tiene into. Repetirlo no duplica nada: lo que ya está se reconoce por su nombre.
func (a *files) bring(ctx context.Context, into releases.Release, from Release) error {
	if a.fetch == nil || len(from.Files)+from.FilesOver == 0 {
		return nil
	}
	have, err := a.r.s.Releases.Attachments(ctx, into.ID)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	sums := map[string]releases.Attachment{} // lo que ya está aquí, por nombre
	for _, h := range have {
		present[strings.ToLower(h.Name)] = true
		sums[strings.ToLower(h.Name)] = h
		a.bytes += h.Size
	}
	var named []string
	left := from.FilesOver
	skip := func(name, why string) {
		left++
		if len(named) < maxNamed {
			named = append(named, "«"+oneLine(issueimport.Clip(name, 200))+"»: "+why)
		}
	}
	if from.FilesOver > 0 {
		named = append(named, fmt.Sprintf("una versión admite hasta %d adjuntos", releases.MaxAttachmentCount)) // idioma: no (nota guardada de la migración)
	}
	seen := map[string]bool{}
	// Los «.sha256», al final: para entonces ya está el archivo del que son.
	list := slices.Clone(from.Files)
	slices.SortStableFunc(list, func(x, y ReleaseFile) int { return cmp.Compare(sumRank(x.Name), sumRank(y.Name)) })
	for _, f := range list {
		if sumRank(f.Name) == 1 {
			if of, ok := sums[strings.ToLower(f.Name[:len(f.Name)-len(".sha256")])]; ok && servesSum(f, of) {
				a.sums++
				continue
			}
		}
		name, err := releases.CleanAttachmentName(f.Name)
		if err != nil {
			skip(f.Name, err.Error())
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			skip(name, "hay otro con el mismo nombre en esta versión") // idioma: no (nota guardada de la migración)
			continue
		}
		seen[key] = true
		if present[key] {
			a.brought++
			continue
		}
		switch {
		case f.Why != "":
			skip(name, f.Why)
		case f.External:
			skip(name, "en el origen es un enlace a otro sitio, no un archivo") // idioma: no (nota guardada de la migración)
		case f.Size <= 0 && !f.NoSize:
			skip(name, "el origen dice que está vacío") // idioma: no (nota guardada de la migración)
		case f.Size > releases.MaxAttachmentSize:
			skip(name, "pasa el tope de "+releases.HumanBytes(releases.MaxAttachmentSize)+" por archivo") // idioma: no (nota guardada de la migración)
		case a.full != nil:
			skip(name, "ya no queda espacio") // idioma: no (nota guardada de la migración)
		case a.asked >= maxFiles:
			skip(name, fmt.Sprintf("una migración pide como mucho %d adjuntos", maxFiles)) // idioma: no (nota guardada de la migración)
		case a.bytes+f.Size > maxFileBytes:
			skip(name, "una migración trae como mucho "+releases.HumanBytes(maxFileBytes)+" de adjuntos") // idioma: no (nota guardada de la migración)
		case time.Since(a.start) > filesTime:
			skip(name, "se acabó el tiempo de este intento; repite la migración hacia este proyecto para traer lo que falta") // idioma: no (nota guardada de la migración)
		default:
			saved, why, err := a.one(ctx, into, f, name)
			if err != nil {
				return err
			}
			if why != "" {
				skip(name, why)
				continue
			}
			a.brought++
			a.bytes += saved.Size
			sums[key] = saved
		}
	}
	if left == 0 {
		return nil
	}
	a.left += left
	msg := fmt.Sprintf("%d %s sin traer. %s", left, pluralWord(left, "adjunto quedó", "adjuntos quedaron"), strings.Join(named, "; ")) // idioma: no (nota guardada de la migración)
	// La referencia lleva algo más que la etiqueta: las notas son una por referencia y la de la versión no se pisa.
	a.r.addNote(ctx, PieceReleases, from.Tag+" · adjuntos", msg, "", from.URL) // idioma: no (nota guardada de la migración)
	return nil
}

// sumRank es 1 para el archivo que trae la suma de otro.
func sumRank(name string) int {
	if strings.HasSuffix(strings.ToLower(name), ".sha256") {
		return 1
	}
	return 0
}

// servesSum dice si el «.sha256» del origen es el que jighub ya da para of (una línea como la de sha256sum): por la suma que
// declara el origen o, si no la declara, porque mide lo mismo.
func servesSum(f ReleaseFile, of releases.Attachment) bool {
	line := of.SHA256 + "  " + of.Name + "\n"
	if f.Digest != "" {
		sum := sha256.Sum256([]byte(line))
		return f.Digest == "sha256:"+hex.EncodeToString(sum[:])
	}
	return !f.NoSize && f.Size == int64(len(line))
}

// one trae un adjunto y lo devuelve como quedó. why dice por qué ese archivo no entró; err para la pieza (espera, cancelación o
// fallo nuestro).
func (a *files) one(ctx context.Context, into releases.Release, f ReleaseFile, name string) (saved releases.Attachment, why string, err error) {
	var none releases.Attachment
	if err := a.r.canceled(ctx); err != nil {
		return none, "", err
	}
	if authz.DiskFull() {
		return none, "", authz.ErrDiskFull
	}
	a.asked++
	var body *exact
	err = a.fetch.FetchFile(ctx, f, func(in io.Reader) error {
		hint := f.Size
		if f.NoSize { // lo que declare la descarga, para no apartar el tope entero por cada archivo
			hint = -1
			if s, ok := in.(interface{ SizeHint() int64 }); ok {
				hint = s.SizeHint()
			}
		}
		body = &exact{r: in, left: f.Size, open: f.NoSize}
		var err error
		saved, err = a.r.s.Releases.AddAttachment(ctx, a.r.proj, into, a.who, name, releases.WithSize(body, hint))
		return err
	})
	var full *quota.Exceeded
	var wait *WaitError
	switch {
	case err == nil:
		return saved, "", nil
	case ctx.Err() != nil:
		return none, "", ctx.Err()
	case errors.As(err, &wait), errors.Is(err, authz.ErrDiskFull):
		return none, "", err
	// Se cortó la red: la pieza se repite más tarde y trae lo que falta. En el último intento queda como nota.
	case !a.r.final && errors.Is(err, issueimport.ErrUnreachable):
		return none, "", err
	case !a.r.final && body != nil && body.broken:
		return none, "", fmt.Errorf("%w: %w", issueimport.ErrUnreachable, errCut)
	case body != nil && body.err != nil:
		return none, body.err.Error(), nil
	case errors.As(err, &full):
		a.full = err
		return none, oneLine(err.Error()), nil
	case errors.Is(err, issueimport.ErrAttachment), releases.IsUserError(err):
		return none, oneLine(err.Error()), nil
	case errors.Is(err, releases.ErrNotFound):
		return none, "la versión ya no está", nil // idioma: no (nota guardada de la migración)
	}
	return none, "", err
}

// detail es lo que el resumen de la pieza dice de los adjuntos.
func (a *files) detail() string {
	var parts []string
	if a.brought > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", a.brought, pluralWord(a.brought, "adjunto", "adjuntos"))) // idioma: no (nota guardada de la migración)
	}
	if a.sums > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", a.sums, pluralWord(a.sums, "suma .sha256 que jighub ya calcula", "sumas .sha256 que jighub ya calcula"))) // idioma: no (nota guardada de la migración)
	}
	if a.left > 0 {
		parts = append(parts, fmt.Sprintf("%d %s sin traer (mira las notas)", a.left, pluralWord(a.left, "adjunto", "adjuntos"))) // idioma: no (nota guardada de la migración)
	}
	if a.full != nil {
		parts = append(parts, "no queda espacio para más") // idioma: no (nota guardada de la migración)
	}
	return strings.Join(parts, ", ")
}
