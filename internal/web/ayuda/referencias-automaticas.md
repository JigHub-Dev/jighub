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

En el proyecto, **Ajustes, Referencias**. Lo cambia quien administra el proyecto (mantenedores y dueños), y cada cambio queda
en la auditoría. Cada referencia se cambia en el sitio, sin quitarla. La [API](/ayuda/api) también lo permite.

## Las de la organización

Quien es dueño de la organización define en su pestaña **Referencias** las que valen en todos sus proyectos; antes de guardar
se le pide confirmar su identidad. Si un proyecto tiene una con el mismo prefijo, en él gana la del proyecto. Al traspasar un
proyecto dejan de aplicarse las de la organización anterior. Quien no es de la organización ve los enlaces en sus proyectos
públicos, pero no la lista. Por la API solo se leen.

## Dónde se ven

En los issues, las propuestas, los comentarios, las revisiones, los motivos y notas de los cambios y la página de cada
versión de ese proyecto (título y notas). En las listas, en la historia, en el feed de versiones y en los archivos, como un
README, el texto sale sin enlace. Vale también para lo escrito antes de añadir la referencia.

## Qué se enlaza

- El prefijo tal cual, distinguiendo mayúsculas, seguido de un número: `JIRA-123`, no `jira-123` ni `XJIRA-123`.
- Nada dentro de código ni de otro enlace.
- En un comentario o una descripción, para escribirlo sin enlace ponlo como código o escribe `JIRA\-123`.
- En un mismo texto se enlazan como mucho 200.

## Qué se admite

- Hasta 20 referencias por proyecto y 20 por organización.
- Prefijos de 2 a 20 letras sin tilde, números, guion o guion bajo, que empiecen por letra y no acaben en número.
- Direcciones `https://` o `http://` de hasta 500 caracteres, sin usuario ni contraseña y con `<num>` fuera del nombre del
  servidor.

jighub nunca visita esas direcciones: solo pone el enlace.
