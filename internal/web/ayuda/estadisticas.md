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

## Límites

En un proyecto con mucha actividad solo cuentan los 10 000 movimientos más recientes del tronco, y la pantalla lo avisa. Las cifras pueden llevar hasta un minuto de retraso. Por la API: `GET /api/v1/projects/{org}/{proyecto}/stats?days=30`.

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
