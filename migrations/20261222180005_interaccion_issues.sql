-- +goose Up
-- Interacción de issues: suscribirse o silenciar un issue, y fijar hasta 3 issues por proyecto.
--
-- La suscripción es de la conversación (`internal/conv`), no del issue: sirve a cualquier sujeto que se registre como
-- suscribible (hoy, los issues). Una fila por persona y sujeto; sin fila no hay suscripción explícita. El estado `muted`
-- (silenciado) gana sobre los automáticos: quien comenta, abre, es asignado o es mencionado queda `subscribed` solo si no
-- tiene ya una fila, así que un silencio nunca se deshace solo. El motivo dice por qué se suscribió.

CREATE TABLE conv_subscriptions (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL CHECK (state IN ('subscribed', 'muted')),
    reason       text NOT NULL CHECK (reason IN ('manual', 'author', 'comment', 'assigned', 'mention')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, subject_kind, subject_key, user_id)
);
CREATE INDEX conv_subscriptions_user_idx ON conv_subscriptions (user_id, project_id);

-- Los issues que ya existen: quien los abrió, los comentó, los tiene asignados o fue mencionado en ellos.
INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT i.project_id, 'issue', i.number::text, i.author_id, 'subscribed', 'author'
FROM issues i WHERE i.author_id IS NOT NULL
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT i.project_id, 'issue', i.number::text, a.user_id, 'subscribed', 'assigned'
FROM issue_assignees a JOIN issues i ON i.id = a.issue_id WHERE a.user_id IS NOT NULL
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT c.project_id, 'issue', c.subject_key, c.author_id, 'subscribed', 'comment'
FROM conv_comments c WHERE c.subject_kind = 'issue' AND c.role = 'comment' AND c.deleted_at IS NULL AND c.author_id IS NOT NULL
ON CONFLICT DO NOTHING;

INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
SELECT DISTINCT n.project_id, 'issue', n.subject_key, n.recipient_user_id, 'subscribed', 'mention'
FROM conv_notices n WHERE n.subject_kind = 'issue' AND n.kind = 'mention' AND n.recipient_user_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- Fijados: `pinned_at` con fecha es un issue fijado (hasta 3 por proyecto, abiertos). Lo cuida internal/issues bajo un cierre
-- consultivo por proyecto; cerrar un issue lo desfija.
ALTER TABLE issues ADD COLUMN pinned_at timestamptz;
CREATE INDEX issues_pinned_idx ON issues (project_id, pinned_at) WHERE pinned_at IS NOT NULL;

-- +goose Down
DROP INDEX issues_pinned_idx;
ALTER TABLE issues DROP COLUMN pinned_at;
DROP TABLE conv_subscriptions;
