-- Levantar a mano la marca de baja SCIM (accounts/scim_levantar.go).

-- name: ScimCorreoSigueDeBaja :one
-- El proveedor sigue teniendo desactivada en la organización a quien usa ese correo, el de su cuenta o el userName del
-- directorio. Es lo que ya le cierra el paso en ScimDeactivatedForJoin, haya marca o no.
SELECT EXISTS (
    SELECT 1 FROM scim_resources r
    JOIN users u ON u.id = r.user_id
    WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.kind = 'user' AND NOT r.active
      AND lower(sqlc.arg(email)::text) IN (lower(u.email), lower(r.user_name))
)::boolean;

-- name: ScimSoltarBajaDeCorreo :execrows
-- Sin token SCIM vigente no queda proveedor que la sostenga: el registro desactivado deja de cerrar el paso. Solo pasa a
-- activo; conserva lo demás y no toca cuentas ni pertenencias. Si un proveedor vuelve y la desactiva, se cierra otra vez.
UPDATE scim_resources r SET active = true, updated_at = now()
FROM users u
WHERE u.id = r.user_id AND r.org_id = sqlc.arg(org_id)::uuid AND r.kind = 'user' AND NOT r.active
  AND lower(sqlc.arg(email)::text) IN (lower(u.email), lower(r.user_name));

-- name: ScimLevantarBajaDeCorreo :execrows
UPDATE scim_bajas SET lifted_at = now()
WHERE org_id = sqlc.arg(org_id)::uuid AND lifted_at IS NULL
  AND email_hash = sha256(convert_to(lower(sqlc.arg(email)::text), 'UTF8'));
