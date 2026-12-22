-- Borrar la propia cuenta (internal/accounts/baja.go). `ids` son la persona y sus agentes.

-- ---- lo que impide o hay que decidir antes ----

-- name: BajaOrgsPropias :many
-- Donde es la única dueña que puede actuar: su espacio personal y las organizaciones que nadie más administra.
SELECT o.* FROM organizations o
WHERE EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
  AND NOT EXISTS (SELECT 1 FROM org_members n JOIN users u ON u.id = n.user_id
                  WHERE n.org_id = o.id AND n.role = 'owner' AND n.user_id <> sqlc.arg(user_id)::uuid AND u.disabled_at IS NULL)
ORDER BY o.slug;

-- name: BajaBloquearOrgs :many
-- Se toman antes de mirar quién queda de dueña: dos codueñas que se van a la vez pasan de una en una.
SELECT o.id FROM organizations o
WHERE o.id IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
ORDER BY o.id FOR NO KEY UPDATE;

-- name: BajaOtrasPersonas :one
SELECT count(*)::int FROM org_members m JOIN users u ON u.id = m.user_id
WHERE m.org_id = sqlc.arg(org_id) AND m.user_id <> sqlc.arg(user_id)::uuid AND u.kind = 'person';

-- name: BajaMembresias :many
SELECT o.id, o.slug, m.role FROM org_members m JOIN organizations o ON o.id = m.org_id
WHERE m.user_id = sqlc.arg(user_id)::uuid ORDER BY o.slug;

-- name: BajaAgentesDeOrgs :many
SELECT * FROM users WHERE kind = 'agent' AND responsible_org_id = ANY(sqlc.arg(orgs)::uuid[]) AND deleted_at IS NULL;

-- name: BajaPlanDePago :one
-- De pago es el plan que cuesta algo: «gratis» y «autoalojado» (instalaciones propias) no cobran a nadie.
SELECT EXISTS (SELECT 1 FROM org_subscriptions s JOIN plans p ON p.key = s.plan_key
               WHERE s.org_id = sqlc.arg(org_id) AND p.monthly_cents > 0 AND s.status <> 'cancelada' AND NOT s.cancel_at_period_end)::boolean;

-- name: BajaImportacionesEnMarcha :one
SELECT ((SELECT count(*) FROM project_imports i
         WHERE i.state IN ('queued', 'cloning', 'importing', 'registering')
           AND (i.requested_by = sqlc.arg(user_id)::uuid OR i.org_id = ANY(sqlc.arg(orgs)::uuid[])))
      + (SELECT count(*) FROM migrations g
         WHERE g.state IN ('queued', 'running', 'waiting')
           AND (g.requested_by = sqlc.arg(user_id)::uuid OR g.org_id = ANY(sqlc.arg(orgs)::uuid[]))))::int;

-- name: BajaPersonasConAcceso :one
SELECT count(DISTINCT r.user_id)::int FROM project_roles r
WHERE r.project_id = sqlc.arg(project_id) AND r.user_id IS NOT NULL AND NOT r.user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: BajaRecuento :one
SELECT (SELECT count(*) FROM sessions s WHERE s.user_id = sqlc.arg(user_id)::uuid)::int AS sesiones,
       (SELECT count(*) FROM webauthn_credentials c WHERE c.user_id = sqlc.arg(user_id)::uuid)::int AS passkeys,
       (SELECT count(*) FROM identities i WHERE i.user_id = sqlc.arg(user_id)::uuid)::int AS entradas,
       (SELECT count(*) FROM api_tokens t WHERE t.user_id = ANY(sqlc.arg(ids)::uuid[]) AND t.revoked_at IS NULL)::int AS tokens,
       (SELECT count(*) FROM oauth_apps a WHERE a.owner_user_id = sqlc.arg(user_id)::uuid)::int AS aplicaciones,
       (SELECT count(*) FROM runners r WHERE r.owner_user_id = sqlc.arg(user_id)::uuid AND r.revoked_at IS NULL)::int AS runners;

-- name: BajaBloquearCuenta :one
SELECT * FROM users WHERE id = $1 FOR UPDATE;

-- ---- el borrado ----

-- name: BajaRevocarRunners :many
UPDATE runners SET revoked_at = now(), revoked_by = sqlc.arg(user_id)::uuid, revoked_reason = 'cuenta borrada', name = 'runner revocado',
       last_seen_ip = ''
WHERE revoked_at IS NULL AND (owner_user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[]))
RETURNING id;

-- name: BajaAccesos :exec
-- Va después de RevokeAccess (cortar.sql), que ya cerró sesiones y revocó tokens, autorizaciones, runners, invitaciones y
-- tokens SCIM: aquí se borra lo que queda para entrar o actuar.
WITH pk AS (DELETE FROM webauthn_credentials WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ce AS (DELETE FROM auth_ceremonies WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     idn AS (DELETE FROM identities WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     tk AS (DELETE FROM api_tokens WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     dc AS (DELETE FROM device_codes WHERE decided_by = ANY(sqlc.arg(ids)::uuid[])),
     og AS (DELETE FROM oauth_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- las de los runners de las organizaciones que quedan vacías (los de la persona ya los cortó RevokeAccess)
     oga AS (UPDATE oauth_grants SET revoked_at = now(), revoked_by = sqlc.arg(user_id)::uuid, revoked_reason = 'cuenta borrada'
             WHERE revoked_at IS NULL AND runner_id = ANY(sqlc.arg(runners)::uuid[])
             RETURNING id),
     ogt AS (UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id IN (SELECT id FROM oga) AND revoked_at IS NULL),
     app AS (DELETE FROM oauth_apps WHERE owner_user_id = sqlc.arg(user_id)::uuid OR owner_org_id = ANY(sqlc.arg(orgs)::uuid[])),
     orq AS (DELETE FROM oauth_org_requests WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     kd AS (DELETE FROM known_devices WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     la AS (DELETE FROM login_alerts WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     totp AS (DELETE FROM user_totp WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rc AS (DELETE FROM recovery_codes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sf AS (DELETE FROM second_factor_challenges WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sc AS (DELETE FROM scim_resources WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     tp AS (DELETE FROM trust_policies WHERE agent_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     -- los avisos salientes que creó en organizaciones ajenas dejan de enviarse (su dueña puede reanudarlos con otro destino)
     wh AS (UPDATE webhooks SET active = false, paused_at = now(), paused_reason = 'la cuenta que lo creó se borró', updated_at = now()
            WHERE created_by = sqlc.arg(user_id)::uuid AND NOT org_id = ANY(sqlc.arg(orgs)::uuid[]) AND active),
     jl AS (DELETE FROM jig_name_links WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- la credencial que dio para espejar el repositorio de otra organización es suya
     mir AS (UPDATE project_mirrors SET token_sealed = NULL, status = 'pausado', pause_reason = 'la cuenta que puso el token se borró',
                    updated_at = now()
             WHERE created_by = sqlc.arg(user_id)::uuid AND token_sealed IS NOT NULL)
SELECT 1;

-- name: BajaPreferencias :exec
WITH np AS (DELETE FROM notification_prefs WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ma AS (DELETE FROM muted_agents WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ps AS (DELETE FROM project_subscriptions WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     cs AS (DELETE FROM conv_subscriptions WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     cn AS (DELETE FROM conv_notices WHERE recipient_user_id = ANY(sqlc.arg(ids)::uuid[])),
     cd AS (DELETE FROM conv_comments WHERE pending_by = ANY(sqlc.arg(ids)::uuid[])),
     nt AS (DELETE FROM notifications WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     st AS (DELETE FROM stars WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     fw AS (DELETE FROM follows WHERE follower_id = ANY(sqlc.arg(ids)::uuid[]) OR followee_user_id = ANY(sqlc.arg(ids)::uuid[])
            OR followee_org_id = ANY(sqlc.arg(orgs)::uuid[])),
     -- los suyos; los que otros le pusieron siguen siendo de quien los puso
     ub AS (DELETE FROM user_blocks WHERE blocker_id = ANY(sqlc.arg(ids)::uuid[])),
     sr AS (DELETE FROM saved_replies WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pl AS (DELETE FROM project_lists WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pli AS (DELETE FROM profile_links WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pst AS (DELETE FROM profile_status WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     av AS (DELETE FROM avatars WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pd AS (DELETE FROM profile_designs WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pdi AS (DELETE FROM profile_design_images WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pp AS (DELETE FROM profile_pins WHERE owner_user_id = ANY(sqlc.arg(ids)::uuid[]) OR owner_org_id = ANY(sqlc.arg(orgs)::uuid[])),
     fv AS (DELETE FROM file_views WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     io AS (DELETE FROM incident_owners WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ia AS (DELETE FROM issue_assignees WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rr AS (DELETE FROM review_requests WHERE requested_user_id = ANY(sqlc.arg(ids)::uuid[]) AND state = 'pending'),
     rp AS (DELETE FROM reputation WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rm AS (DELETE FROM reputation_marks WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     spp AS (DELETE FROM sponsor_profiles WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     sps AS (DELETE FROM sponsorships WHERE sponsor_id = ANY(sqlc.arg(ids)::uuid[])),
     sg AS (DELETE FROM storage_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ag AS (DELETE FROM agent_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sa AS (DELETE FROM storage_alerts WHERE owner_kind = 'persona' AND owner_id = ANY(sqlc.arg(ids)::uuid[])),
     ta AS (UPDATE terms_acceptances SET ip = '' WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rn AS (UPDATE runners SET name = 'runner revocado', last_seen_ip = '' WHERE owner_user_id = ANY(sqlc.arg(ids)::uuid[]))
SELECT 1;

-- name: BajaPertenencias :exec
-- De las organizaciones ajenas sale; las propias se quedan vacías, sin miembros ni nada que actúe por ellas.
WITH tm AS (DELETE FROM team_members WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     pr AS (DELETE FROM project_roles WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     om AS (DELETE FROM org_members WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     inv AS (UPDATE org_invitations SET revoked_at = now() WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]) AND used_at IS NULL AND revoked_at IS NULL),
     wh AS (DELETE FROM webhooks WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     sso AS (DELETE FROM sso_connections WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     dom AS (DELETE FROM org_domains WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     scim AS (DELETE FROM scim_tokens WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     jn AS (DELETE FROM jig_name_links WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     bd AS (DELETE FROM boards WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     col AS (DELETE FROM collections WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     tms AS (DELETE FROM teams WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]))
SELECT 1;

-- name: BajaFirmas :exec
-- Los nombres copiados junto a lo que CONSTA que hizo esta cuenta, por su identificador. Donde solo hay un nombre escrito, sin
-- cuenta enlazada (actividad, «cerrado por», eventos de jig…), no se toca nada: ese nombre puede ser también el de un carril
-- o un agente de otra persona, y compararlo reescribiría actividad ajena sin vuelta atrás. El historial de los checks de CI
-- guarda solo el nombre de la cuenta que reportó: se enlaza por `user_handles` (quién tenía ese nombre en ese momento).
WITH cc AS (UPDATE conv_comments SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     cm AS (UPDATE conv_moderation SET by_name = sqlc.arg(nuevo)::text WHERE by_id = sqlc.arg(user_id)::uuid),
     cr AS (UPDATE conv_revisions SET
                by_name = CASE WHEN by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE by_name END,
                purged_by = CASE WHEN purged_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE purged_by END
            WHERE by_id = sqlc.arg(user_id)::uuid OR purged_by_id = sqlc.arg(user_id)::uuid),
     pr AS (UPDATE purge_requests SET
                requested_by_name = CASE WHEN requested_by = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE requested_by_name END,
                confirmed_by_name = CASE WHEN confirmed_by = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE confirmed_by_name END,
                cancelled_by_name = CASE WHEN cancelled_by = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE cancelled_by_name END
            WHERE requested_by = sqlc.arg(user_id)::uuid OR confirmed_by = sqlc.arg(user_id)::uuid OR cancelled_by = sqlc.arg(user_id)::uuid),
     lr AS (UPDATE land_reviews SET reviewer_name = sqlc.arg(nuevo)::text WHERE reviewer_id = sqlc.arg(user_id)::uuid),
     dis AS (UPDATE discussions SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     iss AS (UPDATE issues SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     pro AS (UPDATE proposals SET
                author_name = CASE WHEN author_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE author_name END,
                author_display = CASE WHEN author_id = sqlc.arg(user_id)::uuid THEN 'Cuenta borrada' ELSE author_display END,
                merged_by_name = CASE WHEN merged_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE merged_by_name END,
                pending_by_name = CASE WHEN pending_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE pending_by_name END
            WHERE author_id = sqlc.arg(user_id)::uuid OR merged_by_id = sqlc.arg(user_id)::uuid OR pending_by_id = sqlc.arg(user_id)::uuid),
     rr AS (UPDATE review_requests SET
                requested_name = CASE WHEN requested_user_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE requested_name END,
                requested_by_name = CASE WHEN requested_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE requested_by_name END
            WHERE requested_user_id = sqlc.arg(user_id)::uuid OR requested_by_id = sqlc.arg(user_id)::uuid),
     chk AS (UPDATE change_checks SET reported_by_name = sqlc.arg(nuevo)::text WHERE reported_by_id = sqlc.arg(user_id)::uuid),
     chh AS (UPDATE change_check_history k SET reported_by_name = sqlc.arg(nuevo)::text FROM user_handles n
             WHERE n.user_id = sqlc.arg(user_id)::uuid AND k.reported_by_name = n.handle
               AND k.reported_at >= n.desde AND (n.hasta IS NULL OR k.reported_at < n.hasta)),
     bo AS (UPDATE boards SET created_by_name = sqlc.arg(nuevo)::text WHERE created_by = sqlc.arg(user_id)::uuid),
     rel AS (UPDATE releases SET created_by = sqlc.arg(nuevo)::text WHERE created_by_id = sqlc.arg(user_id)::uuid)
SELECT 1;

-- name: BajaAnonimizarCuenta :exec
UPDATE users SET handle = sqlc.arg(nuevo)::text,
       display_name = CASE WHEN kind = 'agent' THEN 'Agente de una cuenta borrada' ELSE 'Cuenta borrada' END,
       email = NULL, bio = '', avatar_url = '', company = '', location = '', profile_readme = '', declared_model = '', agent_public = false, profile_hidden = true,
       is_instance_admin = false, disabled_at = COALESCE(disabled_at, now()), deleted_at = now(), updated_at = now()
WHERE id = sqlc.arg(user_id)::uuid;

-- name: BajaCorreos :exec
-- Va después de anonimizar: quitar el correo de la cuenta lo anota como dirección anterior, y esa también se borra.
WITH ms AS (DELETE FROM mail_suppressed WHERE address IN (SELECT lower(a.email) FROM account_emails a WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[]))),
     codes AS (DELETE FROM email_codes WHERE email IN (SELECT a.email FROM account_emails a WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[]))),
     ae AS (DELETE FROM account_emails WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ec AS (DELETE FROM email_confirmations WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sm AS (DELETE FROM security_mails WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     fa AS (DELETE FROM former_security_addresses WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     eo AS (DELETE FROM email_authorship_optouts WHERE user_id = ANY(sqlc.arg(ids)::uuid[]))
SELECT 1;

-- name: BajaVaciarOrganizacion :exec
UPDATE organizations SET name = slug, description = '', website = '', profile_readme = '', private = true, require_sso = false
WHERE id = $1;

-- name: BajaNombreDelEspacio :exec
-- El espacio personal llevaba el nombre de la persona, también si ahora lo lleva otra dueña.
UPDATE organizations o SET name = o.slug FROM org_origins g
WHERE g.organization_id = o.id AND g.personal AND g.created_by = sqlc.arg(user_id)::uuid;

-- name: BajaPropuestas :exec
-- El contenido de una propuesta lo paga quien lo sube (espacio.sql), así que lo que pagaba la cuenta no puede quedarse sin
-- pagador ni pasar a otra persona: se borra. De lo unido queda el diff de la versión que entró, a cuenta de la organización del
-- proyecto (también el de los archivos que eran copia sin cobrar de una versión anterior: su copia cobrada se borra aquí). Se cierra lo que propuso y lo ajeno cuya versión vigente era suya. Las versiones que paga otra persona no se tocan.
-- Las que esperan a jig no llegan aquí (BajaPropuestasEsperando).
WITH pagadas AS (
    SELECT v.id, p.id AS propuesta, j.org_id, (p.state = 'merged' AND v.rev = p.rev)::boolean AS unida, (v.rev = p.rev)::boolean AS vigente
    FROM proposal_revisions v JOIN proposals p ON p.id = v.proposal_id JOIN projects j ON j.id = p.project_id
    WHERE v.charged_user = ANY(sqlc.arg(ids)::uuid[])
       OR (v.charged_user IS NULL AND v.charged_org IS NULL AND COALESCE(p.responsible_id, p.author_id) = ANY(sqlc.arg(ids)::uuid[]))),
     borrar AS (DELETE FROM proposal_changes c USING pagadas g WHERE c.revision_id = g.id AND NOT g.unida),
     vaciar AS (UPDATE proposal_changes c SET new_content = NULL, reused = false FROM pagadas g WHERE c.revision_id = g.id AND g.unida),
     cerrar AS (UPDATE proposals p SET state = 'closed', closed_by = 'cuenta borrada', close_reason = 'author', closed_at = now(), updated_at = now()
                WHERE p.state = 'open' AND p.pending_approval IS NULL
                  AND (p.author_id = ANY(sqlc.arg(ids)::uuid[]) OR EXISTS (SELECT 1 FROM pagadas g WHERE g.propuesta = p.id AND g.vigente)))
UPDATE proposal_revisions v SET charged_user = NULL, charged_org = g.org_id
FROM pagadas g WHERE v.id = g.id;

-- name: BajaPropuestasEsperando :one
-- Las que esperan a jig pueden unirse en cualquier momento: no se puede ir mientras una sea suya o lleve algo que subió. Las de
-- proyectos que se van a borrar no cuentan.
SELECT count(*)::int FROM proposals p JOIN projects j ON j.id = p.project_id
WHERE p.pending_approval IS NOT NULL AND NOT j.org_id = ANY(sqlc.arg(orgs)::uuid[])
  AND (p.author_id = ANY(sqlc.arg(ids)::uuid[])
       OR EXISTS (SELECT 1 FROM proposal_revisions v WHERE v.proposal_id = p.id AND v.charged_user = ANY(sqlc.arg(ids)::uuid[])));

-- name: BajaPropuestasAbiertas :many
SELECT p.id FROM proposals p
WHERE p.state = 'open' AND (p.author_id = ANY(sqlc.arg(ids)::uuid[])
    OR EXISTS (SELECT 1 FROM proposal_revisions v WHERE v.proposal_id = p.id AND v.charged_user = ANY(sqlc.arg(ids)::uuid[])))
ORDER BY p.id;

-- name: BajaCerrojo :one
-- El mismo cerrojo asesor que toma candado (internal/candado), pero hasta el fin de la transacción y sin conexión aparte.
SELECT pg_try_advisory_xact_lock(hashtextextended(sqlc.arg(nombre)::text || ':' || current_schema(), 0))::boolean;
