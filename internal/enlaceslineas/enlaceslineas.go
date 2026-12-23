// Package enlaceslineas dice, desde un archivo, qué conversaciones abiertas hablan de sus líneas: issues, propuestas y
// discusiones de ese proyecto con un enlace a ellas, y los comentarios sin resolver hechos en el diff de un cambio
// (docs/diseno/CITAS-DE-CODIGO.md, «Desde el archivo»). Se busca al pedirlo en lo que ya se guarda, sin índice aparte.
// Quien llama comprueba antes que la persona puede leer el proyecto.
package enlaceslineas

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/blame"
	"jighub/internal/md"
)

const (
	// MaxTexts son los textos que se miran, los más nuevos; con más, la respuesta lo dice.
	MaxTexts = 200
	// MaxTalks son las menciones que se devuelven.
	MaxTalks = 50
	// MaxOld son las versiones anteriores del archivo que se leen para saber dónde quedaron las líneas citadas.
	MaxOld = 8
	// MaxFile es el archivo más grande en el que se siguen líneas.
	MaxFile = 512 << 10
	// MaxFormer son los nombres anteriores del archivo por los que también se busca.
	MaxFormer = 3

	queryWall = 5 * time.Second
)

// DB es lo que se usa de la base de datos.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// File es el archivo por el que se pregunta.
type File struct {
	Project   uuid.UUID
	Org, Slug string // como van en la dirección
	Trunk     string // "" es principal
	Path      string
	// Former son sus nombres anteriores, del más reciente al más viejo (autoría de jig). Lo que apunta a uno de ellos solo sale
	// si sus líneas siguen en el archivo: con ese nombre puede haber hoy otra cosa.
	Former      []string
	Issues      bool // la sección está encendida
	Discussions bool
}

// Kinds de una conversación.
const (
	Issue      = "issue"
	Proposal   = "proposal"
	Discussion = "discussion"
	// Change es un hilo sin resolver en el diff de un cambio que ya entró; Number es su @N.
	Change = "change"
)

// Talk es una conversación abierta que enlaza unas líneas.
type Talk struct {
	Kind   string
	Number int
	Title  string
	Author string // de quien escribió el texto
	Path   string // el nombre anterior al que apunta; "" es el de ahora
	Thread string // Change: el comentario que abre el hilo
	Tx     uint64 // el @N del enlace (en Change, el del diff comentado); 0 si va a la punta
	From   int
	To     int
	// NowFrom y NowTo son esas líneas en la versión que se mira. Cero si ya no están (Gone) o si no se pudo saber.
	NowFrom int
	NowTo   int
	Gone    bool
}

// Overlaps dice si la mención toca las líneas from..to de la versión que se mira.
func (t Talk) Overlaps(from, to int) bool { return t.NowFrom > 0 && t.NowFrom <= to && t.NowTo >= from }

const talksSQL = `SELECT h.kind, t.number, t.title, h.author_name, h.body
FROM (
  SELECT c.subject_kind AS kind, c.subject_key, c.author_name, left(c.body, 131072) AS body, c.created_at, c.id
  FROM conv_comments c
  WHERE c.project_id = $1 AND c.subject_kind = ANY($2::text[])
    AND EXISTS (SELECT 1 FROM unnest($3::text[]) AS needle WHERE strpos(lower(c.body), needle) > 0)
    AND c.deleted_at IS NULL AND c.pending_by IS NULL
    AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
) h
JOIN LATERAL (
  SELECT i.number, i.title FROM issues i
  WHERE h.kind = 'issue' AND i.project_id = $1 AND i.number::text = h.subject_key AND i.state = 'open'
  UNION ALL
  SELECT p.number, p.title FROM proposals p
  WHERE h.kind = 'proposal' AND p.project_id = $1 AND p.number::text = h.subject_key AND p.state = 'open'
  UNION ALL
  SELECT d.number, d.title FROM discussions d
  WHERE h.kind = 'discussion' AND d.project_id = $1 AND d.number::text = h.subject_key AND d.state = 'abierta' AND NOT d.hidden
) t ON true
ORDER BY h.created_at DESC, h.id
LIMIT $4`

// comoNavegador deja sin escapar lo que un navegador no escapa al copiar una dirección.
var comoNavegador = strings.NewReplacer("%28", "(", "%29", ")", "%5B", "[", "%5D", "]", "%21", "!", "%2A", "*", "%27", "'", "%2C", ",", "%3B", ";")

// Los hilos sin resolver del diff de un cambio, anclados al lado nuevo de ese archivo.
const threadsSQL = `SELECT c.anchor_path, c.subject_key, c.id, c.author_name, left(c.body, 400), c.anchor_tx, coalesce(c.anchor_start, c.anchor_line), c.anchor_line
FROM conv_comments c
WHERE c.project_id = $1 AND c.subject_kind = 'land' AND c.anchor_path = ANY($2::text[]) AND c.anchor_side = 'new'
  AND c.thread_id IS NULL AND c.resolved_at IS NULL AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND c.anchor_tx > 0 AND c.anchor_line > 0
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
ORDER BY c.created_at DESC, c.id
LIMIT $3`

// cellAnchors son los archivos cuyos comentarios van por celda o fila, no por línea.
func cellAnchors(path string) bool {
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "ipynb", "csv", "tsv":
		return true
	}
	return false
}

// firstLine es el principio de un comentario, para nombrarlo en una lista.
func firstLine(body string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	if r := []rune(strings.TrimSpace(line)); len(r) > 100 {
		return string(r[:100]) + "…"
	}
	return strings.TrimSpace(line)
}

func findThreads(ctx context.Context, db DB, f File, paths []string, talks []Talk) ([]Talk, bool, error) {
	if cellAnchors(f.Path) {
		return talks, false, nil
	}
	rows, err := db.Query(ctx, threadsSQL, f.Project, paths, MaxTalks+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	more := false
	for rows.Next() {
		var path, key, author, body string
		var id uuid.UUID
		var tx int64
		var from, to int
		if err := rows.Scan(&path, &key, &id, &author, &body, &tx, &from, &to); err != nil {
			return nil, false, err
		}
		number, err := strconv.Atoi(key)
		if err != nil {
			continue
		}
		if len(talks) >= 2*MaxTalks {
			more = true
			continue
		}
		talks = append(talks, Talk{Kind: Change, Number: number, Title: firstLine(body), Author: author, Thread: id.String(), Tx: uint64(tx),
			Path: formerName(f, path), From: min(from, to), To: max(from, to)})
	}
	return talks, more, rows.Err()
}

// formerName es path si es un nombre anterior del archivo, y "" si es el de ahora.
func formerName(f File, path string) string {
	if path == f.Path {
		return ""
	}
	return path
}

// needles son las formas en que puede venir escrita la ruta dentro de un enlace, en minúsculas: tal cual, como la escribe
// jighub y como la copia un navegador.
func needles(path string) [3]string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	tail := func(p string) string { return strings.ToLower("/" + p + "#l") }
	escaped := strings.Join(segs, "/")
	return [3]string{tail(path), tail(escaped), tail(comoNavegador.Replace(escaped))}
}

// Find devuelve las menciones de f, primero las escritas hace menos. more dice que hay más de las que se miran o se devuelven.
func Find(ctx context.Context, db DB, f File) (talks []Talk, more bool, err error) {
	kinds := []string{Proposal}
	if f.Issues {
		kinds = append(kinds, Issue)
	}
	if f.Discussions {
		kinds = append(kinds, Discussion)
	}
	ctx, cancel := context.WithTimeout(ctx, queryWall)
	defer cancel()
	paths := append([]string{f.Path}, f.Former[:min(len(f.Former), MaxFormer)]...)
	var all []string
	for _, path := range paths {
		n := needles(path)
		all = append(all, n[:]...)
	}
	rows, err := db.Query(ctx, talksSQL, f.Project, kinds, all, MaxTexts+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	read := 0
	for rows.Next() {
		var kind, title, author, body string
		var number int
		if err := rows.Scan(&kind, &number, &title, &author, &body); err != nil {
			return nil, false, err
		}
		if read++; read > MaxTexts {
			more = true
			break
		}
		for _, path := range paths {
			for _, l := range md.LinksToLines(body, f.Org, f.Slug, f.Trunk, path) {
				key := kind + "#" + strconv.Itoa(number) + "@" + strconv.FormatUint(l.Tx, 10) + ":" + strconv.Itoa(l.From) + "-" + strconv.Itoa(l.To) + path
				if seen[key] {
					continue
				}
				seen[key] = true
				if len(talks) == MaxTalks {
					more = true
					continue
				}
				talks = append(talks, Talk{Kind: kind, Number: number, Title: title, Author: author, Path: formerName(f, path), Tx: l.Tx, From: l.From, To: l.To})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	talks, extra, err := findThreads(ctx, db, f, paths, talks)
	return talks, more || extra, err
}

// Locate pone en cada mención dónde están sus líneas en la versión tx, cuyo texto es now. before lee el texto del archivo en
// otro @N y con otro nombre (path "" es el de ahora; false si no se puede: no existía con él, es binario o muy grande). Se leen
// MaxOld versiones como mucho.
func Locate(ctx context.Context, talks []Talk, tx uint64, now []string, before func(ctx context.Context, tx uint64, path string) ([]string, bool)) {
	ids := map[string]int32{}
	number := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	type aligned struct {
		match []int // para cada línea de now, la de antes o -1
		lines int
	}
	type version struct {
		tx   uint64
		path string
	}
	old := map[version]*aligned{}
	var nowIDs []int32
	for i := range talks {
		t := &talks[i]
		if t.Path != "" && (t.Tx == 0 || t.Tx >= tx) { // con el nombre de antes ahí ya no está este archivo
			continue
		}
		if t.Tx == 0 || t.Tx == tx { // a la punta, o a esta misma versión: tal como está escrito
			if t.From <= len(now) {
				t.NowFrom, t.NowTo = t.From, min(t.To, len(now))
			} else {
				t.Gone = true
			}
			continue
		}
		v := version{t.Tx, t.Path}
		a, asked := old[v]
		if !asked {
			if len(old) == MaxOld {
				continue
			}
			if lines, ok := before(ctx, t.Tx, t.Path); ok {
				if nowIDs == nil {
					nowIDs = number(now)
				}
				if match, err := blame.Match(ctx, number(lines), nowIDs); err == nil {
					a = &aligned{match, len(lines)}
				}
			}
			old[v] = a
		}
		if a == nil || t.From > a.lines {
			continue
		}
		t.NowFrom, t.NowTo = follow(a.match, t.From, min(t.To, a.lines))
		t.Gone = t.NowFrom == 0
	}
}

// follow dice entre qué líneas nuevas quedaron las viejas from..to, o 0, 0 si queda menos de la mitad: una llave suelta que
// coincida no es el mismo trozo.
func follow(match []int, from, to int) (int, int) {
	first, last, kept := 0, 0, 0
	for i, was := range match {
		if was < from-1 || was > to-1 {
			continue
		}
		if kept == 0 {
			first = i + 1
		}
		last = i + 1
		kept++
	}
	if kept*2 < to-from+1 {
		return 0, 0
	}
	return first, last
}

// Near deja las menciones que tocan las líneas from..to; con from 0, todas. Las ordena por dónde caen, con las que ya no
// están al final.
func Near(talks []Talk, from, to int) []Talk {
	out := make([]Talk, 0, len(talks))
	for _, t := range talks {
		if t.Path != "" && t.NowFrom == 0 {
			continue
		}
		if from == 0 || t.Overlaps(from, to) {
			out = append(out, t)
		}
	}
	at := func(t Talk) int {
		if t.NowFrom == 0 {
			return 1 << 30
		}
		return t.NowFrom
	}
	slices.SortStableFunc(out, func(a, b Talk) int { return at(a) - at(b) })
	return out
}
