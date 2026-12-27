-- Registro de seguridad de la cuenta (internal/accounts/registro.go, docs/diseno/registro-de-seguridad.md).

-- name: ListAccountLog :many
-- Lo que pasó con una cuenta, de la más nueva a la más vieja. Una línea es suya si su recurso es la cuenta (la haya hecho quien
-- sea), si la hizo ella sobre algo que no es una cuenta, si es sobre un token o una autorización suyos, o si cortó los
-- accesos de todas las cuentas estando ya creada la suya. El nombre de usuario
-- vale solo mientras fue suyo (user_handles). Lo que hizo sobre la cuenta de otra persona no sale. Cruza organizaciones: se
-- llama en mantenimiento y el filtro por persona es esta consulta.
SELECT a.id, a.at, a.org_id, a.actor_id, a.actor_kind, a.action, a.resource_kind, a.resource_id, a.result, a.ip, a.detail,
       -- Fuera del registro general no se nombra una organización en la que la persona ya no está.
       (CASE WHEN f.en_registro OR f.legible THEN coalesce(o.slug, '') ELSE '' END)::text AS org_slug,
       f.en_registro::boolean AS in_log,
       -- La credencial de la línea y su nombre, solo si es de la persona o de un agente a su cargo; y ese agente, si lo hizo él.
       coalesce(c.id::text, '')::text AS credential_id, coalesce(c.name, '')::text AS credential_name,
       coalesce((SELECT g.handle FROM users g WHERE g.id = a.actor_id AND g.responsible_user_id = @user_id::uuid), '')::text AS agent_handle
FROM audit_events a
LEFT JOIN organizations o ON o.id = a.org_id
LEFT JOIN LATERAL (
    SELECT x.id, x.name FROM (
        SELECT t.id, t.name FROM api_tokens t
         WHERE (t.id = a.token_id OR (a.resource_kind = 'token' AND a.resource_id = t.id::text))
           AND t.user_id IN (SELECT m.id FROM users m WHERE m.id = @user_id::uuid OR m.responsible_user_id = @user_id::uuid)
        UNION ALL
        SELECT g.id, coalesce(nullif(g.machine, ''), p.name) FROM oauth_grants g JOIN oauth_apps p ON p.id = g.app_id
         WHERE (g.id = a.token_id OR g.id = (SELECT k.grant_id FROM oauth_tokens k WHERE k.id = a.token_id)
                OR (a.resource_kind IN ('oauth_grant', 'device') AND a.resource_id = g.id::text))
           AND g.user_id IN (SELECT m.id FROM users m WHERE m.id = @user_id::uuid OR m.responsible_user_id = @user_id::uuid)
    ) x
    ORDER BY (x.id = sqlc.narg(credential)::uuid) DESC NULLS LAST
    LIMIT 1
) c ON true
-- en_registro: la línea es del registro general. legible: su organización, si tiene, es una en la que la persona está.
CROSS JOIN LATERAL (
    SELECT ((a.action = ANY(@actions::text[]) OR (@prefix::text <> '' AND starts_with(a.action, @prefix::text)))
        AND (
           (a.resource_kind = 'user'
            AND a.resource_id = ANY (ARRAY(SELECT h.handle FROM user_handles h WHERE h.user_id = @user_id::uuid) || (@user_id::uuid)::text)
            AND (a.resource_id = (@user_id::uuid)::text
                 OR EXISTS (SELECT 1 FROM user_handles h WHERE h.user_id = @user_id::uuid AND h.handle = a.resource_id
                              AND h.desde <= a.at AND (h.hasta IS NULL OR a.at < h.hasta))))
        OR (a.actor_id = @user_id::uuid AND a.resource_kind <> 'user')
        OR (a.resource_kind = 'token'
            AND a.resource_id = ANY (ARRAY(SELECT t.id::text FROM api_tokens t WHERE t.user_id = @user_id::uuid)))
        OR (a.resource_kind = 'oauth_grant'
            AND a.resource_id = ANY (ARRAY(SELECT g.id::text FROM oauth_grants g WHERE g.user_id = @user_id::uuid)))
        OR (a.action = 'auth.access.closed' AND a.resource_kind = 'instance'
            AND EXISTS (SELECT 1 FROM users u WHERE u.id = @user_id::uuid AND u.created_at <= a.at))
        ))::boolean AS en_registro,
        (a.org_id IS NULL
         OR EXISTS (SELECT 1 FROM org_members om WHERE om.org_id = a.org_id AND om.user_id = @user_id::uuid))::boolean AS legible
) f
WHERE a.at >= @since::timestamptz AND a.at < @until::timestamptz
  AND a.id < @before::bigint
  -- Con una credencial elegida salen, además de las del registro general, lo que hizo ella (la persona o su agente) y, de lo
  -- que hicieron otros, solo las entradas desde jig y el corte de su acceso a una organización en la que sigue.
  AND (sqlc.narg(credential)::uuid IS NULL OR c.id = sqlc.narg(credential)::uuid)
  AND (f.en_registro
       OR (sqlc.narg(credential)::uuid IS NOT NULL
           AND (a.actor_id IN (SELECT m.id FROM users m WHERE m.id = @user_id::uuid OR m.responsible_user_id = @user_id::uuid)
                OR (f.legible AND a.action IN ('token.exchanged', 'token.rejected', 'token.org_access.removed')))))
  -- Un directorio que no llegó a dar de alta anota el nombre que pidió: no es una cuenta.
  AND NOT jsonb_exists(a.detail, 'alta_rechazada')
ORDER BY a.id DESC
LIMIT @lim::int;
