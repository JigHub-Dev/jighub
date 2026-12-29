package fuentes

// Los documentos del repositorio y las páginas de la wiki que nombran la ruta del archivo o el símbolo. En el repositorio
// busca el buscador de código (internal/codesearch), y de jig solo se leen los que salen.

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/docsviejos"
	"jighub/internal/enlaceweb"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

const (
	maxDocFiles = 4000 // documentos en los que se busca, los tocados hace menos
	maxDocs     = 10
	maxPages    = 8
	docsWall    = 2 * time.Second // plazo de la búsqueda en los textos
)

// isDoc dice si la ruta es un documento del proyecto: Markdown, o texto dentro de docs/.
func isDoc(f string) bool {
	if docsviejos.Skipped(f) {
		return false
	}
	switch strings.ToLower(path.Ext(f)) {
	case ".txt", ".rst", ".adoc", ".mdx":
		return strings.HasPrefix(f, "docs/")
	}
	return docsviejos.IsDoc(f)
}

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// whole es s como palabra entera: «a.go» no está en «data.gob».
func whole(s string) string {
	out := regexp.QuoteMeta(s)
	if wordByte(s[0]) {
		out = `\b` + out
	}
	if wordByte(s[len(s)-1]) {
		out += `\b`
	}
	return out
}

// names son lo que se busca: la ruta y el símbolo, sin su tipo («Server.fill» se escribe también «fill»).
func names(o Objetivo) []string {
	out := []string{o.Path}
	if symbol := o.Symbol[strings.LastIndexByte(o.Symbol, '.')+1:]; symbol != "" {
		out = append(out, symbol)
	}
	return out
}

// written es un nombre escrito como código: `Total`, `precios.Total()` o Total(. Suelto sería cualquier palabra.
func written(name string) string {
	q := regexp.QuoteMeta(name)
	return "`(?:[\\w.]+\\.)?" + q + "(?:\\(\\))?`|\\b" + q + "\\("
}

// nameMatcher reconoce los nombres como palabra entera y los de inside solo escritos como código.
func nameMatcher(names, inside []string) (*codesearch.Matcher, error) {
	alts := make([]string, 0, len(names)+len(inside))
	for _, n := range names {
		alts = append(alts, whole(n))
	}
	for _, n := range inside {
		alts = append(alts, written(n))
	}
	return codesearch.Compile(codesearch.Options{Pattern: strings.Join(alts, "|"), Regex: true, CaseSensitive: true})
}

// lineWith es la primera línea de text que nombra lo buscado, contada desde 1; 0 si ninguna.
func lineWith(m *codesearch.Matcher, text string) (int, string) {
	for i, line := range strings.Split(codesearch.Normalize(text), "\n") {
		if m.Re.MatchString(line) {
			return i + 1, strings.TrimSpace(line)
		}
	}
	return 0, ""
}

// docTitle es el primer encabezado de un documento, o su nombre.
func docTitle(file, content string) string {
	for line := range strings.Lines(content) {
		if t, ok := strings.CutPrefix(line, "# "); ok && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	return path.Base(file)
}

func (s *Service) documents() Proveedor {
	return Proveedor{Nombre: "documents", Buscar: func(ctx context.Context, c Consulta, _ []Fuente) ([]Fuente, error) {
		if c.Objetivo.Path == "" {
			return nil, nil
		}
		m, err := nameMatcher(names(c.Objetivo), c.Dentro)
		if err != nil { // una ruta que no cabe en una búsqueda
			return nil, ErrParcial
		}
		ctx = jigd.WithTrunk(rls.WithOrg(ctx, c.Project.OrgID), c.Objetivo.Trunk)
		out, errDocs := s.repoDocs(ctx, c, m)
		if errDocs != nil && !errors.Is(errDocs, ErrParcial) {
			return nil, errDocs
		}
		pages, err := s.wikiPages(ctx, c, m)
		if err == nil {
			err = errDocs
		}
		return append(out, pages...), err
	}}
}

func (s *Service) repoDocs(ctx context.Context, c Consulta, m *codesearch.Matcher) ([]Fuente, error) {
	if s.JD == nil || s.DB == nil {
		return nil, nil
	}
	p, o := c.Project, c.Objetivo
	tx := o.Tx
	if tx == 0 {
		root, err := s.JD.Tree(ctx, p.JigdProject, 0, "")
		if err != nil {
			return nil, err
		}
		tx = root.Tx
	}
	key := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	if o.Trunk != "" { // cada tronco tiene sus listas
		key += "|" + o.Trunk
	}
	snap, release, err := codesearch.Read(ctx, s.JD, p.ID, key, p.JigdProject, tx)
	if errors.Is(err, codesearch.ErrListTooBig) || errors.Is(err, codesearch.ErrListBusy) {
		return nil, ErrParcial
	}
	if err != nil {
		return nil, err
	}
	defer release()
	var files []codesearch.File
	for _, f := range snap.Files {
		if f.Path != o.Path && isDoc(f.Path) {
			files = append(files, f)
		}
	}
	slices.SortStableFunc(files, func(a, b codesearch.File) int { return int(int64(b.LastTx) - int64(a.LastTx)) })
	partial := len(files) > maxDocFiles
	files = files[:min(len(files), maxDocFiles)]
	res, err := codesearch.Search(ctx, codesearch.Request{Files: files, Matcher: m, Limit: docsWall,
		Engine: codesearch.EngineFor(s.JD, p.JigdProject, tx, o.Trunk, len(snap.Files))})
	if errors.Is(err, codesearch.ErrBusy) || errors.Is(err, codesearch.ErrQuota) || errors.Is(err, codesearch.ErrSearch) {
		return nil, ErrParcial
	}
	if err != nil {
		return nil, err
	}
	partial = partial || res.Cut || len(res.Files) > maxDocs
	hits := res.Files[:min(len(res.Files), maxDocs)]
	if len(hits) == 0 {
		return nil, partialIf(partial)
	}
	txs := make([]int64, len(hits))
	for i, h := range hits {
		txs[i] = int64(h.LastTx)
	}
	var dates map[int64]time.Time
	if o.Trunk == "" { // el índice de cambios es el de principal
		if dates, err = pairs[int64, time.Time](ctx, s.DB, `SELECT tx, landed_at FROM trunk_index WHERE project_id = $1 AND tx = ANY($2::bigint[])`, p.ID, txs); err != nil {
			return nil, err
		}
	}
	reading := ctx
	if o.Trunk != "" {
		reading = jigd.WithTrunk(ctx, o.Trunk)
	}
	out := make([]Fuente, 0, len(hits))
	for _, h := range hits { // como mucho maxDocs, y ninguno pasa de lo que el buscador mira
		// El texto se lee entero: con la línea recortada, media clave no la reconocería el tapado.
		data, _, err := s.JD.ReadFile(reading, p.JigdProject, tx, h.Path, codesearch.MaxFileBytes)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			partial = true
			continue
		}
		text := string(data)
		n, line := lineWith(m, text)
		f := Fuente{Clase: Doc, Relacion: MencionaNombre, Ref: h.Path, Titulo: docTitle(h.Path, text), Texto: line, Fecha: dates[int64(h.LastTx)]}
		e := enlaceweb.Enlace{Clase: enlaceweb.Archivo, Proyecto: c.Org + "/" + c.Slug, Ruta: h.Path, Tronco: o.Trunk, Cambio: strconv.FormatUint(tx, 10)}
		if n > 0 {
			e.Lineas = strconv.Itoa(n)
		}
		f.URL, _ = enlaceweb.Direccion("", e)
		// Un Markdown se enseña pintado, sin líneas: a la línea que lo nombra se llega en su código.
		if ext := strings.ToLower(path.Ext(h.Path)); n > 0 && (ext == ".md" || ext == ".markdown") {
			f.URL = strings.Replace(f.URL, "#", "?fuente=1#", 1)
		}
		out = append(out, f)
	}
	return out, partialIf(partial)
}

func partialIf(partial bool) error {
	if partial {
		return ErrParcial
	}
	return nil
}

// pairs lee una consulta de dos columnas como mapa.
func pairs[K comparable, V any](ctx context.Context, db DB, sql string, args ...any) (map[K]V, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[K]V{}
	for rows.Next() {
		var k K
		var v V
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

const pageTextsSQL = `SELECT p.slug, c.body, r.author_name FROM wiki_pages p
JOIN conv_comments c ON c.id = p.comment_id
JOIN wiki_revisions r ON r.page_id = p.id AND r.rev = p.rev
WHERE p.project_id = $1 AND p.slug = ANY($2::text[]) AND p.deleted_at IS NULL AND c.deleted_at IS NULL`

// wikiPages busca con la búsqueda de la wiki (sin páginas ocultas ni borradas) y deja las que lo nombran tal cual.
func (s *Service) wikiPages(ctx context.Context, c Consulta, m *codesearch.Matcher) ([]Fuente, error) {
	if s.Q == nil || s.DB == nil || c.Project.WikiOff {
		return nil, nil
	}
	partial := false
	var hits []store.SearchWikiPagesRow
	var slugs []string
	for _, name := range append(names(c.Objetivo), c.Dentro...) {
		patterns, first := wiki.Terms(`"` + name + `"`)
		if len(name) < 2 || len(patterns) == 0 {
			continue
		}
		rows, err := s.Q.SearchWikiPages(ctx, store.SearchWikiPagesParams{ProjectID: c.Project.ID, Patterns: patterns, First: first, WithHidden: false})
		if err != nil {
			return nil, err
		}
		partial = partial || len(rows) == 50 // el tope de la consulta
		for _, r := range rows {
			if !slices.Contains(slugs, r.Slug) {
				slugs, hits = append(slugs, r.Slug), append(hits, r)
			}
		}
	}
	if len(hits) == 0 {
		return nil, partialIf(partial)
	}
	rows, err := s.DB.Query(ctx, pageTextsSQL, c.Project.ID, slugs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	texts := map[string][2]string{} // texto y autor
	for rows.Next() {
		var slug, body, author string
		if err := rows.Scan(&slug, &body, &author); err != nil {
			return nil, err
		}
		texts[slug] = [2]string{body, author}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(hits, func(a, b store.SearchWikiPagesRow) int { return b.UpdatedAt.Time.Compare(a.UpdatedAt.Time) })
	var out []Fuente
	for _, h := range hits {
		t, ok := texts[h.Slug]
		n, line := lineWith(m, t[0])
		if !ok || n == 0 && !m.Re.MatchString(h.Title) { // la búsqueda no distingue mayúsculas ni palabra entera
			continue
		}
		if len(out) == maxPages {
			partial = true
			break
		}
		f := Fuente{Clase: Wiki, Relacion: MencionaNombre, Ref: h.Slug, Titulo: h.Title, Texto: line, Autor: t[1], Fecha: h.UpdatedAt.Time}
		f.URL, _ = enlaceweb.Direccion("", enlaceweb.Enlace{Clase: enlaceweb.Pagina, Proyecto: c.Org + "/" + c.Slug, ID: h.Slug})
		out = append(out, f)
	}
	return out, partialIf(partial)
}
