package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/aviso"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El aviso de la instalación: solo quien la administra lo publica o lo quita, y cada cambio queda en la auditoría.

func init() { Reserved["aviso-instalacion"] = true }

// mustAnnounce pasa a la persona que administra la instalación: con su sesión, o con un token suyo sin recortar a unos
// proyectos u organizaciones que lleve instance.manage (lo mismo que el mantenimiento por /api/v1).
func (s *Service) mustAnnounce(ctx context.Context, c Caller) error {
	if t := c.Actor.Token; t != nil && c.Actor.IsHuman() && t.Permissions[authz.InstanceManage] && !t.ListsProjects() {
		c.Actor.Token = nil // c es una copia: la auditoría sigue apuntando el token
	}
	return s.mustAdmin(ctx, c, "aviso de la instalación") // idioma: no, auditoría
}

// Announcement es el aviso guardado, esté o no a la vista; ok en false si no hay ninguno. Quien no administra la instalación
// solo debe ver el que está a la vista (ActiveAt): es el que sale arriba de las páginas, también sin entrar.
func (s *Service) Announcement(ctx context.Context) (aviso.Announcement, bool, error) {
	return aviso.Read(ctx, s.pool)
}

// PublishAnnouncement publica el aviso en lugar del que hubiera. starts a cero: desde ahora. incident nil: sin enlace.
func (s *Service) PublishAnnouncement(ctx context.Context, c Caller, text string, starts, ends time.Time, incident *uuid.UUID) error {
	if err := s.mustAnnounce(ctx, c); err != nil {
		return err
	}
	now := time.Now()
	if starts.IsZero() {
		starts = now
	}
	text, err := aviso.Check(text, starts, ends, now)
	if err != nil {
		return errVisto(KindInvalid, func(ctx context.Context) string { return idioma.Mensaje(ctx, err) })
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if incident != nil {
			var found bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM service_incidents WHERE id = $1)`, *incident).Scan(&found); err != nil {
				return err
			}
			if !found {
				return errFijo(KindInvalid, textos.OrgBErrNoIncidente)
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
	if err := s.mustAnnounce(ctx, c); err != nil {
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
