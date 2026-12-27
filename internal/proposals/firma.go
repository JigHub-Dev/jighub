package proposals

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Por red, lo que se escribe en jig va firmado por una persona y jighub solo le da el token si puede escribirlo
// (internal/jigdauth). Aquí se dice en el contexto quién firma; por el socket local no cambia nada.

// actAs firma como u. Si la llamada viene de una petición manda quien la hace, con los límites de su token; si es una tarea de
// fondo (el vigilante de jigd), la hace jighub a nombre de u.
func (s *Service) actAs(ctx context.Context, p store.Project, u store.User, proposal uuid.UUID) context.Context {
	if _, ok := authz.ActorFrom(ctx); !ok {
		who := s.backed(ctx, p, u, proposal)
		ctx = authz.WithActor(ctx, func() authz.Actor { return who })
	}
	return asRequester(ctx)
}

// backed es u tal como puede actuar en una tarea de jighub sobre esa propuesta. Un agente de organización no tiene una persona
// detrás: actúa solo con el token con el que llegó la propuesta, mientras siga vivo y lo que alcance. Ningún otro suyo vale; sin
// él queda sin quien responda y no se le firma nada.
func (s *Service) backed(ctx context.Context, p store.Project, u store.User, proposal uuid.UUID) authz.Actor {
	who := authz.ActorOf(u)
	if u.Kind != "agent" || u.ResponsibleOrgID == nil {
		return who
	}
	origin, err := s.q.GetProposalOrigin(ctx, proposal)
	if err != nil || origin.AuthorID == nil || *origin.AuthorID != u.ID || origin.OriginTokenID == nil {
		return who
	}
	live, err := s.q.ListTokensOfUser(ctx, u.ID) // sin los revocados
	if err != nil {
		return who
	}
	for _, t := range live {
		if t.ID != *origin.OriginTokenID || t.ExpiresAt.Valid && !t.ExpiresAt.Time.After(time.Now()) {
			continue
		}
		if a := who.WithToken(tokens.ScopeOf(t)); authz.New(s.q).Can(ctx, a, authz.ProjectLand, authz.ProjectRes(p)) {
			return a
		}
	}
	return who
}

// noteOrigin apunta con qué token llegó una versión de la autora.
func (s *Service) noteOrigin(ctx context.Context, proposal uuid.UUID, u store.User) {
	// Una versión que sube otra persona ya no es la que llegó con ese token.
	if err := s.q.ClearProposalOrigin(ctx, store.ClearProposalOriginParams{ID: proposal, UploaderID: u.ID}); err != nil {
		slog.WarnContext(ctx, "no se pudo borrar el origen de la propuesta", "propuesta", proposal, "error", err)
	}
	a, ok := authz.ActorFrom(ctx)
	if !ok || a.ID != u.ID {
		return
	}
	var token *uuid.UUID
	if a.Token != nil && a.Token.ID != uuid.Nil {
		token = &a.Token.ID
	}
	if token != nil && u.Kind != "agent" {
		return // solo importa para los agentes; evita apuntar lo que no es un token largo de una persona
	}
	if err := s.q.SetProposalOrigin(ctx, store.SetProposalOriginParams{ID: proposal, AuthorID: u.ID, TokenID: token}); err != nil {
		slog.WarnContext(ctx, "no se pudo apuntar el origen de la propuesta", "propuesta", proposal, "error", err)
	}
}

// asRequester firma como quien hace la petición; sin nadie, jig solo recibe lo que la identidad de jighub puede.
func asRequester(ctx context.Context) context.Context {
	a, ok := authz.ActorFrom(ctx)
	if !ok || a.IsAnonymous() {
		return ctx
	}
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: a.Handle})
}

// noTrunkRole es lo que se enseña en una propuesta cuya autora no puede escribir en el proyecto: por red no tiene tronco.
const noTrunkRole = "Las pruebas no se han corrido porque quien envió la propuesta no tiene permiso para cambiar el proyecto. No hace falta enviarla otra vez: quien mantiene el proyecto puede aprobar que se corran o unirla sin probarla antes." // idioma: no (se guarda y se compara; ChecksIn lo traduce)

// refusedByRole dice si fue jighub quien negó el token: quien pide no puede eso en el proyecto.
func refusedByRole(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && je.Code == "Forbidden" && strings.Contains(string(je.Details), `"`+jigd.ReasonNoRole+`"`)
}
