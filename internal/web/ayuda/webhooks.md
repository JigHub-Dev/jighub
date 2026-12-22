---
titulo: Webhooks y avisos al chat
resumen: Que los eventos de un proyecto lleguen a tu servidor, a Slack, a Discord, a Microsoft Teams o a Telegram.
grupo: Conceptos de jig en la web
orden: 21
---

Un webhook manda lo que pasa en un proyecto a una dirección tuya. Los de un proyecto están en **Ajustes, Webhooks** (los maneja quien mantiene) y los de toda la organización en **Organización, Webhooks** (solo sus dueños). Hay hasta 20 en cada sitio.

## Por la API

Los de un proyecto están en `/api/v1/projects/{org}/{proyecto}/webhooks`, con un [token](/ayuda/tokens) que lleve `project.settings`. Los de la organización, en `/api/v1/orgs/{org}/webhooks`, con las mismas operaciones: listar, crear, ver, cambiar, borrar, rotar el secreto, enviar una prueba, ver las entregas, reenviar y previsualizar la plantilla.

Para los de la organización hace falta un token personal con `org.webhooks`, ser dueño y no haber recortado el token a proyectos. Como todo token, caduca (90 días como mucho), y deja de servir en cuanto dejas de ser dueño. Cada vez que alguien crea, cambia, apaga o borra uno, por la API o desde la web, las demás personas dueñas reciben un aviso con la máquina de destino. Si quien los creó deja de ser dueño o sale de la organización, siguen activos y las demás dueñas reciben la lista para revisarlos. Reciben lo de todos los proyectos, también de los privados: guarda ese token como una contraseña. La [referencia](/api/#webhooks) tiene cada ruta. Ni la dirección ni el token de Telegram vuelven enteros.

## Formatos

| Formato | Qué pegas en «Dirección» |
|---|---|
| JSON | La de tu servidor. Recibe el evento completo, firmado |
| Slack | La de un «Incoming Webhook» |
| Discord | La de un webhook de canal |
| Microsoft Teams | La de un flujo de Workflows |
| Telegram | Nada: das el token del bot y el chat |

Los formatos de chat reciben por omisión solo excepciones: tronco en rojo, incidentes, reversiones, reparos de revisión y aprobaciones pendientes. Puedes elegir otros eventos.

El texto que escribe la gente no menciona a nadie ni disfraza enlaces, y un enlace de fuera de jighub se ve entero.

## Plantilla del cuerpo

Con el formato **JSON** puedes decidir qué cuerpo recibe tu servidor. En **Plantilla del cuerpo** escribes el JSON que quieres, con marcadores:

```json
{"text": "{{summary.title}}", "autor": "{{actor}}", "cambio": {{data.tx}}, "nota": "{{data.body|200}}"}
```

- Dentro de comillas, el valor entra como texto, con sus comillas y saltos de línea escapados. Fuera de comillas entra como valor JSON (un número sigue siendo un número; lo que el evento no trae es `null`).
- `{{campo|200}}` deja como mucho 200 caracteres.
- Los campos son los que salen bajo la plantilla: los del evento (`type`, `org`, `actor`, `project.name`, `data.title`…) y un resumen de una línea (`summary.title`, `summary.detail`, `summary.severity`). Solo hay sustitución: no hay condiciones, bucles ni funciones, y lo que trae un dato no se vuelve a sustituir.
- Hasta 4096 bytes y 50 marcadores. El cuerpo que sale no pasa de 64 KiB: si un evento no cabe, la entrega falla y lo dice el historial.
- **Vista previa** la rellena con un evento inventado, sin enviar nada. **Enviar prueba** la manda de verdad con el evento de prueba.

La firma y las cabeceras son las mismas, calculadas sobre el cuerpo que sale. Si tu servidor publica el texto en un chat, escapa las menciones: los valores van tal como se escribieron. No pongas contraseñas ni claves en la plantilla. Un reintento o un reenvío usa la plantilla que haya en ese momento.

## Microsoft Teams

Los conectores antiguos de Office 365 ya no funcionan. Se usa un flujo de Workflows:

1. En el canal de Teams, abre **Más opciones (…)** y entra en **Workflows**.
2. Elige la plantilla «Send webhook alerts to a channel», o crea un flujo con el disparador «When a Teams webhook request is received».
3. Deja que lo pueda llamar cualquiera («Anyone»): jighub no envía credenciales de Microsoft.
4. Guarda, copia la dirección del webhook y pégala en jighub con el formato **Microsoft Teams**.
5. Pulsa **Enviar prueba** y mira el canal.

El flujo pertenece a la persona que lo creó: añade un copropietario en Power Automate para que no se quede huérfano si esa persona se va.

## Telegram

1. En Telegram, habla con **@BotFather**, escribe `/newbot` y copia el token que te da.
2. Mete el bot en el grupo (o hazlo administrador del canal). Para un chat contigo, escríbele primero tú.
3. El chat es el `@nombre` de un canal público o su número. Para saber el número, escribe algo en el chat y abre `https://api.telegram.org/bot<token>/getUpdates` en tu navegador: sale en `chat`, `id` (el de un grupo empieza por `-`).
4. En jighub elige el formato **Telegram**, deja la dirección vacía y rellena el token y el chat.
5. Pulsa **Enviar prueba** y mira el chat.

jighub guarda el token cifrado y no lo vuelve a enseñar; al editar, déjalo vacío para conservarlo. Si se te escapa, revócalo en @BotFather y pon el nuevo.

## La dirección es un secreto

Con la dirección de un canal cualquiera puede escribir en él. Por eso jighub no la vuelve a enseñar: en la lista y en la API se ve solo la máquina (`https://host/…`). Para cambiarla, escribe la nueva; si dejas el campo vacío se conserva la que había. Tampoco queda en el historial de entregas.

## Historial

Cada webhook guarda 30 días de entregas, con la respuesta del destino, y permite reenviar. Tras 5 entregas seguidas que agotan sus reintentos se pausa solo y te avisa. La firma de las entregas JSON está en la [referencia de la API](/api/#webhooks).
