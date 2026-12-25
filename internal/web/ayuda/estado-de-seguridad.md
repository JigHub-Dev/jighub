---
titulo: Estado de seguridad
resumen: En una pantalla, lo que está sin atender en un proyecto o en los de una organización, y quién ve cada cosa.
grupo: Conceptos de jig en la web
orden: 18
---

El estado de seguridad junta lo que ya enseñan otras páginas. Se llega desde los [avisos de dependencias](/ayuda/dependencias): el botón **Estado de seguridad** en los de un proyecto y en los de una organización.

## Qué cuenta

- **Avisos de dependencias**: los abiertos, por gravedad. No entran los descartados ni los que ya se arreglaron. Si las dependencias del proyecto aún no se leyeron, lo dice en lugar de cero.
- **Hallazgos de seguridad**: los resultados marcados como de seguridad en el último [análisis](/ayuda/analisis) de cada herramienta y categoría, sin descartar. Si nadie envió ningún análisis lo dice: cero no querría decir nada.
- **Claves filtradas**: las [claves](/ayuda/claves-filtradas) sin marcar, y aparte las de cambios que el proyecto retuvo. La [revisión de claves](/ayuda/claves-filtradas) viene apagada: si lo está, lo dice.
- **Política de seguridad**: si hay `SECURITY.md`, propio o heredado del proyecto `perfil`.

## Quién ve qué

La política la ve quien puede leer el proyecto. Los avisos, los hallazgos y las claves los ve quien además puede entrar cambios, igual que en sus páginas. A los demás esas filas no les salen, ni vacías ni en cero.

El de la organización (`/orgs/ORG/seguridad-de-proyectos`) solo trae proyectos sin archivar en los que puedes entrar cambios. De los demás no sale ni se cuenta nada. No es el [resumen de cumplimiento](/ayuda/seguridad-de-organizacion), que habla de cuentas y accesos y es de los dueños.

## Descargarlo

Las dos páginas tienen **CSV** y **JSON**: una fila por proyecto, con las mismas reglas de quién ve qué. En el CSV, lo que no puedes ver queda en blanco, no en cero. El de la organización los lleva todos.

## Desde fuera de la web

Desde la [terminal](/ayuda/terminal), `{{terminal}} seguridad estado org/proyecto`, o con solo la organización. Por la API, `GET /api/v1/projects/{org}/{project}/security-overview` y `GET /api/v1/orgs/{org}/security-overview`. En MCP, `security_overview`. Un token o un agente necesita `project.land` para ver algo más que la política; sin él, `detail` sale en `false`. Para el CSV: `?format=csv` en la API, `--csv` en la terminal y `csv` en MCP.
