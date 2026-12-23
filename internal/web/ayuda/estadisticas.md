---
titulo: Estadísticas del proyecto
resumen: A qué ritmo entran los cambios, cuántos quedan en verde, cuánto tardan y dónde chocan.
grupo: Conceptos de jig en la web
orden: 19
---

En el proyecto, en **Enjambre**, la pestaña **Estadísticas** (`/{org}/{proyecto}/estadisticas`) muestra los últimos 7, 30 o 90 días del tronco.

## Qué significa cada cifra

- **Entraron**: cambios que entraron en el tronco en ese tiempo.
- **En verde**: los que ya cubre una corrida de pruebas en verde y no se revirtieron.
- **Sin probar**: ni revertidos ni cubiertos todavía por una corrida en verde.
- **Revertidos**: los que se sacaron del tronco.
- **Hasta el verde**: desde que el cambio entró hasta la primera corrida en verde que jighub anotó. Es la mediana: la mitad tardó menos.
- **Choques**: intentos de entrar que no pudieron porque chocaban con otro cambio. Se cuentan desde que jighub los guarda.

Las cifras salen en total, por agente, por persona y por carpeta. Un cambio que toca varias carpetas cuenta en cada una. Las tablas van en **orden alfabético**: describen el trabajo, no clasifican a nadie.

## Quién ve qué

Hace falta poder leer el proyecto. Las cifras por persona y los choques solo las ven los miembros. Quien ocultó su perfil no aparece con su cuenta.

## Cuánto rinde el gasto

En **Gasto de tokens** (enlazado desde aquí), los miembros del proyecto ven lo declarado cruzado con lo que entró: cuántos cambios tienen gasto atribuido, los tokens por cambio (total y mediana), cuántos de ellos se revirtieron y qué parte del gasto no tiene número de cambio, en total, por modelo y por quien lo envió. Se descarga en CSV desde la misma página o con `jh gasto csv {org}/{proyecto}`. Es lo que cada uno envió, no una medida: puede faltar gasto.

## Issues más caros

Los miembros ven los diez issues con más tokens declarados en el periodo, por el número de cambio con que se enviaron, con sus cambios, revertidos, intentos sin éxito y relevos, y cuánto del gasto no se puede atribuir a ningún issue. Un cambio de varios issues cuenta entero en cada uno. Se entra en cada issue para ver su **Cuánto costó**. Lo mismo con `jh estadisticas coste {org}/{proyecto}`.

## Revisión

Solo para miembros, y solo de principal. Dice cuánto de lo que entra lo mira una persona:

- **Vistos antes**: una persona opinó en su propuesta antes de unirla.
- **Vistos después**: una persona lo marcó revisado o puso un reparo ya dentro.
- **Solo por agentes** y **Sin revisar**: ninguna persona lo ha mirado. La revisión de un agente no cuenta como la de una persona, y la del propio autor no cuenta.
- **Hasta la primera revisión**, **Hasta aprobar** y **Hasta unir**: mediana y percentil 90 (9 de cada 10 tardaron eso o menos). En los cambios, desde que entraron; en las propuestas, desde que se abrieron (con el tiempo en borrador). Con 30 o 90 días salen también por semanas.
- **Las que más llevan esperando**: las 20 propuestas abiertas y listas paradas desde hace más, y a quién esperan: el autor (le pidieron cambios), quien tiene una revisión pendiente, la aprobación de una zona, quien la una o, si no es nadie en concreto, alguien que la revise. No depende del periodo.
- **Reglas saltadas**: cambios que entraron sin `check`, los que entraron durante una ventana de congelación, pases de congelación concedidos y esperas de despliegue saltadas.

Van el total y por clase de autor (personas, agentes y sin cuenta enlazada), nunca por persona (la lista de las que esperan sí nombra a quién se espera, como la propia propuesta). Las reversiones y el tiempo en volver a verde están arriba y en Incidentes. Se descarga en CSV desde el mismo panel, con `jh estadisticas revision {org}/{proyecto}` (`--csv`), por la herramienta MCP `review_metrics` o en `GET /api/v1/projects/{org}/{proyecto}/stats/review?days=30`.

## Otros troncos

Desde la página de un tronco, **Estadísticas** enseña los lands por día y las cifras por agente y por persona de lo que entró en él desde que nació. El tiempo en verde, las pruebas, las carpetas y los choques solo se calculan en principal.

## Límites

En un proyecto con mucha actividad solo cuentan los 10 000 movimientos más recientes del tronco, y la pantalla lo avisa. Las cifras pueden llevar hasta un minuto de retraso. Por la API: `GET /api/v1/projects/{org}/{proyecto}/stats?days=30`. Las cifras de los cambios se descargan en CSV desde la propia página, con `jh estadisticas csv {org}/{proyecto}` o añadiendo `format=csv` a esa dirección.

## Tráfico

Quien puede cambiar los ajustes del proyecto tiene, junto a Estadísticas, la página **Tráfico**: cuántas veces se abrieron las páginas del proyecto en los últimos 14 días (en hora UTC). Los demás no la ven.

| Cifra | Qué es |
|---|---|
| Visitas | Páginas web del proyecto que se sirvieron a una persona en un navegador. |
| Visitantes únicos | Cuántos navegadores distintos hubo cada día. La suma de varios días no es el total de personas distintas. |
| Páginas más vistas | Las rutas del proyecto con más visitas, sin lo que va detrás del signo de interrogación. |
| De dónde llegan | El dominio del sitio que tenía el enlace, nunca la página concreta. No sale el de la propia instalación. |

No cuentan la API, lo que entra con un token, los robots evidentes, los refrescos de una página ya abierta ni la propia página de Tráfico. Los clones y sincronizaciones de jig no pasan por jighub y no salen. Las descargas de los archivos de una versión se ven en **Versiones**.

No se guardan la IP, el navegador, cookies ni la cuenta de quien visita. Para contar únicos se usa una huella con una sal que cambia cada día y vive solo en la memoria del servidor. Por eso la cifra es aproximada: tras un reinicio, o con varios servidores, la misma persona puede contar más de una vez.

Las páginas y dominios distintos tienen un tope por día; lo que no cabe sale como «Otras». Las cifras pueden llevar un minuto o dos de retraso. Al traspasar un proyecto, los dominios de procedencia se borran. Quien instala jighub puede apagar el recuento con `JIGHUB_TRAFFIC=off`. Por la API: `GET /api/v1/projects/{org}/{proyecto}/traffic`, con el permiso `project.settings`.
