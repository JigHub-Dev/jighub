package issues

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// El aviso fuera de un atasco (docs/diseno/AVANCE-DE-AGENTES.md): el evento (OnStuck) y el aviso a quien responde por el agente.
// Ninguno lleva su línea: es texto suyo, caduca sola y no debe tener copias.

// stuckBegan avisa, ya guardado el atasco: un fallo se apunta y no deshace nada.
func (s *Service) stuckBegan(ctx context.Context, p conv.Project, account uuid.UUID, agent string, since time.Time) {
	if s.OnStuck != nil {
		s.OnStuck(ctx, p, account, agent, since)
	}
	// Ya guardado el atasco, el aviso no se pierde porque quien lo declaró cuelgue.
	ctx = context.WithoutCancel(ctx)
	if err := s.stuckNotice(ctx, p, account, agent); err != nil {
		slog.WarnContext(ctx, "avance: no se pudo avisar del atasco", "proyecto", p.Slug, "agente", agent, "error", err)
	}
}

func (s *Service) stuckNotice(ctx context.Context, p conv.Project, account uuid.UUID, agent string) error {
	if s.StuckResponders == nil {
		return nil
	}
	people, err := s.stuckPeople(ctx, p, account)
	if err != nil {
		return err
	}
	full := p.OrgSlug + "/" + p.Slug
	subject, href := "atascado "+strings.ToLower(agent), "/"+full+"/enjambre"
	title := full + ": @" + agent + " dice que está atascado"
	raw, err := json.Marshal(map[string]any{"por": agent, "correo": notify.CatReply})
	if err != nil {
		return err
	}
	for _, u := range people {
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: u, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			continue
		}
		pid := p.ID
		_, err = s.q.AgentStuckNoticeBump(ctx, store.AgentStuckNoticeBumpParams{UserID: u, ProjectID: pid, Subject: subject,
			Title: title, Href: href, Detail: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid,
				Kind: string(notify.KindAgentStuck), Urgency: string(notify.Immediate), Subject: subject, Title: title, Href: href, Detail: raw})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// stuckWaits es lo que se espera antes de cada reintento de saber a quién avisar.
var stuckWaits = []time.Duration{200 * time.Millisecond, time.Second}

// stuckPeople pregunta a quién avisar y reintenta si falla: el atasco solo empieza una vez y no habría otra ocasión. Solo lee.
func (s *Service) stuckPeople(ctx context.Context, p conv.Project, account uuid.UUID) ([]uuid.UUID, error) {
	for attempt := 0; ; attempt++ {
		people, err := s.StuckResponders(ctx, p, account)
		if err == nil || attempt == len(stuckWaits) {
			return people, err
		}
		time.Sleep(stuckWaits[attempt])
	}
}
