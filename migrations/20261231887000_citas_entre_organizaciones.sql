-- +goose NO TRANSACTION
-- «Citado desde» entre organizaciones. La fila es de quien cita (org_id), y además la ve la organización citada (target_org_id):
-- solo ella la lee de más; escribir sigue pidiendo la organización de quien cita. Sin target_org_id, como hasta ahora.
-- Sin transacción única y por tandas: rellenar las citas que ya había en la misma transacción que la columna dejaba conv_refs
-- bloqueada hasta el final (28 s con un millón de filas). Repetirla es inocuo.

-- +goose Up
-- jighub:compatible: org_id ya existe desde 000000_rls_todas, así que esta sentencia no cambia nada.
ALTER TABLE conv_refs ADD COLUMN IF NOT EXISTS org_id uuid; -- ya existe (jighub_rls_aplicar): así la conoce sqlc
ALTER TABLE conv_refs ADD COLUMN IF NOT EXISTS target_org_id uuid;

-- El proyecto citado puede pasar a otra organización: las citas lo siguen. La fila es de quien cita, que puede ser una tercera.
-- Va antes del relleno, para que un traspaso a mitad de él no deje una cita con la organización de antes.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_citas_siguen() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE conv_refs SET target_org_id = NEW.org_id WHERE target_project_id = NEW.id;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE OR REPLACE TRIGGER citas_siguen_al_proyecto AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_citas_siguen();

-- +goose StatementBegin
DO $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
    desde bigint;
    tope bigint;
BEGIN
    -- De sesión y no de transacción: cada tanda cierra la suya.
    PERFORM set_config('jighub.bypass', 'on', false);
    SELECT coalesce(min(id), 1), coalesce(max(id), 0) INTO desde, tope FROM conv_refs;
    WHILE desde <= tope LOOP
        UPDATE conv_refs r SET target_org_id = p.org_id FROM projects p
         WHERE r.id >= desde AND r.id < desde + 5000 AND p.id = r.target_project_id AND r.target_org_id IS DISTINCT FROM p.org_id;
        COMMIT;
        desde := desde + 5000;
    END LOOP;
    PERFORM set_config('jighub.bypass', antes, false);
END $$;
-- +goose StatementEnd

-- Solo para leer: aislada_por_org sigue mandando en lo demás, así que la organización citada no cambia ni borra la fila.
DROP POLICY IF EXISTS la_lee_la_citada ON conv_refs;
CREATE POLICY la_lee_la_citada ON conv_refs FOR SELECT USING (jighub_rls_ok(target_org_id));

-- +goose Down
DROP TRIGGER IF EXISTS citas_siguen_al_proyecto ON projects;
DROP FUNCTION IF EXISTS jighub_citas_siguen();
DROP POLICY IF EXISTS la_lee_la_citada ON conv_refs;
ALTER TABLE conv_refs DROP COLUMN IF EXISTS target_org_id;
