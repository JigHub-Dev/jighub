-- Registro de seguridad de la cuenta (internal/accounts/registro.go, docs/diseno/registro-de-seguridad.md).

-- name: ListAccountLog :many
-- Lo que pasó con una cuenta, de la más nueva a la más vieja. Una línea es suya si su recurso es la cuenta (la haya hecho quien
-- sea), si la hizo ella sobre algo que no es una cuenta, si es sobre un token o una autorización suyos, o si cortó los
-- accesos de todas las cuentas estando ya creada la suya. El nombre de usuario
-- vale solo mientras fue suyo (user_handles). Lo que hizo sobre la cuenta de otra persona no sale. Cruza organizaciones: se
-- llama en mantenimiento y el filtro por persona es esta consulta.
SELECT a.id, a.at, a.org_id, a.actor_id, a.actor_kind, a.action, a.resource_kind, a.resource_id, a.result, a.ip, a.detail,
       coalesce(o.slug, '')::text AS org_slug
FROM audit_events a
LEFT JOIN organizations o ON o.id = a.org_id
WHERE a.at >= @since::timestamptz AND a.at < @until::timestamptz
  AND a.id < @before::bigint
  AND (a.action = ANY(@actions::text[]) OR (@prefix::text <> '' AND starts_with(a.action, @prefix::text)))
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
  )
  -- Un directorio que no llegó a dar de alta anota el nombre que pidió: no es una cuenta.
  AND NOT jsonb_exists(a.detail, 'alta_rechazada')
ORDER BY a.id DESC
LIMIT @lim::int;
