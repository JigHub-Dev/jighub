package issues

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Notas del enjambre (docs/diseno/NOTAS-DEL-ENJAMBRE.md): algo corto que un agente o una persona deja para quien venga
// después («las pruebas de X necesitan Y»), sobre el proyecto entero o sobre una carpeta o archivo. Es texto de otros y lo lee
// un modelo: se guarda en una línea, sin caracteres ocultos, y se entrega siempre como dato. Los permisos de proyecto (leer
// pide ser miembro; escribir, poder entrar cambios; fijar, una persona en la web) los deciden la web y la API; aquí va la
// regla que no depende de la ruta: un agente solo borra o retira las suyas, y no las fijadas (SwarmHand).

const (
	SwarmNoteMaxText     = 400
	SwarmNoteMaxWhy      = 200
	swarmNoteMaxPath     = 300
	SwarmNoteDays        = 30  // lo que dura una nota si no se dice otra cosa
	SwarmNoteMaxDays     = 180 // la que tiene que durar más, la fija una persona
	SwarmNotesPerProject = 200 // vigentes en un proyecto
	SwarmNotesPerOwner   = 50  // vigentes de un mismo responsable (una persona y sus agentes)
	swarmNotesDeadKept   = 200 // retiradas y caducadas que se conservan
	swarmNotesListed     = 500
)

var (
	ErrSwarmNoteText  = idioma.NuevoError(textos.IssuesENotaTexto)
	ErrSwarmNotePath  = idioma.NuevoError(textos.IssuesENotaRuta)
	ErrSwarmNoteDays  = idioma.NuevoError(textos.IssuesENotaDias)
	ErrSwarmNoteWhy   = idioma.NuevoError(textos.IssuesENotaMotivo)
	ErrSwarmNoteLimit = idioma.NuevoError(textos.IssuesEFijo(func(ctx context.Context) string {
		return textos.IssuesENotaTope.T(ctx, SwarmNotesPerProject, SwarmNotesPerOwner)
	}))
	ErrNoSwarmNote       = idioma.NuevoError(textos.IssuesENotaNoExiste)
	ErrSwarmNoteNotYours = idioma.NuevoError(textos.IssuesENotaAjena)
	ErrSwarmNoteRetired  = idioma.NuevoError(textos.IssuesENotaRetirada)
)

// Estados de una nota.
const (
	SwarmNoteLive    = "vigente"
	SwarmNoteRetired = "retirada"
	SwarmNoteExpired = "caducada"
)

// SwarmNote es una nota.
type SwarmNote struct {
	ID         uuid.UUID
	Path       string // "": todo el proyecto
	Text       string
	Hidden     bool   // se quitó texto oculto
	Agent      string // "": la escribió una persona
	By         string // la cuenta con que se escribió
	Author     *uuid.UUID
	Pinned     bool
	PinnedBy   string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	RetiredAt  time.Time
	RetiredBy  string
	RetiredWhy string
}

// State dice si vale todavía.
func (n SwarmNote) State(now time.Time) string {
	switch {
	case !n.RetiredAt.IsZero():
		return SwarmNoteRetired
	case !n.Pinned && !n.ExpiresAt.After(now):
		return SwarmNoteExpired
	}
	return SwarmNoteLive
}

// Signed es quién la firma: el nombre con que trabajaba y, si es otro, la cuenta.
func (n SwarmNote) Signed() string {
	switch {
	case n.Agent == "":
		return n.By
	case strings.EqualFold(n.Agent, n.By):
		return n.Agent
	}
	return n.Agent + " (cuenta " + n.By + ")"
}

// SwarmNoteInput es lo que dice quien la escribe.
type SwarmNoteInput struct {
	Text string
	Path string
	Days int // 0: SwarmNoteDays
}

// SwarmWriter es quien escribe una nota: la cuenta, quien responde por ella y, si es un agente, su nombre (QueueTaker).
type SwarmWriter struct {
	User  uuid.UUID
	Name  string
	Owner uuid.UUID
	Agent string
}

// SwarmHand es quien quiere borrar o retirar. Sin Agent es una persona por sí misma y alcanza cualquiera; con Agent, solo
// las que escribió esa cuenta con ese nombre.
type SwarmHand struct {
	User  uuid.UUID
	Agent string
}

// May dice si h puede borrar o retirar n. Que pueda entrar cambios en el proyecto lo comprueba quien llama.
func (h SwarmHand) May(n SwarmNote) bool {
	if h.User == uuid.Nil {
		return false
	}
	if h.Agent == "" {
		return true
	}
	return !n.Pinned && n.Author != nil && *n.Author == h.User && strings.EqualFold(n.Agent, h.Agent)
}

// SwarmNotePath deja una ruta como se guarda: relativa y sin barras de sobra. "" es el proyecto entero.
func SwarmNotePath(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > swarmNoteMaxPath || strings.Contains(s, `\`) {
		return "", ErrSwarmNotePath
	}
	if clean, hidden := VisibleLine(s); hidden || clean != s {
		return "", ErrSwarmNotePath
	}
	s = strings.Trim(strings.TrimPrefix(s, "./"), "/")
	if s == "" || s == "." {
		return "", nil
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return "", ErrSwarmNotePath
		}
	}
	return s, nil
}

// swarmLine es un texto como se guarda: una línea sin caracteres ocultos ni claves a la vista.
func swarmLine(s string, max int) (string, bool, bool) {
	if utf8.RuneCountInString(s) > 4*max { // antes de limpiarlo: no se trabaja sobre un texto enorme
		return "", false, false
	}
	clean, hidden := VisibleLine(s)
	fits := utf8.RuneCountInString(clean) <= max // el tope cuenta lo escrito, no la marca de lo tapado
	return redactCap(clean, max), hidden, fits
}

// redactCap tapa las claves de un texto de una línea sin pasarse de max: la marca puede ser más larga que lo que tapa, y la
// columna tiene el mismo tope que lo escrito.
func redactCap(s string, max int) string {
	out := claves.Redact(s)
	if r := []rune(out); len(r) > max {
		return string(r[:max])
	}
	return out
}

func lockSwarmNotes(ctx context.Context, q *store.Queries, p conv.Project) error {
	return q.LockIssueRelations(ctx, "notas-enjambre:"+p.ID.String())
}

// AddSwarmNote guarda una nota. Si ya hay una vigente que dice lo mismo en el mismo sitio, devuelve esa y created es falso.
func (s *Service) AddSwarmNote(ctx context.Context, p conv.Project, w SwarmWriter, in SwarmNoteInput) (note SwarmNote, created bool, err error) {
	text, hidden, ok := swarmLine(in.Text, SwarmNoteMaxText)
	if !ok || text == "" {
		return note, false, ErrSwarmNoteText
	}
	path, err := SwarmNotePath(in.Path)
	if err != nil {
		return note, false, err
	}
	days := in.Days
	if days == 0 {
		days = SwarmNoteDays
	}
	if days < 1 || days > SwarmNoteMaxDays {
		return note, false, ErrSwarmNoteDays
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockSwarmNotes(ctx, q, p); err != nil {
			return err
		}
		now := s.Now()
		same, err := q.SwarmNoteSame(ctx, store.SwarmNoteSameParams{ProjectID: p.ID, Path: path, Body: text, Now: queueTime(now)})
		if err != nil {
			return err
		}
		if len(same) > 0 {
			id = same[0]
			return nil
		}
		n, err := q.SwarmNoteCounts(ctx, store.SwarmNoteCountsParams{ProjectID: p.ID, Owner: w.Owner, Now: queueTime(now)})
		if err != nil {
			return err
		}
		if n.Total >= SwarmNotesPerProject || n.ByOwner >= SwarmNotesPerOwner {
			return ErrSwarmNoteLimit
		}
		author := w.User
		if id, err = q.SwarmNoteInsert(ctx, store.SwarmNoteInsertParams{ProjectID: p.ID, Path: path, Body: text, Hidden: hidden, Agent: w.Agent,
			Author: &author, AuthorName: w.Name, Owner: w.Owner, CreatedAt: queueTime(now),
			ExpiresAt: queueTime(now.Add(time.Duration(days) * 24 * time.Hour))}); err != nil {
			return err
		}
		created = true
		return q.SwarmNotesPurge(ctx, store.SwarmNotesPurgeParams{ProjectID: p.ID, Now: queueTime(now), Keep: swarmNotesDeadKept})
	})
	if err != nil {
		return SwarmNote{}, false, err
	}
	note, err = s.SwarmNote(ctx, p, id)
	return note, created, err
}

func swarmNoteRows(ctx context.Context, q store.Querier, p conv.Project, id *uuid.UUID, everything bool, now time.Time) ([]SwarmNote, error) {
	rows, err := q.SwarmNoteList(ctx, store.SwarmNoteListParams{ProjectID: p.ID, ID: id, Everything: everything, Now: queueTime(now),
		MaxRows: swarmNotesListed})
	if err != nil {
		return nil, err
	}
	out := make([]SwarmNote, len(rows))
	for k, r := range rows {
		out[k] = SwarmNote{ID: r.ID, Path: r.Path, Text: claves.Redact(r.Body), Hidden: r.Hidden, Agent: r.Agent, By: r.AuthorName, Author: r.Author,
			Pinned: r.Pinned, PinnedBy: r.PinnedHandle, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time,
			RetiredAt: r.ObsoleteAt.Time, RetiredBy: r.RetiredHandle, RetiredWhy: claves.Redact(r.ObsoleteWhy)}
	}
	return out, nil
}

// SwarmNoteFilter acota una lista de notas.
type SwarmNoteFilter struct {
	Path   string // las que valen ahí: las del proyecto, las de sus carpetas y las de dentro
	Search string // en el texto o en la ruta, sin mirar mayúsculas
	All    bool   // también las retiradas y las caducadas
}

// SwarmNotes lista las notas de un proyecto: las vigentes primero y, de ellas, las fijadas.
func (s *Service) SwarmNotes(ctx context.Context, p conv.Project, f SwarmNoteFilter) ([]SwarmNote, error) {
	path, err := SwarmNotePath(f.Path)
	if err != nil {
		return nil, err
	}
	all, err := swarmNoteRows(ctx, s.q, p, nil, f.All, s.Now())
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(strings.TrimSpace(f.Search))
	out := all[:0]
	for _, n := range all {
		if path != "" && n.Path != "" && !underPath(n.Path, path) && !underPath(path, n.Path) {
			continue
		}
		if want != "" && !strings.Contains(strings.ToLower(n.Text), want) && !strings.Contains(strings.ToLower(n.Path), want) {
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

// underPath dice si x es dir o está dentro.
func underPath(dir, x string) bool { return x == dir || strings.HasPrefix(x, dir+"/") }

// SwarmNote es una nota del proyecto.
func (s *Service) SwarmNote(ctx context.Context, p conv.Project, id uuid.UUID) (SwarmNote, error) {
	return swarmNoteByID(ctx, s.q, p, id, s.Now())
}

func swarmNoteByID(ctx context.Context, q store.Querier, p conv.Project, id uuid.UUID, now time.Time) (SwarmNote, error) {
	list, err := swarmNoteRows(ctx, q, p, &id, true, now)
	if err != nil {
		return SwarmNote{}, err
	}
	if len(list) == 0 {
		return SwarmNote{}, ErrNoSwarmNote
	}
	return list[0], nil
}

// DeleteSwarmNote la borra del todo.
func (s *Service) DeleteSwarmNote(ctx context.Context, p conv.Project, id uuid.UUID, h SwarmHand) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockSwarmNotes(ctx, q, p); err != nil { // fijar y borrar no se cruzan
			return err
		}
		n, err := swarmNoteByID(ctx, q, p, id, s.Now())
		if err != nil {
			return err
		}
		if !h.May(n) {
			return ErrSwarmNoteNotYours
		}
		rows, err := q.SwarmNoteDelete(ctx, store.SwarmNoteDeleteParams{ProjectID: p.ID, ID: id})
		if err == nil && rows == 0 {
			err = ErrNoSwarmNote
		}
		return err
	})
}

// RetireSwarmNote la marca como «ya no vale»: se sigue viendo, con quién lo dijo y por qué, y no se entrega.
func (s *Service) RetireSwarmNote(ctx context.Context, p conv.Project, id uuid.UUID, h SwarmHand, why string) error {
	why, _, ok := swarmLine(why, SwarmNoteMaxWhy)
	if !ok {
		return ErrSwarmNoteWhy
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockSwarmNotes(ctx, q, p); err != nil {
			return err
		}
		n, err := swarmNoteByID(ctx, q, p, id, s.Now())
		if err != nil {
			return err
		}
		if !h.May(n) {
			return ErrSwarmNoteNotYours
		}
		rows, err := q.SwarmNoteRetire(ctx, store.SwarmNoteRetireParams{ProjectID: p.ID, ID: id, UserID: h.User, Why: why, Now: queueTime(s.Now())})
		if err == nil && rows == 0 {
			err = ErrSwarmNoteRetired
		}
		return err
	})
}

// PinSwarmNote fija una nota (deja de caducar y sale la primera; una retirada vuelve) o la suelta. Solo una persona: lo
// comprueba quien llama.
func (s *Service) PinSwarmNote(ctx context.Context, p conv.Project, id, person uuid.UUID, pin bool) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockSwarmNotes(ctx, q, p); err != nil {
			return err
		}
		var rows int64
		var err error
		if pin {
			rows, err = q.SwarmNotePin(ctx, store.SwarmNotePinParams{ProjectID: p.ID, ID: id, UserID: person})
		} else {
			rows, err = q.SwarmNoteUnpin(ctx, store.SwarmNoteUnpinParams{ProjectID: p.ID, ID: id})
		}
		if err == nil && rows == 0 {
			err = ErrNoSwarmNote
		}
		return err
	})
}

// ---------- entrega: lo que recibe solo quien se pone a trabajar ----------

// SwarmNotesDelivered son las que caben en un encargo.
const SwarmNotesDelivered = 8

// SwarmFocus es en qué se va a trabajar: las rutas que se saben y el texto de la tarea, que puede nombrar otras.
type SwarmFocus struct {
	Paths []string
	Text  string
}

func (f SwarmFocus) touches(dir string) bool {
	for _, p := range f.Paths {
		if p != "" && (underPath(dir, p) || underPath(p, dir)) {
			return true
		}
	}
	return mentionsPath(f.Text, dir)
}

func nameRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' }

// mentionsPath dice si el texto nombra esa ruta o algo de dentro. Una palabra suelta («web») no lo es: tiene que ir seguida
// de una barra o entre comillas de código.
func mentionsPath(text, path string) bool {
	plain := !strings.ContainsAny(path, "/.")
	for from := 0; ; {
		k := strings.Index(text[from:], path)
		if k < 0 {
			return false
		}
		at := from + k
		end := at + len(path)
		from = at + 1
		if at > 0 {
			before, size := utf8.DecodeLastRuneInString(text[:at])
			if nameRune(before) || before == '.' {
				continue
			}
			if before == '/' { // «otra/internal/api» es otra carpeta; «./internal/api» y «/internal/api», esta
				if outer, _ := utf8.DecodeLastRuneInString(text[:at-size]); nameRune(outer) {
					continue
				}
			}
		}
		rest := text[end:]
		if plain {
			if strings.HasPrefix(rest, "/") || at > 0 && text[at-1] == '`' && strings.HasPrefix(rest, "`") {
				return true
			}
			continue
		}
		if rest == "" {
			return true
		}
		next, size := utf8.DecodeRuneInString(rest)
		if nameRune(next) {
			continue
		}
		if next == '.' && size < len(rest) { // «internal/api.go» no es «internal/api»; el punto de fin de frase no estorba
			if after, _ := utf8.DecodeRuneInString(rest[size:]); nameRune(after) {
				continue
			}
		}
		return true
	}
}

func pathDepth(p string) int {
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

// PickSwarmNotes elige, de las vigentes, las que vienen al caso: las del proyecto entero y las de una ruta que se toca o que
// el texto nombra. Primero las fijadas, luego las de la ruta más concreta y las más nuevas. more son las que no caben.
func PickSwarmNotes(live []SwarmNote, f SwarmFocus, max int) (picked []SwarmNote, more int) {
	for _, n := range live {
		if n.Path == "" || f.touches(n.Path) {
			picked = append(picked, n)
		}
	}
	slices.SortStableFunc(picked, func(a, b SwarmNote) int {
		switch {
		case a.Pinned != b.Pinned && a.Pinned:
			return -1
		case a.Pinned != b.Pinned:
			return 1
		case pathDepth(a.Path) != pathDepth(b.Path):
			return pathDepth(b.Path) - pathDepth(a.Path)
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	if len(picked) > max {
		picked, more = picked[:max], len(picked)-max
	}
	return picked, more
}

// SwarmNotesFor son las que se entregan a quien va a trabajar en f. Solo las de ese proyecto.
func (s *Service) SwarmNotesFor(ctx context.Context, p conv.Project, f SwarmFocus) ([]SwarmNote, int, error) {
	live, err := swarmNoteRows(ctx, s.q, p, nil, false, s.Now())
	if err != nil {
		return nil, 0, err
	}
	picked, more := PickSwarmNotes(live, f, SwarmNotesDelivered)
	return picked, more, nil
}

// SwarmIssueText es la descripción de un issue, para saber qué rutas nombra.
func (s *Service) SwarmIssueText(ctx context.Context, p conv.Project, number int) (string, error) {
	d, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: Subject(p, number).Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return d.Body, err
}

// SwarmNotesText es SwarmNotesTextIn en español.
func SwarmNotesText(notes []SwarmNote, more int) string {
	return SwarmNotesTextIn(textos.IssuesEEspanol(), notes, more)
}

// SwarmNotesTextIn es lo que se añade a un encargo: las notas, una por línea, como dato ajeno.
func SwarmNotesTextIn(ctx context.Context, notes []SwarmNote, more int) string {
	if len(notes) == 0 {
		return ""
	}
	var b strings.Builder
	for _, n := range notes {
		where := textos.EncargoTodoProyecto.T(ctx)
		if n.Path != "" {
			path, _ := VisibleLine(n.Path)
			where = textos.EncargoRuta.T(ctx, path)
		}
		who := n.Signed()
		if n.Agent != "" && !strings.EqualFold(n.Agent, n.By) {
			who = textos.EncargoCuentaDe.T(ctx, n.Agent, n.By)
		}
		signed, _ := VisibleLine(who)
		pinned := ""
		if n.Pinned {
			by, _ := VisibleLine(n.PinnedBy)
			pinned = ", " + textos.EncargoFijadaPor.T(ctx, by)
		}
		text, _ := VisibleLine(n.Text)
		b.WriteString(textos.EncargoNota.T(ctx, where, signed, n.CreatedAt.UTC().Format("2006-01-02")+pinned) + " " + text + "\n")
	}
	out := "\n\n" + textos.EncargoNotas.T(ctx) + "\n\n" + EnvelopeIn(ctx, strings.TrimRight(b.String(), "\n"))
	if more > 0 {
		out += textos.EncargoMasNotas.T(ctx, more) + "\n"
	}
	return out
}
