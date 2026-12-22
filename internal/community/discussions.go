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
		"Llegaste al máximo de %d discusiones nuevas en 24 horas (las de tus agentes cuentan). Puedes volver a intentarlo dentro de %s.", most, tope.Wait(retry))}}
}

// Tipos de categoría de discusión.
const (
	CatGeneral      = "general"
	CatQuestion     = "pregunta" // se marca una respuesta
	CatAnnouncement = "anuncio"  // solo quienes mantienen el proyecto abren
)

// DefaultCategories son las categorías que recibe un proyecto la primera vez que alguien entra a Discusiones.
var DefaultCategories = []store.CreateDiscussionCategoryParams{
	{Slug: "anuncios", Name: "Anuncios", Description: "Novedades del proyecto. Las abre quien lo mantiene.", Kind: CatAnnouncement, Position: 0},
	{Slug: "preguntas", Name: "Preguntas", Description: "Dudas de uso. Se marca la respuesta que resolvió.", Kind: CatQuestion, Position: 1},
	{Slug: "ideas", Name: "Ideas", Description: "Propuestas para pensar antes de escribir código.", Kind: CatGeneral, Position: 2},
	{Slug: "mostrar", Name: "Mostrar y contar", Description: "Lo que hiciste con el proyecto.", Kind: CatGeneral, Position: 3},
	{Slug: "general", Name: "General", Description: "Todo lo demás.", Kind: CatGeneral, Position: 4},
	{Slug: PollCategorySlug, Name: "Encuestas", Description: "Una pregunta con 2 a 6 opciones y un voto por persona.", Kind: CatGeneral, Position: 5},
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
	// PollOptions son las opciones de una encuesta, una por entrada: de 2 a 6 o ninguna (discusiones_avanzadas.go).
	PollOptions []string
	// BodyBytes es lo que medirá el texto, para los topes de escritura.
	BodyBytes int
	// Release es la versión publicada que anuncia (discusion_de_version.go); cero: ninguna.
	Release uuid.UUID
}

// OpenDiscussion crea la discusión (sin su cuerpo: el texto largo es la descripción de su conversación). Aplica el bloqueo del
// proyecto, el interruptor de discusiones y el cupo diario del responsable según su reputación.
func (s *Service) OpenDiscussion(ctx context.Context, in NewDiscussion) (store.Discussion, error) {
	if !in.Project.DiscussionsOn {
		return store.Discussion{}, userError("este proyecto tiene las discusiones apagadas")
	}
	title := strings.TrimSpace(in.Title)
	if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
		return store.Discussion{}, userError("el título necesita entre 3 y 200 caracteres")
	}
	options, err := CleanPollOptions(in.PollOptions)
	if err != nil {
		return store.Discussion{}, err
	}
	if blocked, err := s.BlockedInProject(ctx, in.Project.ID, in.Author); err != nil {
		return store.Discussion{}, err
	} else if blocked {
		return store.Discussion{}, ErrBlocked
	}
	if err := s.Gate(ctx, in.Project, in.Author, ActDiscussion); err != nil {
		return store.Discussion{}, err
	}
	if _, err := s.Categories(ctx, in.Project.ID); err != nil { // la primera discusión siembra las categorías
		return store.Discussion{}, err
	}
	cat, err := s.q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: in.Project.ID, Slug: in.Category})
	if err != nil {
		return store.Discussion{}, userError("esa categoría no existe")
	}
	if cat.Archived {
		return store.Discussion{}, userError("esa categoría está archivada: elige otra")
	}
	if cat.Slug == PollCategorySlug && len(options) == 0 {
		return store.Discussion{}, userError("una encuesta lleva de 2 a 6 opciones, una por línea")
	}
	if cat.Kind == CatAnnouncement && !in.IsMaintainer {
		return store.Discussion{}, userError("los anuncios los abre quien mantiene el proyecto")
	}
	if in.Release != uuid.Nil && cat.Kind != CatAnnouncement {
		return store.Discussion{}, userError("la discusión de una versión va en los anuncios")
	}
	if !in.IsMaintainer {
		quotas, _, err := s.QuotasOf(ctx, in.Author)
		if err != nil {
			return store.Discussion{}, err
		}
		ids, err := s.FamilyIDs(ctx, Root(in.Author))
		if err != nil {
			return store.Discussion{}, err
		}
		var opened []time.Time
		for _, id := range ids {
			id := id
			c, err := s.q.ListDiscussionTimesBy(ctx, store.ListDiscussionTimesByParams{AuthorID: &id, CreatedAt: ts(since24h())})
			if err != nil {
				return store.Discussion{}, err
			}
			for _, at := range c {
				opened = append(opened, at.Time)
			}
		}
		if len(opened) >= quotas.DiscussionsPerDay {
			return store.Discussion{}, discussionsSpent(opened, quotas.DiscussionsPerDay, time.Now())
		}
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
		if len(options) == 0 {
			return nil
		}
		if err := q.MarkDiscussionPoll(ctx, out.ID); err != nil {
			return err
		}
		out.Poll = true
		for i, label := range options {
			if err := q.InsertPollOption(ctx, store.InsertPollOptionParams{DiscussionID: out.ID, Position: int32(i), Label: label}); err != nil {
				return err
			}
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
