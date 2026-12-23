-- Discusiones avanzadas: votos a favor, encuestas, convertir en issue, categorías editables y feed (docs/COMUNIDAD-WEB.md).

-- ---- votos a favor ----

-- name: AddDiscussionVote :execrows
INSERT INTO discussion_votes (discussion_id, target_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveDiscussionVote :execrows
DELETE FROM discussion_votes WHERE discussion_id = $1 AND target_id = $2 AND user_id = $3;

-- name: DiscussionVoteCounts :many
SELECT target_id, count(*)::int AS votes FROM discussion_votes WHERE discussion_id = $1 GROUP BY target_id;

-- name: DiscussionVotesOf :many
SELECT target_id FROM discussion_votes WHERE discussion_id = $1 AND user_id = $2;

-- ---- encuestas ----

-- name: InsertPollOption :exec
INSERT INTO discussion_poll_options (discussion_id, position, label) VALUES ($1, $2, $3);

-- name: ListPollOptions :many
SELECT o.id, o.position, o.label,
       ((SELECT count(*) FROM discussion_poll_votes v WHERE v.option_id = o.id)
        + (SELECT count(*) FROM discussion_poll_picks k WHERE k.option_id = o.id))::int AS votes
FROM discussion_poll_options o WHERE o.discussion_id = $1 ORDER BY o.position;

-- name: PollVoteOf :one
SELECT option_id FROM discussion_poll_votes WHERE discussion_id = $1 AND user_id = $2;

-- name: UpsertPollVote :exec
INSERT INTO discussion_poll_votes (discussion_id, user_id, option_id) VALUES ($1, $2, $3)
ON CONFLICT (discussion_id, user_id) DO UPDATE SET option_id = EXCLUDED.option_id, created_at = now();

-- name: DeletePollVote :execrows
DELETE FROM discussion_poll_votes WHERE discussion_id = $1 AND user_id = $2;

-- name: MarkDiscussionPoll :exec
UPDATE discussions SET poll = true WHERE id = $1;

-- Varias respuestas: se decide al abrirla y no cambia. Sus votos van en discussion_poll_picks, una fila por persona y opción.
-- name: SetDiscussionPollMultiple :exec
UPDATE discussions SET poll_multiple = true WHERE id = $1;

-- Que una persona no mezcle dos selecciones mandadas a la vez.
-- name: LockPollVoter :exec
SELECT pg_advisory_xact_lock(hashtextextended('poll:' || @voter::text, 0));

-- name: InsertPollPick :exec
INSERT INTO discussion_poll_picks (discussion_id, user_id, option_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: PollPicksOf :many
SELECT option_id FROM discussion_poll_picks WHERE discussion_id = $1 AND user_id = $2;

-- name: DeletePollPicks :execrows
DELETE FROM discussion_poll_picks WHERE discussion_id = $1 AND user_id = $2;

-- name: CountPollVoters :one
SELECT count(DISTINCT user_id)::int FROM discussion_poll_picks WHERE discussion_id = $1;

-- name: SetDiscussionPollClosed :exec
UPDATE discussions SET poll_closed = $2, last_activity_at = now() WHERE id = $1;

-- La fecha de cierre se pone al abrir la encuesta; que haya pasado se comprueba al leer y al votar (community.PollEnded).
-- name: SetDiscussionPollCloses :exec
UPDATE discussions SET poll_closes_at = $2 WHERE id = $1;

-- Reabrir una encuesta cuya fecha ya pasó quita la fecha; una fecha por venir se conserva.
-- name: ClearExpiredPollCloses :exec
UPDATE discussions SET poll_closes_at = NULL WHERE id = $1 AND poll_closes_at <= now();

-- ---- convertir en issue ----

-- name: LockDiscussionRow :one
SELECT * FROM discussions WHERE project_id = $1 AND number = $2 FOR UPDATE;

-- Sin filas: otra conversión ganó. Se llama dentro de la transacción que crea el issue, que entonces se deshace.
-- name: MarkDiscussionConverted :execrows
UPDATE discussions SET converted_issue = $3, state = 'cerrada', last_activity_at = now() WHERE project_id = $1 AND number = $2 AND converted_issue IS NULL;

-- ---- categorías editables ----

-- name: InsertDiscussionCategory :one
INSERT INTO discussion_categories (project_id, slug, name, description, kind, position) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: UpdateDiscussionCategoryText :exec
UPDATE discussion_categories SET name = $3, description = $4 WHERE project_id = $1 AND slug = $2;

-- name: SetDiscussionCategoryPosition :exec
UPDATE discussion_categories SET position = $3 WHERE project_id = $1 AND slug = $2;

-- name: SetDiscussionCategoryArchived :exec
UPDATE discussion_categories SET archived = $3 WHERE project_id = $1 AND slug = $2;

-- name: DeleteDiscussionCategory :execrows
DELETE FROM discussion_categories WHERE project_id = $1 AND slug = $2;

-- name: CountDiscussionsInCategory :one
SELECT count(*) FROM discussions WHERE category_id = $1;

-- name: CountDiscussionsPerCategory :many
SELECT category_id, count(*)::int AS n FROM discussions WHERE project_id = $1 GROUP BY category_id;

-- ---- feed Atom ----

-- name: DiscussionDescriptions :many
-- Para el feed: lo oculto por moderación no sale.
SELECT c.subject_key, c.body FROM conv_comments c
WHERE c.project_id = $1 AND c.subject_kind = 'discussion' AND c.role = 'description' AND c.subject_key = ANY(@keys::text[])
  AND c.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden');
