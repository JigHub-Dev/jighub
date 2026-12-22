-- +goose Up
-- Una versión subida con un token que no deja entrar cambios no se prueba sola, tenga el rol que tenga su autor. La marca es de la
-- propuesta y no se quita: cada versión siguiente pide aprobación.
ALTER TABLE proposals ADD COLUMN run_limited boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposals DROP COLUMN run_limited;
