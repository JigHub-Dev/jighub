package community

import (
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
	"jighub/internal/campoerr"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Discusiones avanzadas: votos a favor, encuestas, convertir en issue y categorías editables (docs/COMUNIDAD-WEB.md).
// Como el resto de la capa, aquí solo va lo propio de la comunidad; los permisos de lectura y de moderación los decide la web.

var (
	ErrAgentVote   = userError{textos.ComunidadDominioAgentesNoVotan}
	ErrVoteLocked  = userError{textos.ComunidadDominioVotoBloqueada}
	ErrPollClosed  = userError{textos.ComunidadDominioEncuestaCerrada}
	ErrNotAPoll    = userError{textos.ComunidadDominioNoEsEncuesta}
	ErrNotInThread = userError{textos.ComunidadDominioComentarioAjeno}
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
	MaxPollOptions = 8
	MaxPollLabel   = 100
	// PollCategorySlug es la categoría de origen que pide opciones: una discusión «Encuestas» sin opciones no se abre.
	PollCategorySlug = "encuestas"
)

// RequiresPoll dice si en la categoría solo caben discusiones con opciones para votar: las de formato encuesta y la de
// origen «Encuestas», que nació con formato de conversación.
func RequiresPoll(c store.DiscussionCategory) bool {
	return c.Kind == CatPoll || c.Slug == PollCategorySlug
}

// CleanPollOptions limpia las opciones escritas (una por línea, espacios colapsados). Sin ninguna escrita no es una encuesta
// (nil, nil); con una sola, o con más de ocho, o repetidas, es un error que se le puede mostrar a la persona.
func CleanPollOptions(raw []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		l := strings.Join(strings.Fields(r), " ")
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > MaxPollLabel {
			return nil, campoerr.Con(userData(func(ctx context.Context) string { return textos.ComunidadDominioOpcionLarga.T(ctx, MaxPollLabel) }), campoerr.Dato{Field: "poll_options", Expected: "caracteres por opción", Max: MaxPollLabel}) // idioma: no
		}
		k := strings.ToLower(l)
		if seen[k] {
			return nil, campoerr.Con(userError{textos.ComunidadDominioOpcionesIguales}, campoerr.Dato{Field: "poll_options", Expected: "opciones distintas"}) // idioma: no
		}
		seen[k] = true
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil, nil
	}
	if len(out) < MinPollOptions || len(out) > MaxPollOptions {
		return nil, campoerr.Con(userData(func(ctx context.Context) string {
			return textos.ComunidadDominioEncuestaOpciones.T(ctx, MinPollOptions, MaxPollOptions)
		}), campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	return out, nil
}

// ParsePollClose lee la fecha de cierre de una encuesta: «AAAA-MM-DD» (hasta que acaba ese día), «AAAA-MM-DDTHH:MM» (lo que
// manda un campo de fecha y hora) o RFC 3339. Sin zona es UTC. Vacía: sin fecha (nil, nil).
func ParsePollClose(raw string) (*time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, nil
	}
	if at, err := time.Parse(time.DateOnly, v); err == nil {
		at = at.AddDate(0, 0, 1)
		return &at, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04"} {
		if at, err := time.Parse(layout, v); err == nil {
			at = at.UTC()
			return &at, nil
		}
	}
	return nil, campoerr.Con(userError{textos.ComunidadDominioFechaCierreForma}, campoerr.Dato{Field: "poll_closes_at", Expected: "AAAA-MM-DD o RFC 3339"}) // idioma: no
}

// PollEnded dice si la encuesta ya no admite votos en el momento now: la cerró quien mantiene o pasó su fecha.
func PollEnded(d store.Discussion, now time.Time) bool {
	return d.PollClosed || d.PollClosesAt.Valid && !now.Before(d.PollClosesAt.Time)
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
	Total   int // votos: en una de varias respuestas, una persona puede sumar varios
	Voters  int // personas que votaron; los porcentajes son sobre ellas
	// Multiple: cada persona puede elegir varias opciones.
	Multiple bool
	Closed   bool // cerrada a mano o con la fecha pasada
	Voted    bool // quien mira ya votó
	// ClosesAt es la fecha de cierre, en UTC (nil: sin fecha).
	ClosesAt *time.Time
}

// PollOf lee los resultados; viewer es quien mira (nil: nadie).
func (s *Service) PollOf(ctx context.Context, d store.Discussion, viewer *uuid.UUID) (Poll, error) {
	p := Poll{Closed: PollEnded(d, time.Now()), Multiple: d.PollMultiple}
	if d.PollClosesAt.Valid {
		at := d.PollClosesAt.Time.UTC()
		p.ClosesAt = &at
	}
	rows, err := s.q.ListPollOptions(ctx, d.ID)
	if err != nil {
		return p, err
	}
	mine := map[uuid.UUID]bool{}
	if viewer != nil {
		if d.PollMultiple {
			ids, err := s.q.PollPicksOf(ctx, store.PollPicksOfParams{DiscussionID: d.ID, UserID: *viewer})
			if err != nil {
				return p, err
			}
			for _, id := range ids {
				mine[id] = true
			}
		} else if id, err := s.q.PollVoteOf(ctx, store.PollVoteOfParams{DiscussionID: d.ID, UserID: *viewer}); err == nil {
			mine[id] = true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		p.Voted = len(mine) > 0
	}
	top := 0
	for _, r := range rows {
		p.Total += int(r.Votes)
		top = max(top, int(r.Votes))
		p.Options = append(p.Options, PollOption{ID: r.ID, Label: r.Label, Votes: int(r.Votes), Mine: mine[r.ID]})
	}
	p.Voters = p.Total
	if d.PollMultiple {
		n, err := s.q.CountPollVoters(ctx, d.ID)
		if err != nil {
			return p, err
		}
		p.Voters = int(n)
	}
	for i := range p.Options {
		o := &p.Options[i]
		if p.Voters > 0 {
			o.Percent = (o.Votes*100 + p.Voters/2) / p.Voters
		}
		o.Leads = top > 0 && o.Votes == top
	}
	return p, nil
}

// VotePoll registra el voto de una persona por una opción; cambia lo que tuviera.
func (s *Service) VotePoll(ctx context.Context, u store.User, d store.Discussion, option uuid.UUID) error {
	return s.VotePollMany(ctx, u, d, []uuid.UUID{option})
}

// VotePollMany deja como voto de la persona las opciones dadas, en lugar de lo que tuviera. Solo una, salvo que la encuesta
// admita varias respuestas.
func (s *Service) VotePollMany(ctx context.Context, u store.User, d store.Discussion, options []uuid.UUID) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	if PollEnded(d, time.Now()) {
		return ErrPollClosed
	}
	if err := s.canParticipate(ctx, u, d); err != nil {
		return err
	}
	opts, err := s.q.ListPollOptions(ctx, d.ID)
	if err != nil {
		return err
	}
	ours := map[uuid.UUID]bool{}
	for _, o := range opts {
		ours[o.ID] = true
	}
	var picks []uuid.UUID
	for _, id := range options {
		if !ours[id] {
			return userError{textos.ComunidadDominioOpcionAjena}
		}
		if !slices.Contains(picks, id) {
			picks = append(picks, id)
		}
	}
	if len(picks) == 0 {
		return userError{textos.ComunidadDominioElegirOpcion}
	}
	if !d.PollMultiple {
		if len(picks) > 1 {
			return userError{textos.ComunidadDominioUnaRespuesta}
		}
		return s.q.UpsertPollVote(ctx, store.UpsertPollVoteParams{DiscussionID: d.ID, UserID: u.ID, OptionID: picks[0]})
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockPollVoter(ctx, d.ID.String()+":"+u.ID.String()); err != nil {
			return err
		}
		if _, err := q.DeletePollPicks(ctx, store.DeletePollPicksParams{DiscussionID: d.ID, UserID: u.ID}); err != nil {
			return err
		}
		for _, id := range picks {
			if err := q.InsertPollPick(ctx, store.InsertPollPickParams{DiscussionID: d.ID, UserID: u.ID, OptionID: id}); err != nil {
				return err
			}
		}
		return nil
	})
}

// UnvotePoll quita el voto de la persona en la encuesta: todo lo que eligió.
func (s *Service) UnvotePoll(ctx context.Context, u store.User, d store.Discussion) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	if u.Kind == "agent" {
		return ErrAgentVote
	}
	if PollEnded(d, time.Now()) {
		return ErrPollClosed
	}
	if d.PollMultiple {
		_, err := s.q.DeletePollPicks(ctx, store.DeletePollPicksParams{DiscussionID: d.ID, UserID: u.ID})
		return err
	}
	_, err := s.q.DeletePollVote(ctx, store.DeletePollVoteParams{DiscussionID: d.ID, UserID: u.ID})
	return err
}

// SetPollClosed cierra o reabre los votos; reabrir una con la fecha pasada le quita la fecha. Quien lo llama ya comprobó que
// mantiene el proyecto.
func (s *Service) SetPollClosed(ctx context.Context, d store.Discussion, closed bool) error {
	if !d.Poll {
		return ErrNotAPoll
	}
	if !closed {
		if err := s.q.ClearExpiredPollCloses(ctx, d.ID); err != nil {
			return err
		}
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
		from := *d.FromIssue
		return 0, userData(func(ctx context.Context) string { return textos.ComunidadDominioSalioDeIssue.T(ctx, from) })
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
		return "", userError{textos.ComunidadDominioOcultaTitulo}
	}
	if SameTitle(typed, t.Title) {
		return "", userError{textos.ComunidadDominioOcultaMismoTitulo}
	}
	return typed, nil
}

// SameTitle dice si dos títulos se leen igual, sin contar mayúsculas ni espacios de más.
func SameTitle(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

var errIssueTextChanged = userError{textos.ComunidadDominioDiscusionCambio}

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
	return userData(func(ctx context.Context) string { return textos.ComunidadDominioYaEsIssue.T(ctx, issue) })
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
func CategoryKindLabel(kind string) string { return CategoryKindLabelIn(enEspanol, kind) }

// CategoryKindLabelIn es CategoryKindLabel en el idioma de ctx.
func CategoryKindLabelIn(ctx context.Context, kind string) string {
	switch kind {
	case CatQuestion:
		return textos.ComunidadDominioTipoPregunta.T(ctx)
	case CatAnnouncement:
		return textos.ComunidadDominioTipoAnuncio.T(ctx)
	case CatPoll:
		return textos.ComunidadDominioTipoEncuesta.T(ctx)
	}
	return textos.ComunidadDominioTipoGeneral.T(ctx)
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
		return "", "", campoerr.Con(userData(func(ctx context.Context) string {
			return textos.ComunidadDominioCategoriaNombre.T(ctx, MaxCategoryName)
		}), campoerr.Dato{Field: "name", Min: 1, Max: MaxCategoryName})
	}
	if utf8.RuneCountInString(help) > MaxCategoryHelp {
		return "", "", campoerr.Con(userData(func(ctx context.Context) string {
			return textos.ComunidadDominioCategoriaDescripcion.T(ctx, MaxCategoryHelp)
		}), campoerr.Dato{Field: "description", Max: MaxCategoryHelp})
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

// CreateCategory añade una categoría al final. kind: general, pregunta, anuncio o encuesta.
func (s *Service) CreateCategory(ctx context.Context, projectID uuid.UUID, name, help, kind string) (store.DiscussionCategory, error) {
	name, help, err := cleanCategoryText(name, help)
	if err != nil {
		return store.DiscussionCategory{}, err
	}
	if kind != CatGeneral && kind != CatQuestion && kind != CatAnnouncement && kind != CatPoll {
		return store.DiscussionCategory{}, campoerr.Con(userError{textos.ComunidadDominioTipoCategoria}, campoerr.Dato{Field: "kind", Allowed: []string{CatGeneral, CatQuestion, CatAnnouncement, CatPoll}})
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
			return userData(func(ctx context.Context) string { return textos.ComunidadDominioCategoriasMaximo.T(ctx, MaxCategories) })
		}
		if nameTaken(cs, name, "") {
			return campoerr.Con(userError{textos.ComunidadDominioCategoriaRepetida}, campoerr.Dato{Field: "name", Expected: "un nombre que no use otra categoría"}) // idioma: no
		}
		base := CategorySlug(name)
		if base == "" {
			return campoerr.Con(userError{textos.ComunidadDominioCategoriaLetraONumero}, campoerr.Dato{Field: "name", Expected: "al menos una letra o un número"}) // idioma: no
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
		return campoerr.Con(userError{textos.ComunidadDominioCategoriaRepetida}, campoerr.Dato{Field: "name", Expected: "un nombre que no use otra categoría"}) // idioma: no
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
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockDiscussionNumbers(ctx, projectID.String()); err != nil { // dos archivados a la vez no se cuentan mal
			return err
		}
		cs, err := (&Service{q: q}).Categories(ctx, projectID)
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
				return userError{textos.ComunidadDominioUnaCategoriaActiva}
			}
		}
		return q.SetDiscussionCategoryArchived(ctx, store.SetDiscussionCategoryArchivedParams{ProjectID: projectID, Slug: slug, Archived: archived})
	})
}

// DeleteCategory borra una categoría que no es de origen y no tiene discusiones. Las de origen y las que tienen discusiones se
// archivan.
func (s *Service) DeleteCategory(ctx context.Context, projectID uuid.UUID, by authz.Actor, slug string) error {
	if IsDefaultCategory(slug) {
		return userError{textos.ComunidadDominioCategoriaOrigen}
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
		return userData(func(ctx context.Context) string { return textos.ComunidadDominioCategoriaConDiscusiones.T(ctx, int(n)) })
	}
	project, err := s.q.GetProjectByID(ctx, projectID)
	if err != nil {
		return err
	}
	return papelera.Delete(ctx, s.pool, by, papelera.What{Kind: papelera.DiscussionCategory, ID: c.ID, Org: project.OrgID, Project: projectID}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := store.New(tx).DeleteDiscussionCategory(ctx, store.DeleteDiscussionCategoryParams{ProjectID: projectID, Slug: slug})
		return err
	})
}
