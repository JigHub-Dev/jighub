-- Contexto de organización para la Row Level Security (internal/rls, docs/CUENTAS-Y-PERMISOS.md «RLS en todas las rutas»).

-- name: PinOrg :one
-- Fija `jighub.org_id` solo hasta el final de la transacción en curso: para quien acaba de crear la organización y todavía
-- no tiene a nadie que la fije por él.
SELECT set_config('jighub.org_id', @org_id::text, true)::text;
