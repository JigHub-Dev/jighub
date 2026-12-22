-- +goose Up
-- Envío continuo de la auditoría a un sistema de la empresa (docs/diseno/auditoria-continua.md).

-- Un destino. org_id nulo: el de la instalación, que recibe toda la auditoría.
CREATE TABLE audit_streams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid REFERENCES organizations (id) ON DELETE CASCADE,
    slot          smallint NOT NULL CHECK (slot BETWEEN 1 AND 3), -- hueco del cupo: el índice impide pasarlo aun a la vez
    kind          text NOT NULL CHECK (kind IN ('https', 's3')),
    format        text NOT NULL CHECK (format IN ('jsonl', 'splunk', 'datadog')),
    name          text NOT NULL,
    url           text NOT NULL, -- dirección HTTPS, o punto de acceso del almacén S3
    bucket        text NOT NULL DEFAULT '',
    region        text NOT NULL DEFAULT '',
    prefix        text NOT NULL DEFAULT '',
    access_key_id text NOT NULL DEFAULT '',
    secret_sealed bytea NOT NULL, -- https: clave de firma; s3: clave secreta. Cifrada con la llave maestra.
    token_sealed  bytea,          -- https: token del receptor, si lo pide
    active        boolean NOT NULL DEFAULT true,
    paused_at     timestamptz,
    paused_reason text NOT NULL DEFAULT '',
    version       integer NOT NULL DEFAULT 1, -- sube con cada cambio: un envío a medias no pisa el estado nuevo
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    -- estado del envío
    inflight        bigint[] NOT NULL DEFAULT '{}', -- el lote sin confirmar: se reintenta igual
    last_sent_at    timestamptz,
    last_event_id   bigint,
    last_event_at   timestamptz,
    sent            bigint NOT NULL DEFAULT 0,
    last_error      text NOT NULL DEFAULT '',
    last_error_at   timestamptz,
    failing_since   timestamptz,
    failures        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz,
    skipped         bigint NOT NULL DEFAULT 0, -- eventos que ya no se pudieron enviar
    skipped_at      timestamptz,
    skipped_before  timestamptz,
    dropped         bigint NOT NULL DEFAULT 0, -- pendientes descartados, los más antiguos, por pasar del máximo de la cola
    dropped_at      timestamptz,
    dropped_from    timestamptz,               -- entre qué fechas están: se recuperan con la exportación
    dropped_to      timestamptz
);
CREATE UNIQUE INDEX audit_streams_cupo_idx ON audit_streams (org_id, slot) NULLS NOT DISTINCT;

-- Lo pendiente de cada destino. Lo llena un disparador en la misma transacción que escribe el evento: aparece cuando esa
-- transacción confirma, tarde o temprano, así que no hay cursor que una transacción lenta pueda dejar atrás. Se borra
-- solo lo que el receptor confirmó. Sin clave foránea al destino: nada de aquí puede hacer fallar una escritura de
-- auditoría; lo que quede sin destino lo barre el envío. El máximo por destino lo aplica el envío, no el disparador:
-- escribir auditoría es una alta por destino, esté al día o parado.
CREATE TABLE audit_stream_queue (
    stream_id uuid NOT NULL,
    event_id  bigint NOT NULL,
    event_at  timestamptz NOT NULL,
    org_id    uuid, -- el del destino
    PRIMARY KEY (stream_id, event_id)
);

SELECT jighub_rls_aplicar('audit_streams', NULL, NULL, 'anulable');
SELECT jighub_rls_aplicar('audit_stream_queue', NULL, NULL, 'anulable');

-- Mira los destinos de la organización del evento y los de la instalación, sea cual sea el contexto de quien escribe.
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_encolar() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO audit_stream_queue (stream_id, event_id, event_at, org_id)
    SELECT s.id, NEW.id, NEW.at, s.org_id FROM audit_streams s WHERE s.org_id IS NULL OR s.org_id = NEW.org_id;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo añade filas a una tabla nueva; sin destinos no hace nada y la versión anterior sigue escribiendo igual.
CREATE TRIGGER audit_events_envio AFTER INSERT ON audit_events
    FOR EACH ROW EXECUTE FUNCTION jighub_audit_encolar();

-- +goose Down
DROP TRIGGER audit_events_envio ON audit_events;
DROP FUNCTION jighub_audit_encolar();
DROP TABLE audit_stream_queue;
DROP TABLE audit_streams;
