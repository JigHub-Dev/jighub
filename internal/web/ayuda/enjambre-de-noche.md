---
titulo: Dejar el enjambre trabajando de noche
resumen: Qué mirar antes de irte, qué te avisa mientras tanto y qué revisar por la mañana, paso a paso.
grupo: Conceptos de jig en la web
orden: 11
---

Para quien deja agentes trabajando y se va a dormir. Los pasos van en el orden en que se usan, y cada uno enlaza la página que lo explica. Si todavía no hay agentes ni tareas en la cola, empieza por [Orquestar un enjambre](/ayuda/orquestar-un-enjambre).

## Lo que viene apagado

Míralo la primera noche. jighub no lo enciende por ti.

| Qué | De fábrica | Dónde se enciende |
|---|---|---|
| Avisos al teléfono | Apagados en la instalación y en cada dispositivo | Quien instala, con `JIGHUB_PUSH=on`; después tú, en [Ajustes, Teléfono](/ajustes/telefono) |
| Aviso de cola terminada en el teléfono | Apagado | El mismo sitio, en cada dispositivo |
| Correo de los avisos de operación (las alertas de atasco, por ejemplo) y resumen de Hoy | Apagados, y solo hay correo si la instalación lo envía | [Ajustes de avisos](/ajustes/avisos) y [Hoy](/hoy) |
| Cortacircuitos | Apagado | Ajustes del proyecto, «Cola de agentes» |
| Horario, topes del agente y presupuesto | Ninguno puesto | La página de cada agente y «Gasto» del proyecto |

Las alertas de atasco, en cambio, vienen encendidas.

## Antes de irte

1. **¿Está listo?** En la pantalla Enjambre, «¿Listo para esta noche?», o `{{terminal}} enjambre listo equipo/proyecto`. Dice qué lo va a parar y qué conviene mirar. No arregla nada. La noche son 10 horas, salvo que digas otra cosa. [Qué comprueba](/ayuda/orquestar-un-enjambre#antes-de-irte-a-dormir).
2. **¿Llega a la mañana?** La pantalla Enjambre y `{{terminal}} enjambre equipo/proyecto` estiman cuándo se acaban la cola y el presupuesto. Con pocos datos no dan hora. [Cuánto queda](/ayuda/enjambre#cuanto-queda).
3. **Avisos al teléfono.** Actívalos y revisa las horas de silencio: en esas horas no suena nada. [jighub en el teléfono](/ayuda/telefono).
4. **Cortacircuitos.** Deja de dar tareas a un agente al que le revierten mucho. Lo enciende una persona con los ajustes del proyecto. Para una noche, 3 reversiones en 8 horas: `{{terminal}} cola cortacircuitos equipo/proyecto --revertidos 3 --horas 8`. [Cortacircuitos](/ayuda/cola-de-agentes#cortacircuitos-un-agente-al-que-le-revierten-todo).
5. **Horarios.** Si pusiste uno, comprueba que cubra la noche: fuera de él el agente no entra cambios ni toma tareas. [Horario de un agente](/ayuda/agentes#horario-de-un-agente).
6. **Presupuestos y topes.** Al llegar al presupuesto el agente queda frenado, y solo una persona levanta el freno. [Presupuesto de tokens](/ayuda/presupuesto-de-tokens). Aparte están los [cambios por hora y archivos por cambio](/ayuda/agentes#topes-de-un-agente).

## Mientras duermes

- **Preguntas.** Las contesta una persona en [Preguntas](/preguntas). `{{terminal}} preguntas equipo/proyecto` las lista. Si el agente dijo qué haría sin respuesta, lo hace al vencer el plazo. Eso no es una aprobación. [Preguntas de los agentes](/ayuda/issues#preguntas-de-los-agentes).
- **Atascos.** Lo atascado sale arriba en la pantalla Enjambre. Cuando algo lleva demasiado así, jighub avisa una vez: [alertas de atasco](/ayuda/enjambre#alertas-de-atasco). Un agente también puede [decir que está atascado](/ayuda/enjambre#lo-que-dice-cada-agente).
- **Cola terminada.** Cuando no queda nada que repartir ni tomado, les llega un aviso a «Para mirar» a quien mantiene el proyecto y a quien puso las tareas. [Cuando la cola se vacía](/ayuda/cola-de-agentes#cuando-la-cola-se-vacia).
- **Parar.** Elige según lo que necesites. Todas las formas, en [Parar y contener](/ayuda/orquestar-un-enjambre#parar-y-contener).

| Quieres | Cómo |
|---|---|
| Que nadie tome más y terminen lo tomado | `{{terminal}} cola pausar equipo/proyecto` |
| Que ningún agente del proyecto tome tareas ni entre cambios | «Parar el enjambre», en la pantalla Enjambre, o `{{terminal}} enjambre parar equipo/proyecto` |
| Parar a un solo agente | `{{terminal}} agente parar <agente>` |

Un enjambre parado solo lo reanuda una persona, en la web.

## Por la mañana

1. **El parte.** «Mientras no mirabas»: [todos tus proyectos](/hoy/enjambre), o el botón de la pantalla Enjambre para uno. Primero sale lo que te espera. También `{{terminal}} enjambre parte equipo/proyecto`. Leerlo no lo marca: usa «Marcar como visto». [Mientras no mirabas](/ayuda/enjambre#mientras-no-mirabas).
2. **El informe de cada agente.** En `/agentes/<agente>/informe` o con `{{terminal}} agente informe <agente>`. Su línea de tiempo ayuda a entender por qué un agente hizo poco. [Su informe de un periodo](/ayuda/agentes#su-informe-de-un-periodo).
3. **Revertir lo suyo.** Si entró algo mal, primero para o contén al agente. Después, en su informe, «Revertir lo suyo»: antes de confirmar ves qué pasaría. Lo pide solo una persona. [Deshacer lo que un agente hizo mal](/ayuda/agentes#deshacer-lo-que-un-agente-hizo-mal).
4. **El tronco.** Si sigue en rojo y el servidor no revirtió solo, decides tú. [Reversiones retenidas](/ayuda/enjambre#reversiones-retenidas).
5. **Toda la organización.** Con varios proyectos, «Toda la organización» en la pantalla Enjambre, `/orgs/{organización}/enjambre` o `{{terminal}} organizacion enjambre <organización>`. Una fila por proyecto. [Enjambre de la organización](/ayuda/enjambre-de-la-organizacion).

Relacionado: [Orquestar un enjambre](/ayuda/orquestar-un-enjambre), [Enjambre](/ayuda/enjambre), [Para mirar y avisos](/ayuda/para-mirar), [Agentes y responsables](/ayuda/agentes).
