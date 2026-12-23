package web

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// La paleta ⌘K (web/src/islands/paleta.jsx) pide `/paleta?q=&en=org/proj&rec=…` desde cualquier pantalla y recibe grupos de
// opciones ya ordenados. `en` es el proyecto en el que se está y `rec`, lo visitado hace poco. Todo sale de
// authz.VisibleProjects (y, para las personas, de community.CanSeeProfile): de un proyecto que no se puede leer no se consulta
// nada, y por eso ni `en` ni `rec` pueden enseñar nada de más.

// PaletteItem es una opción de la paleta. Los nombres cortos son el contrato con la isla (islands/paleta.jsx).
type PaletteItem struct {
	T string `json:"t"`           // título
	S string `json:"s,omitempty"` // subtítulo
	H string `json:"h"`           // dirección
	I string `json:"i"`           // icono del sprite
	M bool   `json:"m,omitempty"` // el título va en fuente de código
	P int    `json:"p,omitempty"` // cuánto coincide (nameScore); la isla sube lo reciente
}

// PaletteGroup es un grupo de opciones. P es el de su mejor opción: ordena los grupos.
type PaletteGroup struct {
	K string        `json:"k"`
	T string        `json:"t"`
	P int           `json:"p"`
	N []PaletteItem `json:"n"`
}

const (
	paletteJump      = 200 // un atajo directo va siempre primero
	paletteElsewhere = 10  // lo de otro proyecto va después de lo parecido de este
	paletteLast      = -1  // «Buscar texto exacto»

	paletteMaxRecent     = 12
	paletteFileProjects  = 8 // en cuántos proyectos se buscan archivos fuera del actual
	paletteMaxFiles      = 8
	paletteGoToFiles     = 30 // «Ir a un archivo» (tecla t): solo archivos del proyecto en el que se está
	paletteMaxProjects   = 5
	paletteMaxPeople     = 4
	paletteMaxIssues     = 5
	paletteMaxChanges    = 4
	paletteMaxWiki       = 4
	paletteMaxCandidates = 40

	// Lo que se mira de la historia de cambios con cada tecla. La historia entera la busca /buscar.
	paletteRecentOwn      = 5000 // cambios del proyecto en el que se está
	paletteRecentOther    = 2000 // de cada uno de los demás
	paletteChangeProjects = 20   // en cuántos de los demás
)

// paletteCutNote se enseña cuando algún cambio pudo quedar sin mirar: lo que no sale no es que no exista.
const paletteCutNote = "Aquí solo se miran los cambios más recientes. Los anteriores salen al buscar dentro de cada proyecto."

type palette struct {
	s      *Server
	ctx    context.Context
	actor  authz.Actor
	viewer *store.User // nil: sin sesión
	q      paletteQuery
	raw    string
	refs   []ProjectRef // lo visible: primero lo reciente y después lo de actividad más nueva
	cur    *ProjectRef  // el proyecto en el que se está, si se puede leer
	st     Status
	state  map[uuid.UUID]store.PaletteIndexStateRow
	seen   []string // las entradas de `rec` que se pueden ver
	groups []PaletteGroup
	note   string
	cut    bool   // quedaron cambios sin mirar (paletteCutNote)
	only   bool   // «Ir a un archivo»: solo archivos del proyecto en el que se está
	trunk  string // con only, el tronco que se está mirando, si no es principal
}

func (s *Server) paletteJSON(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, logged := s.currentUser(r)
	var u *store.User
	if logged {
		u = &cu
	}
	v := r.URL.Query()
	raw := []rune(strings.TrimSpace(v.Get("q")))
	raw = raw[:min(len(raw), 100)]
	p := &palette{s: s, ctx: ctx, actor: actorOf(u), viewer: u, raw: string(raw), q: parsePaletteQuery(string(raw)), groups: []PaletteGroup{},
		only: v.Get("solo") == "archivos", trunk: v.Get("tronco")}
	recent := strings.Split(v.Get("rec"), ",")
	if err := p.load(v.Get("en"), recent[:min(len(recent), paletteMaxRecent)]); err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "no se pudieron leer los proyectos"})
		return
	}
	p.find()
	sort.SliceStable(p.groups, func(i, j int) bool { return p.groups[i].P > p.groups[j].P })
	s.writeJSON(w, http.StatusOK, map[string]any{"q": p.raw, "g": p.groups, "vis": p.seen, "nota": p.note})
}

// load lee lo que quien mira puede leer y lo ordena por reciente y por actividad.
func (p *palette) load(en string, recent []string) error {
	s := p.s
	visible, err := s.authz.VisibleProjects(p.ctx, p.actor)
	if err != nil {
		return err
	}
	orgs := map[uuid.UUID]store.Organization{s.org.ID: s.org}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, pr := range visible {
		org, ok := orgs[pr.OrgID]
		if !ok {
			if org, err = s.q.GetOrg(p.ctx, pr.OrgID); err != nil {
				return err
			}
			orgs[pr.OrgID] = org
		}
		p.refs = append(p.refs, ProjectRef{Org: org, Project: pr})
		ids = append(ids, pr.ID)
	}
	p.state = map[uuid.UUID]store.PaletteIndexStateRow{}
	rows, err := s.q.PaletteIndexState(p.ctx, ids)
	if err != nil {
		return err
	}
	for _, r := range rows {
		p.state[r.ProjectID] = r
	}
	order := map[string]int{} // base del proyecto -> puesto en lo reciente
	for i, base := range recent {
		if handle, ok := strings.CutPrefix(base, "/u/"); ok {
			if who, err := s.userByHandle(p.ctx, handle); err == nil && s.com.CanSeeProfile(p.ctx, p.actor, who) {
				p.seen = append(p.seen, base)
			}
			continue
		}
		order[base] = i + 1
	}
	rank := func(ref ProjectRef) int {
		if i, ok := order[ref.Base()]; ok {
			return i
		}
		return paletteMaxRecent + 1
	}
	sort.SliceStable(p.refs, func(i, j int) bool {
		a, b := rank(p.refs[i]), rank(p.refs[j])
		if a != b {
			return a < b
		}
		return p.state[p.refs[i].Project.ID].LastAt.Time.After(p.state[p.refs[j].Project.ID].LastAt.Time)
	})
	for i, ref := range p.refs {
		if _, ok := order[ref.Base()]; ok {
			p.seen = append(p.seen, ref.Base())
		}
		if "/"+en == ref.Base() {
			p.cur = &p.refs[i]
		}
	}
	if p.cur != nil {
		// La punta sale del índice, que el sondeo mantiene al día: teclear no le pregunta a jig. Solo un proyecto sin indexar lo hace.
		p.st = Status{Tip: uint64(p.state[p.cur.Project.ID].IndexedTip)}
		if p.st.Tip == 0 {
			if st, err := s.loadStatus(p.ctx, p.cur.Project); err == nil {
				p.st = st
			}
		}
	}
	return nil
}

func (p *palette) find() {
	switch {
	case p.only:
		p.goToFile()
	case p.raw == "":
		p.start()
	case p.q.people:
		p.people(paletteMaxPeople * 2)
		if len(p.groups) == 0 {
			p.note = "No hay nadie con ese nombre."
		}
	case p.q.symbols:
		if p.cur == nil {
			p.note = "Los símbolos se buscan dentro de un proyecto. Para un issue, escribe # y su número."
			return
		}
		p.symbols(p.q.text)
	case p.q.tx > 0 || p.q.issue > 0:
		p.numbers()
		if p.q.text != "" { // un número a secas también es texto
			p.byText()
		}
	default:
		p.byText()
	}
}

func (p *palette) add(k, title string, items []PaletteItem) {
	if len(items) == 0 {
		return
	}
	best := items[0].P
	for _, it := range items {
		best = max(best, it.P)
	}
	p.groups = append(p.groups, PaletteGroup{K: k, T: title, P: best, N: items})
}

// best deja las n mejores; a igualdad manda el orden en que llegaron.
func best(items []PaletteItem, n int) []PaletteItem {
	sort.SliceStable(items, func(i, j int) bool { return items[i].P > items[j].P })
	return items[:min(len(items), n)]
}

// others son los proyectos visibles menos el actual.
func (p *palette) others() []ProjectRef {
	out := make([]ProjectRef, 0, len(p.refs))
	for _, r := range p.refs {
		if p.cur == nil || r.Project.ID != p.cur.Project.ID {
			out = append(out, r)
		}
	}
	return out
}

// named son los proyectos que dice «proyecto» u «org/proyecto»: los que se llaman así o, si ninguno, los que empiezan así.
func (p *palette) named(name string) []ProjectRef {
	var exact, prefix []ProjectRef
	for _, r := range p.refs {
		full := strings.TrimPrefix(r.Base(), "/")
		switch {
		case strings.EqualFold(r.Project.Slug, name) || strings.EqualFold(full, name):
			exact = append(exact, r)
		case strings.HasPrefix(r.Project.Slug, name) || strings.HasPrefix(full, name):
			prefix = append(prefix, r)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return prefix
}

// fullName es el nombre de un proyecto en una opción: siempre con su organización.
func fullName(r ProjectRef) string { return ui.FullName(r.Org.Slug, r.Project.Slug) }

func refIDs(refs []ProjectRef) ([]uuid.UUID, map[uuid.UUID]ProjectRef) {
	ids := make([]uuid.UUID, len(refs))
	by := map[uuid.UUID]ProjectRef{}
	for i, r := range refs {
		ids[i] = r.Project.ID
		by[r.Project.ID] = r
	}
	return ids, by
}

// tip es la punta de un proyecto visible: la del actual o la indexada.
func (p *palette) tip(r ProjectRef) uint64 {
	if p.cur != nil && r.Project.ID == p.cur.Project.ID {
		return p.st.Tip
	}
	return uint64(p.state[r.Project.ID].IndexedTip)
}

// ---------- sin texto ----------

func (p *palette) start() {
	if p.cur == nil {
		p.add("proyectos", "Proyectos", p.projectItems(p.refs[:min(len(p.refs), 6)]))
		return
	}
	s, ctx, ref := p.s, p.ctx, *p.cur
	base := ref.Base()
	if rows, err := s.q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: ref.Project.ID, Tx: int64(p.st.Tip), Limit: 5}); err == nil {
		s.titleMotives(ctx, ref.Project.ID, motiveFields(rows, func(r *store.TrunkIndex) *string { return &r.Motive })...)
		var items []PaletteItem
		for _, r := range rows {
			items = append(items, PaletteItem{T: "@" + strconv.FormatInt(r.Tx, 10), S: r.Agent + ": " + r.Motive, H: txHref(base, uint64(r.Tx)), I: "tronco", M: true})
		}
		p.add("cambios", "Cambios recientes", items)
	}
	others := p.others()
	p.add("proyectos", "Otros proyectos", p.projectItems(others[:min(len(others), 4)]))
	if ags, err := s.q.ListAgentsByUse(ctx, store.ListAgentsByUseParams{ProjectID: ref.Project.ID, Limit: 4}); err == nil {
		var items []PaletteItem
		for _, a := range ags {
			items = append(items, PaletteItem{T: a.Agent, S: plural(int(a.Changes), "cambio", "cambios"), H: base + "/tronco?agente=" + escQuery(a.Agent), I: "enjambre"})
		}
		p.add("agentes", "Agentes", items)
	}
	if ts, err := s.q.ListTasksByUse(ctx, store.ListTasksByUseParams{ProjectID: ref.Project.ID, Limit: 4}); err == nil {
		var items []PaletteItem
		for _, t := range ts {
			items = append(items, PaletteItem{T: t.Task, S: plural(int(t.Changes), "cambio", "cambios"), H: base + "/buscar?q=" + escQuery("tarea:\""+t.Task+"\""), I: "list"})
		}
		p.add("tareas", "Tareas", items)
	}
	p.add("texto", "Buscar", []PaletteItem{textPaletteItem(base, "")})
}

func (p *palette) projectItems(refs []ProjectRef) []PaletteItem {
	items := make([]PaletteItem, 0, len(refs))
	for _, r := range refs {
		var sub []string
		if n := r.Project.Name; !strings.EqualFold(n, r.Project.Slug) {
			sub = append(sub, n)
		}
		if d := r.Project.Description; d != "" {
			sub = append(sub, d)
		}
		items = append(items, PaletteItem{T: fullName(r), S: strings.Join(sub, " · "), H: r.Base() + "/", I: "folders"})
	}
	return items
}

// ---------- atajos: @N, #N ----------

func (p *palette) numbers() {
	var targets []ProjectRef
	switch {
	case p.q.project != "":
		targets = p.named(p.q.project)
		targets = targets[:min(len(targets), 4)]
		if len(targets) == 0 {
			p.note = "No hay ningún proyecto «" + p.q.project + "» que puedas ver."
			return
		}
	case p.cur != nil:
		targets = []ProjectRef{*p.cur}
	}
	var jump []PaletteItem
	if len(targets) > 0 {
		ids, _ := refIDs(targets)
		var issueRows []store.PaletteIssuesRow
		if p.q.issue > 0 {
			issueRows, _ = p.s.q.PaletteIssues(p.ctx, store.PaletteIssuesParams{ProjectIds: ids, Number: int32(p.q.issue), Patterns: []string{}, MaxRows: int32(len(ids))})
		}
		for _, r := range targets {
			tip := p.tip(r)
			where := ""
			if p.q.project != "" {
				where = fullName(r) + " · "
			}
			if tx := p.q.tx; tx > 0 && tx <= tip {
				n := strconv.FormatUint(tx, 10)
				jump = append(jump, PaletteItem{T: "@" + n, S: where + "Abrir el cambio", H: txHref(r.Base(), tx), I: "corner-down-right", M: true, P: paletteJump},
					PaletteItem{T: "Código en @" + n, S: where + "Explorar el árbol en ese punto", H: codeLinks{Base: r.Base(), Tx: tx}.Tree(""), I: "folder", P: paletteJump - 2})
			}
			for _, i := range issueRows {
				if i.ProjectID == r.Project.ID {
					jump = append(jump, issueItem(r, where, i, paletteJump-1))
				}
			}
		}
	}
	p.add("saltar", "Ir a", jump)
	if p.q.project == "" {
		others := p.others()
		if p.q.issue > 0 {
			p.issues(others, int32(p.q.issue), []string{}, "")
		}
		if p.q.tx > 0 {
			p.changes(others, int64(p.q.tx), []string{})
		}
	}
	if len(p.groups) == 0 && p.q.text == "" {
		p.note = p.missingNote(targets)
	}
}

func (p *palette) missingNote(targets []ProjectRef) string {
	n := strconv.FormatUint(max(p.q.tx, p.q.issue), 10)
	if p.q.issue > 0 {
		return "No hay ningún issue #" + n + " que puedas ver."
	}
	if len(targets) == 1 {
		r := targets[0]
		tip := p.tip(r)
		return "@" + n + " todavía no existe: el tronco de " + fullName(r) + " va en @" + strconv.FormatUint(tip, 10) + "."
	}
	return "Ningún proyecto que puedas ver tiene un @" + n + "."
}

// ---------- por texto ----------

func (p *palette) byText() {
	filters := parseQuery(p.raw)
	if p.cur != nil {
		p.local(filters)
	}
	if filters.Filtered() { // ruta:, agente:, etiqueta: y tarea: son del proyecto
		return
	}
	text := p.q.text
	p.projects(text)
	p.people(paletteMaxPeople)
	if len([]rune(text)) >= 2 {
		others := p.others()
		if p.q.tx == 0 { // con un número a secas, numbers ya listó issues y cambios
			p.issues(others, 0, containsPatterns(text), text)
			p.changes(others, 0, containsPatterns(text))
			p.wiki(others, text, true)
		}
		p.files(others, text)
	}
	if p.cut {
		p.note = paletteCutNote
	}
}

func (p *palette) local(q Query) {
	s, ctx, ref, st := p.s, p.ctx, *p.cur, p.st
	base := ref.Base()
	l := codeLinks{Base: base, Tx: st.Tip, AtTip: true}
	if st.Tip > paletteRecentOwn && q.Tag == "" { // una etiqueta ya acota los cambios a los que la llevan
		q.AfterTx = st.Tip - paletteRecentOwn
	}
	res := s.search(ctx, ref, st, q, paletteMaxFiles, 0, 6)
	terms := q.Terms()
	var files []PaletteItem
	for _, f := range res.Files {
		files = append(files, PaletteItem{T: f.Path, H: l.File(f.Path), I: "file", M: true, P: fileScore(terms, f.Path)})
	}
	if res.Pending {
		files = append(files, PaletteItem{T: "Los archivos todavía se están indexando", S: "Abrir la búsqueda", H: base + "/buscar?q=" + escQuery(p.raw), I: "loader"})
	}
	p.add("archivos", "Archivos", files)
	if !q.Filtered() {
		p.symbols(q.Text)
		if text := p.q.text; p.q.tx == 0 && len([]rune(text)) >= 2 {
			rows, _ := s.q.PaletteIssues(ctx, store.PaletteIssuesParams{ProjectIds: []uuid.UUID{ref.Project.ID}, Patterns: containsPatterns(text), MaxRows: paletteMaxCandidates})
			var items []PaletteItem
			for _, i := range rows {
				items = append(items, issueItem(ref, "", i, max(phraseScore(text, i.Title), matchInside-10)))
			}
			p.add("issues", "Issues", best(items, paletteMaxIssues))
			p.wiki([]ProjectRef{ref}, text, false)
		}
	}
	var changes []PaletteItem
	for _, c := range res.Changes {
		changes = append(changes, PaletteItem{T: "@" + strconv.FormatUint(c.Tx, 10), S: c.Agent + ": " + c.Motive, H: c.Href, I: "tronco", M: true,
			P: max(min(phraseScore(p.q.text, c.Motive), matchWord), matchInside-15)})
	}
	if q.AfterTx > 0 && (q.Text != "" || q.Filtered()) {
		p.cut = true
		changes = append(changes, PaletteItem{T: "Buscar en todos los cambios", S: "Aquí solo se miran los últimos " + strconv.Itoa(paletteRecentOwn),
			H: base + "/buscar?q=" + escQuery(p.raw), I: "search", P: paletteLast})
	}
	p.add("cambios", "Cambios", changes)
	var ags []PaletteItem
	for _, a := range res.Agents {
		ags = append(ags, PaletteItem{T: a, S: "Ver su trabajo en el tronco", H: base + "/tronco?agente=" + escQuery(a), I: "enjambre", P: max(nameScore(p.q.text, a)-5, matchSubsequent)}) // a igualdad, la cuenta va antes que el agente de jig
	}
	p.add("agentes", "Agentes", best(ags, 4))
	var ts []PaletteItem
	for _, t := range res.Tasks {
		ts = append(ts, PaletteItem{T: t, S: "Cambios de esta tarea", H: base + "/buscar?q=" + escQuery("tarea:\""+t+"\""), I: "list", P: max(nameScore(p.q.text, t)-5, matchSubsequent)})
	}
	p.add("tareas", "Tareas", best(ts, 4))
	it := textPaletteItem(base, p.raw)
	it.P = paletteLast
	p.add("texto", "Buscar", []PaletteItem{it})
}

func (p *palette) symbols(text string) {
	items := p.s.paletteSymbols(p.ctx, *p.cur, p.st, text)
	needle := fold(text)
	for i := range items {
		items[i].P = max(min(nameScore(needle, items[i].T), matchPrefix-2), matchInside-5)
	}
	p.add("simbolos", "Símbolos", items)
}

func (p *palette) projects(text string) {
	var items []PaletteItem
	for _, r := range p.refs {
		score := max(nameScore(text, r.Project.Name), nameScore(text, r.Project.Slug), nameScore(text, r.Org.Slug+"/"+r.Project.Slug))
		if score == 0 && len([]rune(text)) >= 3 && strings.Contains(fold(r.Project.Description), text) {
			score = matchSubsequent
		}
		if score > 0 {
			it := p.projectItems([]ProjectRef{r})[0]
			it.P = score
			items = append(items, it)
		}
	}
	p.add("proyectos", "Proyectos", best(items, paletteMaxProjects))
}

func (p *palette) people(limit int) {
	text := p.q.text
	pattern, prefix := "%", "%"
	if text != "" {
		pattern, prefix = subsequencePattern(text), likeEscaper.Replace(text)+"%"
	}
	rows, err := p.s.q.PaletteUsers(p.ctx, store.PaletteUsersParams{Pattern: pattern, Exact: text, Prefix: prefix, MaxRows: paletteMaxCandidates})
	if err != nil {
		return
	}
	var items []PaletteItem
	for _, who := range rows {
		score := max(nameScore(text, who.Handle), nameScore(text, who.DisplayName))
		if text == "" {
			score = matchSubsequent
		}
		if score == 0 || !p.s.com.CanSeeProfile(p.ctx, p.actor, who) {
			continue
		}
		sub := who.DisplayName
		if who.Kind == "agent" {
			sub += " · agente"
		}
		items = append(items, PaletteItem{T: who.Handle, S: sub, H: "/u/" + who.Handle, I: "users", P: score})
	}
	p.add("personas", "Personas", best(items, limit))
}

func issueItem(r ProjectRef, where string, i store.PaletteIssuesRow, score int) PaletteItem {
	n := strconv.Itoa(int(i.Number))
	sub := where
	if i.State == "closed" {
		sub += "Cerrado"
	} else {
		sub += "Abierto"
	}
	return PaletteItem{T: "#" + n + " " + i.Title, S: sub, H: r.Base() + "/issues/" + n, I: "circle-dot", P: score}
}

// elsewhere es el título y la rebaja de un grupo con lo de otros proyectos.
func (p *palette) elsewhere(title string, score int) (string, int) {
	if p.cur == nil {
		return title, score
	}
	return title + " en otros proyectos", max(score-paletteElsewhere, 1)
}

func (p *palette) issues(refs []ProjectRef, number int32, patterns []string, text string) {
	if len(refs) == 0 {
		return
	}
	ids, by := refIDs(refs)
	rows, err := p.s.q.PaletteIssues(p.ctx, store.PaletteIssuesParams{ProjectIds: ids, Number: number, Patterns: patterns, MaxRows: paletteMaxCandidates})
	if err != nil {
		return
	}
	var items []PaletteItem
	title := "Issues"
	for _, i := range rows {
		r := by[i.ProjectID]
		score := matchExact
		if number == 0 {
			score = max(phraseScore(text, i.Title), matchInside-10)
		}
		var sc int
		title, sc = p.elsewhere("Issues", score)
		items = append(items, issueItem(r, fullName(r)+" · ", i, sc))
	}
	p.add("issues-otros", title, best(items, paletteMaxIssues))
}

// wiki añade las páginas cuyo título casa, de una sola consulta para todos los refs (que ya son de lo que se puede leer).
func (p *palette) wiki(refs []ProjectRef, text string, elsewhere bool) {
	if len(refs) == 0 {
		return
	}
	ids, by := refIDs(refs)
	in := store.PaletteWikiParams{ProjectIds: ids, Patterns: containsPatterns(text), ViewerIds: []uuid.UUID{}, MaxRows: paletteMaxCandidates}
	if p.viewer != nil {
		root := community.Root(*p.viewer)
		in.Viewer, in.ViewerIds = &root, []uuid.UUID{root, p.viewer.ID}
	}
	rows, err := p.s.q.PaletteWiki(p.ctx, in)
	if err != nil {
		slog.Warn("paleta: wiki", "error", err)
		return
	}
	key, title := "wiki", "Wiki"
	var items []PaletteItem
	for _, row := range rows {
		r := by[row.ProjectID]
		score, sub := max(phraseScore(text, row.Title), matchInside-10), "Wiki"
		if elsewhere {
			key = "wiki-otros"
			title, score = p.elsewhere("Wiki", score)
			sub = fullName(r) + " · Wiki"
		}
		items = append(items, PaletteItem{T: row.Title, S: sub, H: r.Base() + "/wiki/" + row.Slug, I: "file", P: score})
	}
	p.add(key, title, best(items, paletteMaxWiki))
}

func (p *palette) changes(refs []ProjectRef, tx int64, patterns []string) {
	if len(refs) == 0 {
		return
	}
	ids, by := refIDs(refs)
	var rows []store.PaletteChangesAtRow
	if tx > 0 {
		var err error
		if rows, err = p.s.q.PaletteChangesAt(p.ctx, store.PaletteChangesAtParams{ProjectIds: ids, Tx: tx, MaxRows: paletteMaxChanges}); err != nil {
			return
		}
	} else {
		rows = p.recentChanges(refs, patterns)
	}
	score := matchInside - 15
	if tx > 0 {
		score = matchExact
	}
	motives := make([]motiveIn, len(rows))
	for i := range rows {
		motives[i] = motiveIn{rows[i].ProjectID, &rows[i].Motive}
	}
	p.s.titleMotivesIn(p.ctx, motives)
	title, score := p.elsewhere("Cambios", score)
	var items []PaletteItem
	for _, c := range rows {
		r := by[c.ProjectID]
		items = append(items, PaletteItem{T: "@" + strconv.FormatInt(c.Tx, 10), S: fullName(r) + " · " + c.Agent + ": " + c.Motive, H: txHref(r.Base(), uint64(c.Tx)), I: "tronco", M: true, P: score})
	}
	p.add("cambios-otros", title, items)
}

// recentChanges busca en los últimos cambios de los proyectos de refs (van por reciente y actividad) y deja los más nuevos.
func (p *palette) recentChanges(refs []ProjectRef, patterns []string) []store.PaletteChangesAtRow {
	var rows []store.PaletteChangesAtRow
	searched := 0
	for _, r := range refs {
		tip := p.state[r.Project.ID].IndexedTip
		if tip == 0 {
			continue
		}
		if searched == paletteChangeProjects {
			p.cut = true
			break
		}
		searched++
		after := max(tip-paletteRecentOther, 0)
		found, err := p.s.q.PaletteRecentChanges(p.ctx, store.PaletteRecentChangesParams{ProjectID: r.Project.ID, AfterTx: after, Patterns: patterns, MaxRows: paletteMaxChanges})
		p.cut = p.cut || after > 0 || err != nil
		for _, f := range found {
			rows = append(rows, store.PaletteChangesAtRow(f))
		}
	}
	slices.SortStableFunc(rows, func(a, b store.PaletteChangesAtRow) int { return b.LandedAt.Time.Compare(a.LandedAt.Time) })
	return rows[:min(len(rows), paletteMaxChanges)]
}

// fileScore lleva la puntuación de fuzzyScore a la escala de la paleta: la ruta entera escrita gana a todo.
// goToFile es «Ir a un archivo»: busca por nombre o ruta (`ruta:` también vale) en la punta del proyecto en el que se está, con
// letras sueltas. p.cur solo está puesto si quien mira puede leer el proyecto.
func (p *palette) goToFile() {
	if p.cur == nil {
		p.note = "Abre un proyecto para ir a uno de sus archivos."
		return
	}
	q := parseQuery(p.raw)
	terms := q.Terms()
	if len(terms) == 0 && len(q.Paths) == 0 {
		p.note = "Escribe parte del nombre o de la ruta del archivo."
		return
	}
	if name, tip, ok := p.otherTrunk(); ok {
		p.goToTrunkFile(name, tip)
		return
	}
	if p.st.Tip == 0 {
		p.note = "Este proyecto todavía no tiene archivos."
		return
	}
	found, ready, err := p.s.findFiles(p.ctx, p.cur.Project, p.st.Tip, terms, q.Paths, paletteGoToFiles, true)
	if err != nil {
		slog.WarnContext(p.ctx, "paleta: no se pudieron buscar archivos", "proyecto", p.cur.Project.Slug, "error", err)
		p.note = "No se pudieron buscar los archivos."
		return
	}
	if !ready {
		p.note = "Los archivos todavía se están indexando. Vuelve a probar en unos segundos."
		return
	}
	l := codeLinks{Base: p.cur.Base(), Tx: p.st.Tip, AtTip: true}
	var items []PaletteItem
	for _, path := range found.Paths {
		items = append(items, PaletteItem{T: path, H: l.File(path), I: "file", M: true, P: fileScore(terms, path)})
	}
	p.add("archivos", "Archivos", items)
	if found.More > 0 || found.Cut {
		p.note = "Hay más archivos que coinciden: escribe un poco más."
	}
}

func fileScore(terms []string, path string) int {
	if len(terms) == 0 {
		return matchInside
	}
	if len(terms) == 1 && strings.EqualFold(terms[0], path) {
		return matchExact + 20
	}
	return (fuzzyScore(terms, path) + 9) / (10 * len(terms))
}

// files busca por nombre en los proyectos más recientes, con lo que ya está indexado. «proyecto/ruta» busca solo en él.
func (p *palette) files(others []ProjectRef, text string) {
	refs, terms := others, strings.Fields(text)
	if head, rest, ok := strings.Cut(text, "/"); ok && rest != "" {
		for i, r := range others {
			full := strings.TrimPrefix(r.Base(), "/") + "/"
			if strings.HasPrefix(text, full) && len(text) > len(full) {
				refs, terms = others[i:i+1], strings.Fields(strings.TrimPrefix(text, full))
				break
			}
			if strings.EqualFold(r.Project.Slug, head) {
				refs, terms = others[i:i+1], strings.Fields(rest)
				break
			}
		}
	}
	if len(terms) == 0 {
		return
	}
	var items []PaletteItem
	searched := 0
	title := "Archivos"
	for _, r := range refs {
		tip := uint64(p.state[r.Project.ID].TouchTip)
		if tip == 0 {
			continue
		}
		if searched++; searched > paletteFileProjects {
			break
		}
		found, ready, err := p.s.findFiles(p.ctx, r.Project, tip, terms, nil, paletteMaxFiles, false) // sin letras sueltas: son varios proyectos a cada tecla
		if err != nil {
			slog.WarnContext(p.ctx, "paleta: no se pudieron buscar archivos", "proyecto", r.Project.Slug, "error", err)
		}
		if err != nil || !ready {
			continue
		}
		var mine []PaletteItem
		for _, path := range found.Paths {
			var sc int
			title, sc = p.elsewhere("Archivos", fileScore(terms, path))
			l := codeLinks{Base: r.Base(), Tx: tip, AtTip: true}
			mine = append(mine, PaletteItem{T: path, S: fullName(r), H: l.File(path), I: "file", M: true, P: sc})
		}
		items = append(items, best(mine, paletteMaxFiles)...)
	}
	p.add("archivos-otros", title, best(items, paletteMaxFiles))
}
