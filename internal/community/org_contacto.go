package community

// Dónde está una organización y a qué correo se le escribe. Sale en su página, así que solo está lo que un dueño puso ahí a
// propósito: no se rellena con el correo de ninguna cuenta.

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/textos"
)

// MaxOrgLocation es el largo del lugar.
const MaxOrgLocation = 100

// OrgContact es el lugar y el correo de contacto; cualquiera puede ir vacío.
type OrgContact struct {
	Location string
	Email    string
}

// CleanOrgContact valida antes de guardar.
func CleanOrgContact(location, email string) (OrgContact, error) {
	c := OrgContact{Location: strings.Join(strings.Fields(location), " "), Email: strings.TrimSpace(email)}
	if utf8.RuneCountInString(c.Location) > MaxOrgLocation || hasControl(c.Location) {
		return OrgContact{}, campoerr.Con(userError{textos.ComunidadDominioOrgLugar}, campoerr.Dato{Field: "location", Max: MaxOrgLocation})
	}
	if c.Email != "" {
		a, err := mail.ParseAddress(c.Email)
		if err != nil || a.Address != c.Email || len(c.Email) > 254 || hasControl(c.Email) {
			return OrgContact{}, campoerr.Con(userError{textos.ComunidadDominioOrgCorreo},
				campoerr.Dato{Field: "contact_email", Expected: "una dirección sola", Max: 254}) // idioma: no
		}
	}
	return c, nil
}

// OrgContact es lo publicado; todo vacío si no hay nada.
func (s *Service) OrgContact(ctx context.Context, orgID uuid.UUID) (OrgContact, error) {
	var c OrgContact
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT location, contact_email FROM org_contacts WHERE org_id = $1`, orgID).Scan(&c.Location, &c.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrgContact{}, nil
	}
	return c, err
}

// SetOrgContact guarda lo ya validado con CleanOrgContact; todo vacío lo quita. Quién puede lo decide quien llama.
func (s *Service) SetOrgContact(ctx context.Context, orgID uuid.UUID, c OrgContact) error {
	return setOrgContact(ctx, s.pool, orgID, c)
}

func setOrgContact(ctx context.Context, db pageDB, orgID uuid.UUID, c OrgContact) error {
	if c == (OrgContact{}) {
		_, err := db.Exec(ctx, `DELETE FROM org_contacts WHERE org_id = $1`, orgID)
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO org_contacts (org_id, location, contact_email) VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE SET location = EXCLUDED.location, contact_email = EXCLUDED.contact_email`, orgID, c.Location, c.Email)
	return err
}
