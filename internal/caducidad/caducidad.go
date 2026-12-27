// Package caducidad avisa de las credenciales que van a caducar o que acaban de hacerlo: tokens largos de personas y agentes,
// tokens SCIM y políticas de identidad de CI (docs/diseno/aviso-de-caducidad.md), y de los accesos a proyectos con fecha que van
// a caducar (docs/diseno/accesos-con-caducidad.md). No hay tabla propia: lo avisado queda en
// `events` por su clave, que lleva el vencimiento, así que renovar o rotar empieza la cuenta de nuevo.
package caducidad

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/fecha"
	"jighub/internal/notify"
)

// PerPass es el tope de credenciales que se avisan en una vuelta; las demás salen en la siguiente.
const PerPass = 200

const (
	stageSoon    = "por-caducar"
	stageExpired = "caducada"
)

// live son las credenciales y accesos que todavía importan: ni revocadas, ni ya sustituidas al rotar, ni de una cuenta
// desactivada, ni políticas en pausa. `persona` u `org_id` dicen quién las administra: la titular o la responsable del agente, o
// quienes son dueñas de la organización. `dio` y `titular` son de los accesos: quién puso la fecha (o dio el acceso), si sigue en
// la organización o en el proyecto, y de quién es; `vuelve_a`, el rol que queda cuando venza.
const live = `WITH vivas AS (
	SELECT 'token' AS tipo, t.id, t.name AS nombre, t.created_at, t.expires_at, floor(extract(epoch FROM t.expires_at))::bigint AS vence,
	       (CASE WHEN u.kind = 'agent' THEN u.handle ELSE '' END)::text AS agente, COALESCE(o.slug, '')::text AS org,
	       (CASE WHEN u.kind = 'person' THEN u.id ELSE u.responsible_user_id END) AS persona, u.responsible_org_id AS org_id,
	       NULL::uuid AS dio, ''::text AS titular, ''::text AS vuelve_a
	FROM api_tokens t JOIN users u ON u.id = t.user_id LEFT JOIN organizations o ON o.id = u.responsible_org_id
	WHERE t.revoked_at IS NULL AND u.disabled_at IS NULL AND u.deleted_at IS NULL
	  AND NOT EXISTS (SELECT 1 FROM api_tokens n WHERE n.rotated_from = t.id)
	UNION ALL
	SELECT 'scim', s.id, s.name, s.created_at, s.expires_at, floor(extract(epoch FROM s.expires_at))::bigint,
	       '', o.slug::text, NULL::uuid, s.org_id, NULL::uuid, '', ''
	FROM scim_tokens s JOIN organizations o ON o.id = s.org_id
	WHERE s.revoked_at IS NULL
	UNION ALL
	SELECT 'ci', p.id, p.name, p.created_at, p.expires_at, floor(extract(epoch FROM p.expires_at))::bigint,
	       '', o.slug::text, NULL::uuid, p.org_id, NULL::uuid, '', ''
	FROM trust_policies p JOIN organizations o ON o.id = p.org_id
	WHERE p.enabled
	UNION ALL
	-- De una conexión SSO activa: el secreto OIDC, los certificados del proveedor SAML y el del SP. Se avisa aunque la
	-- conexión sea de hoy, así que no se mira cuándo nació (created_at va un año antes del vencimiento).
	SELECT f.tipo, c.id, c.name, f.expires_at - interval '1 year', f.expires_at, floor(extract(epoch FROM f.expires_at))::bigint,
	       '', o.slug::text, NULL::uuid, c.org_id, NULL::uuid, '', ''
	FROM sso_connections c JOIN organizations o ON o.id = c.org_id
	CROSS JOIN LATERAL (VALUES ('sso-secreto', CASE WHEN c.protocol = 'oidc' THEN c.client_secret_expires END),
	                           ('sso-proveedor', CASE WHEN c.protocol = 'saml' THEN c.saml_idp_cert_expires END),
	                           ('sso-sp', CASE WHEN c.protocol = 'saml' THEN c.saml_sp_cert_expires END)) AS f(tipo, expires_at)
	WHERE c.state = 'active' AND f.expires_at IS NOT NULL
	UNION ALL
	SELECT 'acceso', r.id, (o.slug || '/' || pr.slug)::text, r.created_at, r.expires_at, floor(extract(epoch FROM r.expires_at))::bigint,
	       (CASE WHEN u.kind = 'agent' THEN u.handle ELSE '' END)::text, o.slug::text,
	       (CASE WHEN u.kind = 'person' THEN u.id ELSE u.responsible_user_id END), u.responsible_org_id,
	       (SELECT g.id FROM users g
	        WHERE g.id = coalesce(r.expires_set_by, r.created_by) AND g.kind = 'person' AND g.disabled_at IS NULL AND g.deleted_at IS NULL
	          AND g.id IS DISTINCT FROM (CASE WHEN u.kind = 'person' THEN u.id ELSE u.responsible_user_id END)
	          AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = pr.org_id AND m.user_id = g.id)
	               OR EXISTS (SELECT 1 FROM project_roles_live x WHERE x.project_id = pr.id AND x.user_id = g.id))),
	       u.handle, r.next_role
	FROM project_roles_live r JOIN users u ON u.id = r.user_id JOIN projects pr ON pr.id = r.project_id
	JOIN organizations o ON o.id = pr.org_id
	WHERE r.expires_at IS NOT NULL AND u.disabled_at IS NULL AND u.deleted_at IS NULL
)
`

// Por caducar: dentro de los 7 días (lo del SSO, que se cambia en un proveedor ajeno, con $3 segundos: accounts.SSOExpiryNotice), si nació con más vida que eso. Caducada: en los últimos 3 días (lo de antes ya no es
// noticia), si vivió más de un día. De un acceso a proyecto no se avisa al caducar: project_roles_live lo esconde según el
// reloj de la base, que no tiene que ser el de la vuelta ($1).
const pending = live + `SELECT v.tipo, v.id, v.nombre, v.expires_at, v.vence, v.agente, v.org, e.etapa, d.ids, v.dio, v.titular, v.vuelve_a
FROM vivas v
CROSS JOIN LATERAL (SELECT (CASE WHEN v.expires_at <= $1::timestamptz THEN 'caducada' ELSE 'por-caducar' END)::text AS etapa) e
CROSS JOIN LATERAL (
	SELECT array_agg(r.id ORDER BY r.id) AS ids FROM users r
	WHERE r.id IN (SELECT v.persona UNION ALL SELECT m.user_id FROM org_members m WHERE m.org_id = v.org_id AND m.role = 'owner')
	  AND r.kind = 'person' AND r.disabled_at IS NULL AND r.deleted_at IS NULL
) d
WHERE (d.ids IS NOT NULL OR v.dio IS NOT NULL)
  AND (v.tipo <> 'acceso' OR v.expires_at > $1::timestamptz)
  AND (v.expires_at > $1::timestamptz AND v.expires_at <= $1::timestamptz + CASE WHEN v.tipo LIKE 'sso-%' THEN make_interval(secs => $3::float8) ELSE interval '7 days' END AND v.expires_at - v.created_at > interval '7 days'
       OR v.expires_at <= $1::timestamptz AND v.expires_at > $1::timestamptz - interval '3 days' AND v.expires_at - v.created_at > interval '1 day')
  AND NOT EXISTS (SELECT 1 FROM events ev
                  WHERE ev.dedupe_key = 'caducidad:' || v.tipo || ':' || v.id::text || ':' || v.vence::text || ':' || e.etapa)
ORDER BY v.expires_at, v.id
LIMIT $2`

// Un aviso deja de valer si la credencial se revocó, rotó, renovó o borró, si lo de «por caducar» ya caducó o si quien lo
// recibió dejó de administrarla.
const settle = live + `UPDATE notifications n SET state = 'hecha', done_at = now()
WHERE n.kind = 'caducidad' AND n.state <> 'hecha' AND NOT EXISTS (
	SELECT 1 FROM vivas v
	WHERE n.subject = v.tipo || ':' || v.id::text || ':' || v.vence::text
	  AND (n.detail->>'etapa' = 'caducada' OR v.expires_at > $1::timestamptz)
	  AND (n.user_id = v.persona OR n.user_id = v.dio OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = v.org_id AND m.user_id = n.user_id AND m.role = 'owner')))`

type credential struct {
	kind    string
	id      uuid.UUID
	name    string
	expires time.Time
	unix    int64
	agent   string
	org     string
	stage   string
	to      []uuid.UUID
	// De un acceso a proyecto: quién puso la fecha, de quién es y el rol que le queda al vencer.
	giver  *uuid.UUID
	holder string
	next   string
}

// Publish avisa de lo que toca a la hora now y devuelve cuántos avisos nuevos hubo. Se puede repetir: cada credencial,
// vencimiento y etapa avisa una vez. ctx tiene que ver todas las organizaciones.
func Publish(ctx context.Context, pool *pgxpool.Pool, hub *notify.Hub, now time.Time, limit int) (int, error) {
	rows, err := pool.Query(ctx, pending, now, limit, accounts.SSOExpiryNotice.Seconds())
	if err != nil {
		return 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c credential, err error) {
		err = r.Scan(&c.kind, &c.id, &c.name, &c.expires, &c.unix, &c.agent, &c.org, &c.stage, &c.to, &c.giver, &c.holder, &c.next)
		return c, err
	})
	if err != nil {
		return 0, err
	}
	sent := 0
	var failed []error // el fallo de una no deja sin aviso a las demás
	for _, c := range list {
		subject := c.kind + ":" + c.id.String() + ":" + strconv.FormatInt(c.unix, 10)
		key := "caducidad:" + subject + ":" + c.stage
		publish := func(to []uuid.UUID, key, title, body, href string) bool {
			fresh, err := hub.Publish(ctx, notify.Event{Kind: notify.KindExpiry, Targets: to, Subject: subject, Title: title, Body: body, Href: href,
				Mail: notify.CatExpiry, Data: map[string]any{"etapa": c.stage}, Key: key})
			if err != nil {
				failed = append(failed, err)
				return false
			}
			if fresh {
				sent++
			}
			return true
		}
		// Quien dio el acceso tiene su aviso, y va primero: la consulta da por avisado lo que tiene la clave de la titular.
		if c.giver != nil {
			own := key
			if len(c.to) > 0 {
				own += ":dio"
			}
			title, body, href := giverText(c)
			if !publish([]uuid.UUID{*c.giver}, own, title, body, href) {
				continue
			}
		}
		if len(c.to) > 0 {
			title, body, href := text(c)
			publish(c.to, key, title, body, href)
		}
	}
	return sent, errors.Join(failed...)
}

// Settle cierra los avisos que ya no son ciertos; cerrados tampoco salen por correo. ctx tiene que ver todas las organizaciones.
func Settle(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	_, err := pool.Exec(ctx, settle, now)
	return err
}

// giverText es el aviso a quien dio el acceso: de quién es y dónde se cambia la fecha.
func giverText(c credential) (title, body, href string) {
	after := "A esa hora deja de tener acceso y se corta lo que se apoyaba en él."
	if c.next != "" {
		after = "A esa hora vuelve al rol de " + authz.Role(c.next).Label() + ", que ya tenía."
	}
	return "El acceso de @" + c.holder + " a " + c.name + " caduca el " + fecha.Limite(c.expires),
		after + " Puedes cambiar o quitar la fecha en Ajustes → Quién puede → Acceso.", "/" + c.name + "/ajustes/acceso"
}

// text es el aviso: nombra la credencial y enlaza donde se rota. Nunca lleva su valor ni su prefijo.
func text(c credential) (title, body, href string) {
	what, expired, soon := "", "", ""
	switch c.kind {
	case "acceso":
		what = "Tu acceso a " + c.name
		if c.agent != "" {
			what = "El acceso de @" + c.agent + " a " + c.name
		}
		href = "/" + c.name
		after := "A esa hora deja de valer."
		if c.next != "" {
			after = "A esa hora queda el rol de " + authz.Role(c.next).Label() + ", que ya estaba."
		}
		if c.agent == "" {
			href += "/pedir-acceso"
			soon = after + " Si hace falta más tiempo, pide desde ahí que te lo renueven."
		} else {
			soon = after + " Si hace falta más tiempo, pide a quien administra el proyecto que cambie la fecha."
		}
	case "scim":
		what = "El token SCIM «" + c.name + "» de " + c.org
		href = "/orgs/" + c.org + "/seguridad/scim"
		soon = "Crea otro y cámbialo en tu proveedor de identidad antes de esa fecha: después dejará de sincronizar."
		expired = "El proveedor de identidad ya no puede sincronizar con él. Crea otro y cámbialo allí."
	case "sso-secreto", "sso-proveedor", "sso-sp":
		href = "/orgs/" + c.org + "/seguridad/sso"
		expired = "Puede que ya nadie entre con inicio de sesión único. Cámbialo en Organización → Entrar y seguridad → Seguridad y haz una entrada de prueba."
		switch c.kind {
		case "sso-secreto":
			what = "El secreto del cliente SSO de " + c.org
			soon = "Crea otro en tu proveedor y pégalo en Organización → Entrar y seguridad → Seguridad antes de esa fecha: después nadie podrá entrar con SSO."
		case "sso-proveedor":
			what = "El certificado del proveedor SAML de " + c.org
			soon = "Pega el nuevo en Organización → Entrar y seguridad → Seguridad antes de esa fecha: después nadie podrá entrar con SSO."
		default:
			what = "El certificado del SP de " + c.org
			soon = "Prepara y activa uno nuevo en Organización → Entrar y seguridad → Seguridad y cárgalo en tu proveedor."
		}
	case "ci":
		what = "La identidad de CI «" + c.name + "» de " + c.org
		href = "/orgs/" + c.org + "/identidad-ci"
		soon = "Renuévala para que tus trabajos de CI sigan recibiendo tokens."
		expired = "Tus trabajos de CI ya no reciben tokens con ella. Renuévala si la sigues usando."
	default:
		soon = "Puedes rotarlo antes: el anterior sigue valiendo 24 horas como mucho para que lo cambies sin cortes."
		expired = "Ya no vale. Si lo sigues necesitando, crea uno nuevo."
		switch {
		case c.agent == "":
			what, href = "Tu token «"+c.name+"»", "/ajustes/tokens"
		case c.org == "":
			what, href = "El token «"+c.name+"» de @"+c.agent, "/ajustes/agentes/"+c.agent
		default:
			what, href = "El token «"+c.name+"» de @"+c.agent+" ("+c.org+")", "/orgs/"+c.org+"/agentes/"+c.agent
		}
	}
	day := c.expires.UTC().Format("02/01/2006")
	if c.kind == "acceso" {
		day = fecha.Limite(c.expires) // el acceso dice también la hora
	}
	if c.stage == stageExpired {
		return what + " caducó el " + day, expired, href
	}
	return what + " caduca el " + day, soon, href
}
