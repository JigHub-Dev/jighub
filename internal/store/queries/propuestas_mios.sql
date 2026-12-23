-- name: ListTeamSlugsReaching :many
-- Los equipos de la organización a los que llega alguien: los suyos y sus antepasados (internal/proposals/mios.go).
SELECT DISTINCT t.slug FROM team_reach r JOIN teams t ON t.id = r.team_id
WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = sqlc.arg(user_id)::uuid;
