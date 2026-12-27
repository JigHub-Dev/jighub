package proposals

// Lo que otro paquete hace más tarde, a nombre de quien lo pidió, cuando la propuesta entra (internal/llevar/alunir.go). El permiso
// se vuelve a comprobar con lo mismo que «Unir cuando pase» (automerge.go): la cuenta, su token o sesión, como están al actuar.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Cred es con qué se pidió algo: lo que hace falta para volver a comprobarlo.
type Cred struct {
	Token, Session, Grant *uuid.UUID
	Scope                 []byte // con Grant, a qué llegaba entonces la autorización de la aplicación
}

// CredOf es la credencial con la que actor está pidiendo; session, la sesión web si la hay.
func (s *Service) CredOf(ctx context.Context, actor authz.Actor, session *uuid.UUID) (Cred, error) {
	c, err := s.askedWith(ctx, actor, session)
	return Cred{Token: c.token, Session: c.session, Grant: c.grant, Scope: c.scope}, err
}

// Requester comprueba que account pueda hoy entrar cambios en el proyecto con aquella credencial, y devuelve el contexto con el que
// actúa. lost dice por qué ya no; err es que no se pudo comprobar.
func (s *Service) Requester(ctx context.Context, p store.Project, account uuid.UUID, c Cred) (context.Context, store.User, string, error) {
	return s.autoRequester(ctx, p, account, autoCred{token: c.Token, session: c.Session, grant: c.Grant, scope: c.Scope})
}

// LaterQueue encola un trabajo sobre la #number de un proyecto.
type LaterQueue func(ctx context.Context, project uuid.UUID, number int) error

// SetBackportQueue dice cómo se encola llevar a sus troncos lo pedido de una propuesta. Sin cola no se lleva nada solo.
func (s *Service) SetBackportQueue(f LaterQueue) {
	s.backports = f
}

// KickBackports encola llevar lo pedido de la #number, si hay algo esperando. Un fallo lo recupera el barrido.
func (s *Service) KickBackports(ctx context.Context, p store.Project, proposal uuid.UUID, number int) {
	if s.backports == nil {
		return
	}
	rows, err := s.q.ListProposalBackports(ctx, proposal)
	if err == nil {
		for _, r := range rows {
			if r.State == "waiting" {
				err = s.backports(ctx, p.ID, number)
				break
			}
		}
	}
	if err != nil {
		slog.Warn("propuestas: no se pudo encolar lo que hay que llevar a otros troncos", "proyecto", p.Slug, "propuesta", number, "error", err)
	}
}

// Note deja en la conversación de la #number algo que pasó; by nil: lo hizo jighub.
func (s *Service) Note(ctx context.Context, p store.Project, number int, by *store.User, kind string, data map[string]any) {
	actor := systemActor
	if by != nil {
		actor = convActor(*by)
	}
	if err := s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), actor, kind, data); err != nil {
		slog.Warn("propuestas: no se pudo anotar en la conversación", "proyecto", p.Slug, "propuesta", number, "error", err)
	}
	s.changed(p, number)
}

// TellAsker avisa a quien pidió algo de la #number (si es un agente, a su responsable) y a quien la propuso.
func (s *Service) TellAsker(ctx context.Context, p store.Project, number int, asker uuid.UUID, what func(context.Context) string, kind string) {
	if s.hub == nil {
		return
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		slog.Warn("propuestas: no se pudo avisar", "proyecto", p.Slug, "propuesta", number, "error", err)
		return
	}
	to := []uuid.UUID{s.answersFor(ctx, asker)}
	if t, ok := recipientOf(row); ok && t != to[0] {
		to = append(to, t)
	}
	say := wordings(ctx, func(c context.Context) notify.Wording { return notify.Wording{Title: what(c)} })
	s.publish(ctx, nil, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: to, Actor: systemActor.Name, Subject: subjectOf(row.Number),
		Title: say[idioma.ES].Title, Wordings: say, Href: s.Href(ctx, p, number), Key: fmt.Sprintf("propuesta:%s:%d:%s", p.ID, number, kind),
		Data: map[string]any{"number": row.Number}, Mail: notify.CatReview,
	})
}
