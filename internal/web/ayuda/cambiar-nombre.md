---
titulo: Cambiar el nombre
resumen: Cambiar el nombre corto de una organización, tu nombre de usuario o la dirección de un proyecto.
grupo: Cuentas y permisos
orden: 26
---

Puedes cambiar tres nombres. Solo cambia la dirección: permisos, historia, issues y accesos siguen como estaban.

| Qué | Dónde | Quién |
|---|---|---|
| Nombre corto de una organización | La organización, pestaña **Nombre** | Un dueño |
| Tu nombre de usuario | **Ajustes, Perfil, Cambiar el nombre de usuario** | Tú |
| Dirección de un proyecto | **Ajustes del proyecto, Avanzado, Dirección** | Un dueño de la organización |

Hace falta tu sesión en la web (ni un token ni un agente), confirmar que eres tú y escribir el nombre de ahora. Cada cosa se puede cambiar **3 veces cada 30 días**.

## El nombre de antes

Queda reservado para siempre. Nadie puede registrarlo, ni uno que se lea casi igual, y solo su dueño puede volver a él. Las direcciones de antes llevan a las nuevas a quien puede ver lo que hay al otro lado. A los demás les responden como si no existieran.

## Qué sigue funcionando

- Enlaces, marcadores e insignias ya puestos.
- El inicio de sesión único y el aprovisionamiento SCIM, con la dirección que ya tiene el proveedor.
- Los flujos de CI que dicen `jighub_org` y `jighub_project` con los nombres de antes.
- Las carpetas y órdenes de `jig`: un proyecto conserva allí su nombre.
- Lo escrito con un nombre de antes: `@nombre` y `@organización/equipo` siguen avisando, `CODEOWNERS` sigue sugiriendo a la misma persona y `organización/proyecto#12` sigue enlazando y cerrando. No hace falta reescribir nada.
- Las búsquedas y vistas guardadas con `autor:`, `asignado:` o `menciona:` y el nombre de antes: encuentran lo mismo.
- Lo que entró en jig con tu nombre de antes sigue siendo tuyo: tampoco ahora puedes aprobarlo ni darle el visto bueno.

## Qué hay que revisar

- La dirección de un sitio web publicado cambia y la de antes deja de funcionar.
- Los webhooks envían el nombre nuevo.
- El `package.json` de un paquete npm debe decir el proyecto nuevo en `jighub.project`.
- Los tokens de corta duración emitidos con tu nombre de antes dejan de valer: la siguiente renovación ya lleva el nuevo.

## Cuándo no se puede

- **Organización o usuario:** hay paquetes publicados bajo ese nombre, hay una importación o una migración sin terminar, o la administración tiene algo cerrado. La organización de la instalación no cambia de nombre. Un espacio personal cambia con su cuenta.
- **Proyecto:** está archivado o en duda con jig, tiene paquetes genéricos publicados, hay una importación o una migración sin terminar, o la administración lo tiene cerrado.
- **Agentes:** su nombre es con el que firman en jig y no se cambia.

Todo cambio queda en la auditoría.
