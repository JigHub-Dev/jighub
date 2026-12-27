---
titulo: Sitio web del proyecto
resumen: Publica una carpeta del tronco como sitio estático, con vista previa de cualquier cambio.
grupo: Conceptos de jig en la web
orden: 17
solo: sitios
---

Un proyecto puede publicar una carpeta de su tronco como sitio web: documentación, una demo ya compilada, una página de presentación. jighub sirve los archivos **tal cual**. No construye nada ni ejecuta nada de tu proyecto, así que lo que quieras ver tiene que estar en el tronco.

## Encenderlo

Los sitios vienen apagados de fábrica. Quien instala jighub los enciende dándoles un dominio aparte con `JIGHUB_SITES_DOMAIN`; si ves esta página, ya están encendidos.

En el proyecto, **Ajustes > General > Sitio**. Hace falta el permiso de ajustes (quien mantiene el proyecto). Un agente también puede, por la API, MCP o `jh`, si su token lleva el permiso de publicar (`project.visibility`), mantiene el proyecto y quien responde por él también.

- **Carpeta del tronco**: por ejemplo `docs/sitio`. Vacía, se publica la raíz.
- **Cuándo se publica**: solo en verde (el último cambio que pasó las pruebas) o al entrar cada cambio. Con la verificación apagada no hay verde, así que usa la segunda.

La dirección sale en la misma pantalla. Es un dominio distinto del de jighub, con un nombre por proyecto.

## Qué se sirve

- `index.html` al pedir una carpeta, y `404.html` de la raíz publicada cuando algo no está.
- El tipo de cada archivo sale de su extensión.
- No salen los archivos que empiezan por punto (salvo `.well-known`) ni los enlaces simbólicos.
- Hasta 25 MiB por archivo, con un tope de peticiones y de tráfico por sitio y por dirección.

## Vista previa de un cambio

Escribe el número de un `@N` en la misma pantalla y abre la carpeta como estaba entonces, en su propia dirección.

## Quién lo ve

Quien puede ver el proyecto. Si el proyecto es público, cualquiera. Si no, hay que entrar en jighub: al abrir el sitio se comprueba tu sesión y, en cada visita, que sigues pudiendo verlo. Si cierras la sesión o pierdes el acceso, el sitio deja de abrirse.

## Apagarlo

**Apagar el sitio**, en la misma pantalla. La administración de la instalación también puede apagar un sitio, por ejemplo si engaña a quien lo visita; mientras no lo permita, no se puede volver a encender. Quien administra lo hace en `/admin/sitios`, con `jh instalacion sitios apagar organización/proyecto --motivo "…"` (y `permitir`) o por `/api/v1/instance/sites`; un agente puede listar y apagar (`instance_sites`, `disable_instance_site`), pero permitirlo de nuevo no está en MCP. Un proyecto oculto por moderación o suspendido tampoco se sirve.

## Por la API

`GET`, `PUT` (encender o cambiar) y `DELETE` (apagar) en `/api/v1/projects/{org}/{proyecto}/site`, con un token que tenga el permiso de publicar (`project.visibility`) para encender, cambiar o apagar; para leer vale también el de ajustes. Con `jh`: `jh sitio ver`, `jh sitio encender` (`--carpeta`, `--publicar verde|tronco`) y `jh sitio apagar`. Por MCP: `get_site`, `set_site` y `disable_site`. En `jh entrar` con código, el permiso de ajustes hay que marcarlo al aprobar.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Cuentas, roles y permisos](/ayuda/permisos).
