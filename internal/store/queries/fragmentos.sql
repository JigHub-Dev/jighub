-- name: SnippetStoredBytes :one
-- Lo que los fragmentos ocupan en el espacio de una persona: las versiones de los suyos y los comentarios que escriben ella y
-- sus agentes (internal/espacio).
SELECT (coalesce((SELECT sum(v.bytes) FROM snippet_versions v JOIN snippets s ON s.id = v.snippet_id WHERE s.owner_id = sqlc.arg(person)::uuid), 0)
    + coalesce((SELECT sum(octet_length(c.body)) FROM snippet_comments c
        WHERE c.author_id = sqlc.arg(person)::uuid OR c.author_id IN (SELECT id FROM users WHERE responsible_user_id = sqlc.arg(person)::uuid)), 0))::bigint AS bytes;
