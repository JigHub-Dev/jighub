-- Cómo está ahora cada proyecto (internal/panorama): lo que el vigilante acaba de leer de jig, para que la pantalla de la
-- organización no pregunte a jig proyecto por proyecto. Una fila por proyecto; se reescribe al cambiar y, sin cambios, cada
-- pocos minutos (read_at dice si sigue fresca). No guarda texto de nadie.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE project_now (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    red         boolean NOT NULL,                          -- hay un incidente abierto en el tronco principal
    incident_id bigint,                                    -- cuál; NULL si no hay o no se pudo leer
    red_since   timestamptz,
    green       bigint,                                    -- @verde; NULL: nada probado en verde
    tip         bigint NOT NULL,
    busy        integer NOT NULL CHECK (busy >= 0),        -- carpetas ocupadas con señal
    idle        integer NOT NULL CHECK (idle >= 0),        -- de las ocupadas, paradas o sin latido
    approvals   integer NOT NULL CHECK (approvals >= 0),   -- aprobaciones pendientes en principal
    held        integer NOT NULL CHECK (held >= 0),        -- cambios en rojo sin revertir que alguien decide
    read_at     timestamptz NOT NULL
);
SELECT jighub_rls_aplicar('project_now', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_now');
DROP TABLE project_now;
