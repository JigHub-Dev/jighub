package auth

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Closed cuenta lo que se cortó de una vez.
type Closed struct{ Sessions, Tokens, Apps int64 }

// cuentas es, como condición sobre $1, la cuenta y los agentes a su cargo (todas, con $1 nulo). Los agentes de una
// organización no tienen responsible_user_id: no entran.
const cuentas = `(SELECT id FROM users WHERE $1::uuid IS NULL OR id = $1 OR responsible_user_id = $1)`

// concedido son las autorizaciones de esas cuentas y las que aprobaron (una máquina que actúa como un agente).
const concedido = ` AND (user_id IN ` + cuentas + ` OR approved_by IN ` + cuentas + `)`

// cortado cuenta las credenciales revocadas; las autorizaciones, separadas en máquinas, ejecutores y aplicaciones.
type cortado struct{ tokens, machines, runnerGrants, apps int64 }

// cutCredentials revoca los tokens de la API y lo concedido a aplicaciones, terminales y máquinas de esas cuentas, también lo
// que estaba a medio conceder. by es quién lo revoca (nil: la administración del servidor).
func cutCredentials(ctx context.Context, tx pgx.Tx, who, by *uuid.UUID, reason string) (n cortado, err error) {
	tag, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now(), revoked_by = $2 WHERE revoked_at IS NULL AND expires_at > now() AND user_id IN `+cuentas, who, by)
	if err != nil {
		return n, err
	}
	n.tokens = tag.RowsAffected()
	// Los tokens antes que la concesión: la condición mira las filas sin revocar.
	if _, err = tx.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now() WHERE revoked_at IS NULL AND grant_id IN (SELECT id FROM oauth_grants WHERE true`+concedido+`)`, who); err != nil {
		return n, err
	}
	rows, err := tx.Query(ctx, `UPDATE oauth_grants SET revoked_at = now(), revoked_by = $2, revoked_reason = $3 WHERE revoked_at IS NULL`+concedido+
		` RETURNING jkt <> '', runner_id IS NOT NULL`, who, by, reason)
	if err != nil {
		return n, err
	}
	var machine, runner bool
	if _, err = pgx.ForEachRow(rows, []any{&machine, &runner}, func() error {
		switch {
		case runner:
			n.runnerGrants++
		case machine:
			n.machines++
		default:
			n.apps++
		}
		return nil
	}); err != nil {
		return n, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM oauth_codes WHERE user_id IN `+cuentas, who); err != nil {
		return n, err
	}
	if _, err = tx.Exec(ctx, `UPDATE device_codes SET state = 'denied' WHERE state = 'approved' AND decided_by IN `+cuentas, who); err != nil {
		return n, err
	}
	// Son todos sus accesos a la vez: también se corta en jigd lo ya firmado (internal/cortejigd).
	_, err = tx.Exec(ctx, `INSERT INTO jigd_cortes (sub) SELECT handle FROM users WHERE id IN `+cuentas, who)
	return n, err
}

// CloseAccess es la salida de emergencia tras un incidente: cierra las sesiones web de una cuenta y de los agentes a su cargo (o
// de todas, con user == uuid.Nil). Con tokens revoca además sus tokens de la API y lo concedido a aplicaciones y terminales,
// también lo que estaba a medio conceder. No quita ninguna forma de entrar: la persona vuelve con su passkey, GitHub o Google.
func (s *Service) CloseAccess(ctx context.Context, user uuid.UUID, tokens bool) (c Closed, err error) {
	var who *uuid.UUID
	if user != uuid.Nil {
		who = &user
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id IN `+cuentas, who)
		if err != nil {
			return err
		}
		c.Sessions = tag.RowsAffected()
		if tokens {
			n, err := cutCredentials(ctx, tx, who, nil, "cerrado desde el servidor") // idioma: no
			if err != nil {
				return err
			}
			c.Tokens, c.Apps = n.tokens, n.machines+n.runnerGrants+n.apps
		}
		kind, id := "instance", ""
		if who != nil {
			kind, id = "user", user.String()
		}
		return audit.Write(ctx, store.New(tx), audit.Event{ActorKind: "person", Action: audit.AccessClosed, ResourceKind: kind, ResourceID: id,
			Detail: map[string]any{"por": "administración del servidor", "sesiones": c.Sessions, "tokens": c.Tokens, "aplicaciones": c.Apps}}) // idioma: no
	})
	return c, err
}

// Owned es lo que una persona puede revocar de golpe desde sus ajustes: lo que actúa por ella o por los agentes a su cargo sin
// pedirle que entre. Lo de otras personas y los tokens de los agentes de una organización no son suyos.
type Owned struct{ Tokens, Machines, Runners, Apps int64 }

// Total suma todo.
func (o Owned) Total() int64 { return o.Tokens + o.Machines + o.Runners + o.Apps }

// Revocable cuenta lo que SecureAccount revocaría de la cuenta con Revoke.
func (s *Service) Revocable(ctx context.Context, user uuid.UUID) (o Owned, err error) {
	ctx = rls.Maintenance(ctx, "lo que una persona puede revocar: sus ejecutores están en varias organizaciones") // idioma: no
	err = s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND expires_at > now() AND user_id IN `+cuentas+`),
		(SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL AND jkt <> '' AND runner_id IS NULL`+concedido+`),
		(SELECT count(*) FROM runners WHERE revoked_at IS NULL AND owner_user_id = $1),
		(SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL AND jkt = '' AND runner_id IS NULL`+concedido+`)`, user).
		Scan(&o.Tokens, &o.Machines, &o.Runners, &o.Apps)
	return o, err
}

// Securing es lo que pide quien cierra sus demás sesiones o asegura su cuenta.
type Securing struct {
	Current string // token de la sesión que se conserva
	IP      string
	Revoke  bool   // además, máquinas, tokens, ejecutores y aplicaciones autorizadas
	Passkey []byte // passkey que se quita en el mismo acto; nil, ninguna
}

// Secured es lo que se cortó.
type Secured struct {
	Sessions int64
	Owned
	Gone []uuid.UUID // ejecutores revocados: quien llama avisa a jigd
}

// SecureAccount cierra las demás sesiones de la cuenta y, según se pida, revoca lo que Owned describe y quita una passkey.
// Todo en una transacción: si la passkey no se puede quitar, no se corta nada.
func (s *Service) SecureAccount(ctx context.Context, user uuid.UUID, in Securing) (out Secured, err error) {
	ctx = rls.Maintenance(ctx, "asegurar la cuenta: sus ejecutores y su auditoría están en varias organizaciones") // idioma: no
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		out = Secured{}
		q := store.New(tx)
		if in.Passkey != nil {
			// El mismo cerrojo con que RemovePasskey cuenta las formas de entrar que quedan.
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('jighub-signup'))"); err != nil {
				return err
			}
			if err := removePasskey(ctx, q, user, in.Passkey, in.IP); err != nil {
				return err
			}
		}
		n, err := q.RevokeOtherSessions(ctx, store.RevokeOtherSessionsParams{UserID: user, TokenHash: hash(in.Current)})
		if err != nil {
			return err
		}
		out.Sessions = n
		if n > 0 {
			if err := audit.Write(ctx, q, audit.Event{ActorID: user, ActorKind: "person", Action: audit.OthersRevoked, ResourceKind: "user",
				ResourceID: user.String(), IP: in.IP, Detail: map[string]any{"sesiones": n}}); err != nil {
				return err
			}
		}
		if !in.Revoke {
			return nil
		}
		return revokeOwned(ctx, tx, user, in.IP, &out)
	})
	if err != nil {
		return Secured{}, err
	}
	return out, nil
}

// revokeOwned revoca lo que Owned describe y lo anota en out.
func revokeOwned(ctx context.Context, tx pgx.Tx, user uuid.UUID, ip string, out *Secured) error {
	const reason = "revocado por su dueña al asegurar la cuenta" // idioma: no
	q := store.New(tx)
	// Las sesiones web de sus agentes, como hace CloseAccess.
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE responsible_user_id = $1)`, user); err != nil {
		return err
	}
	// Los ejecutores primero: es el orden en que toma las filas quien refresca (ejecutor, autorización, token).
	rows, err := tx.Query(ctx, `UPDATE runners SET revoked_at = now(), revoked_by = $1, revoked_reason = $2
		WHERE revoked_at IS NULL AND owner_user_id = $1 RETURNING id, org_id, name`, user, reason)
	if err != nil {
		return err
	}
	type runner struct {
		id, org uuid.UUID
		name    string
	}
	var gone []runner
	var r runner
	if _, err := pgx.ForEachRow(rows, []any{&r.id, &r.org, &r.name}, func() error {
		gone = append(gone, r)
		return nil
	}); err != nil {
		return err
	}
	for _, x := range gone {
		id, org := x.id, x.org
		if err := q.RevokeRunnerGrants(ctx, store.RevokeRunnerGrantsParams{RunnerID: &id, RevokedBy: &user, RevokedReason: reason}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org, ActorID: user, ActorKind: "person", Action: audit.RunnerRevoked,
			ResourceKind: "runner", ResourceID: id.String(), IP: ip, Detail: map[string]any{"nombre": x.name}}); err != nil {
			return err
		}
		out.Gone = append(out.Gone, id)
	}
	n, err := cutCredentials(ctx, tx, &user, &user, reason)
	if err != nil {
		return err
	}
	out.Owned = Owned{Tokens: n.tokens, Machines: n.machines, Runners: int64(len(gone)), Apps: n.apps}
	if err := q.DeleteRecoveryEmailCodesOfUser(ctx, user); err != nil {
		return err
	}
	if out.Total() == 0 {
		return nil
	}
	return audit.Write(ctx, q, audit.Event{ActorID: user, ActorKind: "person", Action: audit.AccessClosed, ResourceKind: "user",
		ResourceID: user.String(), IP: ip, Detail: map[string]any{"por": "la propia cuenta", "tokens": out.Tokens, // idioma: no
			"máquinas": out.Machines, "ejecutores": out.Runners, "aplicaciones": out.Apps}}) // idioma: no
}
