// Package resumen guarda el resumen de una conversación (issue, propuesta o discusión) que escribe el agente de quien lo pide.
// jighub no llama a ningún modelo: el agente lee la conversación por la API y publica el texto. Hay uno por conversación, fijado
// arriba, que dice quién lo hizo y hasta dónde llega. Si algo de lo resumido se borra, se oculta o se elimina, la base le quita
// el texto (migración 20261231930100).
package resumen

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// MaxBody es el largo máximo del texto, en caracteres.
const MaxBody = 8000

var (
	ErrBody     = errors.New("el resumen debe tener entre 1 y 8000 caracteres")
	ErrReadAt   = errors.New("falta «read_at»: es el que dio la primera página de la conversación al leerla")
	ErrOutrun   = errors.New("desde que leíste la conversación se borró u ocultó algo: vuelve a leerla y rehaz el resumen")
	ErrNotFound = errors.New("esta conversación no tiene resumen")
)

// Summary es el resumen de una conversación.
type Summary struct {
	AgentID       uuid.UUID
	ResponsibleID *uuid.UUID
	Agent         string
	Responsible   string // de quién es el agente; vacío si es de una organización
	Body          string // Markdown; vacío si Withdrawn
	CreatedAt     time.Time
	UpTo          time.Time
	New           int  // comentarios posteriores a UpTo
	Edited        bool // algo de lo resumido se editó después
	Withdrawn     bool // se borró u ocultó algo de lo que resumía: ya no hay texto
}

// Service administra los resúmenes.
type Service struct {
	q    store.Querier
	conv *conv.Service
}

// New arma el servicio.
func New(q store.Querier, cv *conv.Service) *Service { return &Service{q: q, conv: cv} }

func handle(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Get devuelve el resumen de la conversación, o nil si no tiene.
func (s *Service) Get(ctx context.Context, sub conv.Subject) (*Summary, error) {
	r, err := s.q.GetConvSummary(ctx, store.GetConvSummaryParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	d, err := s.q.ConvSummaryDrift(ctx, store.ConvSummaryDriftParams{Upto: r.UptoAt, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return nil, err
	}
	out := &Summary{AgentID: r.AgentID, ResponsibleID: r.ResponsibleID, Agent: handle(r.AgentHandle), Responsible: handle(r.ResponsibleHandle),
		Body: r.Body, CreatedAt: r.CreatedAt.Time, UpTo: r.UptoAt.Time, New: int(d.Fresh), Edited: d.Edited > 0, Withdrawn: r.WithdrawnAt.Valid}
	if out.Withdrawn {
		out.Body = ""
	}
	return out, nil
}

// Input es lo que publica un agente.
type Input struct {
	Agent       uuid.UUID
	Responsible *uuid.UUID
	Body        string
	ReadAt      time.Time // cuándo empezó a leer la conversación: hasta ahí llega el resumen
}

// Publish guarda el resumen, sustituyendo el que hubiera, y da por atendida la petición de su responsable.
func (s *Service) Publish(ctx context.Context, sub conv.Subject, in Input) (*Summary, error) {
	body := strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	if n := utf8.RuneCountInString(body); n < 1 || n > MaxBody {
		return nil, ErrBody
	}
	if in.ReadAt.IsZero() {
		return nil, ErrReadAt
	}
	at := in.ReadAt
	if now := time.Now(); at.After(now) {
		at = now
	}
	upto := pgtype.Timestamptz{Time: at, Valid: true}
	outrun, err := s.q.ConvSummaryOutrun(ctx, store.ConvSummaryOutrunParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Since: upto})
	if err != nil {
		return nil, err
	}
	if outrun {
		return nil, ErrOutrun
	}
	err = s.q.UpsertConvSummary(ctx, store.UpsertConvSummaryParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
		AgentID: in.Agent, ResponsibleID: in.Responsible, Body: body, UptoAt: upto})
	if err != nil {
		return nil, err
	}
	if in.Responsible != nil {
		if _, err := s.Cancel(ctx, sub, *in.Responsible); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, sub)
}

// Delete quita el resumen.
func (s *Service) Delete(ctx context.Context, sub conv.Subject) error {
	n, err := s.q.DeleteConvSummary(ctx, store.DeleteConvSummaryParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Request anota que user espera un resumen de su agente. Es idempotente.
func (s *Service) Request(ctx context.Context, sub conv.Subject, user uuid.UUID) error {
	return s.q.AddSummaryRequest(ctx, store.AddSummaryRequestParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: user})
}

// Cancel retira la petición; dice si había una.
func (s *Service) Cancel(ctx context.Context, sub conv.Subject, user uuid.UUID) (bool, error) {
	n, err := s.q.RemoveSummaryRequest(ctx, store.RemoveSummaryRequestParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: user})
	return n > 0, err
}

// Requested dice si user está esperando un resumen.
func (s *Service) Requested(ctx context.Context, sub conv.Subject, user uuid.UUID) (bool, error) {
	return s.q.HasSummaryRequest(ctx, store.HasSummaryRequestParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: user})
}

// Allowed dice si el actor puede pedir o publicar un resumen: puede comentar y es miembro del proyecto o abrió la conversación
// (él o quien responde por él). Lo fijado arriba no lo pone cualquiera que pase por un proyecto público.
func (s *Service) Allowed(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project, sub conv.Subject, sponsor *uuid.UUID) bool {
	res := authz.ProjectRes(p)
	if actor.IsAnonymous() || !az.Can(ctx, actor, authz.ProjectComment, res) {
		return false
	}
	if az.Member(ctx, actor, res) {
		return true
	}
	d, err := s.conv.Description(ctx, sub)
	if err != nil || d.Author.ID == nil {
		return false
	}
	return *d.Author.ID == actor.ID || (sponsor != nil && *d.Author.ID == *sponsor)
}

// CanRemove dice si el actor puede borrar sum: la persona de quien es el agente, el propio agente u otro de la misma persona, o
// quien hace triaje.
func CanRemove(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project, sum *Summary, sponsor *uuid.UUID) bool {
	if actor.IsAnonymous() {
		return false
	}
	if sum.AgentID == actor.ID {
		return true
	}
	if r := sum.ResponsibleID; r != nil && (*r == actor.ID || (sponsor != nil && *r == *sponsor)) && az.Can(ctx, actor, authz.ProjectComment, authz.ProjectRes(p)) {
		return true
	}
	return az.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
}
