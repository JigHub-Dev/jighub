package replies

// Plantillas de respuesta compartidas (docs/ISSUES.md, «Plantillas de respuesta»): las de un proyecto, que escribe quien puede
// ajustarlo, y las de una organización, que escribe un dueño. Se ofrecen junto a las respuestas guardadas de cada persona y admiten
// las mismas variables.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxShared es cuántas plantillas puede tener un proyecto, y también cada organización.
const MaxShared = 100

var (
	ErrSharedTaken    = idioma.NuevoError(textos.ProyectoBaseBPlantillaRepetida)
	ErrSharedLimit    = idioma.NuevoError(textos.ProyectoBaseBPlantillaTope)
	ErrSharedNotFound = idioma.NuevoError(textos.ProyectoBaseBPlantillaNoExiste)
)

// Shared es una plantilla compartida. Project dice si es del proyecto (si no, de la organización).
type Shared struct {
	ID        uuid.UUID
	Title     string
	Body      string
	Project   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Scope dice de quién son las plantillas que se escriben: con Project nil, de la organización.
type Scope struct {
	Org     uuid.UUID
	Project *uuid.UUID
}

func (s Scope) owns(r store.SharedReply) bool {
	if s.Project == nil {
		return r.ProjectID == nil
	}
	return r.ProjectID != nil && *r.ProjectID == *s.Project
}

func sharedView(r store.SharedReply) Shared {
	return Shared{ID: r.ID, Title: r.Title, Body: r.Body, Project: r.ProjectID != nil, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
}

func (s *Service) shared(ctx context.Context, org uuid.UUID, project *uuid.UUID) ([]Shared, error) {
	rows, err := s.q.ListSharedReplies(ctx, store.ListSharedRepliesParams{OrgID: org, ProjectID: project})
	if err != nil {
		return nil, err
	}
	out := make([]Shared, 0, len(rows))
	for _, r := range rows {
		out = append(out, sharedView(r))
	}
	return out, nil
}

// ListScope devuelve las plantillas propias de ese proyecto o de esa organización, por título.
func (s *Service) ListScope(ctx context.Context, sc Scope) ([]Shared, error) {
	all, err := s.shared(ctx, sc.Org, sc.Project)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, x := range all {
		if x.Project == (sc.Project != nil) {
			out = append(out, x)
		}
	}
	return out, nil
}

// Visible devuelve las plantillas que el actor ve al comentar en el proyecto: las del proyecto si es miembro de él y las de la
// organización si es de ella. A quien llega de fuera a un proyecto público no se le enseña ninguna.
func (s *Service) Visible(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project) ([]Shared, error) {
	if actor.IsAnonymous() || !az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return nil, nil
	}
	role, err := az.OrgRole(ctx, actor, p.OrgID)
	if err != nil {
		return nil, err
	}
	inOrg, inProject := role != authz.RoleNone, az.Member(ctx, actor, authz.ProjectRes(p))
	if !inOrg && !inProject {
		return nil, nil
	}
	all, err := s.shared(ctx, p.OrgID, &p.ID)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, x := range all {
		if x.Project && inProject || !x.Project && inOrg {
			out = append(out, x)
		}
	}
	return out, nil
}

// GetShared lee una plantilla de ese alcance; la de otro no existe.
func (s *Service) GetShared(ctx context.Context, sc Scope, id uuid.UUID) (Shared, error) {
	r, err := s.q.GetSharedReply(ctx, store.GetSharedReplyParams{ID: id, OrgID: sc.Org})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sc.owns(r)) {
		return Shared{}, ErrSharedNotFound
	} else if err != nil {
		return Shared{}, err
	}
	return sharedView(r), nil
}

// CreateShared guarda una plantilla nueva en ese alcance.
func (s *Service) CreateShared(ctx context.Context, sc Scope, title, body string) (Shared, error) {
	title, body, err := Clean(title, body)
	if err != nil {
		return Shared{}, err
	}
	key := "plantillas:" + sc.Org.String()
	if sc.Project != nil {
		key += ":" + sc.Project.String()
	}
	var r store.SharedReply
	err = s.enOrden(ctx, key, func(q store.Querier) (err error) {
		r, err = q.CreateSharedReply(ctx, store.CreateSharedReplyParams{OrgID: sc.Org, ProjectID: sc.Project, Title: title, Body: body, MaxTotal: MaxShared})
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Shared{}, ErrSharedLimit
	case isUnique(err):
		return Shared{}, ErrSharedTaken
	case err != nil:
		return Shared{}, err
	}
	return sharedView(r), nil
}

// UpdateShared cambia el título y el texto de una plantilla de ese alcance.
func (s *Service) UpdateShared(ctx context.Context, sc Scope, id uuid.UUID, title, body string) (Shared, error) {
	title, body, err := Clean(title, body)
	if err != nil {
		return Shared{}, err
	}
	if _, err := s.GetShared(ctx, sc, id); err != nil {
		return Shared{}, err
	}
	r, err := s.q.UpdateSharedReply(ctx, store.UpdateSharedReplyParams{ID: id, OrgID: sc.Org, Title: title, Body: body})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Shared{}, ErrSharedNotFound
	case isUnique(err):
		return Shared{}, ErrSharedTaken
	case err != nil:
		return Shared{}, err
	}
	return sharedView(r), nil
}

// DeleteShared borra una plantilla de ese alcance.
func (s *Service) DeleteShared(ctx context.Context, pool *pgxpool.Pool, by authz.Actor, sc Scope, id uuid.UUID) error {
	if _, err := s.GetShared(ctx, sc, id); err != nil {
		return err
	}
	del := func(ctx context.Context, q store.Querier) error {
		n, err := q.DeleteSharedReply(ctx, store.DeleteSharedReplyParams{ID: id, OrgID: sc.Org})
		if err == nil && n == 0 {
			return ErrSharedNotFound
		}
		return err
	}
	if by.IsHuman() {
		return del(ctx, s.q)
	}
	if sc.Project == nil {
		return papelera.ErrOrgWide
	}
	return papelera.Delete(ctx, pool, by, papelera.What{Kind: papelera.ReplyTemplate, ID: id, Org: sc.Org, Project: *sc.Project}, func(ctx context.Context, tx pgx.Tx) error {
		return del(ctx, store.New(tx))
	})
}

// Vars son los valores de las variables de una plantilla: {autor}, {yo}, {proyecto} y {numero}.
type Vars struct{ Author, Me, Project, Number string }

// Fill pone los valores que se conocen. La variable sin valor se queda escrita, para que quien comenta la vea.
func Fill(body string, v Vars) string {
	var pairs []string
	for _, kv := range [][2]string{{"{autor}", v.Author}, {"{yo}", v.Me}, {"{proyecto}", v.Project}, {"{numero}", v.Number}} {
		if kv[1] != "" {
			pairs = append(pairs, kv[0], kv[1])
		}
	}
	return strings.NewReplacer(pairs...).Replace(body)
}
