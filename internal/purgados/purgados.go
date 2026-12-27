// Package purgados es la lista de lo que ya se eliminó para siempre, para que un respaldo anterior no lo devuelva. Va en un
// archivo fuera de la base, <JIGHUB_DATA_DIR>/purgados, una línea por cosa eliminada:
//
//	2026-12-22T10:00:00Z tipo proyecto:…;
//
// Solo identificadores y fechas, nunca el texto ni su huella. Solo se añade, nunca se reescribe; los guiones de respaldo unen
// sus versiones con «sort -u». La tabla purged_log dice qué líneas ya están hechas en esta base: una base restaurada no tiene
// las posteriores y el arranque las vuelve a aplicar (web.ReapplyPurged; solo con JIGHUB_PURGA=borrar, si no las pone en cuarentena); una línea que la base tiene y el archivo no es una
// lista perdida o cortada, y jighub no abre. El «;» cierra cada línea: una escritura a medias, cuya transacción no se confirmó,
// no se toma por otra cosa. Los proyectos, además, se miran en cada arranque (proyectos.go).
package purgados

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// FileName es el nombre de la lista dentro de la carpeta de datos (deploy/backup lo conoce).
const FileName = "purgados"

// Kind es qué se eliminó.
type Kind string

// Lo que se puede eliminar para siempre, y lo que identifica a cada cosa detrás del proyecto.
const (
	Comment       Kind = "comentario"        // comentario
	Version       Kind = "version"           // comentario, desde, hasta[, bytes de la copia]: un texto que tuvo
	IssueTitle    Kind = "titulo-issue"      // número, desde, hasta: un título que tuvo
	ProposalTitle Kind = "titulo-propuesta"  // número, desde, hasta
	Review        Kind = "revision"          // revisión, campo (body o resolution)
	Summary       Kind = "resumen"           // @tx, fecha de la entrada de la línea de tiempo
	Content       Kind = "contenido"         // versión de una propuesta: sus archivos
	Entered       Kind = "entrada"           // versión que entró: la copia de su contenido
	Image         Kind = "imagen"            // imagen de un issue (la quitó quien modera o se fue con la baja) o de la wiki
	Run           Kind = "ejecucion"         // ejecución de una tarea, con su registro y sus archivos
	Report        Kind = "reporte-seguridad" // reporte de seguridad, con su conversación
	Question      Kind = "pregunta"          // pregunta de un agente, con su respuesta y sus avisos
	// Retirados: son de cuando había fragmentos sueltos (sin proyecto, uuid.Nil). Ya no queda nada que eliminar, pero la lista
	// y la base siguen teniendo esas líneas y se tienen que entender.
	RetiredSnippet        Kind = "fragmento"            // fragmento
	RetiredSnippetVersion Kind = "version-fragmento"    // fragmento, número de versión
	RetiredSnippetComment Kind = "comentario-fragmento" // comentario
	// Proyectos borrados del todo: Project es el de jighub. Nunca el nombre ni quién lo borró.
	ProjectGone Kind = "proyecto"         // [identificador del de jig, si se sabía]
	ProjectKept Kind = "proyecto-salvado" // hasta qué borrado se deshace (aaaammddhhmmss), usuario de quien restauraba
	// Account: la baja de una cuenta (la persona y cada agente), sin proyecto. No se vuelve a borrar sola: la que un respaldo
	// trae de vuelta queda en cuarentena (web/cuarentena.go).
	Account Kind = "cuenta"
)

// Entry es una línea de la lista. Cada Kind usa los campos que dice su comentario.
type Entry struct {
	At       time.Time // cuándo se eliminó
	Kind     Kind
	Project  uuid.UUID
	ID       uuid.UUID // comentario, revisión o versión de propuesta
	Number   int64     // issue, propuesta o @tx
	Field    string
	From, To time.Time // cuándo estuvo puesto lo eliminado; en Summary, From es la fecha de la entrada
	// Copy, en Version: cuántos bytes del principio del texto eran la copia de una discusión; lo de detrás se queda. 0: se
	// eliminó el texto entero.
	Copy int64
	// JigID, en ProjectGone: el identificador del proyecto de jig; «» si no se sabía.
	JigID string
	// By, en ProjectKept: quién pidió al restaurar que el proyecto no se volviera a borrar. From es el borrado que deja sin efecto.
	By string
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

// NewRow es eliminar lo que dice kind (Comment, Content, Entered, Image, Run, Report o Question) de la fila id.
func NewRow(kind Kind, project, id uuid.UUID) Entry {
	return Entry{At: now(), Kind: kind, Project: project, ID: id}
}

// NewVersion es eliminar el texto que el comentario tuvo entre from y to.
func NewVersion(project, comment uuid.UUID, from, to time.Time) Entry {
	return Entry{At: now(), Kind: Version, Project: project, ID: comment, From: from, To: to}
}

// NewReview es eliminar el texto field de una revisión.
func NewReview(project, review uuid.UUID, field string) Entry {
	return Entry{At: now(), Kind: Review, Project: project, ID: review, Field: field}
}

// NewSummary es eliminar el resumen por lotes anotado en el @tx en el momento at.
func NewSummary(project uuid.UUID, tx int64, at time.Time) Entry {
	return Entry{At: now(), Kind: Summary, Project: project, Number: tx, From: at}
}

// StillCurrent es el «hasta» de un texto que era el vigente al eliminarlo, con margen: la hora de la base y la de jighub no son
// la misma.
func StillCurrent() time.Time { return time.Now().Add(time.Minute) }

func micro(t time.Time) string { return strconv.FormatInt(t.UnixMicro(), 10) }

// digits es la fecha en cifras: deploy/backup/restore.sh la saca de la de una línea quitándole lo que no es cifra.
const digits = "20060102150405"

// jigID es lo que cabe en una línea como identificador de un proyecto de jig.
var jigID = regexp.MustCompile(`^[0-9a-z-]+$`)

// NewProjectGone es borrar del todo el proyecto project de jighub, que registraba el de jig id («» si no se sabe). Un id que no
// cabe en la línea no se anota: sin él no se borrará nada en jig.
func NewProjectGone(project uuid.UUID, id string) Entry {
	if !jigID.MatchString(id) {
		id = ""
	}
	return Entry{At: now(), Kind: ProjectGone, Project: project, JigID: id}
}

// Line es la línea de la lista, sin el salto.
func (e Entry) Line() string {
	id := e.Project.String()
	switch e.Kind {
	case Comment, Content, Entered, RetiredSnippet, RetiredSnippetComment, Image, Run, Report, Question, Account:
		id += ":" + e.ID.String()
	case RetiredSnippetVersion:
		id += ":" + e.ID.String() + ":" + strconv.FormatInt(e.Number, 10)
	case Version:
		id += ":" + e.ID.String() + ":" + micro(e.From) + ":" + micro(e.To)
		if e.Copy > 0 {
			id += ":" + strconv.FormatInt(e.Copy, 10)
		}
	case IssueTitle, ProposalTitle:
		id += ":" + strconv.FormatInt(e.Number, 10) + ":" + micro(e.From) + ":" + micro(e.To)
	case Review:
		id += ":" + e.ID.String() + ":" + e.Field
	case Summary:
		id += ":" + strconv.FormatInt(e.Number, 10) + ":" + micro(e.From)
	case ProjectGone:
		if e.JigID != "" {
			id += ":" + e.JigID
		}
	case ProjectKept:
		id += ":" + e.From.UTC().Format(digits) + ":" + e.By
	}
	return e.At.UTC().Format(time.RFC3339) + " " + string(e.Kind) + " " + id + ";"
}

// fields lee en orden los campos de un identificador y recuerda el primer fallo.
type fields struct {
	parts []string
	err   error
}

func (f *fields) next() string {
	if len(f.parts) == 0 {
		f.err = errors.Join(f.err, errors.New("faltan datos"))
		return ""
	}
	s := f.parts[0]
	f.parts = f.parts[1:]
	return s
}

func (f *fields) uuid() uuid.UUID {
	id, err := uuid.Parse(f.next())
	f.err = errors.Join(f.err, err)
	return id
}

func (f *fields) num() int64 {
	n, err := strconv.ParseInt(f.next(), 10, 64)
	f.err = errors.Join(f.err, err)
	return n
}

func (f *fields) time() time.Time { return time.UnixMicro(f.num()) }

func (f *fields) stamp() time.Time {
	t, err := time.Parse(digits, f.next())
	f.err = errors.Join(f.err, err)
	return t
}

func entryOf(at, kind, id string) (Entry, error) {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return Entry{}, err
	}
	f := fields{parts: strings.Split(id, ":")}
	e := Entry{At: t, Kind: Kind(kind), Project: f.uuid()}
	switch e.Kind {
	case Comment, Content, Entered, RetiredSnippet, RetiredSnippetComment, Image, Run, Report, Question, Account:
		e.ID = f.uuid()
	case RetiredSnippetVersion:
		e.ID, e.Number = f.uuid(), f.num()
	case Version:
		e.ID, e.From, e.To = f.uuid(), f.time(), f.time()
		if len(f.parts) > 0 {
			if e.Copy = f.num(); e.Copy <= 0 {
				f.err = errors.Join(f.err, errors.New("tamaño de la copia no válido")) // idioma: no, para quien opera el servidor
			}
		}
	case IssueTitle, ProposalTitle:
		e.Number, e.From, e.To = f.num(), f.time(), f.time()
	case Review:
		e.ID, e.Field = f.uuid(), f.next()
		if e.Field != "body" && e.Field != "resolution" { // si no, fallaría al aplicarla y «purgados-rehacer» no la apartaría
			f.err = errors.Join(f.err, fmt.Errorf("una revisión no tiene el texto «%s»", e.Field)) // idioma: no, para quien opera el servidor
		}
	case Summary:
		e.Number, e.From = f.num(), f.time()
	case ProjectGone:
		if len(f.parts) > 0 {
			e.JigID = f.next()
		}
	case ProjectKept:
		e.From, e.By = f.stamp(), f.next()
	default:
		return e, fmt.Errorf("tipo «%s» desconocido (¿la escribió una versión más nueva de jighub?)", kind) // idioma: no, para quien opera el servidor
	}
	if f.err == nil && len(f.parts) != 0 {
		f.err = errors.New("sobran datos")
	}
	return e, f.err
}

var record = regexp.MustCompile(`([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z) ([a-z-]+) ([0-9a-z:-]+);`)

// halfTail es lo que puede seguir a la fecha en una línea a medias.
var halfTail = regexp.MustCompile(`^( [a-z-]*( [0-9a-z:-]*)?)?$`)

// half dice si s es el principio de una línea que no se terminó de escribir.
func half(s string) bool {
	const stamp = "0000-00-00T00:00:00Z"
	for i := 0; i < len(s) && i < len(stamp); i++ {
		if stamp[i] == '0' {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		} else if s[i] != stamp[i] {
			return false
		}
	}
	return len(s) <= len(stamp) || halfTail.MatchString(s[len(stamp):])
}

// Parse lee la lista. Las líneas a medias (una escritura cortada, también pegada a la siguiente por un «cat») se cuentan en
// halves y no se aplican; cualquier otra cosa es un error: no se sabe qué había que eliminar. Con error, entries trae lo que sí
// se entiende (lo usa Rebuild).
func Parse(text string) (entries []Entry, halves int, err error) {
	fail := func(e error) {
		if err == nil {
			err = e
		}
	}
	for n, line := range strings.Split(text, "\n") {
		// Un corte de luz puede dejar ceros al final: lo que falte lo dice la base.
		line = strings.TrimRight(strings.ReplaceAll(line, "\x00", ""), "\r")
		end := 0
		gap := func(upTo int) {
			switch s := line[end:upTo]; {
			case s == "":
			case half(s):
				halves++
			default:
				fail(fmt.Errorf("línea %d: no se entiende", n+1)) // idioma: no, para quien opera el servidor
			}
		}
		for _, m := range record.FindAllStringSubmatchIndex(line, -1) {
			gap(m[0])
			if e, bad := entryOf(line[m[2]:m[3]], line[m[4]:m[5]], line[m[6]:m[7]]); bad != nil {
				fail(fmt.Errorf("línea %d: %w", n+1, bad)) // idioma: no, para quien opera el servidor
			} else {
				entries = append(entries, e)
			}
			end = m[1]
		}
		gap(len(line))
	}
	return entries, halves, err
}

// List es el archivo. Un *List nil no anota nada (una instalación sin carpeta de datos: las pruebas).
type List struct{ path string }

// In es la lista de la carpeta de datos dir; nil si no hay.
func In(dir string) *List {
	if dir == "" {
		return nil
	}
	return &List{path: filepath.Join(dir, FileName)}
}

// Read lee el archivo; que no exista es una lista vacía.
func (l *List) Read() (entries []Entry, halves int, err error) {
	b, err := os.ReadFile(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	entries, halves, err = Parse(string(b))
	if err != nil {
		err = fmt.Errorf("%s: %w", l.path, err)
	}
	return entries, halves, err
}

// add añade lines y no vuelve hasta que están en el disco.
func (l *List) add(lines []string) (err error) {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o640)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	text := strings.Join(lines, "\n") + "\n"
	if size := info.Size(); size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if last[0] != '\n' { // lo de antes quedó a medias: no se le pega lo nuevo
			text = "\n" + text
		}
	}
	if _, err := f.WriteString(text); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if info.Size() > 0 {
		return nil
	}
	return syncDir(l.path) // recién creado: también la entrada de la carpeta
}

// Record anota entries. Se llama al final de la transacción q que elimina, justo antes de confirmarla: si no se puede escribir
// el archivo, no se elimina. Así el archivo tiene siempre lo que la base dice; si la confirmación falla después, la línea queda
// y el siguiente arranque elimina lo que ya se había firmado eliminar.
func (l *List) Record(ctx context.Context, q store.Querier, entries ...Entry) error {
	if l == nil || len(entries) == 0 {
		return nil
	}
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = e.Line()
		if err := q.InsertPurgedLine(ctx, lines[i]); err != nil {
			return err
		}
	}
	if err := l.add(lines); err != nil {
		return fmt.Errorf("lista de lo eliminado %s: %w", l.path, err) // idioma: no, para quien opera el servidor
	}
	return nil
}

// ErrLost: la base dice que se eliminaron cosas que la lista no tiene.
var ErrLost = errors.New("la lista de lo eliminado está perdida o incompleta") // idioma: no, para quien opera el servidor

// Pending es lo que la lista tiene y esta base no: hay que volver a eliminarlo antes de abrir. Con la lista perdida, cortada o
// ilegible devuelve un error.
func (l *List) Pending(ctx context.Context, q store.Querier) (pending []Entry, halves int, err error) {
	if l == nil {
		return nil, 0, nil
	}
	// La base antes que el archivo: otro proceso escribe el archivo antes de confirmar, así que lo confirmado ya está en él.
	done, err := q.ListPurgedLines(ctx)
	if err != nil {
		return nil, 0, err
	}
	entries, halves, err := l.Read()
	if err != nil {
		return nil, 0, err
	}
	listed := map[string]bool{}
	for _, e := range entries {
		listed[e.Line()] = true
	}
	applied, missing := map[string]bool{}, 0
	for _, line := range done {
		applied[line] = true
		if !listed[line] {
			missing++
		}
	}
	if missing > 0 {
		return nil, halves, fmt.Errorf("%w: faltan en %s %d líneas que esta base tiene. Repón el archivo (el respaldo guarda una copia) o rehazlo desde la base con «jighub admin purgados-rehacer»", ErrLost, l.path, missing) // idioma: no, para quien opera el servidor
	}
	for _, e := range entries {
		if line := e.Line(); !applied[line] {
			applied[line] = true
			pending = append(pending, e)
		}
	}
	slices.SortStableFunc(pending, func(a, b Entry) int { return a.At.Compare(b.At) })
	return pending, halves, nil
}

// Rebuild completa el archivo con las líneas que la base tiene y él no, y dice cuántas. Un archivo con líneas que no se
// entienden se aparta entero (aside es dónde quedó) y se escribe otro con lo que sí se entiende más lo de la base: lo que
// dijeran esas líneas y la base no tenga hay que mirarlo a mano.
func (l *List) Rebuild(ctx context.Context, q store.Querier) (added int, aside string, err error) {
	if l == nil {
		return 0, "", errors.New("no hay carpeta de datos (JIGHUB_DATA_DIR)") // idioma: no, para quien opera el servidor
	}
	done, err := q.ListPurgedLines(ctx)
	if err != nil {
		return 0, "", err
	}
	b, err := os.ReadFile(l.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, "", err
	}
	entries, _, unreadable := Parse(string(b))
	listed := map[string]bool{}
	var keep, lost []string
	for _, e := range entries {
		if line := e.Line(); !listed[line] {
			listed[line] = true
			keep = append(keep, line)
		}
	}
	for _, line := range done {
		if !listed[line] {
			lost = append(lost, line)
		}
	}
	if unreadable == nil {
		if len(lost) == 0 {
			return 0, "", nil
		}
		return len(lost), "", l.add(lost)
	}
	// Primero la copia y después el cambio de nombre: en ningún momento falta el archivo.
	aside = l.path + ".ilegible-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := write(aside, b); err != nil {
		return 0, "", err
	}
	text := ""
	for _, line := range append(keep, lost...) {
		text += line + "\n"
	}
	next := l.path + ".nuevo"
	if err := write(next, []byte(text)); err != nil {
		return 0, "", err
	}
	if err := os.Rename(next, l.path); err != nil {
		return 0, "", err
	}
	return len(lost), aside, syncDir(l.path)
}

// write deja b en path y no vuelve hasta que está en el disco.
func write(path string, b []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Sync()
}

// syncDir asegura la entrada de path en su carpeta.
func syncDir(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
