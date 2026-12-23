-- +goose Up
-- jighub:compatible: columna opcional y disparador nuevos; el binario anterior no la lee ni la escribe.
-- Cuándo se cerró una discusión, para el resumen de un periodo. La pone la base al cambiar el estado y la quita al reabrir. En
-- las cerradas antes de esta migración queda sin saber y no salen como cerradas en ningún periodo.
ALTER TABLE discussions ADD COLUMN closed_at timestamptz;

-- +goose StatementBegin
CREATE FUNCTION jighub_discusion_cerrada_en() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state = 'abierta' THEN
        NEW.closed_at := NULL;
    ELSIF OLD.state <> 'cerrada' THEN
        NEW.closed_at := now();
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo escribe la columna nueva; no cambia nada de lo que la versión anterior lee.
CREATE TRIGGER discusion_cerrada_en BEFORE UPDATE OF state ON discussions FOR EACH ROW EXECUTE FUNCTION jighub_discusion_cerrada_en();

-- +goose Down
DROP TRIGGER discusion_cerrada_en ON discussions;
DROP FUNCTION jighub_discusion_cerrada_en();
ALTER TABLE discussions DROP COLUMN closed_at;
