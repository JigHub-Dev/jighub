-- Unos pocos datos sobre el esquema publicado, en las tablas que las migraciones posteriores alteran o rellenan: sin filas, una
-- restricción o un relleno que no sirve para datos reales pasaría igual. Todo es inventado.
INSERT INTO organizations (id, slug, name) VALUES ('10000000-0000-4000-8000-000000000001', 'muestra', 'Muestra');
INSERT INTO users (id, handle, display_name) VALUES ('10000000-0000-4000-8000-000000000002', 'ana', 'Ana');
INSERT INTO org_members (org_id, user_id, role)
  VALUES ('10000000-0000-4000-8000-000000000001', '10000000-0000-4000-8000-000000000002', 'owner');
INSERT INTO projects (id, org_id, slug, name, jigd_project)
  VALUES ('10000000-0000-4000-8000-000000000003', '10000000-0000-4000-8000-000000000001', 'demo', 'Demo', 'muestra-demo');
INSERT INTO issues (id, project_id, number, title, author_kind, author_name, org_id)
  VALUES ('10000000-0000-4000-8000-000000000004', '10000000-0000-4000-8000-000000000003', 1, 'Primero', 'user', 'ana',
    '10000000-0000-4000-8000-000000000001');
INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body, org_id)
  VALUES ('10000000-0000-4000-8000-000000000003', 'issue', '1', 'user', 'ana', 'hola', '10000000-0000-4000-8000-000000000001');
INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, org_id)
  VALUES ('10000000-0000-4000-8000-000000000003', 'issue', '1', 'closed', 'user', 'ana', '10000000-0000-4000-8000-000000000001');
INSERT INTO conv_notices (project_id, recipient_user_id, kind, subject_kind, subject_key, from_name, org_id)
  VALUES ('10000000-0000-4000-8000-000000000003', '10000000-0000-4000-8000-000000000002', 'mention', 'issue', '1', 'ana',
    '10000000-0000-4000-8000-000000000001');
INSERT INTO boards (id, org_id, number, title, created_by_name)
  VALUES ('10000000-0000-4000-8000-000000000005', '10000000-0000-4000-8000-000000000001', 1, 'Tablero', 'ana');
INSERT INTO board_items (board_id, position, added_by, org_id, project_id, issue_number)
  VALUES ('10000000-0000-4000-8000-000000000005', 1, 'ana', '10000000-0000-4000-8000-000000000001', '10000000-0000-4000-8000-000000000003', 1);
INSERT INTO reports (target_kind, target_id, reason) VALUES ('project', '10000000-0000-4000-8000-000000000003', 'spam');
INSERT INTO oauth_apps (id, client_id, name, confidential, redirect_uris, scopes, owner_user_id)
  VALUES ('10000000-0000-4000-8000-000000000006', 'muestra-app', 'App', false, '{https://example.test/volver}', '{read}',
    '10000000-0000-4000-8000-000000000002');
INSERT INTO oauth_org_apps (org_id, app_id)
  VALUES ('10000000-0000-4000-8000-000000000001', '10000000-0000-4000-8000-000000000006');
INSERT INTO user_totp (user_id, secret_sealed) VALUES ('10000000-0000-4000-8000-000000000002', '\x00');
INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name, org_id)
  VALUES ('10000000-0000-4000-8000-000000000003', 1, 'ok', 'user', 'ana', '10000000-0000-4000-8000-000000000001');
