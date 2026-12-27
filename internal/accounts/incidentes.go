package accounts

import (
	"context"
	"errors"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// La página de estado del servicio: la publica y escribe sus incidentes solo quien administra la instalación, y cada cambio
// queda en la auditoría.

func init() { Reserved["estado-del-servicio"] = true }

// SetStatusPage publica o retira la página de estado.
func (s *Service) SetStatusPage(ctx context.Context, c Caller, public bool) error {
	if err := s.mustAdminWithToken(ctx, c, "estado del servicio"); err != nil { // idioma: no
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		by := c.Actor.ID
		if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: estado.SettingPublic, Value: strconv.FormatBool(public), UpdatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.StatusPageChanged, ResourceKind: "instance", ResourceID: estado.SettingPublic, IP: c.IP,
			Detail: map[string]any{"publicada": public}}.By(c.Actor))
	})
}

func incidentText(body string) (string, error) {
	body = estado.CleanBody(body)
	switch {
	case body == "":
		return "", errFijo(KindInvalid, textos.OrgDIncWhat)
	case utf8.RuneCountInString(body) > estado.MaxBody:
		return "", errCon1(KindInvalid, textos.OrgDIncTextLong, estado.MaxBody)
	}
	return body, nil
}

// OpenIncident abre un incidente con su primer texto. part vacía: no es de una parte concreta.
func (s *Service) OpenIncident(ctx context.Context, c Caller, title, part, body string) error {
	if err := s.mustAdminWithToken(ctx, c, "abrir un incidente"); err != nil { // idioma: no
		return err
	}
	title = estado.CleanTitle(title)
	switch {
	case title == "":
		return errFijo(KindInvalid, textos.OrgDIncNeedTitle)
	case utf8.RuneCountInString(title) > estado.MaxTitle:
		return errCon1(KindInvalid, textos.OrgDIncTitleLong, estado.MaxTitle)
	case !estado.ValidPart(part):
		return errFijo(KindInvalid, textos.OrgDIncNoPart)
	}
	body, err := incidentText(body)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var open int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM service_incidents WHERE closed_at IS NULL`).Scan(&open); err != nil {
			return err
		}
		if open >= estado.MaxOpen {
			return errCon1(KindConflict, textos.OrgDIncTooMany, open)
		}
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO service_incidents (title, part, opened_by) VALUES ($1, $2, $3) RETURNING id`, title, part, c.Actor.ID).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_incident_updates (incident_id, body, author_id) VALUES ($1, $2, $3)`, id, body, c.Actor.ID); err != nil {
			return err
		}
		if err := estado.Enqueue(ctx, tx, id); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{Action: audit.StatusIncidentOpened, ResourceKind: "instance", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"titulo": title}}.By(c.Actor))
	})
}

// NoteIncident añade un texto a un incidente abierto y, con closing, lo cierra. Al cerrar sin texto queda «Resuelto.».
func (s *Service) NoteIncident(ctx context.Context, c Caller, id uuid.UUID, body string, closing bool) error {
	if err := s.mustAdminWithToken(ctx, c, "actualizar un incidente"); err != nil { // idioma: no
		return err
	}
	if closing && estado.CleanBody(body) == "" {
		body = textos.OrgDIncResolved.En(idioma.ES) // se guarda
	}
	body, err := incidentText(body)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var title string
		var closed bool
		err := tx.QueryRow(ctx, `SELECT title, closed_at IS NOT NULL FROM service_incidents WHERE id = $1 FOR UPDATE`, id).Scan(&title, &closed)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errFijo(KindNotFound, textos.OrgDIncMissing)
		case err != nil:
			return err
		case closed:
			return errFijo(KindConflict, textos.OrgDIncClosedErr)
		}
		var updates int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM service_incident_updates WHERE incident_id = $1`, id).Scan(&updates); err != nil {
			return err
		}
		if updates >= estado.MaxUpdates && !closing {
			return errCon1(KindConflict, textos.OrgDIncTooLong, updates)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_incident_updates (incident_id, body, author_id) VALUES ($1, $2, $3)`, id, body, c.Actor.ID); err != nil {
			return err
		}
		if err := estado.Enqueue(ctx, tx, id); err != nil {
			return err
		}
		action := audit.StatusIncidentUpdated
		if closing {
			action = audit.StatusIncidentClosed
			if _, err := tx.Exec(ctx, `UPDATE service_incidents SET closed_at = now() WHERE id = $1`, id); err != nil {
				return err
			}
		}
		return audit.Write(ctx, store.New(tx), audit.Event{Action: action, ResourceKind: "instance", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"titulo": title}}.By(c.Actor))
	})
}
