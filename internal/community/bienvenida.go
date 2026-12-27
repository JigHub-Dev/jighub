package community

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/store"
)

// Welcome son los hechos de una cuenta con los que se marcan los primeros pasos. Todo sale de datos reales, nada se declara.
type Welcome struct {
	Passkeys   int  // passkeys registradas
	HasBio     bool // el perfil tiene una descripción
	Stars      int  // proyectos destacados
	Watches    int  // proyectos observados a propósito (con avisos)
	Agents     int  // agentes activos de la cuenta
	Tokens     int  // tokens vigentes de la cuenta y de sus agentes
	TokensUsed int  // tokens de la cuenta y de sus agentes que ya se usaron alguna vez
	Lands      int  // cambios en algún tronco con el nombre de la cuenta o de sus agentes
}

// Fresh dice si la cuenta todavía no hizo nada de lo que muestra la bienvenida salvo, a lo sumo, entrar y poner su passkey o su perfil.
func (w Welcome) Fresh() bool {
	return w.Stars == 0 && w.Watches == 0 && w.Agents == 0 && w.Tokens == 0 && w.Lands == 0
}

// ownFamily es Family de la raíz de u. Si la raíz es ella misma, su ficha es la de la sesión y no se vuelve a pedir.
func (s *Service) ownFamily(ctx context.Context, u store.User) ([]store.User, error) {
	root := Root(u)
	if root != u.ID {
		return s.Family(ctx, root)
	}
	agents, err := s.q.ListAgentsOfUser(ctx, &root)
	if err != nil {
		return nil, err
	}
	return append([]store.User{u}, agents...), nil
}

// WelcomeFacts lee los hechos de una persona (y de sus agentes) para los primeros pasos.
func (s *Service) WelcomeFacts(ctx context.Context, u store.User) (Welcome, error) {
	fam, err := s.ownFamily(ctx, u)
	if err != nil {
		return Welcome{}, err
	}
	ids := make([]uuid.UUID, 0, len(fam))
	agents := 0
	for _, m := range fam {
		ids = append(ids, m.ID)
		if m.Kind == "agent" && !m.DisabledAt.Valid {
			agents++
		}
	}
	w := Welcome{Agents: agents, HasBio: strings.TrimSpace(u.Bio) != ""}
	err = db.Joined{Pool: s.pool}.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM webauthn_credentials WHERE user_id = $1),
		       (SELECT count(*) FROM stars WHERE user_id = $1),
		       (SELECT count(*) FROM project_subscriptions WHERE user_id = $1 AND explicit AND level <> 'silencio'),
		       (SELECT count(*) FROM api_tokens WHERE user_id = ANY($2) AND revoked_at IS NULL AND expires_at > now()),
		       (SELECT count(*) FROM api_tokens WHERE user_id = ANY($2) AND last_used_at IS NOT NULL),
		       (SELECT count(*) FROM trunk_index t WHERE t.kind = 'land' AND `+authored+`$3)))`,
		u.ID, ids, s.JigNames(ctx, fam)).Scan(&w.Passkeys, &w.Stars, &w.Watches, &w.Tokens, &w.TokensUsed, &w.Lands)
	return w, err
}
