package reemplazo

// El cálculo sobre un @N: qué archivos cambian y cómo quedan. Un @N no cambia, así que calcularlo dos veces da lo mismo: aplicar
// es volver a calcular en el @N de la vista previa, y si algo de lo tocado cambió después lo dice la escritura (conflict).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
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

const (
	notUTF8 = "No está en UTF-8 (por ejemplo latin1): no se miró ni se cambia."
	notSeen = "No dio tiempo a mirarlo: no se cambia."
)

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
func (p *Plan) notText(path string, data []byte) bool {
	switch {
	case bytes.IndexByte(data, 0) >= 0:
		p.Binary++
	case !utf8.Valid(data):
		p.skip(path, notUTF8)
	default:
		return false
	}
	return true
}

// SkippedNote dice en una línea qué no se miró o no se cambia, para la vista previa de varios proyectos; "" si no hay nada.
func SkippedNote(skipped []Skip, more int) string {
	if len(skipped) == 0 {
		return ""
	}
	named := make([]string, 0, notedSkipped)
	for _, s := range skipped[:min(len(skipped), notedSkipped)] {
		named = append(named, s.Path+" ("+strings.TrimSuffix(s.Why, ".")+")")
	}
	out := fmt.Sprintf("Sin cambiar, %d: %s", len(skipped)+more, strings.Join(named, "; "))
	if rest := len(skipped) + more - len(named); rest > 0 {
		out += fmt.Sprintf("; y %d más", rest)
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
			p.skip(f.Path, notSeen)
			continue
		}
		reads++
		data, _, err := src.ReadFile(bounded, project, p.Tx, f.Path, lim.FileBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big), jigd.IsUnsupportedFile(err):
			p.Binary++
		case err != nil && bounded.Err() != nil && ctx.Err() == nil:
			p.skip(f.Path, notSeen)
		case err != nil:
			return err
		default:
			read += int64(len(data))
			if !p.notText(f.Path, data) {
				p.Binary++ // el índice dijo binario: no se cambia, y se cuenta
			}
		}
	}
	return nil
}

// Build lee files en @tx y devuelve los que cambian con la regla. files ya son los que entran en lo pedido.
func Build(ctx context.Context, src Source, project string, tx uint64, files []codesearch.File, r *Rule, lim escritura.Limits) (Plan, error) {
	out := Plan{Tx: tx}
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
			out.Incomplete = "Se tardaba demasiado: limita las rutas (paths) y repite."
			return out, nil
		case reads == maxReads || read > maxReadBytes:
			out.Incomplete = "Hay demasiados archivos que mirar de una vez: limita las rutas (paths) y repite."
			return out, nil
		case f.Size > lim.FileBytes:
			out.skip(f.Path, "Pesa más de "+kib(lim.FileBytes)+": no se miró.")
			continue
		}
		reads++
		data, _, err := src.ReadFile(bounded, project, tx, f.Path, lim.FileBytes)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			out.skip(f.Path, "Pesa más de "+kib(lim.FileBytes)+": no se miró.")
			continue
		case err != nil && bounded.Err() != nil && ctx.Err() == nil:
			out.Incomplete = "Se tardaba demasiado: limita las rutas (paths) y repite."
			return out, nil
		case err != nil:
			return out, err
		}
		read += int64(len(data))
		if out.notText(f.Path, data) {
			continue
		}
		old := string(data)
		now, n, err := r.Apply(bounded, old, lim.FileBytes)
		switch {
		case err != nil && bounded.Err() != nil:
			if err := ctx.Err(); err != nil {
				return out, err
			}
			out.Incomplete = "Se tardaba demasiado: limita las rutas (paths) y repite."
			return out, nil
		case errors.Is(err, errTooMany):
			out.skip(f.Path, "Tiene demasiadas coincidencias: cámbialo desde una carpeta de jig.")
			continue
		case errors.Is(err, errLongLine):
			out.skip(f.Path, "Tiene coincidencias en una línea demasiado larga para un patrón.")
			continue
		case errors.Is(err, errTooBig):
			out.skip(f.Path, "Quedaría de más de "+kib(lim.FileBytes)+".")
			continue
		case err != nil:
			return out, err
		case n == 0:
			continue
		}
		if why := unwritable(keys, f.Path); why != "" {
			out.skip(f.Path, why)
			continue
		}
		if len(out.Files) == lim.Files {
			out.Incomplete = "Cambian más de " + strconv.Itoa(lim.Files) + " archivos, que es lo que admite un envío: limita las rutas (paths) y hazlo por partes."
			return out, nil
		}
		if bytesOut += int64(len(now)); bytesOut > lim.Bytes {
			out.Incomplete = "Lo que cambia pasa de " + kib(lim.Bytes) + ", que es lo que admite un envío: limita las rutas (paths) y hazlo por partes."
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
		var line int
		var kind string
		if keys.AsksContent(f.Path) {
			line, kind = escritura.SecretLine(f.Path, file.Content, keys.Except(f.Path))
		}
		if line > 0 {
			file.Secret = "línea " + strconv.Itoa(line) + ": parece " + kind
		} else if keys.AsksName(f.Path) {
			file.Secret = "por su nombre"
		}
		out.Files = append(out.Files, file)
		out.Matches += n
	}
	return out, nil
}

// unwritable dice por qué una ruta no se cambia por aquí, como en cualquier envío (escritura.Request.Check).
func unwritable(keys reglaclaves.Rule, path string) string {
	for _, seg := range strings.Split(path, "/") {
		if udiff.CanonicalName(seg) == "jig.toml" {
			return "jig.toml decide qué órdenes ejecuta el servidor: no se reemplaza. Propón el cambio (jh propuesta abrir; en MCP, propose_change), o cámbialo en el editor de la web o con jig."
		}
	}
	if keys.Blocks(path) {
		return keys.Why(path)
	}
	if _, err := escritura.CheckPath(path); err != nil {
		return err.Error()
	}
	return ""
}

func kib(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return strconv.FormatInt(n>>20, 10) + " MiB"
	}
	return strconv.FormatInt((n+1023)>>10, 10) + " KiB"
}
