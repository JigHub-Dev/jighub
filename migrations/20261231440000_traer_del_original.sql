-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- Cada vez que un derivado trae lo nuevo de su original: hasta qué @N del original quedó al día (to_tx) y con qué @N propio entró
-- (tx). Si una zona protegida lo retuvo, tx queda vacío y approval dice cuál; contributors son quienes pusieron algo en lo
-- traído, que no pueden aprobarlo (internal/proposals/aldia.go). La fila se apunta antes del `land`, con su motivo, para que esa
-- lista exista aunque no se llegue a anotar la aprobación. excluded son los jig.toml que se dejaron fuera.
-- origin_project_id va sin referencia: borrar el original no puede llevarse quién no aprueba un cambio que sigue retenido.
CREATE TABLE upstream_pulls (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    origin_project_id uuid NOT NULL,
    from_tx           bigint NOT NULL,
    to_tx             bigint NOT NULL,
    tx                bigint,
    approval          text NOT NULL DEFAULT '',
    contributors      text[] NOT NULL DEFAULT '{}',
    motive            text NOT NULL DEFAULT '',
    excluded          text[] NOT NULL DEFAULT '{}',
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX upstream_pulls_project_idx ON upstream_pulls (project_id, origin_project_id);
SELECT jighub_rls_aplicar('upstream_pulls', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('upstream_pulls');
DROP TABLE upstream_pulls;
