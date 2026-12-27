package fuentes

// Issues, propuestas, discusiones e hilos de cambios: los que citan las líneas (internal/enlaceslineas) y los enlazados con los
// cambios ya encontrados. Lo apagado, lo oculto, lo borrado y lo de un proyecto que quien pregunta no lee se quita antes de
// contar: tampoco sale en Parcial.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/enlaceslineas"
	"jighub/internal/enlaceweb"
	"jighub/internal/highlight"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	maxLinked    = 20   // issues, propuestas y discusiones enlazados con los cambios
	maxLinkedTxs = 100  // cambios cuyos enlaces se miran
	maxLinkRows  = 500  // enlaces que se leen
	maxBody      = 4000 // caracteres de cada texto; Reunir tapa y recorta
)

// visibleRef deja fuera la cita escrita en un comentario borrado, sin enviar u oculto.
const visibleRef = `(r.comment_id IS NULL OR EXISTS (SELECT 1 FROM conv_comments cc WHERE cc.id = r.comment_id
    AND cc.deleted_at IS NULL AND cc.pending_by IS NULL
    AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = cc.id AND m.kind = 'hidden')))`

// Los enlaces de unos cambios, en los dos sentidos: lo que nombra su motivo o su conversación, lo que los nombra, lo puesto a
// mano y la propuesta que entró como ellos. Primero lo del propio proyecto. $2 y $3 son los mismos @N, como texto y número.
const linkedSQL = `SELECT x.project_id, x.kind, x.key FROM (
  SELECT r.target_project_id AS project_id, r.target_kind AS kind, r.target_key AS key FROM conv_refs r
    WHERE r.project_id = $1 AND r.source_kind = 'land' AND r.source_key = ANY($2::text[]) AND r.target_kind = 'issue' AND ` + visibleRef + `
  UNION
  SELECT r.project_id, r.source_kind, r.source_key FROM conv_refs r
    WHERE r.target_project_id = $1 AND r.target_kind = 'land' AND r.target_key = ANY($2::text[]) AND ` + visibleRef + `
  UNION
  SELECT l.issue_project_id, 'issue', l.issue_number::text FROM issue_land_links l WHERE l.project_id = $1 AND l.tx = ANY($3::bigint[])
  UNION
  SELECT target_project_id, target_kind, target_key FROM conv_links WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = ANY($2::text[])
  UNION
  SELECT project_id, subject_kind, subject_key FROM conv_links WHERE target_project_id = $1 AND target_kind = 'land' AND target_key = ANY($2::text[])
  UNION
  SELECT project_id, 'proposal', number::text FROM proposals WHERE project_id = $1 AND trunk = 'principal' AND merged_tx = ANY($3::bigint[])
) x
WHERE x.kind IN ('issue', 'proposal', 'discussion')
ORDER BY x.project_id <> $1, x.project_id, x.kind, x.key
LIMIT $4`

// La ficha de cada issue, propuesta o discusión. «#N» es un issue o una propuesta (comparten número). $4 y $5: issues y
// discusiones encendidos.
const itemsSQL = `SELECT t.kind, t.number, t.title, t.author_name, t.created_at, coalesce(left(c.body, $6), '')
FROM unnest($2::text[], $3::int[]) AS r(kind, number)
JOIN LATERAL (
  SELECT 'issue'::text AS kind, i.number, i.title, i.author_name, i.created_at FROM issues i
    WHERE $4::boolean AND r.kind <> 'discussion' AND i.project_id = $1 AND i.number = r.number
  UNION ALL
  SELECT 'proposal', p.number, p.title, p.author_name, p.created_at FROM proposals p
    WHERE r.kind <> 'discussion' AND p.project_id = $1 AND p.number = r.number
  UNION ALL
  SELECT 'discussion', d.number, d.title, d.author_name, d.created_at FROM discussions d
    WHERE $5::boolean AND r.kind = 'discussion' AND d.project_id = $1 AND d.number = r.number AND NOT d.hidden
) t ON true
LEFT JOIN conv_comments c ON c.project_id = $1 AND c.subject_kind = t.kind AND c.subject_key = t.number::text AND c.role = 'description'
  AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')`

const threadTextsSQL = `SELECT id, left(body, $3), created_at FROM conv_comments WHERE project_id = $1 AND id = ANY($2::uuid[])`

// itemRef nombra un issue o propuesta ("item") o una discusión.
type itemRef struct {
	kind   string
	number int
}

func refOf(kind string, number int) itemRef {
	if kind != enlaceslineas.Discussion {
		kind = "item"
	}
	return itemRef{kind, number}
}

type item struct {
	kind, title, author, body string
	number                    int
	date                      time.Time
}

// fuente es la ficha como fuente; p es su proyecto, que puede no ser el preguntado.
func (it item) fuente(c Consulta, p store.Project, r Relacion) Fuente {
	f := Fuente{Clase: Issue, Relacion: r, Ref: "#" + strconv.Itoa(it.number), Titulo: it.title, Texto: strings.TrimSpace(it.body),
		Autor: it.author, Fecha: it.date}
	web := enlaceweb.Issue
	switch it.kind {
	case enlaceslineas.Proposal:
		f.Clase, web = Propuesta, enlaceweb.Propuesta
	case enlaceslineas.Discussion:
		f.Clase, web = Discusion, enlaceweb.Discusion
	}
	slug := c.Slug
	if p.ID != c.Project.ID {
		slug = p.Slug
		f.Ref = p.Slug + f.Ref
	}
	f.URL, _ = enlaceweb.Direccion("", enlaceweb.Enlace{Clase: web, Proyecto: c.Org + "/" + slug, ID: strconv.Itoa(it.number)})
	return f
}

// items lee las fichas de refs en p, sin las de una sección apagada ni las discusiones ocultas.
func (s *Service) items(ctx context.Context, p store.Project, refs []itemRef) (map[itemRef]item, error) {
	out := map[itemRef]item{}
	if len(refs) == 0 {
		return out, nil
	}
	kinds, numbers := make([]string, len(refs)), make([]int32, len(refs))
	for i, r := range refs {
		kinds[i], numbers[i] = r.kind, int32(r.number)
	}
	rows, err := s.DB.Query(ctx, itemsSQL, p.ID, kinds, numbers, !p.IssuesOff, p.DiscussionsOn, maxBody)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.kind, &it.number, &it.title, &it.author, &it.date, &it.body); err != nil {
			return nil, err
		}
		out[refOf(it.kind, it.number)] = it
	}
	return out, rows.Err()
}

func (s *Service) conversations() Proveedor {
	return Proveedor{Nombre: "conversations", Buscar: func(ctx context.Context, c Consulta, found []Fuente) ([]Fuente, error) {
		if s.DB == nil {
			return nil, nil
		}
		ctx = jigd.WithTrunk(rls.WithOrg(ctx, c.Project.OrgID), c.Objetivo.Trunk)
		out, moreCited, err := s.cited(ctx, c)
		if err != nil {
			return nil, err
		}
		linked, moreLinked, err := s.linked(ctx, c, found)
		if err != nil {
			return out, err
		}
		out = append(out, linked...)
		if moreCited || moreLinked {
			return out, ErrParcial
		}
		return out, nil
	}}
}

// textLines son las líneas de un archivo de texto contadas como en la web; false si no se puede seguir en él.
func textLines(data []byte) ([]string, bool) {
	if len(data) > enlaceslineas.MaxFile || !utf8.Valid(data) || strings.IndexByte(string(data[:min(len(data), 8192)]), 0) >= 0 {
		return nil, false
	}
	return strings.Split(highlight.Normalize(data), "\n"), true
}

// cited son las conversaciones abiertas que enlazan líneas del archivo (las preguntadas, si se preguntó por unas).
func (s *Service) cited(ctx context.Context, c Consulta) (out []Fuente, more bool, err error) {
	o := c.Objetivo
	talks, more, err := enlaceslineas.Find(ctx, s.DB, enlaceslineas.File{Project: c.Project.ID, Org: c.Org, Slug: c.Slug, Trunk: o.Trunk,
		Path: o.Path, Former: c.Former, Issues: !c.Project.IssuesOff, Discussions: c.Project.DiscussionsOn})
	if err != nil || len(talks) == 0 {
		return nil, more, err
	}
	if s.JD != nil {
		read := func(ctx context.Context, tx uint64, path string) ([]string, uint64, bool) {
			data, info, err := s.JD.ReadFile(ctx, c.Project.JigdProject, tx, path, enlaceslineas.MaxFile+1)
			if err != nil {
				return nil, 0, false
			}
			lines, ok := textLines(data)
			return lines, info.Tx, ok
		}
		if now, tx, ok := read(ctx, o.Tx, o.Path); ok {
			enlaceslineas.Locate(ctx, talks, tx, now, func(ctx context.Context, old uint64, was string) ([]string, bool) {
				lines, _, ok := read(ctx, old, cmp.Or(was, o.Path))
				return lines, ok
			})
		}
	}
	talks = enlaceslineas.Near(talks, o.From, o.To)

	var refs []itemRef
	var threads []uuid.UUID
	for _, t := range talks {
		if t.Kind != enlaceslineas.Change {
			refs = append(refs, refOf(t.Kind, t.Number))
		} else if id, err := uuid.Parse(t.Thread); err == nil {
			threads = append(threads, id)
		}
	}
	items, err := s.items(ctx, c.Project, refs)
	if err != nil {
		return nil, more, err
	}
	texts, err := s.threadTexts(ctx, c.Project.ID, threads)
	if err != nil {
		return nil, more, err
	}
	seen := map[string]int{} // los hilos de un mismo cambio van en una sola fuente
	for _, t := range talks {
		var f Fuente
		if t.Kind == enlaceslineas.Change {
			text := texts[t.Thread]
			ref := "@" + strconv.Itoa(t.Number)
			if i, ok := seen[ref]; ok {
				out[i].Texto += "\n—\n" + text.body
				continue
			}
			seen[ref] = len(out)
			f = Fuente{Clase: Hilo, Relacion: CitaLineas, Ref: ref, Titulo: t.Title, Texto: text.body, Autor: t.Author, Fecha: text.date}
			f.URL = changeURL(c.Org, c.Slug, o.Trunk, uint64(t.Number)) + "#c-" + t.Thread
		} else {
			it, ok := items[refOf(t.Kind, t.Number)]
			if !ok {
				continue
			}
			f = it.fuente(c, c.Project, CitaLineas)
		}
		f.From, f.To = t.NowFrom, t.NowTo
		out = append(out, f)
	}
	return out, more, nil
}

func (s *Service) threadTexts(ctx context.Context, project uuid.UUID, ids []uuid.UUID) (map[string]item, error) {
	out := map[string]item{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, threadTextsSQL, project, ids, maxBody)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var it item
		if err := rows.Scan(&id, &it.body, &it.date); err != nil {
			return nil, err
		}
		out[id.String()] = it
	}
	return out, rows.Err()
}

// foundTxs son los @N de los cambios ya encontrados.
func foundTxs(found []Fuente) (keys []string, txs []int64) {
	for _, f := range found {
		n, err := strconv.ParseInt(strings.TrimPrefix(f.Ref, "@"), 10, 64)
		if f.Clase != Cambio || err != nil || n < 1 || slices.Contains(txs, n) || len(txs) == maxLinkedTxs {
			continue
		}
		keys, txs = append(keys, strconv.FormatInt(n, 10)), append(txs, n)
	}
	return keys, txs
}

// readableProject es otro proyecto de la organización que quien pregunta puede leer. Los de otra organización no salen.
func (s *Service) readableProject(ctx context.Context, c Consulta, id uuid.UUID) (store.Project, bool, error) {
	if s.Q == nil {
		return store.Project{}, false, nil
	}
	p, err := s.Q.GetProjectByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	ok := p.OrgID == c.Project.OrgID && p.JigdDoubtMs == nil && authz.New(s.Q).Can(ctx, c.Viewer, authz.ProjectRead, authz.ProjectRes(p))
	return p, ok, nil
}

// linked son los issues, propuestas y discusiones enlazados con los cambios ya encontrados.
func (s *Service) linked(ctx context.Context, c Consulta, found []Fuente) (out []Fuente, more bool, err error) {
	if c.Objetivo.From > 0 { // lo enlazado con un cambio que no pasó por las líneas preguntadas no las explica
		found = slices.DeleteFunc(slices.Clone(found), func(f Fuente) bool { return !f.Tramo })
	}
	keys, txs := foundTxs(found)
	if len(txs) == 0 || c.Objetivo.Trunk != "" { // en otro tronco esos números son otros cambios
		return nil, false, nil
	}
	rows, err := s.DB.Query(ctx, linkedSQL, c.Project.ID, keys, txs, maxLinkRows)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	refs := map[uuid.UUID][]itemRef{}
	var projects []uuid.UUID
	for rows.Next() {
		var project uuid.UUID
		var kind, key string
		if err := rows.Scan(&project, &kind, &key); err != nil {
			return nil, false, err
		}
		n, err := strconv.ParseInt(key, 10, 32)
		if err != nil || n < 1 {
			continue
		}
		if _, ok := refs[project]; !ok {
			projects = append(projects, project)
		}
		if r := refOf(kind, int(n)); !slices.Contains(refs[project], r) {
			refs[project] = append(refs[project], r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	for _, id := range projects {
		p, ok := c.Project, true
		if id != c.Project.ID {
			if p, ok, err = s.readableProject(ctx, c, id); err != nil {
				return nil, false, err
			}
		}
		if !ok {
			continue
		}
		items, err := s.items(ctx, p, refs[id])
		if err != nil {
			return nil, false, err
		}
		for _, r := range refs[id] {
			if it, ok := items[r]; ok {
				f := it.fuente(c, p, EnlazadoDeSuCambio)
				if p.ID != c.Project.ID { // Reunir tapa según el proyecto preguntado; lo de otro se tapa según el suyo
					f.Titulo, f.Texto, f.Autor = tapado.Para(ctx, p.ID, f.Titulo), tapado.Para(ctx, p.ID, f.Texto), tapado.Para(ctx, p.ID, f.Autor)
				}
				out = append(out, f)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Fuente) int { return b.Fecha.Compare(a.Fecha) })
	if len(out) > maxLinked {
		return out[:maxLinked], true, nil
	}
	return out, false, nil
}
