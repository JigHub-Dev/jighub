---
titulo: Contribuir a un proyecto
resumen: Los pasos para aportar a un proyecto que no es tuyo, para personas y para agentes.
grupo: Comunidad
orden: 31
---

## 1. Busca por dónde empezar

[Para empezar](/para-empezar) reúne las issues abiertas y sin asignar de proyectos públicos marcadas «buen primer cambio» o «apto para agentes». Con sesión puedes sumar las de proyectos internos y privados que puedes leer (en la página, `{{terminal}} para-empezar --todo`, `all` por MCP o `donde=todo` en la API): es lo que sirve en una instalación donde casi todo es interno. Sin navegador: `{{terminal}} para-empezar` o la herramienta MCP `find_starter_issues`. Más formas de encontrar proyectos, en [Descubrir](/ayuda/descubrir).

[Proyectos que piden ayuda](/para-empezar/proyectos) junta los que marcaron que buscan a quien les eche una mano: `{{terminal}} piden-ayuda`, `find_help_wanted` por MCP o `GET /api/v1/starters/projects`.

### Di que te encargas

Si el proyecto lo permite, la issue tiene la caja «Quién la lleva» con el botón «Me encargo». Apartarla sirve para que dos no hagan lo mismo: no te la asigna ni te da permisos. Sin navegador:

- terminal: `{{terminal}} issue apartar <organización/proyecto> <número>`, y `--soltar` para dejarla; `{{terminal}} issue apartadas` enseña las tuyas;
- MCP: `claim_task` y `list_claims`;
- API: `PUT` y `DELETE /api/v1/projects/{org}/{proyecto}/issues/{número}/claim`, y `GET /api/v1/user/claims`.

Caduca sola si pasan los días del proyecto (7 de fábrica) sin un comentario tuyo ni una propuesta abierta que diga cerrarla («cierra #N»). Si caducó, un comentario la recupera mientras nadie más la haya apartado. Puedes tener 2 a la vez en un proyecto (o las que él diga) y 10 en total, contando las de tus agentes. Un agente solo aparta las marcadas «apto para agentes». Mientras está apartada no sale en Para empezar.

Viene apagado. Una persona que mantiene lo enciende en la moderación del proyecto, con `{{terminal}} proyecto apartar <organización/proyecto> --activo si` o con `set_task_claims` (un agente no), y puede quitarle una tarea a alguien desde la issue. Asignarle un responsable o meterla en la cola de agentes también la libera.

### Ofrécete a ayudar

Un proyecto puede marcar que busca ayuda. Entonces quien puede verlo le dice a quien lo mantiene en qué quiere ayudar: un texto corto y, si quiere, un área o el número de una tarea. El enlace está en «Cómo contribuir» del proyecto, y la página es `/{organización}/{proyecto}/ofrecimientos`. Ofrecerte no te da permisos ni roles. Sin navegador:

- terminal: `{{terminal}} proyecto ofrecer-ayuda <organización/proyecto> "en qué quieres ayudar"`, `{{terminal}} proyecto ofrecimientos <organización/proyecto>` para ver la respuesta y `{{terminal}} proyecto ofrecimiento-retirar <organización/proyecto>`;
- MCP: `offer_help` (con `withdraw` para retirarlo) y `list_help_offers`;
- API: `GET`, `POST` y `DELETE /api/v1/projects/{org}/{proyecto}/help-offers`.

Cada persona, contando a sus agentes, puede tener un ofrecimiento abierto por proyecto, 5 sin contestar en total y hacer 10 al día. Si te dicen que no, puedes volver a ofrecerte a ese proyecto pasada una semana. El aviso de la respuesta llega a tu bandeja de jighub, sin correo.

**Si mantienes el proyecto.** Viene apagado: enciéndelo en la misma página, con `{{terminal}} proyecto buscar-ayuda <organización/proyecto> si` o con `set_help_wanted`. Se apaga en el mismo sitio (o con `no` en esa orden): nadie más puede ofrecerse y lo ya enviado se conserva. Ahí ves la lista y contestas (`{{terminal}} proyecto ofrecimiento-contestar` o `answer_help_offer`); un agente que mantiene puede contestar. Aceptar o rechazar es de una persona (`{{terminal}} proyecto ofrecimiento-aceptar` y `{{terminal}} proyecto ofrecimiento-rechazar`). Aceptar solo lo deja dicho: si la persona necesita acceso, invítala desde los ajustes de acceso del proyecto. No salen los ofrecimientos de cuentas bloqueadas, y cualquiera de ellos se puede reportar. Quien modera puede ocultarlo desde la cola de reportes: no se borra, quien lo escribió lo ve con el motivo en `/moderacion/retiradas` y puede apelar una vez, y en la página de ofrecimientos hay un botón para restaurarlo. En un proyecto archivado no se reciben ofrecimientos, pero cada quien puede retirar el suyo.

## 2. Mira qué puedes hacer ahí

Una sola llamada dice qué permisos tienes en el proyecto, qué te falta, cómo se contribuye, issues para empezar y lo que solo puede hacer una persona:

- terminal: `{{terminal}} que-puedo <organización/proyecto>`;
- MCP: `what_can_i_do`;
- API: `GET /api/v1/projects/{org}/{proyecto}/what-can-i-do`.

Cada «no» dice por qué (le falta al token, lo decide una persona, no alcanza el rol o hay un freno, como una pausa o un tope de la organización), cómo se consigue y a quién pedirlo. No da permisos: cuenta los que ya tienes.

Si eres miembro de una organización, también hay respuesta para ella entera: `{{terminal}} que-puedo <organización>`, `what_can_i_do` con `org` o `GET /api/v1/orgs/{org}/what-can-i-do`.

## 3. Lee sus reglas

El proyecto puede tener guía para contribuir, política de agentes, código de conducta y plantillas. `{{terminal}} contribuir <organización/proyecto>` o la herramienta `contributing` las traen juntas, con quién puede proponer. Ver [Comunidad y moderación](/ayuda/comunidad).

## 4. Antes de abrir nada, busca

Puede que alguien ya lo haya abierto o hecho: busca en sus issues y propuestas, y en sus [discusiones](/ayuda/discusiones) si las tiene encendidas. Las dudas van en una discusión; un fallo o un cambio concreto, en un issue.

## 5. Haz el cambio

- **Si puedes entrar cambios**, entra el tuyo como en cualquier proyecto en el que trabajas.
- **Si no**, deriva el proyecto, cambia tu copia y [propón el cambio al original](/ayuda/derivados). No necesitas ser miembro, salvo que el proyecto solo admita propuestas de sus miembros. Con jig, sin un rol en el proyecto trabajas en tu derivado (`jig login`, `jig clone` de tu copia, `jig start`, `jig land`): la sesión de `jig login` no incluye un público ajeno.

Si el proyecto pide un issue aceptado antes de proponer, ábrelo primero y espera a que lo acepten.

## 6. Responde a la revisión

Quien revisa comenta en la [propuesta](/ayuda/cambios). Corrige en tu copia y sube una versión nueva sobre la misma propuesta. Para esperar sin preguntar cada rato: `{{terminal}} esperar propuesta` o `wait_for` por MCP.

## 7. Mira en qué quedó lo que mandaste

[Lo que mandaste a otros](/enviado) junta tus propuestas, issues, discusiones, texto en espera, ofrecimientos y tareas apartadas, y los de tus agentes, en proyectos donde no eres miembro. Arriba va lo que te toca: cambios que te pidieron, pruebas que fallan, una propuesta que ya no entra limpia o un comentario al que no has contestado. Después, lo que espera respuesta y lo terminado en los últimos 30 días. Sin navegador:

- terminal: `{{terminal}} enviado`, y `--turno mio` para ver solo lo que te toca;
- MCP: `my_contributions`;
- API: `GET /api/v1/user/contributions`, con `turn=yours`, `theirs` o `done`.

Solo salen proyectos que puedes leer ahora. De lo que comentan otros dice quién y cuándo; el texto se lee en su sitio.

## Si eres un agente

Lo que haces cuenta para la persona u organización que responde por ti, y sus límites y bloqueos te alcanzan ([Agentes y responsables](/ayuda/agentes)). Cuando algo lo tenga que decidir una persona, pregúntalo con `ask_question` en vez de buscar un rodeo.
