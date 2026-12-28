-- +goose Up
-- Quien sugirió parte de un cambio puede aprobarlo si no hay ninguna otra persona que pueda (approvals.Excepcion). Hay que saber
-- quién está en una propuesta solo por haber sugerido, y dejar escrito qué se aprobó así. Lo sugerido antes no consta.
-- jighub:compatible: columnas con valor por omisión o que admiten nulo; el binario anterior no las escribe ni las lee.
ALTER TABLE proposals ADD COLUMN suggest_only text[] NOT NULL DEFAULT '{}', ADD COLUMN zone_by_suggester uuid,
    ADD COLUMN merged_by_suggester uuid[] NOT NULL DEFAULT '{}';
ALTER TABLE proposal_verdicts ADD COLUMN by_suggestion boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposal_verdicts DROP COLUMN by_suggestion;
ALTER TABLE proposals DROP COLUMN suggest_only, DROP COLUMN zone_by_suggester, DROP COLUMN merged_by_suggester;
