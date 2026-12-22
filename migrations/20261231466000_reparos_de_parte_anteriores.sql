-- Los reparos anteriores a by_party quedaron en false. Se marcan los que se atribuyen con lo que hay en la base: la cuenta autora,
-- quien responde por ese agente o un agente suyo, y el nombre con el que jig guardó el cambio (el del agente no cuenta si consta
-- que lo escribió uno y lo entró otro). Lo que solo se atribuye desde Go (propuestas, sugerencias, lanzadores) queda como estaba.
-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);
-- jighub:compatible: solo rellena la columna by_party, que la versión anterior no lee.
UPDATE land_reviews r SET by_party = true
FROM trunk_index t
LEFT JOIN change_authors a ON a.project_id = t.project_id AND a.tx = t.tx
WHERE t.project_id = r.project_id AND t.tx = r.tx AND r.state = 'concern' AND (
    EXISTS (SELECT 1 FROM users me JOIN users au ON au.id = a.author_id
            WHERE me.id = r.reviewer_id
              AND (me.id = au.id OR me.id = au.responsible_user_id OR me.responsible_user_id IN (au.id, au.responsible_user_id)))
    OR lower(r.reviewer_name) = lower(coalesce(t.human, ''))
    OR (lower(r.reviewer_name) = lower(split_part(t.agent, '/', 1))
        AND (a.author_id IS NULL OR a.merger_id IS NULL OR a.author_id = a.merger_id))
);

-- +goose Down
SELECT 1;
