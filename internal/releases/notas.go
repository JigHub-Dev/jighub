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

	"github.com/jackc/pgx/v5"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/trunks"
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

const notesCut = "_Hay más cambios de los que caben en estas notas: los demás están en el tronco._"

// NotesRequest es lo que pide unas notas generadas.
type NotesRequest struct {
	Tx    uint64 // hasta este @N, incluido (0: la punta)
	Tip   uint64
	Since string // etiqueta de una versión publicada anterior; vacío: la publicada anterior
	Link  string // dirección absoluta del proyecto, sin barra final; vacío: referencias sin enlace
}

// NotesDraft es el borrador generado. Markdown vacío: no entró nada.
type NotesDraft struct {
	Markdown  string
	PrevTag   string
	PrevTx    uint64
	Tx        uint64
	Changes   int // cambios que entraron y siguen dentro
	Excluded  int // de ellos, los que una etiqueta deja fuera
	Truncated bool
}

// GenerateNotes arma el borrador. No guarda nada. Quien llama ya comprobó que puede hacer land en p.
func (s *Service) GenerateNotes(ctx context.Context, p store.Project, in NotesRequest) (NotesDraft, error) {
	out := NotesDraft{Tx: in.Tx}
	if out.Tx == 0 {
		out.Tx = in.Tip
	}
	if out.Tx < 1 || out.Tx > in.Tip {
		return out, fail("El @N de la versión debe existir en el tronco (el último es @%d).", in.Tip)
	}
	if since := strings.TrimSpace(in.Since); since != "" {
		prev, err := s.Get(ctx, p.ID, since)
		if errors.Is(err, ErrNotFound) || (err == nil && (prev.Draft || prev.Trunk != trunks.Principal)) {
			return out, fail("No hay una versión publicada «%s».", since)
		}
		if err != nil {
			return out, err
		}
		if prev.Tx >= out.Tx {
			return out, fail("«%s» apunta a @%d: no es anterior a @%d.", prev.Tag, prev.Tx, out.Tx)
		}
		out.PrevTag, out.PrevTx = prev.Tag, prev.Tx
	} else {
		prev, err := s.q.PreviousRelease(ctx, store.PreviousReleaseParams{ProjectID: p.ID, Trunk: trunks.Principal, Tx: int64(out.Tx)})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		if err == nil {
			out.PrevTag, out.PrevTx = prev.Tag, uint64(prev.Tx)
		}
	}

	rows, err := s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(out.PrevTx + 1), Tx_2: int64(out.Tx)})
	if err != nil {
		return out, err
	}
	reverted := map[int64]bool{}
	for _, r := range rows {
		if r.Kind == "revert" && r.OfTx != nil {
			reverted[*r.OfTx] = true
		}
	}
	var lands, undone []store.TrunkIndex // undone: reversiones de algo que ya traía la versión anterior
	var txs, oldTxs []int64
	for _, r := range rows { // del más nuevo al más viejo
		switch {
		case r.Kind == "land" && !reverted[r.Tx]:
			out.Changes++
			if len(lands) < MaxNoteChanges {
				lands = append(lands, r)
				txs = append(txs, r.Tx)
			} else {
				out.Truncated = true
			}
		case r.Kind == "revert" && r.OfTx != nil && uint64(*r.OfTx) <= out.PrevTx:
			if len(undone) < MaxNoteChanges {
				undone = append(undone, r)
				oldTxs = append(oldTxs, *r.OfTx) // para callar la reversión de una propuesta oculta
			} else {
				out.Truncated = true
			}
		}
	}
	if len(lands) == 0 && len(undone) == 0 {
		return out, nil
	}
	slices.Reverse(lands)
	slices.Reverse(undone)

	props, err := s.q.ReleaseNoteProposals(ctx, store.ReleaseNoteProposalsParams{ProjectID: p.ID, Txs: slices.Concat(txs, oldTxs)})
	if err != nil {
		return out, err
	}
	// También lo que cerraron los cambios revertidos: sus etiquetas deciden si la reversión se cuenta.
	closed, err := s.q.ReleaseNoteIssues(ctx, store.ReleaseNoteIssuesParams{ProjectID: p.ID, Txs: slices.Concat(txs, oldTxs)})
	if err != nil {
		return out, err
	}
	rules, _, err := s.NoteRules(ctx, p.ID)
	if err != nil {
		return out, err
	}
	tags, err := s.noteLabels(ctx, p, slices.Concat(txs, oldTxs), props, closed)
	if err != nil {
		return out, err
	}
	for _, r := range lands {
		if rules.excludes(tags.tx[r.Tx]) {
			out.Excluded++
		}
	}
	out.Markdown, out.Truncated = writeNotes(out, in.Link, rules, tags, lands, undone, props, closed)
	return out, nil
}

// writeNotes escribe el markdown. Devuelve además si algo se quedó fuera (por número o por tamaño). Sin nada etiquetado para
// ninguna sección, los apartados son por clase de cosa; si algo lo está, son las secciones y «Otros» con lo demás.
func writeNotes(d NotesDraft, link string, rules NoteRules, tags noteTags, lands, undone []store.TrunkIndex, props []store.ReleaseNoteProposalsRow, closed []store.ReleaseNoteIssuesRow) (string, bool) {
	ref := func(label, path string) string {
		if link == "" {
			return label
		}
		return "[" + label + "](" + link + path + ")"
	}
	at := func(tx int64) string {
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
		if pr.MergedTx <= int64(d.PrevTx) { // solo se pidió por si su reversión está en el rango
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
			who = " por " + w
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
			text := noteText(r.Motive)
			if text == "" {
				text = "Sin motivo"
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
				lines[0] = "**Sin tarea**\n\n" + lines[0]
			}
			out = append(out, lines)
		}
		return out
	}

	rest := buckets[other]
	if grouped {
		for i, sec := range rules.Sections {
			g := buckets[i]
			lines := slices.Concat(join(g.props, g.propRefs, "propuesta "), join(g.issues, g.issueRefs, "issue "), entries(g.lands))
			section("\n### "+noteText(sec.Title)+"\n\n", lines)
		}
		lines := slices.Concat(join(rest.props, rest.propRefs, "propuesta "), join(rest.issues, rest.issueRefs, "issue "))
		for i, group := range byTask(rest.lands) {
			if (i > 0 || len(lines) > 0) && strings.HasPrefix(group[0], "**") { // separa el nombre de la tarea de lo anterior
				group[0] = "\n" + group[0]
			}
			lines = append(lines, group...)
		}
		section("\n### "+noteOther+"\n\n", lines)
	} else {
		section("\n### Propuestas\n\n", join(rest.props, rest.propRefs, ""))
		section("\n### Issues cerrados\n\n", join(rest.issues, rest.issueRefs, ""))
		head := "\n### Cambios\n\n" // el título del apartado, con la primera tarea
		for _, group := range byTask(rest.lands) {
			title := head
			if head == "" {
				title = "\n"
			}
			section(title, group)
			head = ""
		}
	}

	var lines []string
	for _, r := range undone {
		if silent[*r.OfTx] || rules.excludes(tags.tx[*r.OfTx]) {
			continue
		}
		lines = append(lines, "- Se revirtió "+at(*r.OfTx)+" en "+at(r.Tx)+"\n")
	}
	section("\n### Revertido\n\n", lines)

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
			more = " y " + strconv.Itoa(len(names)-maxNoteAuthors) + " más"
			names = names[:maxNoteAuthors]
		}
		add("\nAutores: " + strings.Join(names, ", ") + more + "\n")
	}
	title := "## Qué trae\n"
	if d.PrevTag != "" {
		title = "## Qué trae desde " + mdLiteral(d.PrevTag) + "\n"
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
	s, _ = issues.VisibleLine(s)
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
