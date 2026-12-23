-- Revisión periódica de accesos (internal/accounts/revision_accesos.go).

-- El último uso de cada cuenta del que hay constancia: sesiones, equipos conocidos, passkeys, entradas con un proveedor,
-- tokens, aplicaciones autorizadas y peticiones a la API (de toda la instalación: lo que se lee no queda por organización), y
-- lo que hizo aquí (auditoría y conversación). Sin nada de eso, nulo.
-- name: ListAccountLastUse :many
SELECT u.id, greatest(
    (SELECT max(s.last_seen_at) FROM sessions s WHERE s.user_id = u.id),
    (SELECT max(d.last_seen_at) FROM known_devices d WHERE d.user_id = u.id),
    (SELECT max(w.last_used_at) FROM webauthn_credentials w WHERE w.user_id = u.id),
    (SELECT max(i.last_login_at) FROM identities i WHERE i.user_id = u.id),
    (SELECT max(t.last_used_at) FROM api_tokens t WHERE t.user_id = u.id),
    (SELECT max(g.last_used_at) FROM oauth_grants g WHERE g.user_id = u.id),
    (SELECT max(a.day)::timestamptz FROM api_usage a WHERE a.user_id = u.id),
    (SELECT max(e.at) FROM audit_events e WHERE e.org_id = sqlc.arg(org_id)::uuid AND e.actor_id = u.id),
    (SELECT max(c.created_at) FROM conv_events c JOIN projects p ON p.id = c.project_id
      WHERE p.org_id = sqlc.arg(org_id)::uuid AND c.actor_kind <> 'system' AND c.actor_name = u.handle)
)::timestamptz AS last_used_at
FROM users u WHERE u.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: GetAccessReminder :one
SELECT remind FROM org_access_reviews WHERE org_id = $1;

-- name: SetAccessReminder :exec
INSERT INTO org_access_reviews (org_id, remind) VALUES (sqlc.arg(org_id), sqlc.arg(remind))
ON CONFLICT (org_id) DO UPDATE SET remind = excluded.remind, updated_at = now();

-- name: MarkAccessReminded :exec
INSERT INTO org_access_reviews (org_id, reminded_at) VALUES ($1, now())
ON CONFLICT (org_id) DO UPDATE SET reminded_at = now(), updated_at = now();

-- Las organizaciones a las que toca mirar si hay que recordar la revisión.
-- name: ListOrgsDueAccessReminder :many
SELECT o.id FROM organizations o LEFT JOIN org_access_reviews r ON r.org_id = o.id
WHERE coalesce(r.remind, true) AND coalesce(r.reminded_at, o.created_at) <= sqlc.arg(before)::timestamptz
ORDER BY o.created_at LIMIT 500;
