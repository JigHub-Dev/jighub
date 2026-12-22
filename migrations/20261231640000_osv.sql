-- +goose Up
-- Base de fallos conocidos de OSV (internal/deps/osv), descargada entera por ecosistema. Es pública y de toda la instalación:
-- sin organización y sin RLS (rls.Global). Solo guarda lo que hace falta para casar un paquete con su versión.

-- Una fila por paquete afectado y fallo. ranges son los tramos [{"i","f","l"}] (desde, arreglada, última afectada) y versions,
-- solo las versiones sueltas que el fallo lista y esos tramos no cubren.
CREATE TABLE osv_affected (
    ecosystem text NOT NULL,
    name      text NOT NULL,
    id        text NOT NULL,
    aliases   text[] NOT NULL DEFAULT '{}',
    summary   text NOT NULL DEFAULT '',
    severity  text NOT NULL DEFAULT '' CHECK (severity IN ('', 'low', 'medium', 'high', 'critical')),
    ranges    jsonb NOT NULL DEFAULT '[]',
    versions  text[] NOT NULL DEFAULT '{}',
    modified  timestamptz NOT NULL,
    PRIMARY KEY (ecosystem, name, id)
);

-- La última descarga buena de cada ecosistema. bytes es lo que ocupan más o menos sus filas, para JIGHUB_OSV_MAX_MB.
CREATE TABLE osv_sync (
    ecosystem text PRIMARY KEY,
    synced_at timestamptz NOT NULL DEFAULT now(),
    entries   integer NOT NULL,
    bytes     bigint NOT NULL
);

-- +goose Down
DROP TABLE osv_sync;
DROP TABLE osv_affected;
