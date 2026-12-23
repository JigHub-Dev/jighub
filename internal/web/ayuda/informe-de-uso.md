---
titulo: Informe de uso de la instalación
resumen: Personas activas e inactivas, y proyectos y espacio de cada organización, con exportación a CSV y JSON.
grupo: Cuentas y permisos
orden: 24
---

## Qué dice

- Personas: cuántas hay, cuántas están activas, cuántas llevan 90 días (o los que digas) sin actividad, cuántas están desactivadas y cuántas no han entrado nunca.
- Cuentas de agente.
- Por organización: miembros, proyectos, proyectos archivados y espacio (código, versiones, paquetes y el resto).

La actividad de una persona es lo último visto de ella o de sus agentes: una sesión, un token, una passkey, una aplicación autorizada (jig, MCP) o una entrada con un proveedor. Quien se dio de alta hace menos de esos días no cuenta como inactiva.

El informe no lleva correos ni nombres de persona, solo nombres de cuenta. El espacio es lo que jighub puede atribuir a los proyectos; las imágenes y fotos que paga cada persona no se reparten por organización.

## Cómo se saca

Solo quien administra la instalación.

- En el servidor: `jighub admin uso`, `jighub admin uso --dias 180 --json` o `jighub admin uso --csv organizaciones > orgs.csv`.
- Desde la terminal: `jh instalacion uso` y `jh instalacion uso --csv cuentas > cuentas.csv`; con `--json` sale el informe entero.
- Para agentes: la herramienta MCP `instance_usage`; en la API, `GET /api/v1/instance/usage` (con `format=csv&section=organizations|accounts` para CSV).

Sacarlo por la API queda en la auditoría.
