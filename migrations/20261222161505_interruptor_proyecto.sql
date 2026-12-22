-- +goose Up
-- Interruptor general de un proyecto (COMUNIDAD §6.2 y §6.9): quién puede proponer cambios desde fuera, si hace falta una issue
-- aceptada, y si quien no es del proyecto puede abrir discusiones y comentar. Sin fila valen los valores por defecto (decisión 1 de
-- docs/DECISIONES.md: propuestas de personas y de agentes con responsable). Quien tiene un rol en el proyecto nunca queda fuera.
CREATE TABLE project_interaction (
    project_id              uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    proposals_who           text NOT NULL DEFAULT 'agentes-con-responsable' CHECK (proposals_who IN ('cerrado', 'humanos', 'agentes-con-responsable', 'abierto')),
    requires_accepted_issue boolean NOT NULL DEFAULT false,
    discussions_non_members boolean NOT NULL DEFAULT true,
    comments_non_members    boolean NOT NULL DEFAULT true,
    updated_by              uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at              timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE project_interaction;
