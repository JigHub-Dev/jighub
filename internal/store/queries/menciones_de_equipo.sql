-- Freno por hora de las menciones de equipo (internal/conv/equipos.go, docs/diseno/MENCIONAR-EQUIPOS.md).

-- name: PruneTeamMentions :exec
DELETE FROM team_mention_sends WHERE account = sqlc.arg(account) AND created_at < sqlc.arg(before);

-- name: CountTeamMentions :one
SELECT count(*) FROM team_mention_sends WHERE account = sqlc.arg(account) AND created_at > sqlc.arg(since);

-- name: AddTeamMention :exec
INSERT INTO team_mention_sends (account, created_at) VALUES (sqlc.arg(account), sqlc.arg(created_at));
