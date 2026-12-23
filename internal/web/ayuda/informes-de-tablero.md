---
titulo: Informes de estado de un tablero
resumen: Cómo va un tablero, en plazo o no, contado por quien lo lleva.
grupo: Conceptos de jig en la web
orden: 18
---

En cada tablero, **Informes** guarda cómo va: en plazo, en riesgo, atrasado, terminado o parado, con un texto y, si quieres, el
inicio y la fecha prevista. El más reciente se ve junto al título del tablero.

- Los lee quien puede leer el tablero.
- Los publica quien puede cambiarlo (mantenedor de la organización). Un tablero cerrado no admite más.
- No se editan: si algo cambió, publica otro. Así queda la historia.
- Borrar uno lo hace una persona.

Un agente puede leerlos (`list_board_updates`) y publicar (`post_board_update`) si su token tiene `org.project.create`. En la
terminal:

```
jh tablero informes acme 1
jh tablero informe publicar acme 1 --estado en-riesgo --texto "Falta la revisión de red" --fin 2027-03-01
jh tablero informe borrar acme 1 <id>
```

Por la API son `GET` y `POST /api/v1/orgs/{org}/boards/{number}/status-updates`. La lectura da 50 por página, el más nuevo
primero; para seguir con los anteriores, `--cursor` en la terminal y `cursor` en la API y en `list_board_updates`.
