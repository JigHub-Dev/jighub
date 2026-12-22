package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/aviso"
	"jighub/internal/store"
)

// El aviso de la instalación: solo quien la administra lo publica o lo quita, y cada cambio queda en la auditoría.

func init() { Reserved["aviso-instalacion"] = true }

// PublishAnnouncement publica el aviso en lugar del que hubiera. starts a cero: desde ahora. incident nil: sin enlace.
func (s *Service) PublishAnnouncement(ctx context.Context, c Caller, text string, starts, ends time.Time, incident *uuid.UUID) error {
	if err := s.mustAdmin(ctx, c, "aviso de la instalación"); err != nil {
		return err
	}
	now := time.Now()
	if starts.IsZero() {
		starts = now
	}
	text, err := aviso.Check(text, starts, ends, now)
	if err != nil {
		return invalid("%s", err)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if incident != nil {
			var found bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM service_incidents WHERE id = $1)`, *incident).Scan(&found); err != nil {
				return err
			}
			if !found {
				return invalid("Ese incidente no existe.")
			}
		}
		by := c.Actor.ID
		id, err := aviso.Put(ctx, tx, aviso.Announcement{Text: text, Starts: starts, Ends: ends, Incident: incident}, &by)
		if err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{Action: audit.NoticeSet, ResourceKind: "instance", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"aviso": text, "desde": starts.UTC().Format(time.RFC3339), "hasta": ends.UTC().Format(time.RFC3339)}}.By(c.Actor))
	})
}

// WithdrawAnnouncement quita el aviso, esté o no a la vista.
func (s *Service) WithdrawAnnouncement(ctx context.Context, c Caller) error {
	if err := s.mustAdmin(ctx, c, "aviso de la instalación"); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		was, err := aviso.Clear(ctx, tx)
		if err != nil || !was {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{Action: audit.NoticeCleared, ResourceKind: "instance", IP: c.IP}.By(c.Actor))
	})
}
