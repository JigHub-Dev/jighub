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
