-- La medición de uso por organización (internal/informeuso). Todo corre en mantenimiento: cruza organizaciones.

-- name: CountOrgsWithoutUsageDay :one
SELECT count(*)::int FROM organizations o
 WHERE NOT EXISTS (SELECT 1 FROM org_usage_days d WHERE d.org_id = o.id AND d.day = sqlc.arg(day)::date);

-- name: AddOrgUsageDay :execrows
-- La foto de un día no se reescribe: la primera que se toma es la que vale.
INSERT INTO org_usage_days (org_id, day, members, agents, projects, storage_bytes, plan_key)
SELECT o.id, sqlc.arg(day)::date,
       (SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = o.id AND u.kind = 'person')::int,
       (SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = o.id AND u.kind = 'agent')::int,
       (SELECT count(*) FROM projects p WHERE p.org_id = o.id)::int,
       sqlc.arg(storage_bytes)::bigint,
       COALESCE((SELECT s.plan_key FROM org_subscriptions s WHERE s.org_id = o.id), '')
  FROM organizations o WHERE o.slug = sqlc.arg(slug)
ON CONFLICT (org_id, day) DO NOTHING;

-- name: ListOrgUsageOfMonth :many
SELECT o.slug, o.name,
       count(d.day)::int AS days,
       COALESCE(max(d.members), 0)::int AS members_peak,
       COALESCE(max(d.agents), 0)::int AS agents_peak,
       COALESCE(max(d.projects), 0)::int AS projects_peak,
       COALESCE(max(d.storage_bytes), 0)::bigint AS storage_peak,
       COALESCE(avg(d.storage_bytes), 0)::bigint AS storage_average,
       COALESCE((array_agg(d.plan_key ORDER BY d.day DESC))[1], s.plan_key, '')::text AS plan,
       COALESCE(m.runs, 0)::int AS runs
  FROM organizations o
  LEFT JOIN org_usage_days d ON d.org_id = o.id AND d.day >= sqlc.arg(month)::date AND d.day < (sqlc.arg(month)::date + interval '1 month')
  LEFT JOIN org_usage_months m ON m.org_id = o.id AND m.month = sqlc.arg(month)::date
  LEFT JOIN org_subscriptions s ON s.org_id = o.id
 WHERE d.org_id IS NOT NULL OR m.org_id IS NOT NULL
 GROUP BY o.id, o.slug, o.name, s.plan_key, m.runs
 ORDER BY o.slug;
