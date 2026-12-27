package accounts

// Pausar de una vez todos los agentes a cargo de una persona o de una organización: el freno de cuando algo va mal y no se
// sabe cuál. Cada uno se pausa con las reglas de PauseAgent; quitar la pausa sigue siendo de uno en uno, en la web.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// NoAgentsToStop es la respuesta a pedirlo sobre una organización que no existe o donde no se gestiona ningún agente.
var NoAgentsToStop = textos.OrgAErrNoAgentsThere.En(idioma.ES)

// PauseAgents pausa los agentes que responden ante c, o ante la organización org si no va vacía, y devuelve los que
// pausó ahora. Los que ya estaban en pausa o desactivados no cambian. Solo una persona: un agente no frena a otros.
func (s *Service) PauseAgents(ctx context.Context, c Caller, org, reason string) ([]string, error) {
	if !c.Actor.IsHuman() {
		return nil, forbidden("Un agente solo se pausa a sí mismo.") // idioma: no, solo lo ve un token
	}
	var agents []store.User
	var err error
	if org == "" {
		agents, err = s.q.ListAgentsOfUser(ctx, &c.Actor.ID)
	} else {
		o, oerr := s.q.GetOrgBySlug(ctx, org)
		if errors.Is(oerr, pgx.ErrNoRows) {
			return nil, errFijo(KindNotFound, textos.OrgAErrNoAgentsThere)
		}
		if oerr != nil {
			return nil, oerr
		}
		agents, err = s.q.ListAgentsOfOrg(ctx, &o.ID)
	}
	if err != nil {
		return nil, err
	}
	var mine []store.User
	for _, a := range agents {
		may, err := s.MayStopAgent(ctx, c, a)
		if err != nil {
			return nil, err
		}
		if may {
			mine = append(mine, a)
		}
	}
	if org != "" && len(mine) == 0 {
		return nil, errFijo(KindNotFound, textos.OrgAErrNoAgentsThere)
	}
	paused := []string{}
	for _, a := range mine {
		if a.DisabledAt.Valid || a.PausedAt.Valid {
			continue
		}
		if err := s.PauseAgent(ctx, c, a, reason); err != nil {
			if KindOf(err) == KindConflict { // lo pausaron o desactivaron mientras tanto
				continue
			}
			return paused, err
		}
		paused = append(paused, a.Handle)
	}
	return paused, nil
}
