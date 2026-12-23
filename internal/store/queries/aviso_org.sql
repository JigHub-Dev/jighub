-- El aviso de una organización para sus miembros (internal/accounts/aviso_org.go). Uno como mucho.

-- name: PutOrgAnnouncement :one
INSERT INTO org_announcements (org_id, body, starts_at, ends_at)
VALUES (sqlc.arg(org_id)::uuid, sqlc.arg(body)::text, sqlc.arg(starts_at)::timestamptz, sqlc.arg(ends_at)::timestamptz)
ON CONFLICT (org_id) DO UPDATE SET id = excluded.id, body = excluded.body, starts_at = excluded.starts_at, ends_at = excluded.ends_at
RETURNING id;

-- name: DeleteOrgAnnouncement :execrows
DELETE FROM org_announcements WHERE org_id = sqlc.arg(org_id)::uuid;

-- El que está a la vista. Quien llama ya comprobó que quien pregunta es miembro.
-- name: GetOrgAnnouncement :one
SELECT id, body, starts_at, ends_at FROM org_announcements
 WHERE org_id = sqlc.arg(org_id)::uuid AND starts_at <= now() AND ends_at > now();

-- El que toca enseñar arriba de las páginas de una organización: solo sale a quien es miembro.
-- name: GetOrgAnnouncementForMember :one
SELECT a.id, a.body, o.id AS org_id, o.name
  FROM organizations o
  JOIN org_announcements a ON a.org_id = o.id
  JOIN org_members m ON m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid
 WHERE o.slug = sqlc.arg(slug)::text AND a.starts_at <= now() AND a.ends_at > now();
