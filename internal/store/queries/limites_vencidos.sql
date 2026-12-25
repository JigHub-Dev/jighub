-- Límites de interacción que vencieron solos (community/limites_vencidos.go).

-- name: ClaimExpiredInteractionLimits :many
-- Marca y devuelve los que hay que avisar. Los de hace más de un día no salen: ya no son noticia (tras una actualización o
-- un servidor parado). superseded: hay otro vigente, así que no se avisa de que «se quitó».
UPDATE interaction_limits l SET expiry_notified_at = now()
WHERE l.id IN (
    SELECT x.id FROM interaction_limits x
    WHERE x.lifted_at IS NULL AND x.expiry_notified_at IS NULL AND x.expires_at <= now() AND x.expires_at > now() - interval '1 day'
    ORDER BY x.expires_at LIMIT $1
    FOR UPDATE SKIP LOCKED
)
RETURNING l.id, l.project_id,
    EXISTS (SELECT 1 FROM interaction_limits a WHERE a.project_id = l.project_id AND a.lifted_at IS NULL AND a.expires_at > now()) AS superseded;

-- name: UnclaimExpiredInteractionLimit :exec
-- No se pudo avisar: queda por avisar en la siguiente pasada.
UPDATE interaction_limits SET expiry_notified_at = NULL WHERE id = $1;

-- name: ClaimExpiredOrgInteractionLimits :many
-- Lo mismo con los de toda la organización. superseded: la organización ya puso otro vigente.
UPDATE org_interaction_limits l SET expiry_notified_at = now()
WHERE l.id IN (
    SELECT x.id FROM org_interaction_limits x
    WHERE x.lifted_at IS NULL AND x.expiry_notified_at IS NULL AND x.expires_at <= now() AND x.expires_at > now() - interval '1 day'
    ORDER BY x.expires_at LIMIT $1
    FOR UPDATE SKIP LOCKED
)
RETURNING l.id, l.org_id,
    EXISTS (SELECT 1 FROM org_interaction_limits a WHERE a.org_id = l.org_id AND a.lifted_at IS NULL AND a.expires_at > now()) AS superseded;

-- name: UnclaimExpiredOrgInteractionLimit :exec
-- No se pudo avisar: queda por avisar en la siguiente pasada.
UPDATE org_interaction_limits SET expiry_notified_at = NULL WHERE id = $1;
