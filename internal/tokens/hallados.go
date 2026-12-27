package tokens

// Secretos de jighub vistos escritos en jighub: en el código (internal/claves) o en issues, propuestas, discusiones y
// comentarios (los anotan los disparadores de la base, migración 20261241520000). Quien responde por la credencial recibe un
// aviso y puede anularla en un paso. Anularla sola, sin que nadie lo pida, no se hace.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Executor y Beginner son lo que hace falta de la base (un *pgxpool.Pool cumple los dos).
type (
	Executor interface {
		Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	}
	Beginner interface {
		Begin(ctx context.Context) (pgx.Tx, error)
	}
)

// NotePublished anota que un secreto se vio en el código de un proyecto. Solo guarda su huella.
func NotePublished(ctx context.Context, db Executor, raw string, project uuid.UUID, path string) error {
	if !Presentable(raw) {
		return nil
	}
	prefix, hashes := split(raw)
	for _, h := range hashes {
		if _, err := db.Exec(ctx, `INSERT INTO token_sightings (token_hash, prefix, place_kind, place_key, project_id)
			VALUES ($1, $2, 'code', $3, $4) ON CONFLICT DO NOTHING`, h, prefix, path, project); err != nil {
			return err
		}
	}
	return nil
}

const sweepBatch = 100

// SweepSightings mira lo anotado desde la última pasada: borra lo que no es de ninguna credencial que valga y avisa de lo
// demás, como mucho una vez al día por secreto. Devuelve de cuántos avisó.
func SweepSightings(ctx context.Context, db Beginner) (noticed int, err error) {
	ctx = rls.Maintenance(ctx, "avisar de secretos de jighub a la vista: se buscan por su huella") // idioma: no: motivo para los registros
	for range sweepBatch {
		var done, sent bool
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) (err error) {
			done, sent, err = noticeNext(ctx, tx)
			return err
		})
		if err != nil || done {
			return noticed, err
		}
		if sent {
			noticed++
		}
	}
	return noticed, nil
}

func noticeNext(ctx context.Context, tx pgx.Tx) (done, sent bool, err error) {
	var (
		id                       uuid.UUID
		prefix, placeKind, place string
		hash                     []byte
		project                  *uuid.UUID
		gone                     bool
	)
	err = tx.QueryRow(ctx, `SELECT id, prefix, token_hash, place_kind, place_key, project_id, gone FROM token_sightings
		WHERE noticed_at IS NULL ORDER BY found_at, id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &prefix, &hash, &placeKind, &place, &project, &gone)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, nil
	} else if err != nil {
		return false, false, err
	}
	h, ok, err := findHeld(ctx, tx, prefix, [][]byte{hash})
	if err != nil {
		return false, false, err
	}
	if !ok {
		_, err = tx.Exec(ctx, `DELETE FROM token_sightings WHERE id = $1`, id)
		return false, false, err
	}
	var already bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM token_sightings WHERE token_hash = $1 AND noticed_at > now() - interval '1 day')`,
		hash).Scan(&already); err != nil {
		return false, false, err
	}
	// Lo que se borró antes de mirarlo (`gone`, migración 20261241770000) se avisa igual y no se queda.
	mark := `UPDATE token_sightings SET noticed_at = now() WHERE id = $1`
	if gone {
		mark = `DELETE FROM token_sightings WHERE id = $1`
	}
	if _, err := tx.Exec(ctx, mark, id); err != nil || already {
		return false, false, err
	}
	q := store.New(tx)
	people, org, holder, err := answerers(ctx, q, h)
	if err != nil {
		return false, false, err
	}
	az := authz.New(q)
	for _, u := range people {
		say, projectOrg, err := placeName(authz.WithSession(ctx, nil), q, az, authz.ActorOf(u), placeKind, place, project)
		if err != nil {
			return false, false, err
		}
		where := say(spanish)
		// La línea queda en la auditoría de la organización de la credencial: no nombra proyectos de otra.
		if org != nil && projectOrg != nil && *projectOrg != *org {
			where = textos.CuentasTokensOtraOrg.En(idioma.ES)
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: org, Action: audit.CredentialExposed, ResourceKind: "user", ResourceID: u.Handle,
			Detail: map[string]any{"clase": h.kind, "nombre": h.name, "titular": holder, "donde": where}}); err != nil {
			return false, false, err
		}
	}
	return false, len(people) > 0, nil
}

// placeName dice dónde se vio, nombrando el proyecto solo a quien puede leerlo; lo devuelve sin idioma, para escribirlo en el
// que toque. projectOrg es la organización del proyecto cuando el texto lo nombra.
func placeName(ctx context.Context, q *store.Queries, az *authz.Authorizer, actor authz.Actor, kind, key string, project *uuid.UUID) (func(context.Context) string, *uuid.UUID, error) {
	switch kind {
	case "security":
		return textos.CuentasTokensInformeSegur.T, nil, nil
	}
	hidden := textos.CuentasTokensSitioCerrado.T
	if project == nil {
		return hidden, nil, nil
	}
	p, err := q.GetProjectByID(ctx, *project)
	if errors.Is(err, pgx.ErrNoRows) {
		return hidden, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	if !az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return hidden, nil, nil
	}
	org, err := q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil, nil, err
	}
	name := org.Slug + "/" + p.Slug
	number := ""
	if key != "" && strings.Trim(key, "0123456789") == "" {
		number = " " + key
	}
	var say func(context.Context) string
	switch kind {
	case "code":
		say = func(ctx context.Context) string { return textos.CuentasTokensCodigoDe.T(ctx, name, key) }
	case "issue":
		say = func(ctx context.Context) string { return textos.CuentasTokensIssueDe.T(ctx, number, name) }
	case "proposal":
		say = func(ctx context.Context) string { return textos.CuentasTokensPropuestaDe.T(ctx, number, name) }
	case "discussion":
		say = func(ctx context.Context) string { return textos.CuentasTokensDiscusionDe.T(ctx, number, name) }
	default:
		say = func(ctx context.Context) string { return textos.CuentasTokensConversacionDe.T(ctx, name) }
	}
	return say, &p.OrgID, nil
}

// Exposed es una credencial que todavía vale y cuyo secreto se vio escrito en jighub.
type Exposed struct {
	ID   uuid.UUID
	Kind string // Cred*
	Name string
	// Holder es la cuenta que actúa con ella; vacío si es de una organización.
	Holder string
	Where  string // en español, lo que lee la API; para la web, WhereIn
	Found  time.Time

	say func(context.Context) string
}

// WhereIn es Where en el idioma de ctx.
func (e Exposed) WhereIn(ctx context.Context) string {
	if e.say == nil {
		return e.Where
	}
	return e.say(ctx)
}

// ErrNoExposed es la respuesta a todo lo que no se puede anular por aquí: que no exista, que ya no valga o que sea de otra.
var ErrNoExposed = refuse(accounts.KindNotFound, textos.CuentasTokensNadaALaVista)

const exposedQuery = `
WITH duenas AS (SELECT org_id FROM org_members WHERE user_id = $1 AND role = 'owner'),
cuentas AS (SELECT id, handle, responsible_org_id FROM users
	WHERE id = $1 OR (kind = 'agent' AND (responsible_user_id = $1 OR responsible_org_id IN (SELECT org_id FROM duenas)))),
vivas AS (
	SELECT t.token_hash, 'token' AS clase, t.name, c.handle AS titular, c.id AS cuenta, c.responsible_org_id AS org
		FROM api_tokens t JOIN cuentas c ON c.id = t.user_id WHERE t.revoked_at IS NULL AND t.expires_at > now()
	UNION ALL SELECT t.token_hash, 'autorizacion', COALESCE(NULLIF(g.machine, ''), a.name), c.handle, c.id, c.responsible_org_id
		FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN oauth_apps a ON a.id = g.app_id JOIN cuentas c ON c.id = g.user_id
		WHERE t.revoked_at IS NULL AND t.expires_at > now() AND g.revoked_at IS NULL
	UNION ALL SELECT token_hash, 'scim', name, '', NULL, org_id FROM scim_tokens
		WHERE org_id IN (SELECT org_id FROM duenas) AND revoked_at IS NULL AND expires_at > now()
	UNION ALL SELECT secret_hash, 'secreto_de_aplicacion', name, '', NULL, owner_org_id FROM oauth_apps
		WHERE confidential AND (owner_user_id = $1 OR owner_org_id IN (SELECT org_id FROM duenas))
	UNION ALL SELECT previous_secret_hash, 'secreto_de_aplicacion', name, '', NULL, owner_org_id FROM oauth_apps
		WHERE confidential AND previous_secret_until > now() AND (owner_user_id = $1 OR owner_org_id IN (SELECT org_id FROM duenas))
	UNION ALL SELECT token_hash, 'enlace', note, '', NULL, org_id FROM org_invitations
		WHERE org_id IN (SELECT org_id FROM duenas) AND revoked_at IS NULL AND used_at IS NULL AND expires_at > now()
)
SELECT s.id, v.clase, v.name, v.titular, v.cuenta, v.org, s.place_kind, s.place_key, s.project_id, s.found_at
FROM token_sightings s JOIN vivas v ON v.token_hash = s.token_hash
WHERE s.noticed_at IS NOT NULL
ORDER BY s.found_at DESC, s.id LIMIT $2`

// MaxExposed es cuántos hallazgos salen de una vez; al anular estos salen los demás. exposedScan es cuántos se miran para juntarlos.
const (
	MaxExposed  = 200
	exposedScan = 10 * MaxExposed
)

// reaches dice si la credencial con la que se pide llega a algo cuya dueña o responsable ya es actor. La cuenta que actúa con
// ella siempre puede con la suya, y lo personal no pide más. De un agente de organización vale lo que el token alcance de ella,
// como en «sesiones y aparatos». Lo que es de la organización misma (SCIM, sus aplicaciones, sus enlaces) pide orgAct.
func (s *Service) reaches(ctx context.Context, actor authz.Actor, account, org *uuid.UUID, orgAct authz.Action) bool {
	if org == nil || (account != nil && *account == actor.ID) {
		return true
	}
	if account == nil {
		return s.az.Can(ctx, actor, orgAct, authz.OrgRes(*org))
	}
	if actor.Token == nil {
		return true
	}
	if actor.Token.DenyOrgs[*org] {
		return false
	}
	shut, err := s.az.SSOShutsToken(ctx, actor, *org)
	return err == nil && !shut
}

// errExposedOnWeb: se ve, pero anularla es administrar la seguridad de la organización y eso no lo lleva ningún token.
var errExposedOnWeb = refuse(accounts.KindForbidden, textos.CuentasTokensSeAnulanEnWeb)

// Exposed lista las credenciales de actor (las suyas, las de sus agentes y las de las organizaciones que posee) cuyo secreto
// se vio escrito y que todavía valen. truncated: hay más de los que salen.
func (s *Service) Exposed(ctx context.Context, actor authz.Actor) (out []Exposed, truncated bool, err error) {
	if actor.IsAnonymous() || actor.Disabled {
		return nil, false, nil
	}
	inside := rls.Maintenance(ctx, "secretos a la vista de quien los pide: sus credenciales y las que responde") // idioma: no: motivo para los registros
	type row struct {
		ID                  uuid.UUID
		Kind, Name, Holder  string
		Account, Org        *uuid.UUID
		PlaceKind, PlaceKey string
		Project             *uuid.UUID
		Found               time.Time
	}
	rows, err := s.pool.Query(inside, exposedQuery, actor.ID, exposedScan)
	if err != nil {
		return nil, false, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return nil, false, err
	}
	truncated = len(found) == exposedScan
	for _, r := range found {
		if !s.reaches(ctx, actor, r.Account, r.Org, authz.OrgSecurityRead) {
			continue
		}
		if len(out) == MaxExposed {
			return out, true, nil
		}
		say, _, err := placeName(inside, s.q, s.az, actor, r.PlaceKind, r.PlaceKey, r.Project)
		if err != nil {
			return nil, false, err
		}
		out = append(out, Exposed{ID: r.ID, Kind: r.Kind, Name: r.Name, Holder: r.Holder, Where: say(spanish), Found: r.Found, say: say})
	}
	return out, truncated, nil
}

// RevokeExposed anula la credencial de un hallazgo de Exposed. Vuelve a comprobar que sea de quien lo pide.
func (s *Service) RevokeExposed(ctx context.Context, actor authz.Actor, ip string, id uuid.UUID) error {
	if actor.IsAnonymous() || actor.Disabled {
		return ErrNoExposed
	}
	inside := rls.Maintenance(ctx, "anular una credencial propia, o por la que se responde, cuyo secreto se vio escrito") // idioma: no: motivo para los registros
	return pgx.BeginFunc(inside, s.pool, func(tx pgx.Tx) error {
		var prefix string
		var hash []byte
		err := tx.QueryRow(inside, `SELECT prefix, token_hash FROM token_sightings WHERE id = $1 AND noticed_at IS NOT NULL`, id).Scan(&prefix, &hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoExposed
		} else if err != nil {
			return err
		}
		h, ok, err := findHeld(inside, tx, prefix, [][]byte{hash})
		if err != nil {
			return err
		} else if !ok {
			return ErrNoExposed
		}
		q := store.New(tx)
		people, org, holder, err := answerers(inside, q, h)
		if err != nil {
			return err
		}
		own := h.account != nil && *h.account == actor.ID
		if !own && !slices.ContainsFunc(people, func(u store.User) bool { return u.ID == actor.ID }) {
			return ErrNoExposed
		}
		if !s.reaches(ctx, actor, h.account, org, authz.OrgSecurity) {
			if s.reaches(ctx, actor, h.account, org, authz.OrgSecurityRead) {
				return errExposedOnWeb
			}
			return ErrNoExposed
		}
		if err := kill(inside, tx, h); err != nil {
			return err
		}
		return audit.Write(inside, q, audit.Event{OrgID: org, Action: audit.CredentialRevokedExposed, ResourceKind: "user", ResourceID: actor.Handle, IP: ip,
			Detail: map[string]any{"clase": h.kind, "nombre": h.name, "titular": holder}}.By(actor))
	})
}
