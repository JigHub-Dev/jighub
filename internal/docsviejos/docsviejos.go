// Package docsviejos dice qué documentación nombra archivos que cambiaron después de escribirla: una página de la wiki que
// habla de un archivo tocado ayer, o un .md que nombra uno borrado. No entiende el texto: solo cuenta las rutas escritas en él.
// La fecha de cada ruta sale del índice de rutas de principal.
package docsviejos

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DB es lo que hace falta de la base.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

const (
	// maxMentions son las rutas distintas que se miran de un texto; maxPath, lo que mide como mucho una.
	maxMentions = 500
	maxPath     = 300
)

// Mention es una ruta escrita en un texto: las rutas del proyecto que puede querer decir, por orden de preferencia.
type Mention []string

// Mentions son las rutas escritas en text. doc es la ruta del documento en el repositorio (vacía: una página de la wiki) y
// web la dirección web del proyecto («/org/proyecto»), para reconocer un enlace a uno de sus archivos. Cuentan las rutas
// enteras desde la raíz o desde la carpeta del documento; las direcciones de otras webs no.
func Mentions(text, doc, web string) []Mention {
	dir := ""
	if i := strings.LastIndexByte(doc, '/'); i >= 0 {
		dir = doc[:i]
	}
	var out []Mention
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(text, separator) {
		if len(out) == maxMentions {
			break
		}
		m := mention(f, dir, web)
		if len(m) == 0 || seen[m[0]] {
			continue
		}
		seen[m[0]] = true
		out = append(out, m)
	}
	return out
}

func separator(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("\"'`<>()[]{}|*,;:!?#=", r)
}

func mention(f, dir, web string) Mention {
	if i := strings.Index(f, web+"/archivo/"); web != "" && i >= 0 {
		rest := f[i+len(web)+len("/archivo/"):]
		if strings.HasPrefix(rest, "@") {
			_, rest, _ = strings.Cut(rest, "/")
		}
		return one(rest)
	}
	if strings.HasPrefix(f, "//") { // lo que queda de «https://…»: otra web
		return nil
	}
	f = strings.TrimPrefix(strings.TrimRight(f, "./"), "./")
	if !strings.ContainsAny(f, "./") {
		return nil
	}
	if strings.HasPrefix(f, "/") {
		return one(strings.TrimLeft(f, "/"))
	}
	root := one(f)
	if dir == "" {
		return root
	}
	return append(one(path.Join(dir, f)), root...)
}

// one es p como única candidata, si puede ser la ruta de un archivo del proyecto.
func one(p string) Mention {
	p = strings.TrimRight(p, "./")
	if p == "" || len(p) > maxPath {
		return nil
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return nil
	}
	return Mention{p}
}

// Skipped dice si el documento f no es del proyecto (el de una dependencia copiada o de datos de prueba).
func Skipped(f string) bool {
	for _, seg := range strings.Split(path.Dir(f), "/") {
		if seg == "node_modules" || seg == "vendor" || seg == "third_party" || seg == "testdata" {
			return true
		}
	}
	return false
}

// IsDoc dice si la ruta es Markdown: sus cambios no dejan vieja a otra documentación.
func IsDoc(f string) bool {
	switch strings.ToLower(path.Ext(f)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// File es el último cambio de una ruta del proyecto.
type File struct {
	Tx      uint64
	At      time.Time
	Deleted bool // borrada o movida
}

// Change es una ruta nombrada que cambió después de escribir el texto.
type Change struct {
	Path string
	File
}

// Newer son las rutas nombradas que cambiaron después de escribir, las más recientes primero. after dice si un cambio es
// posterior; files es el último de cada ruta que existió. El Markdown y el propio documento no cuentan.
func Newer(mentions []Mention, doc string, files map[string]File, after func(File) bool) []Change {
	var out []Change
	seen := map[string]bool{}
	for _, m := range mentions {
		for _, p := range m {
			f, known := files[p]
			if !known {
				continue
			}
			if p != doc && !IsDoc(p) && !seen[p] && after(f) {
				seen[p] = true
				out = append(out, Change{Path: p, File: f})
			}
			break
		}
	}
	slices.SortFunc(out, func(a, b Change) int { return cmp.Or(cmp.Compare(b.Tx, a.Tx), cmp.Compare(a.Path, b.Path)) })
	return out
}

const lastChanges = `SELECT c.path, c.tx, c.live, i.landed_at FROM path_current c
JOIN trunk_index i ON i.project_id = c.project_id AND i.tx = c.tx
WHERE c.project_id = $1 AND c.path = ANY($2::text[])`

// Files es el último cambio de cada ruta de paths que existe o existió. Quien llama ya comprobó que puede leer el proyecto,
// puso su organización en ctx y dejó el índice de rutas al día.
func Files(ctx context.Context, db DB, project uuid.UUID, paths []string) (map[string]File, error) {
	out := map[string]File{}
	if len(paths) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, lastChanges, project, paths)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var tx int64
		var live bool
		var at time.Time
		if err := rows.Scan(&p, &tx, &live, &at); err != nil {
			return nil, err
		}
		out[p] = File{Tx: uint64(tx), At: at, Deleted: !live}
	}
	return out, rows.Err()
}

const liveDocs = `SELECT c.path, c.tx FROM path_current c
WHERE c.project_id = $1 AND c.live AND (lower(c.path) LIKE '%.md' OR lower(c.path) LIKE '%.markdown')
ORDER BY c.path LIMIT $2`

// Doc es un documento Markdown del repositorio y el @N en que se escribió por última vez.
type Doc struct {
	Path string
	Tx   uint64
}

// Docs son los Markdown que hay hoy, por ruta, como mucho limit; los de dependencias copiadas no salen. Mismas condiciones
// que Files.
func Docs(ctx context.Context, db DB, project uuid.UUID, limit int) ([]Doc, error) {
	rows, err := db.Query(ctx, liveDocs, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		var p string
		var tx int64
		if err := rows.Scan(&p, &tx); err != nil {
			return nil, err
		}
		if !Skipped(p) {
			out = append(out, Doc{Path: p, Tx: uint64(tx)})
		}
	}
	return out, rows.Err()
}
