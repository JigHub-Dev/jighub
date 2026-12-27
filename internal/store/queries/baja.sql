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
-- Todas las organizaciones donde están ella o sus agentes, no solo las suyas: dar y quitar acceso toman este cerrojo
-- (acceso.go), y dos codueñas que se van a la vez pasan de una en una. Va antes que cualquier fila, la de la cuenta incluida.
SELECT o.id FROM organizations o
WHERE o.id IN (SELECT m.org_id FROM org_members m JOIN users u ON u.id = m.user_id
               WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid
               UNION
               SELECT r.org_id FROM project_roles r JOIN users v ON v.id = r.user_id
               WHERE v.id = sqlc.arg(user_id)::uuid OR v.responsible_user_id = sqlc.arg(user_id)::uuid)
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
SELECT count(*)::int FROM migrations g
WHERE g.state IN ('queued', 'running', 'waiting')
  AND (g.requested_by = sqlc.arg(user_id)::uuid OR g.org_id = ANY(sqlc.arg(orgs)::uuid[]));

-- name: BajaPersonasConAcceso :one
SELECT count(DISTINCT r.user_id)::int FROM project_roles_live r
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

-- name: BajaEnlacesDeDirectorio :exec
-- Va antes de BajaAccesos, que quita su ficha SCIM. Sin ficha, la baja que el proveedor mande después ya no la encuentra: se
-- hace ahora lo que esa baja haría con los enlaces (no van atados a un correo y ella puede guardar uno).
UPDATE org_invitations SET revoked_at = now()
WHERE org_id IN (SELECT r.org_id FROM scim_resources r WHERE r.user_id = sqlc.arg(user_id)::uuid AND r.kind = 'user')
  AND used_at IS NULL AND revoked_at IS NULL;

-- name: BajaHuellasDeDirectorio :exec
-- De quien el proveedor ya había dado de baja queda la huella. Va antes de BajaAccesos y de anonimizar, que quita su correo.
INSERT INTO scim_bajas (org_id, email_hash)
SELECT e.org_id, sha256(convert_to(e.correo, 'UTF8'))
FROM (SELECT r.org_id, lower(u.email) AS correo FROM scim_resources r JOIN users u ON u.id = r.user_id
      WHERE r.user_id = sqlc.arg(user_id)::uuid AND r.kind = 'user' AND NOT r.active
      UNION SELECT s.org_id, lower(s.user_name) FROM scim_resources s
      WHERE s.user_id = sqlc.arg(user_id)::uuid AND s.kind = 'user' AND NOT s.active) e
WHERE coalesce(e.correo, '') <> ''
ON CONFLICT (org_id, email_hash) DO UPDATE SET created_at = now(), lifted_at = NULL WHERE scim_bajas.lifted_at IS NOT NULL;

-- name: BajaMarcas :exec
-- Va antes de BajaAccesos, BajaPertenencias y de anonimizar, que quitan los correos. Solo si hay algo que no deba quitarse al
-- volver a registrarse (20261231893000_marcas_de_baja.sql); un aviso no cuenta.
INSERT INTO closed_account_marks (email_hash, user_id)
SELECT sha256(convert_to(e.correo, 'UTF8')), sqlc.arg(user_id)::uuid
FROM (SELECT lower(a.email) AS correo FROM account_emails a WHERE a.user_id = sqlc.arg(user_id)::uuid
      UNION SELECT lower(i.email) FROM identities i WHERE i.user_id = sqlc.arg(user_id)::uuid AND i.email_verified
      UNION SELECT lower(u.email) FROM users u WHERE u.id = sqlc.arg(user_id)::uuid) e
WHERE coalesce(e.correo, '') <> ''
  AND (EXISTS (SELECT 1 FROM sanctions s WHERE s.user_id = sqlc.arg(user_id)::uuid AND s.lifted_at IS NULL AND s.level <> 'aviso'
               AND (s.expires_at IS NULL OR s.expires_at > now()))
    OR EXISTS (SELECT 1 FROM org_blocks b WHERE b.user_id = sqlc.arg(user_id)::uuid)
    OR EXISTS (SELECT 1 FROM project_blocks b WHERE b.user_id = sqlc.arg(user_id)::uuid AND (b.expires_at IS NULL OR b.expires_at > now()))
    OR EXISTS (SELECT 1 FROM user_blocks b WHERE b.blocked_id = sqlc.arg(user_id)::uuid))
ON CONFLICT DO NOTHING;

-- name: BajaPasarEspacios :exec
-- El espacio que creó y sigue con otra gente lo paga desde ahora quien queda como dueña; deja de ser el personal de nadie. Va
-- después de BajaNombreDelEspacio.
UPDATE org_origins g SET created_by = n.user_id, personal = false
FROM (SELECT DISTINCT ON (m.org_id) m.org_id, m.user_id FROM org_members m JOIN users u ON u.id = m.user_id
      WHERE m.role = 'owner' AND m.user_id <> sqlc.arg(user_id)::uuid AND u.disabled_at IS NULL
      ORDER BY m.org_id, m.user_id) n
WHERE g.organization_id = n.org_id AND g.created_by = sqlc.arg(user_id)::uuid;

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
     -- lo anotado de sus secretos vistos escritos (token_sightings): la huella apuntaría a la cuenta
     ts AS (DELETE FROM token_sightings WHERE token_hash IN (
                SELECT token_hash FROM api_tokens WHERE user_id = ANY(sqlc.arg(ids)::uuid[])
                UNION ALL SELECT t.token_hash FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE g.user_id = ANY(sqlc.arg(ids)::uuid[])
                UNION ALL SELECT a.secret_hash FROM oauth_apps a WHERE a.owner_user_id = sqlc.arg(user_id)::uuid OR a.owner_org_id = ANY(sqlc.arg(orgs)::uuid[])
                UNION ALL SELECT a.previous_secret_hash FROM oauth_apps a WHERE a.owner_user_id = sqlc.arg(user_id)::uuid OR a.owner_org_id = ANY(sqlc.arg(orgs)::uuid[])
                UNION ALL SELECT token_hash FROM scim_tokens WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])
                UNION ALL SELECT token_hash FROM org_invitations WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]))),
     au AS (DELETE FROM api_usage WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     cv AS (DELETE FROM client_versions WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     gt AS (DELETE FROM agent_token_usage WHERE account_id = ANY(sqlc.arg(ids)::uuid[])),
     bu AS (DELETE FROM token_budgets WHERE account_id = ANY(sqlc.arg(ids)::uuid[])),
     dc AS (DELETE FROM device_codes WHERE decided_by = ANY(sqlc.arg(ids)::uuid[])),
     og AS (DELETE FROM oauth_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- las de los runners de las organizaciones que quedan vacías (los de la persona ya los cortó RevokeAccess)
     oga AS (UPDATE oauth_grants SET revoked_at = now(), revoked_by = sqlc.arg(user_id)::uuid, revoked_reason = 'cuenta borrada'
             WHERE revoked_at IS NULL AND runner_id = ANY(sqlc.arg(runners)::uuid[])
             RETURNING id),
     ogt AS (UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id IN (SELECT id FROM oga) AND revoked_at IS NULL),
     app AS (DELETE FROM oauth_apps WHERE owner_user_id = sqlc.arg(user_id)::uuid OR owner_org_id = ANY(sqlc.arg(orgs)::uuid[])),
     orq AS (DELETE FROM oauth_org_requests WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ins AS (DELETE FROM app_installations WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     kd AS (DELETE FROM known_devices WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     la AS (DELETE FROM login_alerts WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     totp AS (DELETE FROM user_totp WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rc AS (DELETE FROM recovery_codes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sf AS (DELETE FROM second_factor_challenges WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sc AS (DELETE FROM scim_resources WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     tp AS (DELETE FROM trust_policies WHERE agent_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     -- los avisos salientes de proyecto que creó en organizaciones ajenas dejan de enviarse (su dueña puede reanudarlos con
     -- otro destino); los de organización siguen y sus dueñas reciben el aviso para revisarlos (internal/miembros)
     wh AS (UPDATE webhooks SET active = false, paused_at = now(), paused_reason = 'la cuenta que lo creó se borró', updated_at = now()
            WHERE created_by = sqlc.arg(user_id)::uuid AND project_id IS NOT NULL AND NOT org_id = ANY(sqlc.arg(orgs)::uuid[]) AND active),
     -- solo los suyos: los de sus agentes se quedan, apuntando a la cuenta borrada, o quien lanzó a uno de ellos dejaría de ser
     -- parte de lo que aún espera aprobación (internal/approvals) y podría aprobarlo
     jl AS (DELETE FROM jig_name_links WHERE user_id = sqlc.arg(user_id)::uuid),
     -- tablas de antes (importar desde una dirección y espejo entrante): ya no se usan, pero pueden guardar credenciales suyas
     imp AS (UPDATE project_imports SET token_sealed = NULL, token_expires_at = NULL, ssh_key_sealed = NULL, updated_at = now()
             WHERE requested_by = sqlc.arg(user_id)::uuid AND (token_sealed IS NOT NULL OR ssh_key_sealed IS NOT NULL)),
     mir AS (UPDATE project_mirrors SET token_sealed = NULL, updated_at = now()
             WHERE created_by = sqlc.arg(user_id)::uuid AND token_sealed IS NOT NULL),
     -- y la que dio para escribir en un repositorio externo: el envío se para y se olvida
     env AS (UPDATE project_push_mirrors SET token_sealed = NULL, status = 'pausado', pause_reason = 'la cuenta que lo configuró se borró',
                    failures = -1, -- falta avisar a quien queda (ListUntoldPushMirrors)
                    error = 'Se borró la cuenta que configuró el envío, y con ella su credencial. Reintenta para hacerte cargo (con un token nuevo si va por https).',
                    updated_at = now()
             WHERE created_by = sqlc.arg(user_id)::uuid)
SELECT 1;

-- Las imágenes que la persona y sus agentes pegaron en issues, también en los ajenos: el texto se queda, la imagen no.
-- Devuelve cuáles, para la lista de lo eliminado. Va antes de BajaPreferencias, que borra sus borradores y se las llevaría
-- sin decir cuáles.
-- name: BajaImagenes :many
DELETE FROM issue_images WHERE uploader_id = ANY(sqlc.arg(ids)::uuid[]) RETURNING id, project_id;

-- Las que tienen ahora: se miran antes y después de borrar cada proyecto suyo, que se las lleva en cascada.
-- name: BajaImagenesQueTiene :many
SELECT id, project_id FROM issue_images WHERE uploader_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: BajaPreferencias :exec
WITH np AS (DELETE FROM notification_prefs WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- los partes diarios al chat que encendió dejan de salir: se armaban con sus permisos
     pdc AS (UPDATE webhooks SET daily_hour = NULL, daily_zone = '', daily_by = NULL WHERE daily_by = ANY(sqlc.arg(ids)::uuid[])),
     ma AS (DELETE FROM muted_agents WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pdv AS (DELETE FROM push_devices WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ps AS (DELETE FROM project_subscriptions WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     par AS (DELETE FROM project_access_requests WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     oar AS (DELETE FROM org_access_requests WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     hof AS (DELETE FROM help_offers WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR root_id = ANY(sqlc.arg(ids)::uuid[])),
     hcr AS (DELETE FROM help_credits WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rw AS (DELETE FROM release_watches WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rnp AS (DELETE FROM release_notices_pending WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     af AS (DELETE FROM analysis_follow WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     df AS (DELETE FROM discussion_follows WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sl AS (DELETE FROM saved_later WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     wsn AS (DELETE FROM waiting_snoozes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     hc AS (DELETE FROM held_contributions WHERE author_id = ANY(sqlc.arg(ids)::uuid[])),
     pw AS (DELETE FROM path_watches WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     cw AS (DELETE FROM code_watches WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pi AS (DELETE FROM path_intents WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     tf AS (DELETE FROM topic_follows WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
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
     cse AS (DELETE FROM code_searches WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     uiv AS (DELETE FROM user_issue_views WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- sus filtros propios y sus avisos; los compartidos son del proyecto
     ifi AS (DELETE FROM issue_filters WHERE owner_id = ANY(sqlc.arg(ids)::uuid[])),
     ifa AS (DELETE FROM issue_filter_alerts WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pl AS (DELETE FROM project_lists WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pli AS (DELETE FROM profile_links WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pst AS (DELETE FROM profile_status WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     av AS (DELETE FROM avatars WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pd AS (DELETE FROM profile_designs WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pdi AS (DELETE FROM profile_design_images WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pp AS (DELETE FROM profile_pins WHERE owner_user_id = ANY(sqlc.arg(ids)::uuid[]) OR owner_org_id = ANY(sqlc.arg(orgs)::uuid[])),
     fv AS (DELETE FROM file_views WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pfv AS (DELETE FROM proposal_file_views WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     cvistos AS (DELETE FROM change_seen WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     io AS (DELETE FROM incident_owners WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     iqa AS (DELETE FROM incident_queue_auto WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ia AS (DELETE FROM issue_assignees WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- los nombres de otra instalación que dijo (o le propusieron) que eran suyos quedan libres
     iip AS (DELETE FROM issue_import_people WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rr AS (DELETE FROM review_requests WHERE requested_user_id = ANY(sqlc.arg(ids)::uuid[]) AND state = 'pending'),
     prr AS (DELETE FROM proposal_review_requests WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pa AS (DELETE FROM proposal_assignees WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rp AS (DELETE FROM reputation WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rm AS (DELETE FROM reputation_marks WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     spp AS (DELETE FROM sponsor_profiles WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     sps AS (DELETE FROM sponsorships WHERE sponsor_id = ANY(sqlc.arg(ids)::uuid[])),
     sg AS (DELETE FROM storage_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ag AS (DELETE FROM agent_grants WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ah AS (DELETE FROM agent_hours WHERE agent_id = ANY(sqlc.arg(ids)::uuid[])),
     atr AS (DELETE FROM agent_trunks WHERE agent_id = ANY(sqlc.arg(ids)::uuid[])),
     aqr AS (DELETE FROM agent_queue_rules WHERE agent_id = ANY(sqlc.arg(ids)::uuid[])),
     iqk AS (DELETE FROM issue_queue_askers WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR assignee_id = ANY(sqlc.arg(ids)::uuid[])),
     sa AS (DELETE FROM storage_alerts WHERE owner_kind = 'persona' AND owner_id = ANY(sqlc.arg(ids)::uuid[])),
     ta AS (UPDATE terms_acceptances SET ip = '' WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     rn AS (UPDATE runners SET name = 'runner revocado', last_seen_ip = '' WHERE owner_user_id = ANY(sqlc.arg(ids)::uuid[]))
SELECT 1;

-- name: BajaPertenencias :exec
-- De las organizaciones ajenas sale; las propias se quedan vacías, sin miembros ni nada que actúe por ellas.
WITH tm AS (DELETE FROM team_members WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     pr AS (DELETE FROM project_roles WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     fm AS (DELETE FROM org_former_members WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     om AS (DELETE FROM org_members WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR org_id = ANY(sqlc.arg(orgs)::uuid[])),
     inv AS (UPDATE org_invitations SET revoked_at = now() WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]) AND used_at IS NULL AND revoked_at IS NULL),
     -- las invitaciones por nombre del directorio o de quien administra la instalación no se anulan solas: aceptada después,
     -- una metería a alguien en una organización sin dueña
     minv AS (UPDATE org_member_invites SET outcome = 'revoked', closed_at = now()
              WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]) AND (outcome IS NULL OR from_directory AND outcome = 'rejected')),
     sp AS (DELETE FROM scim_team_pending WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     atr AS (DELETE FROM agent_transfers WHERE agent_id = ANY(sqlc.arg(ids)::uuid[]) OR from_user = ANY(sqlc.arg(ids)::uuid[])
             OR to_user = ANY(sqlc.arg(ids)::uuid[])),
     wh AS (DELETE FROM webhooks WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     sso AS (DELETE FROM sso_connections WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     dom AS (DELETE FROM org_domains WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     scim AS (DELETE FROM scim_tokens WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     jn AS (DELETE FROM jig_name_links WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     -- el diseño propio de su página, sus imágenes y lo que la moderación guardó de él
     od AS (DELETE FROM org_designs WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     odi AS (DELETE FROM org_design_images WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     odm AS (DELETE FROM moderation_actions WHERE organization_id = ANY(sqlc.arg(orgs)::uuid[])),
     tkd AS (DELETE FROM takedowns WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) OR author_id = ANY(sqlc.arg(ids)::uuid[])
             OR organization_id = ANY(sqlc.arg(orgs)::uuid[])),
     col AS (DELETE FROM collections WHERE org_id = ANY(sqlc.arg(orgs)::uuid[])),
     -- sus sugerencias a wikis y las de sus agentes, con su texto
     wsg AS (DELETE FROM wiki_suggestions WHERE author_id = ANY(sqlc.arg(ids)::uuid[]) OR owner_id = ANY(sqlc.arg(ids)::uuid[])),
     tms AS (DELETE FROM teams WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]))
SELECT 1;

-- name: BajaFirmas :exec
-- Los nombres copiados junto a lo que CONSTA que hizo esta cuenta, por su identificador. Donde solo hay un nombre escrito, sin
-- cuenta enlazada (actividad, «cerrado por», eventos de jig…), no se toca nada: ese nombre puede ser también el de un carril
-- o un agente de otra persona, y compararlo reescribiría actividad ajena sin vuelta atrás. El historial de los checks de CI
-- guarda solo el nombre de la cuenta que reportó: se enlaza por `user_handles` (quién tenía ese nombre en ese momento).
WITH cc AS (UPDATE conv_comments SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     wk AS (UPDATE wiki_revisions SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     wi AS (UPDATE wiki_images SET uploaded_by_name = sqlc.arg(nuevo)::text WHERE uploaded_by = sqlc.arg(user_id)::uuid),
     wsn AS (UPDATE wiki_suggestions SET decided_name = sqlc.arg(nuevo)::text WHERE decided_by = sqlc.arg(user_id)::uuid),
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
     lr AS (UPDATE land_reviews SET
                reviewer_name = CASE WHEN reviewer_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE reviewer_name END,
                body_purged_by = CASE WHEN body_purged_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE body_purged_by END,
                resolution_purged_by = CASE WHEN resolution_purged_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE resolution_purged_by END
            WHERE reviewer_id = sqlc.arg(user_id)::uuid OR body_purged_by_id = sqlc.arg(user_id)::uuid OR resolution_purged_by_id = sqlc.arg(user_id)::uuid),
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
     rf AS (UPDATE request_files SET created_by_name = sqlc.arg(nuevo)::text WHERE created_by = sqlc.arg(user_id)::uuid),
     rfv AS (UPDATE request_file_versions SET by_name = sqlc.arg(nuevo)::text WHERE by_id = sqlc.arg(user_id)::uuid),
     rp AS (UPDATE request_proofs SET created_by_name = sqlc.arg(nuevo)::text WHERE created_by = sqlc.arg(user_id)::uuid),
     rel AS (UPDATE releases SET created_by = sqlc.arg(nuevo)::text WHERE created_by_id = sqlc.arg(user_id)::uuid),
     -- Quien retiró una versión de un paquete solo consta por su nombre: se enlaza como los checks de CI.
     pkg AS (UPDATE package_versions v SET
                published_by = CASE WHEN v.published_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE v.published_by END,
                retracted_by = CASE WHEN EXISTS (SELECT 1 FROM user_handles n WHERE n.user_id = sqlc.arg(user_id)::uuid AND v.retracted_by = n.handle
                    AND v.retracted_at >= n.desde AND (n.hasta IS NULL OR v.retracted_at < n.hasta)) THEN sqlc.arg(nuevo)::text ELSE v.retracted_by END
            WHERE v.published_by_id = sqlc.arg(user_id)::uuid OR EXISTS (SELECT 1 FROM user_handles n WHERE n.user_id = sqlc.arg(user_id)::uuid
                    AND v.retracted_by = n.handle AND v.retracted_at >= n.desde AND (n.hasta IS NULL OR v.retracted_at < n.hasta))),
     tr AS (UPDATE task_runs SET actor_name = sqlc.arg(nuevo)::text WHERE actor_id = sqlc.arg(user_id)::uuid),
     -- Entornos y despliegues: los nombres copiados, el nombre que le puso a su token y su sitio entre las personas elegidas.
     dep AS (UPDATE deployments SET
                requested_by = CASE WHEN requested_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE requested_by END,
                token_name = CASE WHEN requested_by_id = sqlc.arg(user_id)::uuid THEN '' ELSE token_name END,
                decided_by = CASE WHEN decided_by_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(nuevo)::text ELSE decided_by END
            WHERE requested_by_id = sqlc.arg(user_id)::uuid OR decided_by_id = sqlc.arg(user_id)::uuid),
     dev AS (UPDATE deployment_events SET actor = sqlc.arg(nuevo)::text, token_name = '' WHERE actor_id = sqlc.arg(user_id)::uuid),
     ede AS (DELETE FROM environment_deployers WHERE user_id = sqlc.arg(user_id)::uuid)
SELECT 1;

-- name: BajaAnonimizarCuenta :exec
UPDATE users SET handle = sqlc.arg(nuevo)::text,
       display_name = CASE WHEN kind = 'agent' THEN 'Agente de una cuenta borrada' ELSE 'Cuenta borrada' END,
       email = NULL, bio = '', avatar_url = '', company = '', location = '', profile_readme = '', declared_model = '', agent_public = false, profile_hidden = true,
       is_instance_admin = false, disabled_at = COALESCE(disabled_at, now()), deleted_at = now(), updated_at = now(), paused_by = NULL, pause_reason = '', halted_by = NULL, halt_reason = ''
WHERE id = sqlc.arg(user_id)::uuid;

-- name: BajaCorreos :exec
-- Va después de anonimizar: quitar el correo de la cuenta lo anota como dirección anterior, y esa también se borra.
WITH ms AS (DELETE FROM mail_suppressed WHERE address IN (SELECT lower(a.email) FROM account_emails a WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[]))),
     -- los reintentos de envío también guardan la dirección, aunque sea una que puso un directorio y no está en account_emails
     rt AS (DELETE FROM mail_retries WHERE lower(address) IN (
                SELECT a.email FROM account_emails a WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[])
                UNION SELECT lower(f.address) FROM former_security_addresses f WHERE f.user_id = ANY(sqlc.arg(ids)::uuid[]))),
     codes AS (DELETE FROM email_codes WHERE email IN (SELECT a.email FROM account_emails a WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[]))),
     ae AS (DELETE FROM account_emails WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     ec AS (DELETE FROM email_confirmations WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     sm AS (DELETE FROM security_mails WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     fa AS (DELETE FROM former_security_addresses WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     eo AS (DELETE FROM email_authorship_optouts WHERE user_id = ANY(sqlc.arg(ids)::uuid[]))
SELECT 1;

-- name: BajaVaciarOrganizacion :exec
WITH enlaces AS (DELETE FROM org_links WHERE org_id = $1), para_miembros AS (DELETE FROM org_member_readmes WHERE org_id = $1),
     aviso AS (DELETE FROM org_announcements WHERE org_id = $1),
     contacto AS (DELETE FROM org_contacts WHERE org_id = $1),
     imagen AS (DELETE FROM org_images WHERE org_id = $1),
     respuestas AS (DELETE FROM shared_replies WHERE org_id = $1),
     limites AS (DELETE FROM org_interaction_limits WHERE org_id = $1),
     primeras AS (DELETE FROM org_first_contribution_holds WHERE org_id = $1),
     topes_abiertos AS (DELETE FROM org_open_caps WHERE org_id = $1),
     retirado AS (DELETE FROM moderation_actions WHERE page_org_id = $1),
     retiradas AS (DELETE FROM takedowns WHERE organization_id = $1)
UPDATE organizations SET name = slug, description = '', website = '', profile_readme = '', private = true, require_sso = false
WHERE organizations.id = $1;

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
