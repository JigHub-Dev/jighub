-- +goose Up
-- Cabeceras del último intento de cada entrega (internal/webhooks/cabeceras.go). Si se borra de verdad o se aparta un texto de
-- la entrega, las de la respuesta se van con él: el destino pudo repetirlo.
ALTER TABLE webhook_deliveries ADD COLUMN headers jsonb NOT NULL DEFAULT '{}';

-- +goose StatementBegin
CREATE FUNCTION webhook_deliveries_purge_headers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Un intento nuevo (attempts sube) no es un borrado.
    IF NEW.attempts = OLD.attempts AND (NEW.payload IS DISTINCT FROM OLD.payload OR NEW.response_excerpt IS DISTINCT FROM OLD.response_excerpt) THEN
        NEW.headers := NEW.headers - 'response'::text;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER webhook_deliveries_purge_headers BEFORE UPDATE OF payload, response_excerpt ON webhook_deliveries
    FOR EACH ROW EXECUTE FUNCTION webhook_deliveries_purge_headers();

-- +goose Down
DROP TRIGGER webhook_deliveries_purge_headers ON webhook_deliveries;
DROP FUNCTION webhook_deliveries_purge_headers();
ALTER TABLE webhook_deliveries DROP COLUMN headers;
