package community

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/textos"
)

// MaxProfileReadme es el tope del README de perfil guardado en la base (caracteres). Es el mismo de la restricción de la tabla.
const MaxProfileReadme = 10000

// MaxPins es cuántos proyectos puede fijar una cuenta.
const MaxPins = 6

// CleanProfileReadme normaliza el markdown de un perfil: saltos de línea unix, sin espacios al final y sin pasar el tope.
func CleanProfileReadme(raw string) (string, error) {
	t := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"))
	if strings.ContainsRune(t, 0) || utf8.RuneCountInString(t) > MaxProfileReadme {
		return "", userError{textos.ComunidadDominioReadmePerfil}
	}
	return t, nil
}

// Owner es la cuenta que fija proyectos: una persona o agente, o una organización (exactamente una de las dos).
type Owner struct {
	User *uuid.UUID
	Org  *uuid.UUID
}

// UserOwner y OrgOwner arman un Owner.
func UserOwner(id uuid.UUID) Owner { return Owner{User: &id} }
func OrgOwner(id uuid.UUID) Owner  { return Owner{Org: &id} }

func (o Owner) where() (string, uuid.UUID) {
	if o.Org != nil {
		return "owner_org_id", *o.Org
	}
	return "owner_user_id", *o.User
}

// Pins devuelve los proyectos fijados que siguen siendo públicos, en el orden elegido.
func (s *Service) Pins(ctx context.Context, o Owner) ([]uuid.UUID, error) {
	col, id := o.where()
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT pp.project_id FROM profile_pins pp JOIN projects p ON p.id = pp.project_id
		WHERE pp.`+col+` = $1 AND p.visibility = 'public' ORDER BY pp.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var pid uuid.UUID
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}

// SetPins reemplaza lo fijado. Cada proyecto debe existir y ser público; no se admiten repetidos ni más de MaxPins. Quién puede
// fijar qué lo decide la capa web antes de llamar.
func (s *Service) SetPins(ctx context.Context, o Owner, ids []uuid.UUID) error {
	return setPins(ctx, s.joined(), o, ids)
}

// joined es la base, o la transacción que ya lleve ctx: lo que se guarda por aquí entra junto con lo de quien llama.
type joined struct{ db.Joined }

func (j joined) Begin(ctx context.Context) (pgx.Tx, error) { return db.Begin(ctx, j.Pool) }

func (s *Service) joined() joined { return joined{db.Joined{Pool: s.pool}} }

func setPins(ctx context.Context, db pageDB, o Owner, ids []uuid.UUID) error {
	if len(ids) > MaxPins {
		return userError{textos.ComunidadDominioMaxFijados}
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if seen[id] {
			return userError{textos.ComunidadDominioFijarDosVeces}
		}
		seen[id] = true
		var public bool
		if err := db.QueryRow(ctx, `SELECT visibility = 'public' FROM projects WHERE id = $1`, id).Scan(&public); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !public {
			return userError{textos.ComunidadDominioFijarPublicos}
		}
	}
	col, owner := o.where()
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM profile_pins WHERE `+col+` = $1`, owner); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(ctx, `INSERT INTO profile_pins (`+col+`, project_id, position) VALUES ($1, $2, $3)`, owner, id, i); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// PinsRaw devuelve lo fijado sin filtrar por visibilidad (para pintar el editor con lo que ya había).
func (s *Service) PinsRaw(ctx context.Context, o Owner) ([]uuid.UUID, error) {
	col, id := o.where()
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM profile_pins WHERE `+col+` = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var pid uuid.UUID
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}
