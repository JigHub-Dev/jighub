package reemplazo

// El cálculo sobre un @N: qué archivos cambian y cómo quedan. Un @N no cambia, así que calcularlo dos veces da lo mismo: aplicar
// es volver a calcular en el @N de la vista previa, y si algo de lo tocado cambió después lo dice la escritura (conflict).

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/secretos"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Lo que se mira de un proyecto en una petición. Lo que cambia, además, cabe en los topes de un envío (escritura.Limits).
const (
	maxReads     = 3000     // archivos leídos de jig
	maxReadBytes = 64 << 20 // y sus bytes
	maxTime      = 30 * time.Second
	maxDiffs     = 512 << 10 // bytes de diff que se enseñan
	maxSkipped   = 100
	// maxBinaryTime es lo que se gasta, además, en separar de los binarios el texto que no está en UTF-8.
	maxBinaryTime = 5 * time.Second
	notedSkipped  = 3 // los que nombra SkippedNote
)

// enEspanol es el idioma de lo que leen la API, jh y lo que se guarda.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

var notUTF8 = textos.CuentasDatosReempNoUTF8.En(idioma.ES)

type claveParaVer struct{}

// EnIdiomaDeQuienMira hace que Run y Build escriban Why, Incomplete y Secret en el idioma de ctx, para una pantalla. Sin esto
// salen en español, que es lo que leen la API, jh y lo que se guarda.
func EnIdiomaDeQuienMira(ctx context.Context) context.Context {
	return context.WithValue(ctx, claveParaVer{}, true)
}

// dicho es el contexto en cuyo idioma se escribe lo que dice el plan.
func dicho(ctx context.Context) context.Context {
	if ctx.Value(claveParaVer{}) != nil {
		return ctx
	}
	return enEspanol
}

// File es un archivo que cambiaría.
type File struct {
	Path           string
	Matches        int
	Added, Removed int
	Diff           string
	DiffOmitted    bool // los diffs juntos ya pasaban de lo que se enseña
	// Secret dice qué parece un secreto en cómo quedaría: aplicar pide confirmar la ruta (allow_secrets).
	Secret  string
	Content []byte
}

// Skip es un archivo que no se miró o no se cambia.
type Skip struct{ Path, Why string }

// Plan es lo que pasaría al reemplazar sobre @Tx.
type Plan struct {
	Tx          uint64
	Files       []File
	Matches     int
	Skipped     []Skip
	MoreSkipped int
	Binary      int // archivos binarios, que no se miran; el texto que no está en UTF-8 va en Skipped
	// Incomplete dice por qué Files no es todo lo que cambiaría; con él no se aplica.
	Incomplete string
}

func (p *Plan) skip(path, why string) {
	if len(p.Skipped) == maxSkipped {
		p.MoreSkipped++
		return
	}
	p.Skipped = append(p.Skipped, Skip{path, why})
}

// notText cuenta o nombra un contenido que no es texto en UTF-8; falso: lo es.
func (p *Plan) notText(ctx context.Context, path string, data []byte) bool {
	switch {
	case bytes.IndexByte(data, 0) >= 0:
		p.Binary++
	case !utf8.Valid(data):
		p.skip(path, textos.CuentasDatosReempNoUTF8.T(dicho(ctx)))
	default:
		return false
	}
	return true
}

// SkippedNote dice en una línea qué no se miró o no se cambia, para la vista previa de varios proyectos; "" si no hay nada.
func SkippedNote(skipped []Skip, more int) string {
	return SkippedNoteIn(enEspanol, skipped, more)
}

// SkippedNoteIn es SkippedNote en el idioma de ctx; el Why de cada uno llega ya escrito.
func SkippedNoteIn(ctx context.Context, skipped []Skip, more int) string {
	if len(skipped) == 0 {
		return ""
	}
	named := make([]string, 0, notedSkipped)
	for _, s := range skipped[:min(len(skipped), notedSkipped)] {
		named = append(named, s.Path+" ("+strings.TrimSuffix(s.Why, ".")+")")
	}
	out := textos.CuentasDatosReempSinCambiar.T(ctx, len(skipped)+more, strings.Join(named, "; "))
	if rest := len(skipped) + more - len(named); rest > 0 {
		out += textos.CuentasDatosReempYMas.T(ctx, rest)
	}
	return out + "."
}

// Changes es el envío que deja los archivos como dice el plan.
func (p Plan) Changes() []escritura.Change {
	out := make([]escritura.Change, len(p.Files))
	for i, f := range p.Files {
		out[i] = escritura.Change{Path: f.Path, Content: f.Content}
	}
	return out
}

// Source es lo que se lee de jig para calcular.
type Source interface {
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Jig es lo que se le pide a jigd (jigd.Client).
type Jig interface {
	Source
	codesearch.TreeReader
}

// Env es con qué se calcula. DB nil: sin índice, se lee todo lo pedido.
type Env struct {
	JD Jig
	DB codesearch.DB
}

// Run calcula el plan de o sobre @tx (0: la punta) del tronco principal de p, con el hueco, la cuota y la memoria de una búsqueda:
// es el freno de las operaciones caras. Quien llama comprobó que puede proponer en p. Los errores son *Invalid,
// codesearch.ErrBusy, ErrQuota, ErrListTooBig o ErrListBusy, *tope.MemoryError o lo que conteste jig.
func Run(ctx context.Context, env Env, p store.Project, tx uint64, o Options, lim escritura.Limits) (Plan, error) {
	// El tope por archivo es el mismo entrando al tronco o proponiendo: si no, lo aplicado como propuesta dejaría fuera sin decirlo
	// archivos que la vista previa enseñó. Los topes de la suma no hace falta: dejan el plan incompleto y no se aplica.
	lim.FileBytes = min(lim.FileBytes, int64(proposals.CurrentLimits().FileBytes))
	ctx = codesearch.Enter(ctx) // el hueco antes que la memoria, como en la búsqueda
	defer codesearch.Leave(ctx)
	if err := codesearch.Refused(ctx); err != nil {
		return Plan{}, err
	}
	ctx, release, err := tope.Heavy.Reserve(ctx, min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if err != nil {
		return Plan{}, err
	}
	defer release()
	r, err := Compile(ctx, o)
	if err != nil {
		return Plan{}, err
	}
	root, err := env.JD.Tree(ctx, p.JigdProject, tx, "") // con tx 0 dice en qué @N está la punta
	if err != nil {
		return Plan{}, err
	}
	snap, done, err := codesearch.Read(ctx, env.JD, p.ID, jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs), p.JigdProject, root.Tx)
	if err != nil {
		return Plan{}, err
	}
	defer done()
	spent, err := codesearch.Turn(ctx) // el tiempo de reemplazar cuenta como tiempo de búsqueda
	if err != nil {
		return Plan{}, err
	}
	defer spent()
	var files []codesearch.File
	for _, f := range snap.Files {
		if r.Selects(f.Path) {
			files = append(files, f)
		}
	}
	var binary []codesearch.File
	if env.DB != nil {
		if files, binary, err = codesearch.MayHold(ctx, env.DB, p.ID, files, r.need); err != nil {
			return Plan{}, err
		}
	}
	plan, err := Build(ctx, env.JD, p.JigdProject, snap.Tx, files, r, lim)
	if err == nil {
		err = plan.sortBinary(ctx, env.JD, p.JigdProject, binary, lim)
	}
	return plan, err
}

// sortBinary separa, de lo que el índice apartó como binario, el texto que no está en UTF-8: el índice no los distingue y ese hay
// que nombrarlo. Tiene su propio tope y no deja el plan incompleto: ninguno de estos se cambia.
func (p *Plan) sortBinary(ctx context.Context, src Source, project string, files []codesearch.File, lim escritura.Limits) error {
	bounded, cancel := context.WithTimeout(ctx, maxBinaryTime)
	defer cancel()
	var reads int
	var read int64
	for _, f := range files {
		if f.Size > lim.FileBytes {
			p.Binary++
			continue
		}
		if bounded.Err() != nil || reads == maxReads || read > maxReadBytes {
			if err := ctx.Err(); err != nil {
				return err
			}
			p.skip(f.Path, textos.CuentasDatosReempNoDioTiempo.T(dicho(ctx)))
			continue
		}
		reads++
		data, _, err := src.ReadFile(bounded, project, p.Tx, f.Path, lim.FileBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big), jigd.IsUnsupportedFile(err):
			p.Binary++
		case err != nil && bounded.Err() != nil && ctx.Err() == nil:
			p.skip(f.Path, textos.CuentasDatosReempNoDioTiempo.T(dicho(ctx)))
		case err != nil:
			return err
		default:
			read += int64(len(data))
			if !p.notText(ctx, f.Path, data) {
				p.Binary++ // el índice dijo binario: no se cambia, y se cuenta
			}
		}
	}
	return nil
}

// Build lee files en @tx y devuelve los que cambian con la regla. files ya son los que entran en lo pedido.
func Build(ctx context.Context, src Source, project string, tx uint64, files []codesearch.File, r *Rule, lim escritura.Limits) (Plan, error) {
	out := Plan{Tx: tx}
	say := dicho(ctx)
	keys := reglaclaves.For(ctx, src, project)
	bounded, cancel := context.WithTimeout(ctx, maxTime)
	defer cancel()
	var reads int
	var read, bytesOut, diffs int64
	for _, f := range files {
		switch {
		case bounded.Err() != nil:
			if err := ctx.Err(); err != nil {
				return out, err
			}
			out.Incomplete = textos.CuentasDatosReempTardaba.T(say)
			return out, nil
		case reads == maxReads || read > maxReadBytes:
			out.Incomplete = textos.CuentasDatosReempMuchosMirar.T(say)
			return out, nil
		case f.Size > lim.FileBytes:
			out.skip(f.Path, textos.CuentasDatosReempPesa.T(say, kib(lim.FileBytes)))
			continue
		}
		reads++
		data, _, err := src.ReadFile(bounded, project, tx, f.Path, lim.FileBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			out.skip(f.Path, textos.CuentasDatosReempPesa.T(say, kib(lim.FileBytes)))
			continue
		case err != nil && bounded.Err() != nil && ctx.Err() == nil:
			out.Incomplete = textos.CuentasDatosReempTardaba.T(say)
			return out, nil
		case err != nil:
			return out, err
		}
		read += int64(len(data))
		if out.notText(ctx, f.Path, data) {
			continue
		}
		old := string(data)
		now, n, err := r.Apply(bounded, old, lim.FileBytes)
		switch {
		case err != nil && bounded.Err() != nil:
			if err := ctx.Err(); err != nil {
				return out, err
			}
			out.Incomplete = textos.CuentasDatosReempTardaba.T(say)
			return out, nil
		case errors.Is(err, errTooMany):
			out.skip(f.Path, textos.CuentasDatosReempCoincidencias.T(say))
			continue
		case errors.Is(err, errLongLine):
			out.skip(f.Path, textos.CuentasDatosReempLineaLarga.T(say))
			continue
		case errors.Is(err, errTooBig):
			out.skip(f.Path, textos.CuentasDatosReempQuedaria.T(say, kib(lim.FileBytes)))
			continue
		case err != nil:
			return out, err
		case n == 0:
			continue
		}
		if why := unwritable(say, keys, f.Path); why != "" {
			out.skip(f.Path, why)
			continue
		}
		if len(out.Files) == lim.Files {
			out.Incomplete = textos.CuentasDatosReempCambianMas.T(say, lim.Files)
			return out, nil
		}
		if bytesOut += int64(len(now)); bytesOut > lim.Bytes {
			out.Incomplete = textos.CuentasDatosReempPasaDe.T(say, kib(lim.Bytes))
			return out, nil
		}
		file := File{Path: f.Path, Matches: n, Content: []byte(now)}
		d := udiff.Make(bounded, old, now)
		file.Added, file.Removed = d.Added, d.Removed
		switch {
		case !d.Compared() || diffs+int64(len(d.Text)) > maxDiffs:
			file.DiffOmitted = true
		default:
			file.Diff = d.Text
			diffs += int64(len(d.Text))
		}
		var found []secretos.Hallazgo
		if keys.AsksContent(f.Path) {
			found = secretos.Detectar(f.Path, file.Content, keys.Except(f.Path))
		}
		if len(found) > 0 {
			file.Secret = textos.CuentasDatosReempLineaParece.T(say, found[0].Linea, found[0].PareceTexto().T(say))
		} else if keys.AsksName(f.Path) {
			file.Secret = textos.CuentasDatosReempPorNombre.T(say)
		}
		out.Files = append(out.Files, file)
		out.Matches += n
	}
	return out, nil
}

// unwritable dice por qué una ruta no se cambia por aquí, como en cualquier envío (escritura.Request.Check).
func unwritable(ctx context.Context, keys reglaclaves.Rule, path string) string {
	for _, seg := range strings.Split(path, "/") {
		if udiff.CanonicalName(seg) == "jig.toml" {
			return textos.CuentasDatosReempJigToml.T(ctx)
		}
	}
	if keys.Blocks(path) {
		return keys.WhyIn(ctx, path)
	}
	if _, err := escritura.CheckPath(path); err != nil {
		return idioma.Mensaje(ctx, err)
	}
	return ""
}

func kib(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return strconv.FormatInt(n>>20, 10) + " MiB"
	}
	return strconv.FormatInt((n+1023)>>10, 10) + " KiB"
}
