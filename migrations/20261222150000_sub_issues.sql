-- +goose Up
-- Sub-issues y dependencias entre issues del mismo proyecto. Tablas propias (no conv_links): un issue tiene a lo sumo un
-- padre (la clave primaria es el hijo), y las dependencias necesitan integridad referencial y consultas recursivas.
-- Sin ciclos ni más de 8 niveles: lo comprueba internal/issues bajo un cierre por proyecto.

CREATE TABLE issue_parents (
    child_id   uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    parent_id  uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT issue_parents_not_self CHECK (child_id <> parent_id)
);
CREATE INDEX issue_parents_parent_idx ON issue_parents (parent_id);

-- blocker_id bloquea a blocked_id: blocked_id no puede terminar mientras blocker_id siga abierto.
CREATE TABLE issue_blocks (
    blocker_id uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    blocked_id uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (blocker_id, blocked_id),
    CONSTRAINT issue_blocks_not_self CHECK (blocker_id <> blocked_id)
);
CREATE INDEX issue_blocks_blocked_idx ON issue_blocks (blocked_id);

-- Aviso nuevo: «ya no te bloquea nada» (se cerró el último bloqueador de un issue que tienes asignado).
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'unblocked';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened'));
DROP TABLE issue_blocks;
DROP TABLE issue_parents;
