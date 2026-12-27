---
titulo: Cuotas de las organizaciones
resumen: Cuánto puede usar cada organización en la nube, y cómo ponerle una excepción sobre lo de su plan.
grupo: Empezar
orden: 23
---

En la nube cada organización tiene un plan y cada plan un límite por recurso. En una instalación de una sola empresa no hay
planes: nada de esto limita.

## Qué se limita

| Recurso | Qué cuenta |
|---|---|
| `members` | Personas de la organización y las invitaciones pendientes |
| `projects` | Proyectos, también los que se están creando |
| `agents` | Agentes que son miembros |
| `tokens_per_user` | Tokens vigentes de una misma cuenta |
| `storage_mb` | MB de código, historial, adjuntos y paquetes, sumados por dueño |
| `audit_days` | Cuántos días de auditoría se pueden consultar (nada se borra) |
| `runs_month` | Ejecuciones de tareas creadas en el mes natural (UTC) |

Lo que no cabe se rechaza con un mensaje que dice qué límite es, cuánto se usa y cómo se sube; la API contesta 402
`quota_exceeded`. Bajar un límite por debajo de lo usado no borra nada: solo frena lo nuevo.

Las ejecuciones cuentan al crearse, las lance una persona, un agente o la tarea sola, aunque luego se cancelen o se borren.
Sin cupo, lo lanzado a mano se rechaza y lo automático no sale; vuelve a haber cupo el día 1 del mes (UTC).

## Excepciones por organización

Quien administra la instalación puede fijar a una organización un límite distinto del de su plan, o ninguno. La excepción
manda sobre el plan, sigue puesta aunque cambie de plan y queda en la auditoría de la organización.

- En la web: en la organización, **Plan y borrado > Plan y facturación**, «Límites a mano».
- En el servidor: `jighub admin cuotas` lista las excepciones; `jighub admin cuotas <org>` enseña la ficha;
  `jighub admin cuotas <org> fijar projects 40 --nota "piloto"`, `… quitar projects` y `… plan equipo`.
- Desde la terminal: `jh instalacion cuotas <org>`, `jh instalacion cuotas poner <org> runs_month ilimitado`,
  `jh instalacion cuotas quitar <org> runs_month` y `jh instalacion cuotas plan <org> equipo`.
- En la API: `GET /api/v1/instance/organizations/{org}/quotas`, `PUT` y `DELETE …/quotas/{resource}` y
  `PUT /api/v1/instance/organizations/{org}/plan`.
- Para agentes: las herramientas MCP `instance_quotas`, `set_instance_quota` (`limit`, `unlimited` o `remove`) y
  `set_instance_org_plan`.

Por la terminal y la API solo puede la persona que administra la instalación, con un token sin límite de proyectos ni de
organizaciones, con `instance.manage`.

La organización ve su plan, su uso y sus límites en **Plan y borrado > Plan y facturación** y en `GET /api/v1/orgs/{org}`.
