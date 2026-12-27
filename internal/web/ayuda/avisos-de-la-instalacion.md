---
titulo: Comprobaciones y avisos de la instalación
resumen: Qué vigila jighub de su propia instalación, dónde se ve y cómo llega el aviso cuando algo falla.
grupo: Empezar
orden: 22
---

Para quien administra la instalación. jighub se mira a sí mismo cada minuto y avisa solo cuando algo sigue mal.

## Qué mira

| Qué | Cuándo avisa |
|---|---|
| Base de datos y jigd | 5 minutos sin responder |
| Cola de trabajos | 5 minutos parada, con trabajos esperando más de 30, o con una pasada periódica de los agentes (atascos, preguntas vencidas, issues que se repiten, correo, tareas en runners, CI) sin terminar pasado su plazo, de 30 a 60 minutos |
| Trabajos descartados | alguno agotó sus intentos en las últimas 24 horas |
| Base de vulnerabilidades (OSV) | algún ecosistema no se pudo actualizar durante 2 horas; en Administración se ve desde el primer fallo, con su motivo |
| Índice del código | algún cambio no se pudo indexar en las últimas 24 horas; el resto sigue al día |
| Respaldo | el último completo tiene más de 26 horas, falló el último intento, la restauración de prueba o la copia fuera de la máquina |
| Sitio para respaldos | el respaldo dice que se le acaba |
| Código guardado | jig encontró en el último día algo guardado que está dañado, al leerlo o al copiar un proyecto, o un proyecto que no abre |
| Disco | ocupado al 80 % |
| Memoria | menos del 5 % libre durante 10 minutos (solo en Linux) |
| Certificado (el de jighub, el de jigd y el de los sitios) | le quedan menos de 14 días, venció o no es de ese nombre |
| Correo saliente | 3 envíos seguidos o más fallidos durante 10 minutos |

Cada comprobación dice **Bien**, **Mal** o **Sin dato**. «Sin dato» es que desde dentro no se puede saber (por ejemplo, el
certificado cuando el servidor no llega a su propia dirección): nunca avisa.

Lo que sale **Mal** dice además si afecta ya a quien usa la instalación, qué hacer (la página, el ajuste o la orden) y si se
arregla solo.

## Elegir qué avisa y a quién

De fábrica avisa de todo, por correo a quien administra (hasta tres cuentas) y por el webhook. Cada comprobación se cambia
por separado: se le quita el correo o el webhook, se elige quién de la administración recibe su correo (hasta diez) o se
silencia un tiempo (90 días como mucho). Silenciada no sale por ningún canal; al acabar el silencio, si sigue mal, vuelve a
avisar. El vigilante del servidor (`JIGHUB_ALERT_EMAIL`, instalación sin Docker) también calla por correo lo que aquí se
silencia o se deja sin correo; escribe siempre a su única dirección, así que no mira a quién se eligió, y que jighub no
conteste lo dice siempre.

- En la web: **Administración**, «Elegir qué avisa y a quién».
- En la terminal: `jh instalacion alertas`, y `jh instalacion alertas poner disco --para ana,beto --silenciar 24`.
  `jh instalacion alertas quitar disco` vuelve a lo de fábrica.
- En el servidor: `jighub admin alertas`, con las mismas opciones.
- Para agentes: `instance_alerts` y `set_instance_alert`; en la API, `GET /api/v1/instance/alerts` y `PUT` o `DELETE
  /api/v1/instance/alerts/{key}`.

Claves: `base`, `jigd`, `cola`, `trabajos`, `vulnerabilidades`, `indice`, `respaldo_atrasado`, `respaldo_fallido`, `respaldo_sitio`, `danado`, `disco`,
`memoria`, `certificado`, `certificado_jigd`, `certificado_sitios` y `correo`. Para verlo o cambiarlo hace falta administrar la instalación y,
con un token, `instance.manage`. Cada cambio queda en la auditoría.

## Dónde se ve

En **Administración**, en «Comprobaciones». También con `jh instalacion salud`, con la herramienta MCP `instance_health` y con
`GET /api/v1/instance/health`. Hace falta ser la persona que administra la instalación, con un token sin recortar.

## Cómo llega el aviso

- **Correo** a quien administra, si la instalación tiene correo saliente.
- **Webhook**, si se define `JIGHUB_ALERT_WEBHOOK_URL`: un `POST` con `text`, `title` y `key`. Vale un canal de Slack o de
  Mattermost. Es lo que queda cuando falla el correo. Se prueba en el servidor con `jighub admin comprobar --webhook`.

Un problema avisa una vez y, mientras siga igual, una vez por semana. Cuando se arregla llega otro aviso que dice que vuelve
a estar bien (menos para el correo saliente, los trabajos descartados y los cambios sin indexar). Si se arregla y vuelve, avisa otra vez pasado un día
(una hora para jigd y la cola). Los avisos no llevan datos de personas ni nombres de proyectos.

jighub no puede avisar de que él mismo está apagado. Vigila `/salud` desde otra máquina o define `JIGHUB_HEARTBEAT_URL` con
la dirección de un monitor de latidos (healthchecks.io y parecidos): jighub la pide cada minuto y, si deja de llegar, avisa
el monitor.
