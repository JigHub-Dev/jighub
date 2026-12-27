package accounts

// El aviso de una organización para sus miembros: un texto corto con fecha de fin que sale arriba de sus páginas. Lo publica
// o lo quita quien es dueño (un token o un agente, con org.announce marcado) y lo leen los miembros.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/aviso"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func init() { Reserved["aviso-organizacion"] = true }

// Días que dura el aviso si no se dice otra cosa, y como mucho.
const (
	OrgAnnouncementDays    = 7
	MaxOrgAnnouncementDays = 30
)

// OrgNotice es el aviso de una organización.
type OrgNotice struct {
	ID           uuid.UUID
	Text         string
	Starts, Ends time.Time
}

// announce corre fn si c puede publicar avisos en la organización.
func (s *Service) announce(ctx context.Context, c Caller, org store.Organization, fn func(ctx context.Context, q *store.Queries) error) error {
	res, act := authz.OrgRes(org.ID), authz.OrgSettings
	if c.Actor.Token != nil {
		act = authz.OrgAnnounce
	} else if !c.Actor.IsHuman() {
		return errFijo(KindForbidden, textos.OrgBErrNoPublicarAvisos)
	}
	if err := s.must(ctx, c, act, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, act, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, fn)
}

// SetOrgNotice publica el aviso en lugar del que hubiera, desde ahora y durante days días (0: OrgAnnouncementDays).
func (s *Service) SetOrgNotice(ctx context.Context, c Caller, org store.Organization, text string, days int) (out OrgNotice, err error) {
	if days == 0 {
		days = OrgAnnouncementDays
	}
	if days < 1 || days > MaxOrgAnnouncementDays {
		return out, atField(errCon1(KindInvalid, textos.OrgBErrAvisoDura, MaxOrgAnnouncementDays), badNoticeDays)
	}
	now := s.now()
	out = OrgNotice{Starts: now, Ends: now.AddDate(0, 0, days)}
	if out.Text, err = aviso.Check(text, out.Starts, out.Ends, now); err != nil {
		why := err
		return out, atField(errVisto(KindInvalid, func(ctx context.Context) string { return idioma.Mensaje(ctx, why) }), badNoticeText)
	}
	err = s.announce(ctx, c, org, func(ctx context.Context, q *store.Queries) (err error) {
		held, err := q.ModerationHoldsOrgPage(ctx, org.ID)
		if err != nil {
			return err
		}
		if held {
			return errFijo(KindConflict, textos.OrgBErrAvisoModerado)
		}
		if out.ID, err = q.PutOrgAnnouncement(ctx, store.PutOrgAnnouncementParams{OrgID: org.ID, Body: out.Text,
			StartsAt: pgtype.Timestamptz{Time: out.Starts, Valid: true}, EndsAt: pgtype.Timestamptz{Time: out.Ends, Valid: true}}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAnnouncementSet, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"aviso": out.Text, "hasta": out.Ends.UTC().Format(time.RFC3339)}}.By(c.Actor))
	})
	return out, err
}

// ClearOrgNotice quita el aviso. Sin aviso no hace nada.
func (s *Service) ClearOrgNotice(ctx context.Context, c Caller, org store.Organization) error {
	return s.announce(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		n, err := q.DeleteOrgAnnouncement(ctx, org.ID)
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAnnouncementRemoved, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
}

// OrgNotice es el aviso a la vista; ok en false si no hay. Solo para miembros.
func (s *Service) OrgNotice(ctx context.Context, c Caller, org store.Organization) (out OrgNotice, ok bool, err error) {
	if err := s.must(ctx, c, authz.OrgRead, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, false, err
	}
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID}); errors.Is(err, pgx.ErrNoRows) {
			return errFijo(KindForbidden, textos.OrgBErrAvisoMiembros)
		} else if err != nil {
			return err
		}
		row, err := q.GetOrgAnnouncement(ctx, org.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out, ok = OrgNotice{ID: row.ID, Text: row.Body, Starts: row.StartsAt.Time, Ends: row.EndsAt.Time}, true
		return nil
	})
	return out, ok, err
}
