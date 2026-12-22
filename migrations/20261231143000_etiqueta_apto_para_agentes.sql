-- +goose Up
-- «apto para agentes», la segunda etiqueta «para empezar» del juego por defecto (internal/labels). Las organizaciones nuevas la
-- reciben al sembrar su juego; las que ya lo tienen la reciben aquí, solo si conservan «buen primer cambio» (quien borró el juego
-- no lo quiere de vuelta) y no tienen ya una con ese nombre.
SELECT set_config('jighub.bypass', 'on', true);
INSERT INTO labels (org_id, name, color, description)
SELECT org_id, 'apto para agentes', '0d9488', 'Un agente puede resolverlo sin más contexto del que trae'
FROM labels WHERE project_id IS NULL AND lower(name) = 'buen primer cambio'
ON CONFLICT DO NOTHING;

-- +goose Down
-- No se borra: quitar la etiqueta quitaría también las que las personas ya pusieron.
SELECT 1;
