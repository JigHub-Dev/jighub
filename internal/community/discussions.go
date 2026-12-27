package community

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// spentQuota es ErrQuota diciendo qué cupo se gastó y cuándo vuelve a caber: errors.Is encuentra ErrQuota y errors.As, el
// *accounts.Error de tipo KindRate que la web contesta con 429 y Retry-After.
type spentQuota struct {
	e   *accounts.Error
	say func(context.Context) string
}

func spent(retry time.Duration, say func(context.Context) string) error {
	return spentQuota{&accounts.Error{Kind: accounts.KindRate, Retry: retry, Msg: say(enEspanol)}, say}
}

func (q spentQuota) Error() string                      { return q.e.Msg }
func (q spentQuota) Unwrap() []error                    { return []error{ErrQuota, q.e} }
func (q spentQuota) Mensaje(ctx context.Context) string { return q.say(ctx) }

// discussionsSpent es el aviso del cupo diario de discusiones: opened son las de las últimas 24 horas, de la más vieja a la
// más nueva y al menos most.
func discussionsSpent(opened []time.Time, most int, now time.Time) error {
	retry := 24 * time.Hour
	if most > 0 {
		retry = max(opened[len(opened)-most].Add(retry).Sub(now), time.Second)
	}
	return spent(retry, func(ctx context.Context) string {
		return textos.ComunidadDominioDiscusionesAlDia.T(ctx, most, tope.Wait(retry))
	})
}

// discussionBudget es de dónde sale la cuenta del cupo diario de discusiones de una cuenta.
type discussionBudget struct {
	owner   uuid.UUID          // quién responde: la raíz, o la organización de un agente que abre fuera de ella
	authors []uuid.UUID        // las cuentas que lo comparten
	person  uuid.UUID          // la raíz: lo que ella abre en free no lo gasta
	free    map[uuid.UUID]bool // proyectos que mantiene
}

// opened son las fechas de las discusiones de las últimas 24 horas que gastan cupo, la más vieja primero, leídas con q.
func (b discussionBudget) opened(ctx context.Context, q store.Querier) ([]time.Time, error) {
	rows, err := q.ListDiscussionTimesBy(ctx, store.ListDiscussionTimesByParams{Authors: b.authors, Since: ts(since24h())})
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for _, r := range rows {
		if r.AuthorID != nil && *r.AuthorID == b.person && b.free[r.ProjectID] {
			continue
		}
		out = append(out, r.CreatedAt.Time)
	}
	return out, nil
}

// discussionBudget es el cupo que comparte quien responde por u, contando a sus agentes. Los agentes de una organización lo
// comparten en los proyectos de fuera de ella: crear más agentes no da más (COMUNIDAD §1). host es la organización del
// proyecto donde se abre; uuid.Nil es «en uno de fuera». Lo que la persona abrió en un proyecto que mantiene no lo gasta.
func (s *Service) discussionBudget(ctx context.Context, u store.User, host uuid.UUID) (discussionBudget, error) {
	root := Root(u)
	b := discussionBudget{owner: root, person: root, free: map[uuid.UUID]bool{}}
	if orgAgent(u) && *u.ResponsibleOrgID != host {
		agents, err := s.q.ListAgentsOfOrg(ctx, u.ResponsibleOrgID)
		if err != nil {
			return b, err
		}
		b.owner = *u.ResponsibleOrgID
		for _, a := range agents {
			b.authors = append(b.authors, a.ID)
		}
		return b, nil
	}
	var err error
	if b.authors, err = s.FamilyIDs(ctx, root); err != nil {
		return b, err
	}
	rows, err := s.q.ListDiscussionTimesBy(ctx, store.ListDiscussionTimesByParams{Authors: []uuid.UUID{root}, Since: ts(since24h())})
	if err != nil || len(rows) == 0 {
		return b, err
	}
	person := u
	if u.ID != root {
		if person, err = s.q.GetUser(ctx, root); err != nil {
			return b, err
		}
	}
	for _, r := range rows {
		if _, seen := b.free[r.ProjectID]; seen {
			continue
		}
		p, err := s.q.GetProjectByID(ctx, r.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return b, err
		}
		_, b.free[r.ProjectID] = s.accessOf(ctx, person, p)
	}
	return b, nil
}

// Tipos de categoría de discusión.
const (
	CatGeneral      = "general"
	CatQuestion     = "pregunta" // se marca una respuesta
	CatAnnouncement = "anuncio"  // solo quienes mantienen el proyecto abren
	CatPoll         = "encuesta" // cada discusión lleva opciones para votar
)

// DefaultCategories son las categorías que recibe un proyecto la primera vez que alguien entra a Discusiones.
var DefaultCategories = []store.CreateDiscussionCategoryParams{
	{Slug: "anuncios", Name: "Anuncios", Description: "Novedades del proyecto. Las abre quien lo mantiene.", Kind: CatAnnouncement, Position: 0}, // idioma: no
	{Slug: "preguntas", Name: "Preguntas", Description: "Dudas de uso. Se marca la respuesta que resolvió.", Kind: CatQuestion, Position: 1},     // idioma: no
	{Slug: "ideas", Name: "Ideas", Description: "Propuestas para pensar antes de escribir código.", Kind: CatGeneral, Position: 2},               // idioma: no
	{Slug: "mostrar", Name: "Mostrar y contar", Description: "Lo que hiciste con el proyecto.", Kind: CatGeneral, Position: 3},                   // idioma: no
	{Slug: "general", Name: "General", Description: "Todo lo demás.", Kind: CatGeneral, Position: 4},                                             // idioma: no
	{Slug: PollCategorySlug, Name: "Encuestas", Description: "Una pregunta con varias opciones para votar.", Kind: CatGeneral, Position: 5},      // idioma: no
}

// Categories lista las categorías del proyecto; la primera vez siembra las de por defecto.
func (s *Service) Categories(ctx context.Context, projectID uuid.UUID) ([]store.DiscussionCategory, error) {
	cs, err := s.q.ListDiscussionCategories(ctx, projectID)
	if err != nil || len(cs) > 0 {
		return cs, err
	}
	for _, c := range DefaultCategories {
		c.ProjectID = projectID
		if _, err := s.q.CreateDiscussionCategory(ctx, c); err != nil {
			return nil, err
		}
	}
	return s.q.ListDiscussionCategories(ctx, projectID)
}

// NewDiscussion es lo que pide abrir una discusión.
type NewDiscussion struct {
	Project  store.Project
	Author   store.User
	Category string // slug
	Title    string
	// IsMaintainer: puede abrir en categorías de anuncios.
	IsMaintainer bool
	// PollOptions son las opciones de una encuesta, una por entrada: de 2 a 8 o ninguna (discusiones_avanzadas.go).
	PollOptions []string
	// PollCloses es la fecha de cierre de la encuesta tal como la escribieron (ParsePollClose); vacía: sin fecha.
	PollCloses string
	// PollMultiple: en la encuesta cada persona puede elegir varias opciones.
	PollMultiple bool
	// BodyBytes es lo que medirá el texto, para los topes de escritura.
	BodyBytes int
	// Release es la versión publicada que anuncia (discusion_de_version.go); cero: ninguna.
	Release uuid.UUID
	// Body es el texto: solo hace falta para dejarla en espera (primeras.go), que si no lo escribe quien llama.
	Body string
	// InTx corre al final de la transacción que la crea; lo usa la publicación de una que esperaba.
	InTx func(ctx context.Context, q *store.Queries, d store.Discussion) error
}

// openCategories son los nombres que valen en `category` al abrir.
func openCategories(cats []store.DiscussionCategory) string {
	return strings.Join(openSlugs(cats), ", ")
}

// openSlugs son las categorías sin archivar: las que admite `category`.
func openSlugs(cats []store.DiscussionCategory) []string {
	var out []string
	for _, c := range cats {
		if !c.Archived {
			out = append(out, c.Slug)
		}
	}
	return out
}

// OpenDiscussion crea la discusión (sin su cuerpo: el texto largo es la descripción de su conversación). Aplica el bloqueo del
// proyecto, el interruptor de discusiones y el cupo diario del responsable según su reputación.
func (s *Service) OpenDiscussion(ctx context.Context, in NewDiscussion) (store.Discussion, error) {
	if !in.Project.DiscussionsOn {
		return store.Discussion{}, userError{textos.ComunidadDominioDiscusionesApagadas}
	}
	if in.Project.DiscussionsReadOnly {
		return store.Discussion{}, userError{textos.ComunidadDominioDiscusionesSoloLectura}
	}
	title := strings.TrimSpace(in.Title)
	if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
		return store.Discussion{}, campoerr.Con(userError{textos.ComunidadDominioTituloDiscusion}, campoerr.Dato{Field: "title", Min: 3, Max: 200})
	}
	options, err := CleanPollOptions(in.PollOptions)
	if err != nil {
		return store.Discussion{}, err
	}
	closes, err := ParsePollClose(in.PollCloses)
	if err != nil {
		return store.Discussion{}, err
	}
	if closes != nil && len(options) == 0 {
		return store.Discussion{}, campoerr.Con(userError{textos.ComunidadDominioCierreEsDeEncuesta}, campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	if in.PollMultiple && len(options) == 0 {
		return store.Discussion{}, campoerr.Con(userError{textos.ComunidadDominioVariasEsDeEncuesta}, campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	if blocked, err := s.BlockedInProject(ctx, in.Project.ID, in.Author); err != nil {
		return store.Discussion{}, err
	} else if blocked {
		return store.Discussion{}, ErrBlocked
	}
	// Publicar lo que esperaba es decisión de quien modera: ni el límite de quién participa ni el cupo del día la frenan.
	releasing := conv.IsReleasing(ctx)
	// Una que esperaba en la cola se publica aunque su fecha haya pasado: nace cerrada.
	if closes != nil && !releasing && !closes.After(time.Now()) {
		return store.Discussion{}, campoerr.Con(userError{textos.ComunidadDominioCierreFuturo}, campoerr.Dato{Field: "poll_closes_at", Expected: "fecha futura"}) // idioma: no
	}
	if !releasing {
		if err := s.Gate(ctx, in.Project, in.Author, ActDiscussion); err != nil {
			return store.Discussion{}, err
		}
	}
	cats, err := s.Categories(ctx, in.Project.ID) // la primera discusión siembra las categorías
	if err != nil {
		return store.Discussion{}, err
	}
	cat, err := s.q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: in.Project.ID, Slug: in.Category})
	if err != nil {
		return store.Discussion{}, campoerr.Con(userData(func(ctx context.Context) string {
			return textos.ComunidadDominioCategoriaNoExisteDeEstas.T(ctx, openCategories(cats))
		}), campoerr.Dato{Field: "category", Allowed: openSlugs(cats)})
	}
	if cat.Archived {
		return store.Discussion{}, campoerr.Con(userData(func(ctx context.Context) string {
			return textos.ComunidadDominioCategoriaElegirOtra.T(ctx, openCategories(cats))
		}), campoerr.Dato{Field: "category", Allowed: openSlugs(cats)})
	}
	if RequiresPoll(cat) && len(options) == 0 {
		return store.Discussion{}, campoerr.Con(userError{textos.ComunidadDominioEncuesta2a8}, campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	if cat.Kind == CatAnnouncement && !in.IsMaintainer {
		return store.Discussion{}, userError{textos.ComunidadDominioAnunciosMantenedor}
	}
	if in.Release != uuid.Nil && cat.Kind != CatAnnouncement {
		return store.Discussion{}, userError{textos.ComunidadDominioVersionEnAnuncios}
	}
	// room dice si cabe otra en el cupo del día; nil: no se le aplica.
	var room func(ctx context.Context, q store.Querier) error
	var budget discussionBudget
	if !in.IsMaintainer && !releasing {
		quotas, _, err := s.QuotasOf(ctx, in.Author)
		if err != nil {
			return store.Discussion{}, err
		}
		if budget, err = s.discussionBudget(ctx, in.Author, in.Project.OrgID); err != nil {
			return store.Discussion{}, err
		}
		room = func(ctx context.Context, q store.Querier) error {
			opened, err := budget.opened(ctx, q)
			if err == nil && len(opened) >= quotas.DiscussionsPerDay {
				err = discussionsSpent(opened, quotas.DiscussionsPerDay, time.Now())
			}
			return err
		}
		if err := room(ctx, s.q); err != nil {
			return store.Discussion{}, err
		}
	}
	// Primera contribución: lo que se podría abrir espera en la cola y aquí no se crea nada.
	if err := s.holdDiscussion(ctx, in, title, options); err != nil {
		return store.Discussion{}, err
	}
	var out store.Discussion
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if room != nil { // otra vez con el candado: dos altas a la vez no se saltan el cupo
			if err := q.LockDiscussionQuota(ctx, budget.owner); err != nil {
				return err
			}
			if err := room(ctx, q); err != nil {
				return err
			}
		}
		if s.Meter != nil {
			if err := s.Meter.Charge(ctx, q, in.Project.ID, in.Author.ID, conv.WriteDiscussion, len(title)+in.BodyBytes); err != nil {
				return err
			}
		}
		if err := q.LockDiscussionNumbers(ctx, in.Project.ID.String()); err != nil {
			return err
		}
		n, err := q.NextDiscussionNumber(ctx, in.Project.ID)
		if err != nil {
			return err
		}
		out, err = q.CreateDiscussion(ctx, store.CreateDiscussionParams{
			ProjectID: in.Project.ID, Number: n, CategoryID: cat.ID, Title: title, AuthorID: &in.Author.ID, AuthorName: in.Author.Handle,
		})
		if err != nil {
			return err
		}
		if in.Release != uuid.Nil {
			if err := linkRelease(ctx, q, out.ID, in.Release); err != nil {
				return err
			}
		}
		if len(options) > 0 {
			if err := q.MarkDiscussionPoll(ctx, out.ID); err != nil {
				return err
			}
			out.Poll = true
			if in.PollMultiple {
				if err := q.SetDiscussionPollMultiple(ctx, out.ID); err != nil {
					return err
				}
				out.PollMultiple = true
			}
			if closes != nil {
				out.PollClosesAt = ts(*closes)
				if err := q.SetDiscussionPollCloses(ctx, store.SetDiscussionPollClosesParams{ID: out.ID, PollClosesAt: out.PollClosesAt}); err != nil {
					return err
				}
			}
			for i, label := range options {
				if err := q.InsertPollOption(ctx, store.InsertPollOptionParams{DiscussionID: out.ID, Position: int32(i), Label: label}); err != nil {
					return err
				}
			}
		}
		if in.InTx != nil {
			return in.InTx(ctx, q, out)
		}
		return nil
	})
	return out, err
}

// DiscussionByNumber lee una discusión con su categoría.
func (s *Service) DiscussionByNumber(ctx context.Context, projectID uuid.UUID, n int32) (store.Discussion, store.DiscussionCategory, error) {
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: n})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return d, store.DiscussionCategory{}, ErrNotFound
		}
		return d, store.DiscussionCategory{}, err
	}
	c, err := s.q.GetDiscussionCategoryByID(ctx, d.CategoryID)
	return d, c, err
}
