package community

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Discusiones avanzadas: votos a favor, encuestas, convertir en issue y categorías editables (docs/COMUNIDAD-WEB.md).
// Como el resto de la capa, aquí solo va lo propio de la comunidad; los permisos de lectura y de moderación los decide la web.

var (
	ErrAgentVote   = userError("los agentes no votan: vota la persona que los dirige")
	ErrVoteLocked  = userError("esta discusión está bloqueada: ya no admite votos")
	ErrPollClosed  = userError("la encuesta está cerrada: ya no admite cambios")
	ErrNotAPoll    = userError("esta discusión no es una encuesta")
	ErrNotInThread = userError("ese comentario no es de esta discusión")
)

// ---------- votos a favor ----------

// DiscussionVotes son los votos a favor de una discusión y de sus respuestas, listos para pintar.
type DiscussionVotes struct {
	Counts map[uuid.UUID]int  // por destino: el id de la discusión o el de un comentario
	Mine   map[uuid.UUID]bool // los destinos que votó quien mira
}

// VotesOf lee los votos de la discusión; viewer es quien mira (nil: nadie, sin «mis votos»).
func (s *Service) VotesOf(ctx context.Context, d store.Discussion, viewer *uuid.UUID) (DiscussionVotes, error) {
	out := DiscussionVotes{Counts: map[uuid.UUID]int{}, Mine: map[uuid.UUID]bool{}}
	rows, err := s.q.DiscussionVoteCounts(ctx, d.ID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Counts[r.TargetID] = int(r.Votes)
	}
	if viewer != nil {
		mine, err := s.q.DiscussionVotesOf(ctx, store.DiscussionVotesOfParams{DiscussionID: d.ID, UserID: *viewer})
		if err != nil {
			return out, err
		}
		for _, id := range mine {
			out.Mine[id] = true
		}
	}
	return out, nil
}

// canParticipate es lo común de votar: una persona, que no esté bloqueada en el proyecto, en una discusión que no esté bloqueada.
func (s *Service) canParticipate(ctx context.Context, u store.User, d store.Discussion) error {
	if u.Kind == "agent" {
		return ErrAgentVote
	}
	if d.Locked {
		return ErrVoteLocked
	}
	if blocked, err := s.BlockedInProject(ctx, d.ProjectID, u); err != nil {
		return err
	} else if blocked {
		return ErrBlocked
	}
	return nil
}

// VoteDiscussion pone (on) o quita el voto a favor de la discusión. Poner un voto que ya está no cambia nada.
func (s *Service) VoteDiscussion(ctx context.Context, u store.User, d store.Discussion, on bool) error {
	return s.setVote(ctx, u, d, d.ID, on)
}

// VoteComment pone o quita el voto a favor de una respuesta de la discusión. El comentario tiene que ser de esa discusión.
func (s *Service) VoteComment(ctx context.Context, u store.User, d store.Discussion, commentID uuid.UUID, on bool) error {
	if on {
		c, err := s.q.GetComment(ctx, commentID)
		if err != nil || c.ProjectID != d.ProjectID || c.SubjectKind != "discussion" || c.SubjectKey != strconv.Itoa(int(d.Number)) || c.Role != "comment" || c.DeletedAt.Valid {
			return ErrNotInThread
		}
	}
	return s.setVote(ctx, u, d, commentID, on)
}

func (s *Service) setVote(ctx context.Context, u store.User, d store.Discussion, target uuid.UUID, on bool) error {
	if u.Kind == "agent" {
		return ErrAgentVote
	}
	if !on { // quitar un voto siempre se puede
		_, err := s.q.RemoveDiscussionVote(ctx, store.RemoveDiscussionVoteParams{DiscussionID: d.ID, TargetID: target, UserID: u.ID})
		return err
	}
	if err := s.canParticipate(ctx, u, d); err != nil {
		return err
	}
	_, err := s.q.AddDiscussionVote(ctx, store.AddDiscussionVoteParams{DiscussionID: d.ID, TargetID: target, UserID: u.ID})
	return err
}

// ---------- encuestas ----------

const (
	MinPollOptions = 2
	MaxPollOptions = 6
	MaxPollLabel   = 100
	// PollCategorySlug es la categoría de origen que pide opciones: una discusión «Encuestas» sin opciones no se abre.
	PollCategorySlug = "encuestas"
)

// CleanPollOptions limpia las opciones escritas (una por línea, espacios colapsados). Sin ninguna escrita no es una encuesta
// (nil, nil); con una sola, o con más de seis, o repetidas, es un error que se le puede mostrar a la persona.
func CleanPollOptions(raw []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		l := strings.Join(strings.Fields(r), " ")
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > MaxPollLabel {
			return nil, userError(fmt.Sprintf("cada opción admite hasta %d caracteres", MaxPollLabel))
		}
		k := strings.ToLower(l)
		if seen[k] {
			return nil, userError("hay dos opciones iguales: cada una se escribe una vez")
		}
		seen[k] = true
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil, nil
	}
	if len(out) < MinPollOptions || len(out) > MaxPollOptions {
		return nil, userError(fmt.Sprintf("una encuesta lleva de %d a %d opciones, una por línea", MinPollOptions, MaxPollOptions))
	}
	return out, nil
}

// PollOption es una opción con sus votos.
type PollOption struct {
	ID      uuid.UUID
	Label   string
	Votes   int
	Percent int // redondeado: la suma puede dar 99 o 101
	Mine    bool
	Leads   bool // tiene más votos que ninguna otra (y al menos uno)
}

// Poll son las opciones de una encuesta y sus resultados.
type Poll struct {
	Options []PollOption
	Total   int
	Closed  bool
	Voted   bool // quien mira ya votó
}

// PollOf lee los resultados; viewer es quien mira (nil: nadie).
func (s *Service) PollOf(ctx context.Context, d store.Discussion, viewer *uuid.UUID) (Poll, error) {
	p := Poll{Closed: d.PollClosed}
	rows, err := s.q.ListPollOptions(ctx, d.ID)
	if err != nil {
		return p, err
	}
	var mine uuid.UUID
	if viewer != nil {
		if id, err := s.q.PollVoteOf(ctx, store.PollVoteOfParams{DiscussionID: d.ID, UserID: *viewer}); err == nil {
			mine, p.Voted = id, true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
	}
	top := 0
	for _, r := range rows {
		p.Total += int(r.Votes)
		top = max(top, int(r.Votes))
		p.Options = append(p.Options, PollOption{ID: r.ID, Label: r.Label, Votes: int(r.Votes), Mine: p.Voted && r.ID == mine})
	}
	for i := range p.Options {
		o := &p.Options[i]
		if p.Total > 0 {
			o.Percent = (o.Votes*100 + p.Total/2) / p.Total
		}
		o.Leads = top > 0 && o.Votes == top
	}
	return p, nil
}

// VotePoll registra el voto de una persona (cambia el anterior si lo había): un voto por persona.
func (s *Service) VotePoll(ctx context.Context, u store.User, d store.Discussion, option uuid.UUID) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	if d.PollClosed {
		return ErrPollClosed
	}
	if err := s.canParticipate(ctx, u, d); err != nil {
		return err
	}
	opts, err := s.q.ListPollOptions(ctx, d.ID)
	if err != nil {
		return err
	}
	for _, o := range opts {
		if o.ID == option {
			return s.q.UpsertPollVote(ctx, store.UpsertPollVoteParams{DiscussionID: d.ID, UserID: u.ID, OptionID: option})
		}
	}
	return userError("esa opción no es de esta encuesta")
}

// UnvotePoll quita el voto de la persona en la encuesta.
func (s *Service) UnvotePoll(ctx context.Context, u store.User, d store.Discussion) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	if u.Kind == "agent" {
		return ErrAgentVote
	}
	if d.PollClosed {
		return ErrPollClosed
	}
	_, err := s.q.DeletePollVote(ctx, store.DeletePollVoteParams{DiscussionID: d.ID, UserID: u.ID})
	return err
}

// SetPollClosed cierra o reabre los votos. Quien lo llama ya comprobó que mantiene el proyecto.
func (s *Service) SetPollClosed(ctx context.Context, d store.Discussion, closed bool) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	return s.q.SetDiscussionPollClosed(ctx, store.SetDiscussionPollClosedParams{ID: d.ID, PollClosed: closed})
}

// ---------- convertir en issue ----------

// ConvertToIssue convierte la discusión en un issue. create abre el issue (con el texto de la discusión) y devuelve su número;
// tiene que llamar a claim dentro de la transacción en la que lo crea. claim marca y cierra la discusión solo si nadie la había
// convertido, así que la base impide el segundo issue aunque haya varias réplicas: quien pierde no deja nada creado.
func (s *Service) ConvertToIssue(ctx context.Context, projectID uuid.UUID, number int32,
	create func(ctx context.Context, d store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error)) (int32, error) {
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: number})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}
	if d.ConvertedIssue != nil {
		return 0, alreadyConverted(*d.ConvertedIssue)
	}
	if d.FromIssue != nil {
		return 0, userError(fmt.Sprintf("esta discusión salió del issue #%d: no se convierte de vuelta", *d.FromIssue))
	}
	return create(ctx, d, func(ctx context.Context, q store.Querier, issue int32) error {
		n, err := q.MarkDiscussionConverted(ctx, store.MarkDiscussionConvertedParams{ProjectID: projectID, Number: number, ConvertedIssue: &issue})
		if err != nil || n > 0 {
			return err
		}
		now, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: number})
		if err != nil {
			return err
		}
		if now.ConvertedIssue == nil {
			return ErrNotFound
		}
		return alreadyConverted(*now.ConvertedIssue)
	})
}

// IssueText es lo de una discusión de lo que sale el issue.
type IssueText struct {
	Title, Body, AuthorName string
	Hidden                  bool // la discusión
}

// IssueText lee lo que se copia al convertir. De una discusión oculta, o de una descripción oculta o borrada, el texto no
// sale: lo oculto no se copia a otro sitio, tampoco quien modera. El título de una oculta sí se lee, para notar que cambió;
// con cuál se abre el issue lo dice IssueText.IssueTitle.
func (s *Service) IssueText(ctx context.Context, d store.Discussion) (IssueText, error) {
	return issueText(ctx, s.q, d)
}

func issueText(ctx context.Context, q store.Querier, d store.Discussion) (IssueText, error) {
	out := IssueText{Title: d.Title, AuthorName: d.AuthorName, Hidden: d.Hidden}
	// La descripción es un comentario: ocultarla, editarla o borrarla bloquea su fila, no la de la discusión.
	// EnsureDescription la deja bloqueada hasta que acabe la transacción de q.
	c, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: d.ProjectID, SubjectKind: "discussion", SubjectKey: strconv.Itoa(int(d.Number))})
	if err != nil {
		return out, err
	}
	_, err = q.GetConvHidden(ctx, &c.ID)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if !d.Hidden && !c.DeletedAt.Valid {
		out.Body = strings.TrimSpace(c.Body)
	}
	return out, nil
}

// IssueTitle es el título con el que se abre el issue. El de una discusión oculta no se copia: quien modera escribe otro
// (typed). En las demás es el de la discusión y typed no cuenta.
func (t IssueText) IssueTitle(typed string) (string, error) {
	if !t.Hidden {
		return t.Title, nil
	}
	if typed = strings.TrimSpace(typed); typed == "" {
		return "", userError("la discusión está oculta y su título no se copia: escribe un título nuevo para el issue")
	}
	if SameTitle(typed, t.Title) {
		return "", userError("ese es el título de la discusión oculta: escribe otro para el issue")
	}
	return typed, nil
}

// SameTitle dice si dos títulos se leen igual, sin contar mayúsculas ni espacios de más.
func SameTitle(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

var errIssueTextChanged = userError("la discusión cambió mientras se convertía: revísala y vuelve a intentarlo")

// LockForIssue es issues.CreateInput.Lock al convertir: bloquea la discusión en la transacción que abre el issue, antes de
// cobrar nada. Quien llega segundo espera aquí y recibe que ya se convirtió, no un «llegaste al máximo» por lo que cobró el
// primero. Orden de bloqueo, el de la purga (conv/purga.go, lockChain): la fila de la discusión va la primera y después la
// de su descripción.
//
// want es el texto con el que se armó el issue, leído antes de la transacción: con las filas ya bloqueadas se vuelve a leer
// y, si lo ocultaron, editaron o borraron entretanto, no se abre nada.
func (s *Service) LockForIssue(projectID uuid.UUID, number int32, want IssueText) func(context.Context, store.Querier) error {
	return func(ctx context.Context, q store.Querier) error {
		d, err := q.LockDiscussionRow(ctx, store.LockDiscussionRowParams{ProjectID: projectID, Number: number})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if d.ConvertedIssue != nil {
			return alreadyConverted(*d.ConvertedIssue)
		}
		now, err := issueText(ctx, q, d)
		if err != nil {
			return err
		}
		if now != want {
			return errIssueTextChanged
		}
		return nil
	}
}

func alreadyConverted(issue int32) error {
	return userError(fmt.Sprintf("esta discusión ya se convirtió en el issue #%d", issue))
}

// ---------- categorías editables ----------

const (
	MaxCategories   = 20
	MaxCategoryName = 40
	MaxCategoryHelp = 140
)

// IsDefaultCategory dice si el slug es de una categoría de origen: esas no se borran, solo se archivan.
func IsDefaultCategory(slug string) bool {
	for _, c := range DefaultCategories {
		if c.Slug == slug {
			return true
		}
	}
	return false
}

// CategoryKindLabel es el nombre que ve la persona de un tipo de categoría.
func CategoryKindLabel(kind string) string {
	switch kind {
	case CatQuestion:
		return "Preguntas con respuesta marcada"
	case CatAnnouncement:
		return "Anuncios (solo los abre quien mantiene)"
	}
	return "Conversación libre"
}

var slugAccents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u", "ç", "c")

// CategorySlug saca de un nombre el slug de la categoría: minúsculas sin acentos y guiones, de 1 a 39 caracteres. Vacío si el
// nombre no tiene letras ni números.
func CategorySlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range slugAccents.Replace(strings.ToLower(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	out := b.String()
	if len(out) > 39 {
		out = strings.TrimRight(out[:39], "-")
	}
	return out
}

func cleanCategoryText(name, help string) (string, string, error) {
	name = strings.Join(strings.Fields(name), " ")
	help = strings.Join(strings.Fields(help), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxCategoryName {
		return "", "", userError(fmt.Sprintf("el nombre de la categoría lleva de 1 a %d caracteres", MaxCategoryName))
	}
	if utf8.RuneCountInString(help) > MaxCategoryHelp {
		return "", "", userError(fmt.Sprintf("la descripción de la categoría admite hasta %d caracteres", MaxCategoryHelp))
	}
	return name, help, nil
}

func nameTaken(cs []store.DiscussionCategory, name, exceptSlug string) bool {
	for _, c := range cs {
		if c.Slug != exceptSlug && strings.EqualFold(c.Name, name) {
			return true
		}
	}
	return false
}

// CreateCategory añade una categoría al final. kind: general, pregunta o anuncio.
func (s *Service) CreateCategory(ctx context.Context, projectID uuid.UUID, name, help, kind string) (store.DiscussionCategory, error) {
	name, help, err := cleanCategoryText(name, help)
	if err != nil {
		return store.DiscussionCategory{}, err
	}
	if kind != CatGeneral && kind != CatQuestion && kind != CatAnnouncement {
		return store.DiscussionCategory{}, userError("ese tipo de categoría no existe")
	}
	var out store.DiscussionCategory
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockDiscussionNumbers(ctx, projectID.String()); err != nil { // el mismo candado que numera: serializa los cambios de categorías
			return err
		}
		cs, err := (&Service{q: q}).Categories(ctx, projectID)
		if err != nil {
			return err
		}
		if len(cs) >= MaxCategories {
			return userError(fmt.Sprintf("un proyecto admite hasta %d categorías: archiva o borra alguna", MaxCategories))
		}
		if nameTaken(cs, name, "") {
			return userError("ya hay una categoría con ese nombre")
		}
		base := CategorySlug(name)
		if base == "" {
			return userError("el nombre necesita al menos una letra o un número")
		}
		slug := base
		for i := 2; ; i++ {
			free := true
			for _, c := range cs {
				if c.Slug == slug {
					free = false
				}
			}
			if free {
				break
			}
			suffix := "-" + strconv.Itoa(i)
			slug = strings.TrimRight(base[:min(len(base), 39-len(suffix))], "-") + suffix
		}
		var pos int32
		for _, c := range cs {
			pos = max(pos, c.Position+1)
		}
		out, err = q.InsertDiscussionCategory(ctx, store.InsertDiscussionCategoryParams{ProjectID: projectID, Slug: slug, Name: name, Description: help, Kind: kind, Position: pos})
		return err
	})
	return out, err
}

func findCategory(cs []store.DiscussionCategory, slug string) (int, bool) {
	for i, c := range cs {
		if c.Slug == slug {
			return i, true
		}
	}
	return 0, false
}

// RenameCategory cambia el nombre y la descripción. El slug (la dirección) y el tipo no cambian.
func (s *Service) RenameCategory(ctx context.Context, projectID uuid.UUID, slug, name, help string) error {
	name, help, err := cleanCategoryText(name, help)
	if err != nil {
		return err
	}
	cs, err := s.Categories(ctx, projectID)
	if err != nil {
		return err
	}
	if _, ok := findCategory(cs, slug); !ok {
		return ErrNotFound
	}
	if nameTaken(cs, name, slug) {
		return userError("ya hay una categoría con ese nombre")
	}
	return s.q.UpdateDiscussionCategoryText(ctx, store.UpdateDiscussionCategoryTextParams{ProjectID: projectID, Slug: slug, Name: name, Description: help})
}

// MoveCategory sube (delta -1) o baja (+1) una categoría en el orden. En el borde no hace nada.
func (s *Service) MoveCategory(ctx context.Context, projectID uuid.UUID, slug string, delta int) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockDiscussionNumbers(ctx, projectID.String()); err != nil {
			return err
		}
		cs, err := q.ListDiscussionCategories(ctx, projectID)
		if err != nil {
			return err
		}
		i, ok := findCategory(cs, slug)
		if !ok {
			return ErrNotFound
		}
		j := i + delta
		if j < 0 || j >= len(cs) {
			return nil
		}
		cs[i], cs[j] = cs[j], cs[i]
		for n, c := range cs { // se reescribe todo el orden: 0, 1, 2… sin huecos ni empates
			if err := q.SetDiscussionCategoryPosition(ctx, store.SetDiscussionCategoryPositionParams{ProjectID: projectID, Slug: c.Slug, Position: int32(n)}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ArchiveCategory archiva o restaura una categoría. Una archivada no admite discusiones nuevas; las que tiene se siguen viendo.
// Siempre queda al menos una activa.
func (s *Service) ArchiveCategory(ctx context.Context, projectID uuid.UUID, slug string, archived bool) error {
	cs, err := s.Categories(ctx, projectID)
	if err != nil {
		return err
	}
	if _, ok := findCategory(cs, slug); !ok {
		return ErrNotFound
	}
	if archived {
		active := 0
		for _, c := range cs {
			if !c.Archived && c.Slug != slug {
				active++
			}
		}
		if active == 0 {
			return userError("tiene que quedar al menos una categoría activa")
		}
	}
	return s.q.SetDiscussionCategoryArchived(ctx, store.SetDiscussionCategoryArchivedParams{ProjectID: projectID, Slug: slug, Archived: archived})
}

// DeleteCategory borra una categoría que no es de origen y no tiene discusiones. Las de origen y las que tienen discusiones se
// archivan.
func (s *Service) DeleteCategory(ctx context.Context, projectID uuid.UUID, slug string) error {
	if IsDefaultCategory(slug) {
		return userError("las categorías de origen no se borran: archívala")
	}
	c, err := s.q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: projectID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	n, err := s.q.CountDiscussionsInCategory(ctx, c.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return userError(fmt.Sprintf("la categoría tiene %d %s: archívala en vez de borrarla", n, map[bool]string{true: "discusión", false: "discusiones"}[n == 1]))
	}
	_, err = s.q.DeleteDiscussionCategory(ctx, store.DeleteDiscussionCategoryParams{ProjectID: projectID, Slug: slug})
	return err
}
