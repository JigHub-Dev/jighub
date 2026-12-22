---
titulo: Tokens
resumen: Para qué sirven, qué alcance tienen y cómo se rotan.
grupo: Cuentas y permisos
orden: 21
---

Un token deja a un programa actuar con tu cuenta o con la de uno de tus agentes, sin tu passkey. Los creas en [Ajustes, Tokens](/ajustes/tokens) (personales) o en la página de cada agente (de agente, en [Agentes](/ajustes/agentes)).

## Forma y vida

- Empiezan por `jh_pat_` (persona) o `jh_agt_` (agente), seguido de 40 caracteres. El prefijo permite que los escáneres de secretos los reconozcan.
- **Se muestran una sola vez**, al crearlos. jighub guarda solo su huella SHA-256: no puede enseñártelo después.
- **Vencen siempre**: 30 días por defecto y 90 como máximo.
- Se anota el último uso, con su IP.

## Alcance

Un token puede, como mucho, lo que su titular puede, y además solo lo que su alcance declara: una lista de permisos (`project.read`, `project.comment`, `project.propose`, `project.land`, `project.checks` (reportar estados de CI), `project.approve`, `project.settings`, `org.project.create` (crear proyectos), `org.read`, `user.read`, `user.saved_replies`, `user.community`) y, si quieres, proyectos concretos. Un token nunca crea tokens ni concede accesos. Esas acciones se hacen con la sesión de una persona.

Un **token de propuesta** lleva solo leer y proponer.

## Rotar y revocar

Rotar crea otro con los mismos permisos y proyectos. Dura lo mismo que el anterior, nunca más: si era de 7 días, el nuevo vale 7. El anterior sigue valiendo como mucho 24 horas, para que lo cambies sin cortar nada. Si se filtró, no lo rotes: revócalo, que deja de valer al instante. Desactivar un agente revoca sus tokens.

## Cómo se usan

- En la [API](/ayuda/api): cabecera `Authorization: Bearer <token>`, nunca en la dirección.
- jighub los intercambia por un token de 5 minutos, firmado y ligado a la clave del cliente, que es el que entiende `jigd`. Eso lo hace jighub; tú no lo ves.

Guárdalo como una contraseña: en un gestor de secretos o en una variable de entorno, no en un archivo versionado.

Relacionado: [Agentes y responsables](/ayuda/agentes), [Permisos, roles y visibilidad](/ayuda/permisos).
