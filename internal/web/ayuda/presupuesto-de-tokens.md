---
titulo: Presupuesto de tokens
resumen: Cómo se anota el gasto, cómo se le pone un tope y qué pasa al llegar.
grupo: Conceptos de jig en la web
orden: 14
---

La página «Gasto de tokens» de un proyecto (`/{org}/{proyecto}/gasto`) suma lo que cada persona o agente ha enviado. En su apartado «Presupuesto» se pone un tope a ese gasto.

## Anotar el gasto

jighub no mide nada: cuenta solo lo que alguien le envía, y enviarlo es voluntario.

- `{{terminal}} gasto importar org/proyecto` lee los registros de Claude Code de las carpetas del proyecto y enseña las cifras. No manda nada hasta que repites con `--enviar`, y solo salen el día, el modelo y las cifras.
- `{{terminal}} gasto anotar org/proyecto --clave K --modelo M --entrada N --salida N` anota unas cifras a mano. Repetir la clave las reemplaza.
- Un agente usa la herramienta `report_token_usage` de `/mcp`.

Quien lo envió puede borrarlo con `{{terminal}} gasto borrar org/proyecto`.

## Poner un presupuesto

Lo pone, lo cambia y lo quita una persona con permiso de ajustes del proyecto, en la web. No hay orden de `{{terminal}}`, ruta de la API ni herramienta de MCP para escribirlo.

- Puede haber uno para todo el proyecto y uno por agente.
- El periodo es por día, por semana (desde el lunes) o por mes natural, siempre en UTC.
- Cuentan entrada, salida y caché leída y escrita, sin distinguirlas y sin costes en dinero.
- El del proyecto suma lo de personas y agentes. El de un agente, lo que envió su cuenta.
- Cerca del tope (al 80 % si no dices otra cifra) llega un aviso a quien mantiene el proyecto y, en el de un agente, a quien responde por él.

## Al llegar al tope

El agente queda **frenado**: no toma tareas de la cola, no propone, no entra cambios ni lanza tareas. Leer, comentar y preguntar siguen igual. El del proyecto frena a todos sus agentes; el de un agente, solo a él. A las personas no las frena.

El freno **solo lo levanta una persona** con permiso de ajustes, en la misma página. No se va al empezar otro periodo, ni por subir el presupuesto, ni por borrar o rebajar lo enviado. Si lo levantas sin haber subido el presupuesto, lo gastado hasta ese momento deja de contar en ese periodo. Quitar el presupuesto quita su freno.

## Cuánto queda

El agente lo mira antes de empezar algo largo: `{{terminal}} gasto presupuesto org/proyecto`, la herramienta `get_token_budget` o `GET /api/v1/projects/{org}/{proyecto}/token-budget`.

El gasto por persona, agente y modelo, el de cada `@N` y los presupuestos los ven solo los miembros del proyecto. En un proyecto público, quien no lo es ve el total del periodo y el freno que le alcance.

## Lo que no frena

Es un freno **cooperativo**: el gasto lo declara la misma máquina que gasta, así que no alcanza a quien no lo envía. Tampoco frena lo que entra desde la máquina donde corre `jig`, ni lo que un agente haga con el token de una persona, y un permiso para `jig` ya dado dura hasta 5 minutos.

Relacionado: [Agentes y responsables](/ayuda/agentes), [Cola de agentes](/ayuda/cola-de-agentes).
