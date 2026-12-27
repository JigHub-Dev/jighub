package tokens

// Un secreto de jighub a la vista se anula presentándolo (docs en internal/web/ayuda/tokens.md, «Un token filtrado»): quien lo
// tiene en la mano puede apagarlo, sea de quien sea, y no se entera de nada más. Quien responde por él recibe el aviso.
//
// El secreto entero no se guarda, no se registra y no llega a la base: se busca por su huella.

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// presentable son los secretos de jighub que se pueden anular presentándolos. Los códigos de un solo uso (`jh_oac_`,
// `jh_dvc_`) vencen en minutos y no están.
var presentable = regexp.MustCompile(`^jh_(?:pat|agt|oat|ort|scim|ocs|inv)_[0-9A-Za-z]{20,100}$`)

// Presentable dice si raw tiene la forma de un secreto que se puede anular. No mira si existe.
func Presentable(raw string) bool { return presentable.MatchString(raw) }

// Las clases de credencial, como van en la auditoría y en los avisos.
const (
	CredToken        = "token"
	CredGrant        = "autorizacion"
	CredScim         = "scim"
	CredClientSecret = "secreto_de_aplicacion"
	CredInvite       = "enlace"
)

// held es una credencial que hoy vale.
type held struct {
	kind string
	id   uuid.UUID
	name string
	// account es la cuenta que actúa con ella; org, la organización que responde cuando no es de una cuenta.
	account, org *uuid.UUID
	// previous: es el secreto anterior de una aplicación, que aún vale durante el solape.
	previous bool
}

// split da el prefijo público de un secreto presentable y las huellas bajo las que puede estar guardado.
func split(raw string) (prefix string, hashes [][]byte) {
	prefix = raw[:strings.LastIndexByte(raw, '_')+1]
	if prefix == "jh_inv_" {
		return prefix, accounts.LinkHashes(raw)
	}
	return prefix, [][]byte{secret.Hash(raw)}
}

// findHeld busca la credencial viva de esas huellas y la deja bloqueada hasta que termine la transacción. ok falso: no hay
// ninguna que valga.
func findHeld(ctx context.Context, tx pgx.Tx, prefix string, hashes [][]byte) (h held, ok bool, err error) {
	switch prefix {
	case PrefixPerson, PrefixAgent:
		h.kind = CredToken
		err = tx.QueryRow(ctx, `SELECT id, name, user_id FROM api_tokens
			WHERE token_hash = ANY($1) AND revoked_at IS NULL AND expires_at > now() FOR UPDATE`, hashes).Scan(&h.id, &h.name, &h.account)
	case PrefixOAuthAccess, "jh_ort_":
		h.kind = CredGrant
		err = tx.QueryRow(ctx, `SELECT g.id, COALESCE(NULLIF(g.machine, ''), a.name), g.user_id
			FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN oauth_apps a ON a.id = g.app_id
			WHERE t.token_hash = ANY($1) AND t.revoked_at IS NULL AND t.expires_at > now() AND g.revoked_at IS NULL
			FOR UPDATE OF g`, hashes).Scan(&h.id, &h.name, &h.account)
	case accounts.ScimPrefix:
		h.kind = CredScim
		err = tx.QueryRow(ctx, `SELECT id, name, org_id FROM scim_tokens
			WHERE token_hash = ANY($1) AND revoked_at IS NULL AND expires_at > now() FOR UPDATE`, hashes).Scan(&h.id, &h.name, &h.org)
	case "jh_ocs_":
		h.kind = CredClientSecret
		err = tx.QueryRow(ctx, `SELECT id, name, owner_user_id, owner_org_id, NOT (secret_hash = ANY($1)) FROM oauth_apps
			WHERE confidential AND (secret_hash = ANY($1) OR (previous_secret_hash = ANY($1) AND previous_secret_until > now()))
			FOR UPDATE`, hashes).Scan(&h.id, &h.name, &h.account, &h.org, &h.previous)
	case "jh_inv_":
		h.kind = CredInvite
		err = tx.QueryRow(ctx, `SELECT id, note, org_id FROM org_invitations
			WHERE token_hash = ANY($1) AND revoked_at IS NULL AND used_at IS NULL AND expires_at > now() FOR UPDATE`, hashes).Scan(&h.id, &h.name, &h.org)
	default:
		return h, false, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return h, false, nil
	}
	return h, err == nil, err
}

// kill deja h sin valer.
func kill(ctx context.Context, tx pgx.Tx, h held) error {
	var err error
	switch h.kind {
	case CredToken:
		_, err = tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, h.id)
	case CredGrant:
		if _, err = tx.Exec(ctx, `UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'secreto a la vista' WHERE id = $1 AND revoked_at IS NULL`, h.id); err == nil {
			_, err = tx.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id = $1 AND revoked_at IS NULL`, h.id)
		}
	case CredScim:
		_, err = tx.Exec(ctx, `UPDATE scim_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, h.id)
	case CredClientSecret:
		if h.previous {
			_, err = tx.Exec(ctx, `UPDATE oauth_apps SET previous_secret_hash = ''::bytea, previous_secret_until = NULL, updated_at = now() WHERE id = $1`, h.id)
		} else {
			// Una aplicación confidencial siempre tiene un secreto: queda uno que nadie conoce hasta que se genere otro.
			_, err = tx.Exec(ctx, `UPDATE oauth_apps SET secret_hash = $2, secret_hint = '', secret_rotated_at = now(), updated_at = now() WHERE id = $1`,
				h.id, secret.Hash(secret.Random(secretLen)))
		}
	case CredInvite:
		_, err = tx.Exec(ctx, `UPDATE org_invitations SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, h.id)
	}
	return err
}

// answerers son las personas que responden por h: su titular, la responsable del agente o, si es cosa de una organización, sus
// dueñas. holder es la cuenta que actúa con ella, si la hay.
func answerers(ctx context.Context, q *store.Queries, h held) (people []store.User, org *uuid.UUID, holder string, err error) {
	org = h.org
	var ids []uuid.UUID
	if h.account != nil {
		u, err := q.GetUser(ctx, *h.account)
		if err != nil {
			return nil, nil, "", err
		}
		holder = u.Handle
		switch {
		case u.Kind != "agent":
			return []store.User{u}, org, holder, nil
		case u.ResponsibleUserID != nil:
			ids = []uuid.UUID{*u.ResponsibleUserID}
		default:
			org = u.ResponsibleOrgID
		}
	}
	if len(ids) == 0 && org != nil {
		if ids, err = q.ListOrgOwnerIDs(ctx, *org); err != nil {
			return nil, nil, "", err
		}
	}
	for _, id := range ids {
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return nil, nil, "", err
		}
		people = append(people, u)
	}
	return people, org, holder, nil
}

// noteHeld anota un hecho sobre h con una línea por persona que responde: de ahí sale su aviso de seguridad.
func noteHeld(ctx context.Context, q *store.Queries, h held, people []store.User, org *uuid.UUID, holder string, e audit.Event, extra map[string]any) error {
	detail := map[string]any{"clase": h.kind, "nombre": h.name, "titular": holder}
	for k, v := range extra {
		detail[k] = v
	}
	e.OrgID, e.ResourceKind, e.Detail = org, "user", detail
	if len(people) == 0 {
		e.ResourceID = holder
		return audit.Write(ctx, q, e)
	}
	for _, u := range people {
		e.ResourceID = u.Handle
		if err := audit.Write(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

// RevokeByHolder anula el secreto que alguien presenta, valga para quien valga. No dice si existía: que no haya ninguno no es
// un error. Quien llama ya limitó los intentos y comprobó la forma (Presentable).
func (s *Service) RevokeByHolder(ctx context.Context, raw, ip string) error {
	if !Presentable(raw) {
		return nil
	}
	prefix, hashes := split(raw)
	ctx = rls.Maintenance(ctx, "anular un secreto que presenta quien lo tiene: se busca por su huella") // idioma: no: motivo para los registros
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		h, ok, err := findHeld(ctx, tx, prefix, hashes)
		if err != nil || !ok {
			return err
		}
		if err := kill(ctx, tx, h); err != nil {
			return err
		}
		q := store.New(tx)
		people, org, holder, err := answerers(ctx, q, h)
		if err != nil {
			return err
		}
		return noteHeld(ctx, q, h, people, org, holder, audit.Event{Action: audit.CredentialRevokedByHolder, IP: ip}, nil)
	})
}
