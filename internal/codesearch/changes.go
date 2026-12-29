package codesearch

// Buscar en los motivos de los cambios (@N): el de un proyecto y el de todos los que quien busca puede leer
// (docs/diseno/BUSCAR-CAMBIOS.md). Lee trunk_index, el índice del tronco; no pide nada a jig.
//
// Gasta el hueco y la cuota de una búsqueda normal. Como la búsqueda de código entre proyectos, qué proyectos se miran sale de
// la lista de visibles antes de leer nada.

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Topes de la búsqueda de cambios entre proyectos; son variables para las pruebas.
var (
	// ChangesWall es lo que dura como mucho una tanda.
	ChangesWall = 5 * time.Second
	// ChangeWindow es cuántos @N hacia atrás se miran de cada proyecto.
	ChangeWindow int64 = 20_000
)

const (
	changeRows     = 10 // cambios por proyecto
	changeRowsOne  = 50 // si se pidió un solo proyecto
	maxChangeTerms = 10
	maxChangeQuery = 300  // bytes
	maxMotive      = 500  // caracteres del motivo que se devuelven
	maxCutSecret   = 1024 // lo que se lee de más: una clave partida por el recorte no se reconocería
)

// ChangeFilter es lo que se pide a los cambios de un tronco.
type ChangeFilter struct {
	Words, Not        []string // en minúsculas y sin tildes: todas tienen que estar, o ninguna
	Tasks             []string // trozos del nombre de la tarea
	Agents, NotAgents []string // en minúsculas
	People, NotPeople []string // en minúsculas: la persona detrás del cambio, como la dice jig
	Kind              string   // "" | land | revert | import
	Since, Until      time.Time
	Before            int64 // antes:@N, sin incluirlo; 0: desde la punta
	// Under deja solo los que tocaron ese archivo o algo dentro de esa carpeta (ruta:, solo entre proyectos: en el Tronco va
	// en su campo). Sale del índice de rutas.
	Under string
}

// Active dice si hay algo que filtrar.
func (f ChangeFilter) Active() bool {
	return len(f.Words)+len(f.Not)+len(f.Tasks)+len(f.Agents)+len(f.NotAgents)+len(f.People)+len(f.NotPeople) > 0 || f.Kind != "" ||
		!f.Since.IsZero() || !f.Until.IsZero() || f.Before > 0 || f.Under != ""
}

var foldAccents = strings.NewReplacer("á", "a", "à", "a", "ä", "a", "é", "e", "è", "e", "ë", "e", "í", "i", "ì", "i", "ï", "i",
	"ó", "o", "ò", "o", "ö", "o", "ú", "u", "ù", "u", "ü", "u", "ñ", "n")

// foldChange pasa a minúsculas y sin tildes, igual que la consulta de changesSQL.
func foldChange(s string) string { return foldAccents.Replace(strings.ToLower(s)) }

var changeKinds = map[string]string{
	"land": "land", "cambio": "land",
	"revert": "revert", "reversion": "revert",
	"import": "import", "importacion": "import",
}

var changeKeys = map[string]string{
	"agente": "agente", "agent": "agente", "persona": "persona", "human": "persona", "tarea": "tarea", "task": "tarea", "tipo": "tipo", "type": "tipo",
	"desde": "desde", "since": "desde", "hasta": "hasta", "until": "hasta", "antes": "antes", "before": "antes",
}

// ParseChanges lee la consulta. Una clave que no se conoce («fix:») es texto. Los errores son *QueryError.
func ParseChanges(raw string) (ChangeFilter, error) {
	var f ChangeFilter
	if len(raw) > maxChangeQuery {
		return f, NuevoQueryError(textos.CodigoBuscaQueryLong.T, textos.CodigoBuscaMax300)
	}
	terms := 0
	for rest := strings.TrimLeft(raw, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
		tok, after := nextToken(rest)
		rest = after
		body, neg := tok, false
		if len(tok) > 1 && tok[0] == '-' {
			body, neg = tok[1:], true
		}
		key, val, found := strings.Cut(body, ":")
		if found && val != "" {
			switch strings.ToLower(key) {
			case "etiqueta", "label":
				return f, NuevoQueryError(textos.CodigoBuscaLabelTrunk.T, idioma.Texto{})
			case "ruta", "path":
				return f, NuevoQueryError(textos.CodigoBuscaPathNotHere.T, textos.CodigoBuscaPathField)
			}
		}
		key = changeKeys[strings.ToLower(key)]
		val = strings.TrimSpace(strings.Trim(val, `"`))
		if found && key != "" && val != "" {
			if neg && key != "agente" && key != "persona" {
				return f, NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaNoExclude.T(ctx, key) }, textos.CodigoBuscaOnlyExclude)
			}
			switch key {
			case "agente":
				terms++
				if neg {
					f.NotAgents = append(f.NotAgents, strings.ToLower(val))
				} else {
					f.Agents = append(f.Agents, strings.ToLower(val))
				}
			case "persona":
				terms++
				if neg {
					f.NotPeople = append(f.NotPeople, strings.ToLower(val))
				} else {
					f.People = append(f.People, strings.ToLower(val))
				}
			case "tarea":
				terms++
				f.Tasks = append(f.Tasks, foldChange(val))
			case "tipo":
				if f.Kind = changeKinds[foldChange(val)]; f.Kind == "" {
					return f, NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaBadType.T(ctx, val) }, textos.CodigoBuscaTypes)
				}
			case "desde", "hasta":
				day, err := time.Parse(time.DateOnly, val)
				if err != nil || day.Year() < 1970 || day.Year() > 9999 {
					return f, NuevoQueryError(func(ctx context.Context) string { return textos.CodigoBuscaWantsDate.T(ctx, key) }, idioma.Texto{})
				}
				if key == "desde" {
					f.Since = day
				} else {
					f.Until = day.AddDate(0, 0, 1) // el día entero
				}
			case "antes":
				n, err := strconv.ParseInt(strings.TrimPrefix(val, "@"), 10, 64)
				if err != nil || n < 1 {
					return f, NuevoQueryError(textos.CodigoBuscaWantsChange.T, idioma.Texto{})
				}
				f.Before = n
			}
			continue
		}
		word := foldChange(strings.TrimSpace(strings.Trim(body, `"`)))
		if word == "" {
			continue
		}
		terms++
		if neg {
			f.Not = append(f.Not, word)
		} else {
			f.Words = append(f.Words, word)
		}
	}
	if terms > maxChangeTerms {
		return f, NuevoQueryError(textos.CodigoBuscaTooManyTerms.T, textos.CodigoBuscaTenTerms)
	}
	return f, nil
}

// Change es un cambio del tronco hallado.
type Change struct {
	Tx       int64
	Kind     string
	RevertOf *int64
	Agent    string
	Motive   string
	Task     string
	At       time.Time
	InNotes  bool // alguna palabra buscada no está en el motivo ni en la tarea: está en las notas largas
	Declared bool // subido con jig desde otro jig: Kind dice si es cambio o reversión
}

// Lo subido con jig se guarda como `import`: se busca por lo que es, y su aviso de motivo sin publicar no cuenta como texto.
const (
	searchedKind   = `CASE WHEN declared_at IS NULL THEN kind WHEN of_tx IS NULL THEN 'land' ELSE 'revert' END`
	searchedMotive = `CASE WHEN declared_at IS NOT NULL AND motive = 'motivo no publicado' THEN '' ELSE motive END` // idioma: no
)

// proposedBy son los @N unidos desde una propuesta de alguien de la lista que le sigue: agente: y -agente: cuentan a quien
// propuso además de a quien unió.
const proposedBy = `SELECT pr.merged_tx FROM proposals pr
    WHERE pr.project_id = $1 AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL AND lower(pr.author_name) = ANY`

// Las listas van siempre como arreglos, nunca NULL: `LIKE ALL` de una vacía es cierto y `LIKE ANY`, falso.
const changesSQL = `SELECT i.tx, ` + searchedKind + `, of_tx, agent, left(motive, $15), task, landed_at,
  cardinality($9::text[]) > 0 AND NOT (translate(lower(` + searchedMotive + ` || ' ' || task), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL($9::text[])),
  declared_at IS NOT NULL
FROM trunk_index i LEFT JOIN trunk_notes n ON n.project_id = i.project_id AND n.tx = i.tx
WHERE i.project_id = $1 AND i.tx > $2 AND i.tx < $3
  AND ($4::text = '' OR ` + searchedKind + ` = $4)
  AND (cardinality($5::text[]) = 0 OR lower(agent) = ANY($5::text[]) OR (declared_at IS NULL AND i.tx IN (` + proposedBy + `($5::text[]))))
  AND NOT (lower(agent) = ANY($6::text[]) OR (declared_at IS NULL AND i.tx IN (` + proposedBy + `($6::text[]))))
  AND ($7::timestamptz IS NULL OR landed_at >= $7)
  AND ($8::timestamptz IS NULL OR landed_at < $8)
  AND translate(lower(` + searchedMotive + ` || ' ' || task || ' ' || coalesce(n.notes, '')), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL($9::text[])
  AND NOT (translate(lower(` + searchedMotive + ` || ' ' || task || ' ' || coalesce(n.notes, '')), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ANY($10::text[]))
  AND translate(lower(task), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL($11::text[])
  AND (NOT $12::boolean OR i.tx = ANY($13::bigint[]))
  AND (cardinality($16::text[]) = 0 OR lower(coalesce(human, '')) = ANY($16::text[]))
  AND NOT (lower(coalesce(human, '')) = ANY($17::text[]))
  AND ($18::text = '' OR EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = i.project_id AND t.tx = i.tx AND (t.path = $18 OR starts_with(t.path, $18 || '/'))))
ORDER BY i.tx DESC
LIMIT $14`

// likeContains arma los patrones de `LIKE` «lleva esto».
func likeContains(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = "%" + likeEscape(w) + "%"
	}
	return out
}

// ProjectChanges devuelve los cambios de un proyecto que cumplen f, del más nuevo al más viejo, con after < tx < before
// (before 0: sin tope). only, si no es nil, los limita a esos @N. El proyecto ya está autorizado y ctx lleva su organización.
func ProjectChanges(ctx context.Context, db DB, project uuid.UUID, f ChangeFilter, after, before int64, only []int64, limit int) ([]Change, error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	var since, until *time.Time
	if !f.Since.IsZero() {
		since = &f.Since
	}
	if !f.Until.IsZero() {
		until = &f.Until
	}
	restrict := only != nil
	if only == nil {
		only = []int64{}
	}
	rows, err := db.Query(ctx, changesSQL, project, after, before, f.Kind, append([]string{}, f.Agents...), append([]string{}, f.NotAgents...),
		since, until, likeContains(f.Words), likeContains(f.Not), likeContains(f.Tasks), restrict, only, limit, maxMotive+maxCutSecret,
		append([]string{}, f.People...), append([]string{}, f.NotPeople...), f.Under)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var at *time.Time
		if err := rows.Scan(&c.Tx, &c.Kind, &c.RevertOf, &c.Agent, &c.Motive, &c.Task, &at, &c.InNotes, &c.Declared); err != nil {
			return nil, err
		}
		if at != nil {
			c.At = *at
		}
		c.Motive, c.Task = cutRunes(tapado.Para(ctx, project, c.Motive), maxMotive), tapado.Para(ctx, project, c.Task)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ProjectChangeHits es lo hallado en un proyecto.
type ProjectChangeHits struct {
	Target
	Changes []Change
	Older   int64 // con antes:@Older se sigue hacia atrás; 0: no queda nada
	// pathsUpTo: buscando con ruta:, el índice de rutas va atrasado y solo se miró hasta este @N.
	pathsUpTo int64
}

// ChangesAcross es el resultado de una tanda. Todas sus cifras son de proyectos que quien busca puede leer.
type ChangesAcross struct {
	Hits       []ProjectChangeHits
	Unsearched []Unsearched
	Searched   int    // proyectos en los que se buscó
	Projects   int    // proyectos de esta tanda
	Matches    int    // cambios devueltos
	Next       string // para seguir: el «organización/nombre» del último dado por mirado; "" si no quedan
	Stopped    string // StopTime si no se llegó a todos los de la tanda
	Elapsed    time.Duration
}

// ChangesEverywhere busca en los motivos de los proyectos que actor puede leer. Los errores de la consulta son *QueryError;
// los del servidor, ErrBusy, ErrQuota o el que sea.
func ChangesEverywhere(ctx context.Context, az *authz.Authorizer, q store.Querier, db DB, actor authz.Actor, raw, after string) (ChangesAcross, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2*maxChangeQuery {
		return ChangesAcross{}, NuevoQueryError(textos.CodigoBuscaQueryLong.T, idioma.Texto{})
	}
	rest, rng := SplitRange(raw)
	if len(after) <= maxAfter {
		rng.After = after
	}
	rest, under, err := splitPath(rest)
	if err != nil {
		return ChangesAcross{}, err
	}
	f, err := ParseChanges(rest)
	f.Under = under
	switch {
	case err != nil:
		return ChangesAcross{}, err
	case !f.Active():
		return ChangesAcross{}, NuevoQueryError(textos.CodigoBuscaNothingToFind.T, textos.CodigoBuscaMotiveHint)
	case f.Before > 0 && rng.Project == "":
		return ChangesAcross{}, NuevoQueryError(textos.CodigoBuscaBeforeProject.T, textos.CodigoBuscaOwnChanges)
	}
	done, err := turn(ctx)
	if err != nil {
		return ChangesAcross{}, err
	}
	defer done()
	targets, more, err := Targets(ctx, az, q, actor, rng, GlobalProjects)
	if err != nil {
		return ChangesAcross{}, err
	}
	rows := changeRows
	if rng.Project != "" {
		rows = changeRowsOne
	}
	start := time.Now()
	wall, cancel := context.WithDeadline(ctx, start.Add(ChangesWall))
	defer cancel()
	res := ChangesAcross{Projects: len(targets)}
	last := ""
	for i, t := range targets {
		// Del primero siempre se dice algo: si no, seguir desde aquí no avanzaría.
		if i > 0 && wall.Err() != nil {
			res.Stopped, res.Next, res.Elapsed = StopTime, last, time.Since(start)
			return res, nil
		}
		hits, why, err := changesIn(wall, db, t, f, rows)
		switch {
		case ctx.Err() != nil:
			return res, ctx.Err()
		case err != nil && wall.Err() != nil:
			if i > 0 { // otra tanda le da el plazo entero
				res.Stopped, res.Next, res.Elapsed = StopTime, last, time.Since(start)
				return res, nil
			}
			why = textos.CodigoBuscaSlowTrunk
		case err != nil:
			slog.Warn("búsqueda de cambios: no se pudo leer", "proyecto", t.Name(), "error", err)
			why = textos.CodigoBuscaUnreadable
		}
		last = t.Name()
		if why != (idioma.Texto{}) {
			res.Unsearched = append(res.Unsearched, unsearched(t, why))
			continue
		}
		if hits.pathsUpTo > 0 {
			upTo := strconv.FormatInt(hits.pathsUpTo, 10)
			res.Unsearched = append(res.Unsearched, Unsearched{Target: t, Why: textos.CodigoBuscaPathsBehind.T(ctxES, upTo), en: textos.CodigoBuscaPathsBehind.T(ctxEN, upTo)})
		}
		res.Searched++
		res.Matches += len(hits.Changes)
		if len(hits.Changes) > 0 || hits.Older > 0 {
			res.Hits = append(res.Hits, hits)
		}
	}
	if more {
		res.Next = last
	}
	res.Elapsed = time.Since(start)
	return res, nil
}

// changesIn busca en un proyecto ya autorizado. why dice por qué no se miró.
func changesIn(ctx context.Context, db DB, t Target, f ChangeFilter, limit int) (ProjectChangeHits, idioma.Texto, error) {
	h := ProjectChangeHits{Target: t}
	p := t.Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto
		return h, textos.CodigoBuscaNotLinked, nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	var tip, touch int64
	err := db.QueryRow(ctx, `SELECT indexed_tip, touch_tip FROM trunk_index_state WHERE project_id = $1`, p.ID).Scan(&tip, &touch)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, textos.CodigoBuscaNoHistory, nil
	}
	if err != nil {
		return h, idioma.Texto{}, err
	}
	if f.Under != "" && touch < tip { // más allá, «no tocó esa ruta» sería mentira
		if touch == 0 {
			return h, textos.CodigoBuscaNoPaths, nil
		}
		tip, h.pathsUpTo = touch, touch
	}
	high := tip + 1
	if f.Before > 0 && f.Before < high {
		high = f.Before
	}
	low := max(high-1-ChangeWindow, 0)
	found, err := ProjectChanges(ctx, db, p.ID, f, low, high, nil, limit+1)
	if err != nil {
		return h, idioma.Texto{}, err
	}
	switch {
	case len(found) > limit:
		found = found[:limit]
		h.Older = found[limit-1].Tx
	case low > 0:
		h.Older = low + 1
	}
	h.Changes = found
	return h, idioma.Texto{}, nil
}

// splitPath aparta ruta: de la consulta entre proyectos: un archivo o una carpeta, sin comodines.
func splitPath(raw string) (rest, under string, err error) {
	var keep []string
	for left := strings.TrimLeft(raw, " \t"); left != ""; left = strings.TrimLeft(left, " \t") {
		tok, after := nextToken(left)
		left = after
		key, val, found := strings.Cut(tok, ":")
		if k := strings.ToLower(key); !found || val == "" || (k != "ruta" && k != "path") {
			keep = append(keep, tok)
			continue
		}
		val = strings.Trim(strings.Trim(val, `"`), "/")
		val = strings.TrimSuffix(strings.TrimSuffix(val, "/**"), "/*")
		switch {
		case under != "":
			return "", "", NuevoQueryError(textos.CodigoBuscaOnePath.T, textos.CodigoBuscaEachFolder)
		case val == "" || strings.ContainsAny(val, "*?"):
			return "", "", NuevoQueryError(textos.CodigoBuscaPathPlain.T, textos.CodigoBuscaPathExample)
		}
		under = val
	}
	return strings.Join(keep, " "), under, nil
}

// cutRunes son los primeros n caracteres de s.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// likeEscape escapa lo que LIKE trata como comodín (la barra invertida es el escape por defecto de PostgreSQL).
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
