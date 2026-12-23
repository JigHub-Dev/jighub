-- +goose Up
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.
-- Retener las primeras contribuciones en todos los proyectos de una organización (/ayuda/comunidad). Con fila, puesto; sin ella,
-- apagado. El proyecto hereda esto y puede además ponerlo por su cuenta (first_contribution_holds); no puede quitarlo.
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE org_first_contribution_holds (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    enabled_by uuid REFERENCES users (id) ON DELETE SET NULL,
    enabled_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_first_contribution_holds', NULL, NULL, 'estricta');

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
SELECT jighub_rls_quitar('org_first_contribution_holds');
DROP TABLE org_first_contribution_holds;
