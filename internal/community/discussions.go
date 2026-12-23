package community

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// spentQuota es ErrQuota diciendo qué cupo se gastó y cuándo vuelve a caber: errors.Is encuentra ErrQuota y errors.As, el
// *accounts.Error de tipo KindRate que la web contesta con 429 y Retry-After.
type spentQuota struct{ e *accounts.Error }

func (q spentQuota) Error() string   { return q.e.Msg }
func (q spentQuota) Unwrap() []error { return []error{ErrQuota, q.e} }

// discussionsSpent es el aviso del cupo diario de discusiones: opened son las de las últimas 24 horas, al menos most.
func discussionsSpent(opened []time.Time, most int, now time.Time) error {
	slices.SortFunc(opened, time.Time.Compare) // vienen ordenadas por cuenta, no entre la persona y sus agentes
	retry := 24 * time.Hour
	if most > 0 {
		retry = max(opened[len(opened)-most].Add(retry).Sub(now), time.Second)
	}
	return spentQuota{&accounts.Error{Kind: accounts.KindRate, Retry: retry, Msg: fmt.Sprintf(
		"Llegaste al máximo de %d discusiones nuevas en 24 horas (también cuentan las de los demás agentes del mismo responsable). Puedes volver a intentarlo dentro de %s.", most, tope.Wait(retry))}}
}

// discussionTimes es cuándo abrió discusiones en las últimas 24 horas quien responde por u, contando a sus agentes. Los
// agentes de una organización comparten el cupo en los proyectos de fuera de ella: crear más agentes no da más
// (COMUNIDAD §1). host es la organización del proyecto donde se abre; uuid.Nil es «en uno de fuera».
func (s *Service) discussionTimes(ctx context.Context, u store.User, host uuid.UUID) ([]time.Time, error) {
	ids, err := s.FamilyIDs(ctx, Root(u))
	if err != nil {
		return nil, err
	}
	if orgAgent(u) && *u.ResponsibleOrgID != host {
		agents, err := s.q.ListAgentsOfOrg(ctx, u.ResponsibleOrgID)
		if err != nil {
			return nil, err
		}
		ids = make([]uuid.UUID, len(agents))
		for i, a := range agents {
			ids[i] = a.ID
		}
	}
	var opened []time.Time
	for _, id := range ids {
		c, err := s.q.ListDiscussionTimesBy(ctx, store.ListDiscussionTimesByParams{AuthorID: &id, CreatedAt: ts(since24h())})
		if err != nil {
			return nil, err
		}
		for _, at := range c {
			opened = append(opened, at.Time)
		}
	}
	return opened, nil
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
	{Slug: "anuncios", Name: "Anuncios", Description: "Novedades del proyecto. Las abre quien lo mantiene.", Kind: CatAnnouncement, Position: 0},
	{Slug: "preguntas", Name: "Preguntas", Description: "Dudas de uso. Se marca la respuesta que resolvió.", Kind: CatQuestion, Position: 1},
	{Slug: "ideas", Name: "Ideas", Description: "Propuestas para pensar antes de escribir código.", Kind: CatGeneral, Position: 2},
	{Slug: "mostrar", Name: "Mostrar y contar", Description: "Lo que hiciste con el proyecto.", Kind: CatGeneral, Position: 3},
	{Slug: "general", Name: "General", Description: "Todo lo demás.", Kind: CatGeneral, Position: 4},
	{Slug: PollCategorySlug, Name: "Encuestas", Description: "Una pregunta con varias opciones para votar.", Kind: CatGeneral, Position: 5},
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
		return store.Discussion{}, userError("este proyecto tiene las discusiones apagadas")
	}
	if in.Project.DiscussionsReadOnly {
		return store.Discussion{}, userError("las discusiones de este proyecto están en solo lectura")
	}
	title := strings.TrimSpace(in.Title)
	if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
		return store.Discussion{}, campoerr.Con(userError("el título necesita entre 3 y 200 caracteres"), campoerr.Dato{Field: "title", Min: 3, Max: 200})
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
		return store.Discussion{}, campoerr.Con(userError("la fecha de cierre es de una encuesta: escribe también sus opciones"), campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	if in.PollMultiple && len(options) == 0 {
		return store.Discussion{}, campoerr.Con(userError("elegir varias respuestas es de una encuesta: escribe también sus opciones"), campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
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
		return store.Discussion{}, campoerr.Con(userError("la fecha de cierre tiene que estar por venir"), campoerr.Dato{Field: "poll_closes_at", Expected: "fecha futura"})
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
		return store.Discussion{}, campoerr.Con(userError("esa categoría no existe; las de este proyecto son: "+openCategories(cats)), campoerr.Dato{Field: "category", Allowed: openSlugs(cats)})
	}
	if cat.Archived {
		return store.Discussion{}, campoerr.Con(userError("esa categoría está archivada: elige otra de "+openCategories(cats)), campoerr.Dato{Field: "category", Allowed: openSlugs(cats)})
	}
	if RequiresPoll(cat) && len(options) == 0 {
		return store.Discussion{}, campoerr.Con(userError("una encuesta lleva de 2 a 8 opciones, una por línea"), campoerr.Dato{Field: "poll_options", Min: MinPollOptions, Max: MaxPollOptions})
	}
	if cat.Kind == CatAnnouncement && !in.IsMaintainer {
		return store.Discussion{}, userError("los anuncios los abre quien mantiene el proyecto")
	}
	if in.Release != uuid.Nil && cat.Kind != CatAnnouncement {
		return store.Discussion{}, userError("la discusión de una versión va en los anuncios")
	}
	if !in.IsMaintainer && !releasing {
		quotas, _, err := s.QuotasOf(ctx, in.Author)
		if err != nil {
			return store.Discussion{}, err
		}
		opened, err := s.discussionTimes(ctx, in.Author, in.Project.OrgID)
		if err != nil {
			return store.Discussion{}, err
		}
		if len(opened) >= quotas.DiscussionsPerDay {
			return store.Discussion{}, discussionsSpent(opened, quotas.DiscussionsPerDay, time.Now())
		}
	}
	// Primera contribución: lo que se podría abrir espera en la cola y aquí no se crea nada.
	if err := s.holdDiscussion(ctx, in, title, options); err != nil {
		return store.Discussion{}, err
	}
	var out store.Discussion
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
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
