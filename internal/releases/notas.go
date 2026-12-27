package releases

// Notas generadas: el borrador que rellena el texto de una versión con lo que entró desde otra anterior.
//
// Quién las lee no es quien las genera: acaban en una versión que ve cualquiera que lea el proyecto (sin cuenta, si es público). Por
// eso solo salen cosas de este proyecto que todo lector ve: nada de issues o propuestas de otros proyectos, nada de lo que la
// moderación ocultó y ninguna etiqueta de borrador. Cómo se agrupan por etiqueta, en agrupar.go.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/issues"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

const (
	// MaxNoteChanges es cuántos cambios, los más nuevos, entran en unas notas generadas.
	MaxNoteChanges = 300
	// MaxNoteBytes es cuánto ocupan como mucho: deja sitio a lo escrito a mano dentro de MaxNotes.
	MaxNoteBytes = 60000
	// MaxNotes es el tope de las notas de una versión.
	MaxNotes = 100000

	maxNoteText    = 200 // letras de un título o un motivo
	maxNoteAuthors = 50
)

const notesCut = "_Hay más cambios de los que caben en estas notas: los demás están en el tronco._" // idioma: no (notas generadas: contenido de la versión, se guarda)

// NotesRequest es lo que pide unas notas generadas.
type NotesRequest struct {
	Tx    uint64 // hasta este @N, incluido (0: la punta)
	Trunk string // el tronco de Tx; vacío: principal
	Tip   uint64 // la punta de principal
	Since string // etiqueta de una versión publicada anterior; vacío: la publicada anterior
	Link  string // dirección absoluta del proyecto, sin barra final; vacío: referencias sin enlace
}

// NotesDraft es el borrador generado. Markdown vacío: no entró nada.
type NotesDraft struct {
	Markdown  string
	PrevTag   string
	PrevTx    uint64
	PrevTrunk string // el tronco de PrevTx
	Tx        uint64
	Trunk     string // el tronco de Tx
	Changes   int    // cambios que entraron y siguen dentro
	Excluded  int    // de ellos, los que una etiqueta deja fuera
	Truncated bool
}

// GenerateNotes arma el borrador. No guarda nada. Quien llama ya comprobó que puede hacer land en p.
func (s *Service) GenerateNotes(ctx context.Context, p store.Project, in NotesRequest) (NotesDraft, error) {
	n, err := s.noted(ctx, p, in)
	out := NotesDraft{Tx: n.tx, Trunk: n.trunk}
	if err != nil {
		return out, err
	}
	if n.prev != nil {
		out.PrevTag, out.PrevTx, out.PrevTrunk = n.prev.Tag, n.prev.Tx, TrunkName(n.prev.Trunk)
	}
	out.Truncated, out.Changes = n.truncated, n.changes
	if n.empty() {
		return out, nil
	}
	for _, r := range n.lands {
		if n.rules.excludes(n.tags.tx[r.Tx]) {
			out.Excluded++
		}
	}
	var first map[string]bool
	if n.prev != nil {
		if first, err = s.firstTimers(ctx, p, n.lands, n.props); err != nil {
			return out, err
		}
	}
	out.Markdown, out.Truncated = writeNotes(out, in.Link, n.rules, n.tags, n.c, n.lands, n.gone, n.removed, n.cancelled, n.props, n.closed, first)
	out.Markdown = s.thankHelpers(ctx, p, n.prev, out.Markdown) // reconocidas.go
	return out, nil
}

// noted es lo leído de un rango para contarlo. Lo usan las notas generadas y el número de versión que se sugiere.
type noted struct {
	tx    uint64
	trunk string
	prev  *Release // la versión desde la que se cuenta; nil: desde el principio
	c     changes
	// changes son los cambios que entraron y siguen dentro; lands, los más viejos primero, hasta MaxNoteChanges de ellos.
	changes int
	lands   []store.TrunkIndex
	gone    map[int64]bool // los @N que no se cuentan como novedad
	// removed: lo que ya traía la versión anterior y esta quita. cancelled: lo que entró y se deshizo sin llegar a salir.
	removed, cancelled []undoPair
	props              []store.ReleaseNoteProposalsRow
	closed             []store.ReleaseNoteIssuesRow
	rules              NoteRules
	tags               noteTags
	truncated          bool
}

// empty dice que no hay nada que contar.
func (n noted) empty() bool { return len(n.lands) == 0 && len(n.removed) == 0 && len(n.cancelled) == 0 }

func (s *Service) noted(ctx context.Context, p store.Project, in NotesRequest) (noted, error) {
	out := noted{tx: in.Tx, gone: map[int64]bool{}}
	l, err := s.lineOf(ctx, p, in.Trunk, in.Tx, in.Tip, true)
	if err != nil {
		return out, err
	}
	out.trunk, out.tx = l[0].trunk, l[0].upper
	var prev *Release
	var sp span
	if since := strings.TrimSpace(in.Since); since != "" {
		x, err := s.Get(ctx, p.ID, since)
		if errors.Is(err, ErrNotFound) || (err == nil && x.Draft) {
			return out, failEntregaA(func(ctx context.Context) string { return textos.EntregaENoHayVersion.T(ctx, since) })
		}
		if err != nil {
			return out, err
		}
		var ok bool
		if sp, ok = spanFrom(l, &x); !ok {
			return out, failEntregaA(func(ctx context.Context) string {
				return textos.EntregaENoEsAnterior.T(ctx, x.Tag, x.Ref(), TxRef(out.trunk, out.tx))
			})
		}
		prev = &x
	} else {
		if prev, err = s.previous(ctx, p, l); err != nil {
			return out, err
		}
		var ok bool
		if sp, ok = spanFrom(l, prev); !ok {
			prev = nil
			sp, _ = spanFrom(l, nil)
		}
	}
	out.prev = prev

	c, err := s.gather(ctx, p, sp)
	if err != nil {
		return out, err
	}
	out.truncated = c.truncated
	undo, err := s.undoingOf(ctx, p, c)
	if err != nil {
		return out, err
	}
	out.c = c
	var txs, oldTxs []int64
	keep := func(list []undoPair, of, by int64) []undoPair {
		if len(list) == MaxNoteChanges {
			out.truncated = true
			return list
		}
		oldTxs = append(oldTxs, of) // para callar lo de una propuesta oculta
		return append(list, undoPair{of: of, by: by})
	}
	for _, r := range c.rows { // del más nuevo al más viejo
		of, undoes := undo.of[r.Tx]
		by, dead := undo.deadBy(r.Tx)
		if undoes || dead {
			out.gone[r.Tx] = true
		}
		switch {
		case undoes && c.shipped[of]:
			if !dead {
				out.removed = keep(out.removed, of, r.Tx)
			}
		case undoes:
		case r.Kind == "land" && dead:
			out.cancelled = keep(out.cancelled, r.Tx, by)
		case r.Kind == "land":
			out.changes++
			if len(out.lands) < MaxNoteChanges {
				out.lands = append(out.lands, r)
				txs = append(txs, r.Tx)
			} else {
				out.truncated = true
			}
		}
	}
	if out.empty() {
		return out, nil
	}
	slices.Reverse(out.lands)
	slices.Reverse(out.removed)
	slices.Reverse(out.cancelled)

	out.props, err = s.q.ReleaseNoteProposals(ctx, store.ReleaseNoteProposalsParams{ProjectID: p.ID, Txs: slices.Concat(txs, oldTxs)})
	if err != nil {
		return out, err
	}
	// También lo que cerraron los cambios revertidos: sus etiquetas deciden si la reversión se cuenta.
	out.closed, err = s.q.ReleaseNoteIssues(ctx, store.ReleaseNoteIssuesParams{ProjectID: p.ID, Txs: slices.Concat(txs, oldTxs)})
	if err != nil {
		return out, err
	}
	if out.rules, _, err = s.NoteRules(ctx, p.ID); err != nil {
		return out, err
	}
	out.tags, err = s.noteLabels(ctx, p, slices.Concat(txs, oldTxs), out.props, out.closed)
	return out, err
}

// undoPair es un cambio deshecho (of) y quien lo deshizo (by).
type undoPair struct{ of, by int64 }

// firstTimers son los nombres de lands (agente o persona, como están en el tronco) y de quien propuso lo que entró con ellos
// que no habían entrado ni propuesto nada antes del primero de ellos en principal. Lo de un tronco de versión no cuenta: su
// numeración es otra.
func (s *Service) firstTimers(ctx context.Context, p store.Project, lands []store.TrunkIndex, props []store.ReleaseNoteProposalsRow) (map[string]bool, error) {
	before := int64(0)
	first := map[string]bool{}
	entered := map[int64]bool{}
	for _, r := range lands {
		if r.Tx <= 0 {
			continue
		}
		if before == 0 || r.Tx < before {
			before = r.Tx
		}
		entered[r.Tx] = true
		if r.Agent != "" {
			first[r.Agent] = true
		}
		if r.Human != nil && *r.Human != "" {
			first[*r.Human] = true
		}
	}
	// Lo propuesto entra a nombre de quien lo une: quien lo propuso solo sale de la propuesta.
	for _, pr := range props {
		if !pr.Hidden && entered[pr.MergedTx] && pr.AuthorName != "" {
			first[pr.AuthorName] = true
		}
	}
	if len(first) == 0 {
		return first, nil
	}
	names := make([]string, 0, len(first))
	for n := range first {
		names = append(names, n)
	}
	earlier, err := s.q.ReleaseNoteEarlierAuthors(ctx, store.ReleaseNoteEarlierAuthorsParams{ProjectID: p.ID, Before: before, Names: names})
	if err != nil {
		return nil, err
	}
	for _, r := range earlier {
		delete(first, r.Agent)
		delete(first, r.Human)
	}
	return first, nil
}

// writeNotes escribe el markdown. Devuelve además si algo se quedó fuera (por número o por tamaño). Sin nada etiquetado para
// ninguna sección, los apartados son por clase de cosa; si algo lo está, son las secciones y «Otros» con lo demás.
func writeNotes(d NotesDraft, link string, rules NoteRules, tags noteTags, c changes, lands []store.TrunkIndex, gone map[int64]bool, removed, cancelled []undoPair, props []store.ReleaseNoteProposalsRow, closed []store.ReleaseNoteIssuesRow, first map[string]bool) (string, bool) {
	ref := func(label, path string) string {
		if link == "" {
			return label
		}
		return "[" + label + "](" + link + path + ")"
	}
	at := func(tx int64) string {
		if r, mine := c.own[tx]; mine { // solo existe en un tronco de versión: enlaza a lo que cambió allí
			slug := strings.ReplaceAll(r.trunk, "/", "~")
			return ref(TxRef(r.trunk, r.tx), "/comparar/"+slug+"@"+strconv.FormatUint(max(r.tx, 1)-1, 10)+".."+strconv.FormatUint(r.tx, 10))
		}
		n := strconv.FormatInt(tx, 10)
		return ref("@"+n, "/cambio/"+n)
	}
	authors := map[string]bool{}
	author := func(name string) {
		if name = noteText(name); name != "" {
			authors[name] = true
		}
	}

	var b strings.Builder
	cut := d.Truncated
	full := false
	add := func(chunk string) {
		if full || b.Len()+len(chunk) > MaxNoteBytes {
			full, cut = true, true
			return
		}
		b.WriteString(chunk)
	}
	// section escribe el título junto con su primera línea: un título nunca queda solo.
	section := func(title string, lines []string) {
		for i, l := range lines {
			if i == 0 {
				l = title + l
			}
			add(l)
		}
	}

	// bucket es lo que va en una sección: propuestas, issues y los cambios sueltos.
	type bucket struct {
		props, issues []string // sin el número, que se escribe según haya secciones o no
		propRefs      []string
		issueRefs     []string
		lands         []store.TrunkIndex
	}
	buckets := make([]bucket, len(rules.Sections)+1) // la última es «Otros»
	other := len(rules.Sections)
	grouped := false
	place := func(sec int) *bucket {
		if sec < 0 {
			return &buckets[other]
		}
		grouped = true
		return &buckets[sec]
	}

	proposed, silent := map[int64]bool{}, map[int64]bool{} // los @N que ya cuenta una propuesta y los que no se cuentan
	for _, pr := range props {
		if pr.Hidden {
			silent[pr.MergedTx] = true
			continue
		}
		if c.shipped[pr.MergedTx] || gone[pr.MergedTx] { // solo se pidió por si hay que callarlo
			continue
		}
		proposed[pr.MergedTx] = true
		set := tags.tx[pr.MergedTx]
		if rules.excludes(set) {
			continue
		}
		n := strconv.Itoa(int(pr.Number))
		line := "- " + noteText(pr.Title)
		tail := ref("#"+n, "/propuestas/"+n)
		who := ""
		if w := noteText(pr.AuthorName); w != "" {
			who = " por " + w // idioma: no (notas generadas: contenido de la versión, se guarda)
		}
		author(pr.AuthorName)
		g := place(rules.section(set))
		g.props = append(g.props, line)
		g.propRefs = append(g.propRefs, tail+")"+who+"\n")
	}

	inRange := map[int64]bool{}
	for _, r := range lands {
		inRange[r.Tx] = true
	}
	// Un issue puede venir cerrado por varios cambios: cuenta si alguno está en el rango y ninguna etiqueta lo deja fuera.
	type done struct {
		title string
		set   labelSet // las de los cambios que lo cerraron y se cuentan
	}
	issuesDone := map[int32]*done{}
	var numbers []int32
	for _, i := range closed {
		if !inRange[i.Tx] || rules.excludes(tags.tx[i.Tx]) || rules.excludes(tags.issue[i.Number]) {
			continue
		}
		x := issuesDone[i.Number]
		if x == nil {
			x = &done{title: i.Title, set: labelSet{}}
			issuesDone[i.Number] = x
			numbers = append(numbers, i.Number)
		}
		x.set.add(tags.tx[i.Tx])
	}
	slices.Sort(numbers)
	for _, number := range numbers {
		x := issuesDone[number]
		sec := rules.section(tags.issue[number]) // mandan las suyas; sin ninguna que sirva, las del cambio que lo cerró
		if sec < 0 {
			sec = rules.section(x.set)
		}
		n := strconv.Itoa(int(number))
		g := place(sec)
		g.issues = append(g.issues, "- "+noteText(x.title))
		g.issueRefs = append(g.issueRefs, ref("#"+n, "/issues/"+n)+")\n")
	}

	for _, r := range lands {
		if proposed[r.Tx] || silent[r.Tx] || rules.excludes(tags.tx[r.Tx]) {
			continue
		}
		g := place(rules.section(tags.tx[r.Tx]))
		g.lands = append(g.lands, r)
		author(r.Agent)
		if r.Human != nil {
			author(*r.Human)
		}
	}

	// join escribe las líneas de propuestas o de issues. kind distingue su número cuando van juntos en una sección.
	join := func(starts, ends []string, kind string) []string {
		out := make([]string, len(starts))
		for i := range starts {
			out[i] = starts[i] + " (" + kind + ends[i]
		}
		return out
	}
	// Los cambios sueltos de motivo repetido van en una sola línea.
	type entry struct {
		text string
		txs  []string
	}
	entries := func(rows []store.TrunkIndex) []string {
		var list []*entry
		byText := map[string]*entry{}
		for _, r := range rows {
			text := noteText(mensaje.Titulo(r.Motive))
			if text == "" {
				text = "Sin motivo" // idioma: no (notas generadas: contenido de la versión, se guarda)
			}
			e := byText[text]
			if e == nil {
				e = &entry{text: text}
				byText[text] = e
				list = append(list, e)
			}
			e.txs = append(e.txs, at(r.Tx))
		}
		out := make([]string, len(list))
		for i, e := range list {
			out[i] = "- " + e.text + " (" + strings.Join(e.txs, ", ") + ")\n"
		}
		return out
	}
	// byTask reparte los sueltos por tarea, los sin tarea al final, cada grupo con su nombre delante de la primera línea.
	byTask := func(rows []store.TrunkIndex) [][]string {
		groups := map[string][]store.TrunkIndex{}
		var tasks []string
		for _, r := range rows {
			task := noteText(r.Task)
			if _, ok := groups[task]; !ok {
				tasks = append(tasks, task)
			}
			groups[task] = append(groups[task], r)
		}
		slices.SortStableFunc(tasks, func(a, b string) int {
			switch {
			case (a == "") == (b == ""):
				return 0
			case a == "":
				return 1
			}
			return -1
		})
		out := make([][]string, 0, len(tasks))
		for _, task := range tasks {
			lines := entries(groups[task])
			switch {
			case task != "":
				lines[0] = "**" + task + "**\n\n" + lines[0]
			case len(tasks) > 1:
				lines[0] = "**Sin tarea**\n\n" + lines[0] // idioma: no (notas generadas: contenido de la versión, se guarda)
			}
			out = append(out, lines)
		}
		return out
	}

	rest := buckets[other]
	if grouped {
		for i, sec := range rules.Sections {
			g := buckets[i]
			lines := slices.Concat(join(g.props, g.propRefs, "propuesta "), join(g.issues, g.issueRefs, "issue "), entries(g.lands)) // idioma: no (notas generadas: contenido de la versión, se guarda)
			section("\n### "+noteText(sec.Title)+"\n\n", lines)
		}
		lines := slices.Concat(join(rest.props, rest.propRefs, "propuesta "), join(rest.issues, rest.issueRefs, "issue ")) // idioma: no (notas generadas: contenido de la versión, se guarda)
		for i, group := range byTask(rest.lands) {
			if (i > 0 || len(lines) > 0) && strings.HasPrefix(group[0], "**") { // separa el nombre de la tarea de lo anterior
				group[0] = "\n" + group[0]
			}
			lines = append(lines, group...)
		}
		section("\n### "+noteOther+"\n\n", lines)
	} else {
		section("\n### Propuestas\n\n", join(rest.props, rest.propRefs, ""))        // idioma: no (notas generadas: contenido de la versión, se guarda)
		section("\n### Issues cerrados\n\n", join(rest.issues, rest.issueRefs, "")) // idioma: no (notas generadas: contenido de la versión, se guarda)
		head := "\n### Cambios\n\n"                                                 // el título del apartado, con la primera tarea // idioma: no (notas generadas: contenido de la versión, se guarda)
		for _, group := range byTask(rest.lands) {
			title := head
			if head == "" {
				title = "\n"
			}
			section(title, group)
			head = ""
		}
	}

	said := func(list []undoPair, line func(undoPair) string) (lines []string) {
		for _, u := range list {
			if silent[u.of] || rules.excludes(tags.tx[u.of]) {
				continue
			}
			lines = append(lines, line(u))
		}
		return lines
	}
	section("\n### Revertido\n\n", said(removed, func(u undoPair) string { // idioma: no (notas generadas: contenido de la versión, se guarda)
		return "- Se revirtió " + at(u.of) + " en " + at(u.by) + "\n" // idioma: no (notas generadas: contenido de la versión, se guarda)
	}))
	section("\n### Deshecho antes de esta versión\n\n", said(cancelled, func(u undoPair) string { // idioma: no (notas generadas: contenido de la versión, se guarda)
		return "- " + at(u.of) + " entró y se deshizo en " + at(u.by) + ": no está en esta versión\n" // idioma: no (notas generadas: contenido de la versión, se guarda)
	}))

	if b.Len() == 0 {
		return "", cut
	}
	names := make([]string, 0, len(authors))
	for n := range authors {
		names = append(names, n)
	}
	slices.Sort(names)
	if len(names) > 0 {
		more := ""
		if len(names) > maxNoteAuthors {
			more = " y " + strconv.Itoa(len(names)-maxNoteAuthors) + " más" // idioma: no (notas generadas: contenido de la versión, se guarda)
			names = names[:maxNoteAuthors]
		}
		add("\nAutores: " + strings.Join(names, ", ") + more + "\n") // idioma: no (notas generadas: contenido de la versión, se guarda)
	}
	// Solo nombres que ya salen en «Autores»: lo oculto y lo que una etiqueta deja fuera no se asoma por aquí.
	var news []string
	for n := range first {
		if shown := noteText(n); authors[shown] && !slices.Contains(news, shown) {
			news = append(news, shown)
		}
	}
	slices.Sort(news)
	if len(news) > 0 {
		add("Gracias a quien contribuye por primera vez: " + strings.Join(news[:min(len(news), maxNoteAuthors)], ", ") + "\n") // idioma: no (notas generadas: contenido de la versión, se guarda)
	}
	title := "## Qué trae\n" // idioma: no (notas generadas: contenido de la versión, se guarda)
	if d.PrevTag != "" {
		title = "## Qué trae desde " + mdLiteral(d.PrevTag) + "\n" // idioma: no (notas generadas: contenido de la versión, se guarda)
	}
	text := title + b.String()
	if cut {
		text += "\n" + notesCut + "\n"
	}
	return text, cut
}

// noteText deja un título, un motivo o un nombre en una línea, sin caracteres ocultos, con tope y como texto literal: lo escribió
// otra persona y aquí no debe convertirse en HTML, en un enlace ni en otra maquetación.
func noteText(s string) string {
	s, _ = issues.VisibleLine(tapado.Texto(s)) // las notas se guardan y se publican
	if utf8.RuneCountInString(s) > maxNoteText {
		s = string([]rune(s)[:maxNoteText]) + "…"
	}
	return mdLiteral(s)
}

var mdEscape = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "#", `\#`, "!", `\!`,
	"|", `\|`, "~", `\~`, "$", `\$`, "&", "&amp;", "<", "&lt;", ">", "&gt;")

func mdLiteral(s string) string {
	s = mdEscape.Replace(s)
	if s == "" {
		return s
	}
	if strings.ContainsRune("-+=", rune(s[0])) { // una lista o un subrayado de título
		return `\` + s
	}
	if i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }); i > 0 && (s[i] == '.' || s[i] == ')') {
		return s[:i] + `\` + s[i:] // una lista numerada
	}
	return s
}

// AppendNotes pone lo generado detrás de lo escrito: no lo pisa ni lo repite. Devuelve false si juntos no caben.
func AppendNotes(written, generated string) (string, bool) {
	written = strings.TrimSpace(strings.ReplaceAll(written, "\r\n", "\n"))
	switch {
	case generated == "" || strings.Contains(written, strings.TrimSpace(generated)):
		return written, true
	case written == "":
		return generated, true
	case len(written)+2+len(generated) > MaxNotes:
		return written, false
	}
	return written + "\n\n" + generated, true
}
