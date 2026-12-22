-- +goose Up
-- Bloqueo por organización (docs/COMUNIDAD-WEB.md «Moderación de la instalación»). Quien es dueña de una organización bloquea a una
-- cuenta para todos los proyectos de la organización: no comenta, no propone, no abre discusiones ni destaca. Se guarda la raíz (la
-- persona responsable): sus agentes quedan bloqueados con ella, como en los bloqueos de proyecto. Con motivo y fecha; lo lee la persona.
-- La versión va después de 20261231000000 porque jighub_rls_aplicar nace en esa migración.
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE org_blocks (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reason     text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id)
);
CREATE INDEX org_blocks_user_idx ON org_blocks (user_id);

SELECT jighub_rls_aplicar('org_blocks', NULL, NULL, 'estricta');

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
SELECT jighub_rls_quitar('org_blocks');
DROP TABLE org_blocks;
