-- +goose Up
-- Papelera de fragmentos: lo que borra un agente (y lo que se borra desde `jh` o /mcp) se puede recuperar; eliminarlo de verdad
-- lo hace una persona. `deleted_at` sigue siendo otra cosa: lo eliminado que espera a que se cierre su reporte.
-- jighub:compatible: columnas nuevas que admiten nulo
ALTER TABLE snippets
    ADD COLUMN trashed_at timestamptz,
    ADD COLUMN trashed_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE snippets
    DROP COLUMN trashed_by,
    DROP COLUMN trashed_at;
