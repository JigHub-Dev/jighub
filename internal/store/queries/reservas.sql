-- Reservas de nombre y plaza de un proyecto mientras jig lo escribe (internal/reservas).

-- Las vencidas que estorban a este nombre se quitan al pedirlo otra vez; se devuelven para reconocer un intento a medias.
-- name: DeleteStaleReservations :many
DELETE FROM project_reservations
WHERE expires_at <= now() AND ((org_id = sqlc.arg(org_id) AND jighub_clave(slug) = jighub_clave(sqlc.arg(slug)::text)) OR jigd_project = sqlc.arg(jigd_project))
RETURNING org_id, slug, jigd_project, origin_project_id;

-- name: ProjectSlotTaken :one
SELECT (EXISTS (SELECT 1 FROM projects p WHERE p.org_id = sqlc.arg(org_id) AND (jighub_clave(p.slug) = jighub_clave(sqlc.arg(slug)::text) OR p.jigd_project = sqlc.arg(jigd_project)))
    OR EXISTS (SELECT 1 FROM project_imports i WHERE ((i.org_id = sqlc.arg(org_id) AND jighub_clave(i.slug) = jighub_clave(sqlc.arg(slug)::text)) OR i.jigd_project = sqlc.arg(jigd_project))
        AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering')))::boolean AS taken;

-- Si alguna organización tiene ya registrado ese proyecto de jig (con rls.Maintenance).
-- name: JigdNameRegistered :one
SELECT EXISTS (SELECT 1 FROM projects p WHERE p.jigd_project = $1) AS registered;

-- name: CreateReservation :one
INSERT INTO project_reservations (org_id, slug, jigd_project, requested_by, origin_project_id, expires_at)
VALUES (sqlc.arg(org_id), sqlc.arg(slug), sqlc.arg(jigd_project), sqlc.arg(requested_by), sqlc.arg(origin_project_id),
    now() + make_interval(secs => sqlc.arg(ttl_seconds)::int))
RETURNING id;

-- name: ClaimReservation :one
DELETE FROM project_reservations WHERE id = $1 RETURNING (expires_at > now())::boolean AS live;

-- name: ReleaseReservation :exec
DELETE FROM project_reservations WHERE id = $1;

-- name: AbandonReservation :exec
UPDATE project_reservations SET expires_at = now() WHERE id = $1;

-- name: ReservationLive :one
SELECT EXISTS (SELECT 1 FROM project_reservations
    WHERE expires_at > now() AND ((org_id = sqlc.arg(org_id) AND jighub_clave(slug) = jighub_clave(sqlc.arg(slug)::text)) OR jigd_project = sqlc.arg(jigd_project)))::boolean AS live;

-- La reserva viva de esta misma copia (persona, origen y nombre): la dejó un intento cortado a medias y la cola espera a que venza.
-- name: OwnCopyReservationLive :one
SELECT EXISTS (SELECT 1 FROM project_reservations
    WHERE expires_at > now() AND org_id = sqlc.arg(org_id) AND jighub_clave(slug) = jighub_clave(sqlc.arg(slug)::text) AND jigd_project = sqlc.arg(jigd_project) AND requested_by = sqlc.arg(requested_by) AND origin_project_id = sqlc.arg(origin_project_id))::boolean AS live;

-- name: ListReservedJigdNames :many
SELECT jigd_project FROM project_reservations;
