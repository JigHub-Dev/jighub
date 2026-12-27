---
titulo: Referencias automáticas
resumen: Que JIRA-123, o el número de tu sistema de tickets, se muestre como enlace en un proyecto.
grupo: Conceptos de jig en la web
orden: 18
---

Si tu equipo apunta los tickets en otro sistema, el proyecto puede enlazarlos solo. Defines un prefijo, como `JIRA-`, y una
dirección con `<num>` donde va el número, como `https://ejemplo.atlassian.net/browse/JIRA-<num>`. Desde entonces `JIRA-123` se
muestra como enlace a `https://ejemplo.atlassian.net/browse/JIRA-123`.

## Dónde se configura

En el proyecto, **Ajustes > Automatizar > Avanzado > Referencias**. Lo cambia quien administra el proyecto (mantenedores y dueños), y cada cambio queda
en la auditoría. Cada referencia se cambia en el sitio, sin quitarla. La [API](/ayuda/api) también lo permite, igual que la terminal
(`jh referencias lista|crear|editar|borrar`) y las herramientas MCP `list_autolinks`, `set_autolink` y `delete_autolink`.

## Las de la organización

Quien es dueño de la organización define en **Automatizar > Avanzado > Referencias** de la organización las que valen en todos sus proyectos; antes de guardar
se le pide confirmar su identidad. Si un proyecto tiene una con el mismo prefijo, en él gana la del proyecto. Al traspasar un
proyecto dejan de aplicarse las de la organización anterior. Quien no es de la organización ve los enlaces en sus proyectos
públicos, pero no la lista. Por la API, la terminal (`jh referencias crear|editar|borrar ORG …`) y MCP también se cambian,
con una credencial de un dueño que lleve `org.defaults` marcado y sin recortar a proyectos.

## Dónde se ven

En los issues, las propuestas, los comentarios, las revisiones, los motivos y notas de los cambios y la página de cada
versión de ese proyecto (título y notas). También en los motivos del Tronco, de las historias, de Comparar, de Buscar y de
«Traer lo nuevo». Donde la fila entera ya es un enlace (listas de varios proyectos, «Avisos»), en el feed de versiones y en
los archivos, como un README, el texto sale sin enlace. Vale también para lo escrito antes de añadir la referencia.

## Qué se enlaza

- El prefijo, sin mirar mayúsculas, seguido de un número: `JIRA-123` o `jira-123`, no `XJIRA-123`.
- Nada dentro de código ni de otro enlace.
- En un comentario o una descripción, para escribirlo sin enlace ponlo como código o escribe `JIRA\-123`.
- En un mismo texto se enlazan como mucho 200.

## Qué se admite

- Hasta 20 referencias por proyecto y 20 por organización.
- Prefijos de 2 a 20 letras sin tilde, números, guion o guion bajo, que empiecen por letra y no acaben en número.
- Direcciones `https://` o `http://` de hasta 500 caracteres, sin usuario ni contraseña y con `<num>` fuera del nombre del
  servidor.

jighub nunca visita esas direcciones: solo pone el enlace.
