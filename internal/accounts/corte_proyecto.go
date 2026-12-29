package accounts

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
)

// firmado es un proyecto del que una cuenta tiene algo firmado hacia jigd que sigue vigente.
type firmado struct{ cuenta, proyecto uuid.UUID }

// alcance es lo que la cuenta puede hoy en ese proyecto de lo que jigd deja hacer.
type alcance struct{ leer, entrar bool }

// conCorteEnJigd corre fn y, en la misma transacción, apunta el corte (cuenta, proyecto) de lo ya firmado para quien con fn deja de
// leer o de entrar cambios en un proyecto de la organización. En los demás proyectos lo firmado sigue valiendo.
func conCorteEnJigd(ctx context.Context, tx pgx.Tx, org uuid.UUID, fn func() error) error {
	antes, err := firmados(ctx, tx, org)
	if err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	ahora, err := firmados(ctx, tx, org)
	if err != nil {
		return err
	}
	for k, puede := range ahora {
		podia, estaba := antes[k]
		if !estaba { // firmado mientras tanto: no se sabe con qué permiso, así que vale solo si hoy lo puede todo
			podia = alcance{true, true}
		}
		if (!podia.leer || puede.leer) && (!podia.entrar || puede.entrar) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO jigd_cortes (sub, jigd) SELECT u.handle, p.jigd_project FROM users u, projects p
			WHERE u.id = $1 AND p.id = $2`, k.cuenta, k.proyecto); err != nil {
			return fmt.Errorf("apuntar el corte en jigd: %w", err) // idioma: no
		}
	}
	return nil
}

func firmados(ctx context.Context, tx pgx.Tx, org uuid.UUID) (map[firmado]alcance, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT u.id, p.id FROM jigd_emitidos e
		JOIN users u ON u.handle = e.sub JOIN projects p ON p.jigd_project = ANY(e.proyectos)
		WHERE e.vence > now() AND p.org_id = $1`, org)
	if err != nil {
		return nil, fmt.Errorf("leer lo firmado hacia jigd: %w", err) // idioma: no
	}
	claves, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (k firmado, err error) {
		return k, r.Scan(&k.cuenta, &k.proyecto)
	})
	if err != nil || len(claves) == 0 {
		return nil, err
	}
	q := store.New(tx)
	az := authz.New(q)
	ctx = db.Forgetful(ctx) // nada de lo leído antes del cambio
	out := make(map[firmado]alcance, len(claves))
	for _, k := range claves {
		u, err := q.GetUser(ctx, k.cuenta)
		if err != nil {
			return nil, err
		}
		p, err := q.GetProjectByID(ctx, k.proyecto)
		if err != nil {
			return nil, err
		}
		actor, res := authz.ActorOf(u), authz.ProjectRes(p)
		out[k] = alcance{az.Can(ctx, actor, authz.ProjectRead, res), az.Can(ctx, actor, authz.ProjectLand, res)}
	}
	return out, nil
}
