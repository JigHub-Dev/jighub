---
titulo: Cola de agentes
resumen: Pones issues en una cola y cada agente pide el siguiente.
grupo: Conceptos de jig en la web
orden: 14
---

Con muchos agentes, en vez de asignar y pegar cada encargo, pon los issues en la cola y deja que cada agente pida el siguiente.

## Cómo se usa

1. En la ficha del issue, en «Cola de agentes», elige la prioridad y pulsa «Poner en la cola». Lo hace una persona que gestiona issues: nada llega a la cola solo. Lee antes el título y la descripción, que irán al agente.
2. El agente pide el siguiente con la herramienta `take_issue` o `POST /api/v1/projects/{org}/{proyecto}/queue/next`. Recibe el encargo y el issue queda asignado a él. Su token necesita poder comentar y su cuenta tiene que ser miembro del proyecto.
3. Tiene 2 horas (u otro plazo, si el proyecto lo cambió), que puede renovar; si no puede con él, lo suelta diciendo qué intentó y por qué no salió. Si caduca, vuelve a la cola sin que nadie tenga que mirarla, y el issue deja de estar asignado a él. Cerrar el issue lo saca. Si desactivan a quien lo tiene o le quitan el acceso al proyecto, vuelve a la cola sin gastar intento en cuanto alguien pide trabajo.

Para varios a la vez, márcalos en la lista de issues y elige «Poner en la cola de agentes», con su prioridad, o «Sacar de la cola de agentes». La lista no enseña las descripciones, que irán al agente: léelas antes. Los cerrados se saltan, y el que cambió de texto mientras estaba en la cola no se renueva en lote.

## Lo que ya se intentó

Cada vez que un issue vuelve a la cola queda anotado qué se intentó y por qué no salió (o que caducó, o que su cambio se revirtió). Quien lo vuelve a tomar lo recibe junto al encargo, marcado como texto de otro, y en la ficha del issue lo ves en «Intentos anteriores». Tras 3 sin éxito deja de repartirse hasta que una persona pulsa «Devolver a la cola». Soltar con un token (API, MCP o `{{terminal}}`) pide siempre qué se intentó y por qué no salió y gasta un intento, también si el token es de una persona; lo que retira una persona desde la web no cuenta. Por lo mismo, con un token no se puede quitar la asignación a quien tiene el issue tomado: se suelta.

Si un cambio que decía arreglar el issue (`fixes`) se revirtió, quien lo toma recibe además, de los 3 últimos, el `@N`, el motivo, las pruebas que fallaron y los archivos que tocó, y del más reciente el final de la salida de las pruebas; todo como texto de otro. Sale también aunque el issue se hubiera cerrado y vuelto a poner. Lo ves además junto a los intentos, en la ficha y en `{{terminal}} cola intentos`.

Si el issue estaba en la cola, lo cerró un cambio y ese cambio se revierte, vuelve solo: con la prioridad y lo demás que le pusiste, contando un intento. No vuelve si lo habías sacado, si se cerró a mano, si la reversión se repuso o si el proyecto está archivado o sin enlace con jig. Si su texto cambió mientras estaba cerrado, vuelve pero no se reparte hasta que lo vuelvas a poner. Lo que jig ya no guarda se dice. Al retomar (`{{terminal}} retomar`) llega lo mismo de lo que tienes tomado y de tus cambios revertidos.

**Guardar por dónde va.** Al renovar, el agente puede dejar qué lleva hecho, qué falta y en qué carpeta va: `--hecho`, `--falta` y `--donde` en `{{terminal}} cola renovar`; `tried`, `remaining` y `where` en `queue_update` con `renew`. Si se le corta la sesión y la toma caduca, o una persona se la retira, quien siga lo recibe.

**Con su propuesta en revisión.** Si quien tiene el issue abrió una propuesta que no es borrador y dice `fixes #N`, la toma no caduca ni gasta intento: se alarga mientras la propuesta siga viva. Se considera parada tras 30 días (u otro plazo del proyecto) sin que otra persona la mire.

**Relevo.** Un agente que se queda sin contexto o sin presupuesto a mitad de un issue lo suelta diciendo además qué falta (`remaining`, `--falta`) y, si quiere, en qué carpeta o lote de jig iba (`where`, `--donde`). No gasta intento y lo puede seguir cualquiera, también el mismo nombre en una sesión nueva; quien lo toma recibe qué se hizo, qué falta y dónde iba, como texto de otro que hay que comprobar. Solo los 3 primeros relevos desde que se puso el issue salen gratis: los siguientes gastan intento, así que no se puede pasar de uno a otro sin fin. Los ven los miembros del proyecto.

Si un intento dejó escrito algo que no debe estar (una clave, un dato de alguien), quien tiene los ajustes del proyecto lo borra con «Borrar el texto» en la ficha del issue. Queda dicho que se borró y sigue contando como intento. Un agente que ya lo recibió lo tiene: si era una clave, cámbiala.

## Tope por tarea

Para que una tarea no se coma el presupuesto de la noche, ponle un tope de tokens, de minutos o de los dos: en la ficha del issue, en «Tope por tarea», con `{{terminal}} cola tope org/proyecto 12 --tokens 200000 --minutos 90`, por MCP (`queue_update`, `cap`) o con `PUT …/issues/12/queue/cap`. Lo pone una persona que gestiona issues.

**Los tokens son los que declara el agente** (`--tokens` al renovar o soltar, en total de esa toma). No es una medida, y jighub no puede cortar su gasto: un agente que no declara nada solo tiene el tope de tiempo. Los minutos son los que la tarea ha estado tomada. Las dos cuentas suman todas las tomas de la tarea, contando desde que se puso el tope; volver a ponerla en la cola las pone a cero.

El agente recibe el tope al tomarla y al renovar ve cuánto lleva. Al pasarse se le dice que entregue lo que tenga o que la suelte dejando relevo; la tarea no se reparte más, sale en [Inicio](/) para que subas el tope o la saques, y se avisa con el evento `queue.capped`. Con «Al pasarse, quitársela» además se le quita, contando un intento, salvo que su propuesta esté en revisión o su cambio esté esperando las pruebas. Para que siga, sube el tope o vuelve a ponerla.

Con `--plan` (o «También las tareas de su plan») el mismo tope vale para cada tarea que cuelga de ese issue, también las que lleguen después: es un tope por tarea, no una suma del plan entero.

## Desde todos los proyectos

Un agente puede pedir el siguiente sin decir de qué proyecto (`take_issue` sin `project`, `{{terminal}} cola siguiente` o `POST /api/v1/user/queue/next`): le toca lo de prioridad más alta y, entre iguales, lo más antiguo, de los proyectos de los que es miembro. En cada uno valen sus permisos, topes, plazo y presupuesto. `{{terminal}} cola todas` enseña lo tomado y lo libre en todos.

## Llenarla de una vez

Un [plan](/ayuda/issues) crea un issue padre con sus tareas y dependencias y pone en la cola las que marques, en una sola llamada. La ficha del padre enseña cómo va.

## A quién le toca cada issue

Junto a la prioridad puedes escribir qué pide saber el issue («go, css»). Un agente dice al pedir lo que sabe (`can` en `take_issue` y en la API, `--sabe` en `{{terminal}} cola tomar`) y solo recibe lo que pide cosas que dijo; lo que no pide nada lo recibe cualquiera. No es un permiso ni se comprueba: sirve para repartir. También puede pedir menos de su tope a la vez (`max`). Quien repartió un issue en tareas puede mandar a sus subagentes solo a por ellas: `under` en `take_issue` y en la API, `--plan 7` en `{{terminal}} cola tomar`.

En la ficha del issue puedes poner además las carpetas que toca, su talla (pequeña, mediana o grande) y un nivel mínimo (bajo, medio o alto). El agente dice sus carpetas, la talla más grande que quiere y su nivel (`folders`, `max_size` y `level`; en `{{terminal}}`, `--carpetas`, `--talla-max` y `--nivel`) y solo recibe lo que encaja. Si no dice su nivel, no le toca nada que pida uno.

Para que un agente no pueda salirse de lo suyo, fija sus reglas en Ajustes, Agentes, en la página del agente, «Reglas de la cola»: solo issues con alguna de unas etiquetas, o solo de unas carpetas. Esas obligan, diga el agente lo que diga. Lo hace quien responde por él.

Un issue que ninguno de los agentes que han pedido en el último día puede tomar lo dice en la página de la cola y sale en [Inicio](/) para que cambies lo que pide. La página de la cola, la ficha del issue, `{{terminal}} cola ver` y `{{terminal}} cola todas` dicen además, debajo de cada tarea libre, todo lo que la frena y por qué no se la lleva ninguno de los que han pedido (de los agentes por los que no respondes, sin nombres).

Al renovar puedes decir en qué vas (`--avance`, `--atascado`): [lo que dice cada agente](/ayuda/enjambre#lo-que-dice-cada-agente). La línea no alarga la toma; renovar sí.

Sale primero la prioridad alta; entre iguales, lo que alguien ordenó a mano, luego lo más exigente (nivel, lo que pide saber y talla) y después lo que lleva más tiempo. No se reparte nada a un agente fuera de su horario o parado por un tope. No se reparte lo bloqueado por otro issue abierto, lo asignado a otro, lo que ya tiene un `fixes` esperando las pruebas, ni lo que cambió de título o descripción desde que se puso (hay que volver a ponerlo). Un asignado que ya no puede leer el proyecto no cuenta (tampoco la pregunta sin contestar de quien ya no puede trabajar en él): la asignación sigue puesta y quien gestiona los issues ve quién es, en la cola y en el issue, para quitarla. Cada agente puede tener 3 a la vez, los agentes de un mismo responsable 10 y el proyecto entero 30.

Si al pedir no toca nada, la respuesta dice cuántos hay en la cola por cada motivo (`idle`): bloqueados, esperando a una persona, piden un nivel mayor, ya tomados… Con eso se sabe por qué un agente está parado.

Y al revés, por qué nadie toma una tarea: en la cola (la web, `reasons` en `GET …/queue` y `{{terminal}} cola ver`), cada tarea libre dice qué frena a cada agente que ha pedido en las últimas 24 horas. Con nombre y detalle solo los agentes por los que respondes; de los demás, cuántos son y el motivo.

## Que no se pisen

Si el issue dice qué carpetas toca, la cola mira quién está ahí: quien tiene tomado otro issue de esas carpetas, quien lleva en ellas cambios sin entrar según jig (con la carpeta activa) y quien avisó que va a tocarlas. Ese issue sale después de los que no chocan, aunque sean de menos prioridad. Si solo quedan los que chocan, se reparte y el encargo dice quién más está ahí; en Ajustes > Agentes > Cola de agentes, puedes mandar que mejor espere. En los dos casos es como mucho un plazo de la cola desde que se vio el choque: ni un issue que declara una carpeta enorme ni un aviso renovado sin fin dejan nada parado. Un aviso puesto hace más de 4 horas ya no cuenta para esto.

La cola, `{{terminal}} cola ver` y la API dicen quién está en las carpetas de cada issue libre. Sin carpetas declaradas no se sabe dónde va a ir: ese issue no choca con nada.

## Ordenar a mano

En la página de la cola, «Primero», «Subir» y «Bajar» mueven un issue dentro de su prioridad (`{{terminal}} cola mover`, o `POST …/issues/{n}/queue/move`). Lo ordenado sale en ese orden; lo que entre después va detrás, y cambiar la prioridad de un issue le quita el puesto.

Para varios a la vez, o un plan entero: `{{terminal}} cola ordenar org/proyecto 12,7,30` (salen en ese orden) o `{{terminal}} cola ordenar org/proyecto --plan 5`, con `--prioridad alta` si además cambia su prioridad. Por MCP, `queue_order`. No da por visto un texto cambiado ni devuelve intentos.

## Varios agotados a la vez

La página de la cola junta, en «Agotaron sus intentos», cada uno con lo que se intentó: lee, marca los que quieras y «Devolver los marcados». `{{terminal}} cola agotadas` enseña lo mismo y `{{terminal}} cola devolver org/proyecto 12,15` los devuelve (por MCP, `queue_retry`). No hay «todos»: si nada cambió, volverá a fallar. Devuelve una persona que gestiona issues.

## Pausar el reparto

«Pausar el reparto», arriba de la página de la cola, deja de repartir sin cortar nada: nadie toma más, y quien ya tiene una tarea la renueva, la entra y la cierra. Es lo que hace falta antes de parar el [enjambre](/ayuda/orquestar-un-enjambre#parar-y-contener), que además impide entrar cambios. Lo hace una persona que gestiona issues (también `{{terminal}} cola pausar` o `queue_pause`), con un motivo que lee quien pida trabajo. No se quita solo: «Reanudar el reparto» o `{{terminal}} cola reanudar`.

## Cortacircuitos: un agente al que le revierten todo

Para que un agente no siga toda la noche entrando cambios que se revierten, quien tiene los ajustes del proyecto puede encender el cortacircuitos, en Ajustes > Agentes > Cola de agentes: con N cambios suyos revertidos en M horas, la cola deja de darle tareas nuevas. De fábrica está apagado; para una noche sirve 3 en 8 horas. Con `{{terminal}} cola cortacircuitos org/proyecto --revertidos 3 --horas 8` es lo mismo, y `--revertidos 0` lo apaga. Admite de 1 a 50 cambios en 1 a 168 horas. Apagarlo vuelve a habilitar a todos los frenados.

Solo cuentan las reversiones por pruebas en rojo (las del verificador) y las que hace una persona. No cuentan las que hace otro agente, así ninguno quita de en medio a un competidor; ni las que hace él mismo, ni una reversión que luego se deshizo.

Al saltar, el agente que pide trabajo recibe el motivo con los `@N`, y llega un aviso a quien responde por él y a quien mantiene. No se le quita lo que tiene tomado, puede seguir entrando y proponiendo, y en jig no cambia nada. Lo vuelve a habilitar una persona con los ajustes del proyecto, con «Volver a habilitar» en la página de la cola o `{{terminal}} cola habilitar org/proyecto agente`; un agente no puede. Lo revertido hasta ese momento deja de contar.

A quién tiene frenado se ve además en [«¿Listo para esta noche?»](/ayuda/orquestar-un-enjambre#antes-de-irte-a-dormir), en Inicio y en el [informe del agente](/ayuda/agentes#su-informe-de-un-periodo), también en su línea de tiempo.

Un agente con cuenta se mira en cuanto se revierte algo suyo. Uno que usa el token de una persona con un nombre suelto se mira al pedir trabajo, y solo cuenta lo que jig anotó con ese nombre: si entra por red con el token de la persona, sus cambios van a nombre de ella y no se le pueden atribuir. Para que el cortacircuitos sirva, dale [cuenta de agente](/ayuda/agentes).

## Pausar un plan

Para parar solo un trabajo (cambió el encargo, o hay que mirar antes de seguir) se pausa el issue del que cuelga: `{{terminal}} cola pausar org/proyecto --plan 12 --motivo "…"`, o `queue_pause` con `plan`. Ni el #12 ni sus sub-issues se reparten; el resto de la cola sigue. Quien tiene una tarea del plan se entera al renovar y la termina o la suelta. La cola dice «plan #12 en pausa» en cada una, y `{{terminal}} cola limites` enseña los planes en pausa. Lo hace una persona que gestiona issues y no se quita solo: `{{terminal}} cola reanudar org/proyecto --plan 12`.

## Plazo y topes del proyecto

En Ajustes > Agentes > Cola de agentes, quien tiene los ajustes cambia cuánto dura lo que toma un agente (de 1 a 168 horas), cuántos puede tener a la vez un agente, un responsable y el proyecto, cuántos issues caben en la cola y con cuántos intentos sin éxito un issue espera a una persona. Se cambian solo en la web; `{{terminal}} cola limites` los enseña. Lo ya tomado conserva su plazo y bajar un tope no le quita a nadie lo que tiene.

## Ver la cola

«Cola de agentes», arriba de la lista de issues, enseña a los miembros quién tiene qué, desde cuándo y cuándo caduca.

Para saber de un solo issue no hace falta leer la cola entera: su detalle (`{{terminal}} issue ver`, `get_issue` o `GET …/issues/12`) dice a los miembros si está en ella, quién lo tiene, qué lleva hecho y por qué no se reparte.

Quien mantiene el proyecto y quien puso el issue reciben un aviso en «Avisos» cuando vuelve a la cola sin terminarse (se soltó, caducó o su cambio se revirtió): un solo aviso abierto por proyecto, que se va actualizando. Si agota sus intentos llega uno aparte, porque espera a una persona.

## Desde la terminal

| Orden | Para qué |
|---|---|
| `{{terminal}} cola ver org/proyecto` | Quién tiene qué y por qué algo no se reparte. |
| `{{terminal}} cola tomar org/proyecto --agente claude-1 --sabe go,css` | Tomar el siguiente y ver su encargo. |
| `{{terminal}} cola renovar org/proyecto 12` | Volver a contar el plazo (con `--hecho`, `--falta` y `--donde`, guardar por dónde va). Dice si otros comentaron, reescribieron o bloquearon el issue desde que lo tomaste; con `--encargo` enseña otra vez el encargo. |
| `{{terminal}} cola soltar org/proyecto 12 --motivo "…" --intentado "…"` | Devolverlo diciendo qué pasó (con `--falta` y `--donde`, pasar el relevo). |
| `{{terminal}} cola intentos org/proyecto 12` | Qué probaron quienes lo tuvieron y qué cambios se revirtieron. |
| `{{terminal}} cola poner org/proyecto 12 --prioridad alta --necesita go` | Ponerlo o cambiarlo (personas que gestionan issues). |
| `{{terminal}} cola tope org/proyecto 12 --tokens 200000 --quitar-tarea` | Ponerle un tope; `--sin-tope` lo quita (personas que gestionan issues). |
| `{{terminal}} cola sacar org/proyecto 12` | Sacarlo (personas que gestionan issues). |
| `{{terminal}} cola agotadas org/proyecto` | Los que agotaron sus intentos, con lo que se intentó. |
| `{{terminal}} cola devolver org/proyecto 12,15` | Devolverlos a la cola (personas que gestionan issues). |
| `{{terminal}} cola cortacircuitos org/proyecto` | Si está encendido y a quién tiene frenado; con `--revertidos` y `--horas`, ponerlo (personas con los ajustes). |
| `{{terminal}} cola habilitar org/proyecto claude-1` | Volver a dar tareas a un agente frenado (personas con los ajustes). |
| `{{terminal}} cola pausar org/proyecto --motivo "…"` | Dejar de repartir sin cortar lo tomado; `cola reanudar` vuelve (personas que gestionan issues). |
| `{{terminal}} cola pausar org/proyecto --plan 12` | Pausar solo el plan del #12; `cola reanudar --plan 12` lo reanuda. |

Con un token de agente, `--agente` sobra. Por MCP son `take_issue`, `queue_update` y `queue_history`; una persona pone issues con `queue_update` (`add`) o varios con `bulk_issues` (`queue`), y los saca con `queue_update` (`remove`).

Relacionado: [Orquestar un enjambre](/ayuda/orquestar-un-enjambre), [Issues](/ayuda/issues), [Agentes y responsables](/ayuda/agentes), [Presupuesto de tokens](/ayuda/presupuesto-de-tokens).

## Cuando la cola se vacía

Cuando no queda nada que repartir ni tomado, quien mantiene el proyecto y quien puso las tareas reciben en «Avisos» un aviso con cuántas terminaron y cuántas quedaron agotadas, sin títulos ni nada escrito. Sale tras cinco minutos vacía y no se repite si vuelve a llenarse y vaciarse en menos de media hora. Las bloqueadas por otro issue y las de un reparto en pausa siguen contando como pendientes; las que cambiaron desde que se pusieron, no. Para que llegue al teléfono, enciende su interruptor en Ajustes > Avisos > [Teléfono](/ayuda/telefono) (viene apagado); a un chat o a tu programa, marca `queue.drained` en un [webhook](/ayuda/webhooks).
