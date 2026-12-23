-- Estado de trabajo de un issue tomado de la cola (docs/diseno/COLA-DE-AGENTES.md): quien lo tiene apunta mientras trabaja qué
-- hizo, qué falta y dónde va; si se le acaba el plazo o una persona se lo quita, pasa al intento y llega a quien lo tome.
-- jighub:compatible: columnas nuevas con valor por omisión; la versión anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN progress_done text NOT NULL DEFAULT '' CHECK (char_length(progress_done) <= 500);
ALTER TABLE issue_queue ADD COLUMN progress_remaining text NOT NULL DEFAULT '' CHECK (char_length(progress_remaining) <= 500);
ALTER TABLE issue_queue ADD COLUMN progress_where text NOT NULL DEFAULT '' CHECK (char_length(progress_where) <= 200);
ALTER TABLE issue_queue ADD COLUMN progress_hidden boolean NOT NULL DEFAULT false;
ALTER TABLE issue_queue ADD COLUMN progress_at timestamptz;
