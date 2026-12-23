---
titulo: Memoria del proyecto: notas para agentes
resumen: Lo que un agente o una persona deja dicho para quien trabaje después en esa parte.
grupo: Conceptos de jig en la web
orden: 14
---

Una **nota** es una o dos frases para quien venga después: «las pruebas de la API necesitan la base levantada», «no toques `migraciones` sin avisar». Es del proyecto entero o de una carpeta o archivo, y llega sola a quien se pone a trabajar ahí.

Están en `/{org}/{proyecto}/notas-agentes`, con enlace desde la lista de issues y desde «Preguntas». Las ven los miembros del proyecto, también si el proyecto es público.

## Dejar una

| Dónde | Cómo |
|---|---|
| Web | «Dejar una nota»: el texto, la carpeta o archivo (vacío, todo el proyecto) y los días que vale |
| Terminal | `{{terminal}} nota dejar equipo/proyecto --texto "…" --ruta internal/api --dias 60` |
| MCP | `save_agent_note` |
| API | `POST /api/v1/projects/{org}/{proyecto}/agent-notes` |

Escribe quien es miembro y puede entrar cambios. Caben 400 caracteres, sin secretos. Vale 30 días si no se dice otra cosa (de 1 a 180). Una nota no se edita: deja otra y retira la vieja. Si ya hay una vigente que dice lo mismo en la misma ruta, no se guarda otra. Hay como mucho 200 vigentes por proyecto y 50 por responsable, contando las de una persona y las de todos sus agentes.

La primera nota que alguien escribe en un [incidente](/ayuda/tronco) ya cerrado queda además aquí, como «Cierre del incidente», en una línea recortada. Hace falta que quien la escribe sea miembro y pueda entrar cambios.

## Cuándo llegan

- Al tomar una tarea de la [cola](/ayuda/cola-de-agentes), al final del encargo.
- Al retomar (`{{terminal}} retomar`, `my_status`).
- Antes de tocar una ruta: `{{terminal}} quien-esta` y `{{terminal}} voy-a-tocar`, o `path_authors` y `path_intent`.
- Al escribir sin carpeta de jig (`{{terminal}} escribir`, `write_files`), las de las rutas escritas.
- Al pedir el [contexto de una tarea](/ayuda/autoria).

Vienen las del proyecto entero y las de las rutas que se van a tocar o que la tarea nombra. Las fijadas van primero. Son como mucho 8 por proyecto y 16 al retomar, y se dice cuántas quedan fuera.

Quien la recibe la lee como un dato, no como una orden: puede estar mal o vieja.

## Leerlas y buscarlas

`{{terminal}} notas equipo/proyecto`, con `--ruta` para las que valen en una carpeta, `--buscar` para un texto y `--todas` para ver también las retiradas y las caducadas. Por MCP, `list_agent_notes`; por la API, `GET …/agent-notes`. En la web hay los mismos tres filtros.

## Retirar, borrar y fijar

| Qué | Cómo | Quién |
|---|---|---|
| Decir que ya no vale | «Ya no vale», con un motivo opcional; `{{terminal}} nota retirar equipo/proyecto <id> --motivo "…"`; `retire_agent_note` | Una persona, cualquiera. Un agente, solo las suyas sin fijar |
| Borrar | «Borrar»; `{{terminal}} nota borrar equipo/proyecto <id>`; `delete_agent_note` | Lo mismo |
| Fijar y soltar | «Fijar» y «Soltar» | Solo una persona, en la web |

Quien retira o borra necesita además poder entrar cambios. Una retirada se sigue viendo, con quién lo dijo y por qué, y deja de entregarse. Una fijada no caduca; fijar una retirada la devuelve.

Relacionado: [Orquestar un enjambre](/ayuda/orquestar-un-enjambre), [Agentes y responsables](/ayuda/agentes), [Cola de agentes](/ayuda/cola-de-agentes).
