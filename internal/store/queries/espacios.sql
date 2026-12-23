-- name: LockOrgCreator :exec
-- Cierra, hasta el fin de la transacción, las altas de organización de una persona: dos a la vez no se saltan su límite.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:org-de:' || sqlc.arg(user_id)::uuid::text, 0));

-- name: AddOrgOrigin :exec
INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, $3);

-- name: CountFreeOrgsCreatedBy :one
-- Las que creó, sin contar su espacio personal ni las de un plan de pago.
SELECT count(*)::int FROM org_origins o
LEFT JOIN org_subscriptions s ON s.org_id = o.organization_id
WHERE o.created_by = $1 AND NOT o.personal AND COALESCE(s.plan_key, 'gratis') = 'gratis';

-- name: GetPersonalSpaceOwner :one
-- La persona de un espacio personal; sin filas si es una organización.
SELECT created_by FROM org_origins WHERE organization_id = $1 AND personal;

-- name: PersonalSpaceOf :one
-- El espacio personal de una persona; sin filas si no lo tiene.
SELECT organization_id FROM org_origins WHERE created_by = $1 AND personal LIMIT 1;

-- name: ListPeopleWithoutSpace :many
SELECT u.* FROM users u
WHERE u.kind = 'person' AND u.disabled_at IS NULL AND u.deleted_at IS NULL AND u.quarantined_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM org_origins g WHERE g.created_by = u.id AND g.personal)
ORDER BY u.created_at, u.id;
