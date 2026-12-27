---
titulo: Enviar el código a GitHub, GitLab u otro git
resumen: Cada cambio del tronco llega solo a un repositorio tuyo, para que sigan funcionando tus despliegues e integraciones.
grupo: Conceptos de jig en la web
orden: 18
---

Si tus despliegues (Vercel, Netlify), tus acciones u otras integraciones miran un repositorio git, el proyecto puede enviarle cada cambio que entra en el tronco principal. Está en **Ajustes del proyecto > Publicar > Avanzado > Envío a git**. Si no ves esa pestaña, tu instalación no lo admite. En una instalación propia viene encendido; en la nube, apagado. Quien instala lo cambia con `JIGHUB_GIT_PUSH_MIRROR`.

**El código sale de esta instalación.** Se copia el tronco entero, con su historia, y en el destino mandan los permisos de allí. Por eso solo lo configura un dueño del proyecto, confirmando que es esa persona, y queda en la auditoría.

## Cómo se configura

1. Crea en el destino un repositorio **vacío**.
2. Pega su dirección y la rama (por ejemplo `main`).
3. Da la credencial, con permiso de escritura:
   - por `https`, un token de acceso limitado a ese repositorio. Se guarda cifrado y no se vuelve a enseñar;
   - por `ssh`, la llave de despliegue del proyecto: la página te da la clave pública, la pegas en el destino permitiendo escribir y pulsas «Reintentar». GitHub admite cada llave en un solo repositorio: si el proyecto ya la usa en otro (por el espejo entrante), envía por `https`.

No sirven direcciones de la red interna ni `http`, salvo que quien administra la instalación lo permita (la misma regla que para los webhooks).

## Qué se envía

Una confirmación por cambio (`@N`), con su autor y su motivo, en la rama que elegiste. El envío sale como mucho un minuto después de que el cambio entre. La página dice el último `@N` enviado y el último error.

Cada versión que se publica del tronco principal deja además en el destino una etiqueta git con su nombre, en la confirmación de su `@N`. Allí solo se ven el nombre y esa confirmación: ni las notas ni los archivos de la versión. Una versión recién publicada llega como mucho un minuto después.

**Las versiones ya publicadas no se etiquetan solas**, porque en el destino una etiqueta puede publicar un paquete o desplegar. Se etiquetan solas las que publiques desde que configuras el envío (en un envío que ya tenías, desde que jighub admite etiquetas). Para las anteriores, elige «También las ya publicadas» al configurarlo, o pulsa después «Etiquetar las anteriores» en la página del envío; lo hace quien puede configurarlo.

Las etiquetas **nunca se pisan**. Si el destino ya tiene una con ese nombre en otra confirmación, la página del envío dice cuál y por qué: bórrala allí y pulsa «Reintentar» si quieres la de aquí.

No salen los borradores, las versiones retiradas (la etiqueta que ya se puso se queda) ni las versiones cortadas en otro tronco, que no se envía.

## Cuándo se para

jighub **nunca fuerza** el envío. Se para, lo dice en la página y avisa a quien lo configuró si:

- el destino tiene confirmaciones que jighub no envió (alguien confirmó allí, o no estaba vacío). Usa otro repositorio u otra rama, o deja la rama como estaba, y reintenta;
- la credencial no deja escribir, o el destino rechaza el envío (rama protegida, su freno de claves);
- la historia lleva archivos que `[export] private` del `jig.toml` marca (ahora o cuando entraron), o incumple las reglas de la instalación sobre lo que puede salir del proyecto: entonces no sale nada. Como se envía la historia, quitar el archivo o la lista después puede no bastar;
- la historia del proyecto se rehízo y ya no continúa lo que está en el destino. Borra allí la rama y reintenta, o configura el envío hacia otro repositorio u otra rama;
- la historia pesa más de lo que admite la instalación, o el destino no admite un archivo o un envío tan grande (GitHub no pasa de 100 MB por archivo; como va la historia entera, borrar el archivo después no basta);
- las reglas de la organización lo prohíben;
- quien lo configuró deja de poder ajustar el proyecto, o el proyecto se desenlaza de jig.

Un fallo de red, un disco lleno (aquí o en el destino) o una rama ocupada se reintentan solos, cada vez más tarde, hasta una vez por hora, aunque no haya cambios nuevos. Al tercer fallo seguido se avisa a quien lo configuró.

## Apagarlo

Quien mantiene el proyecto puede reintentar y apagar, pero no cambiar el destino ni el token.

«Apagar el envío» borra el destino y el token. Al borrar el proyecto o traspasarlo también se borran. Lo ya enviado sigue en el destino: retira allí el token o la llave si no los vas a usar.

La [API](/ayuda/api) deja ver el estado, pedir un envío y apagarlo; encenderlo es siempre desde la web. Desde la terminal, `jh envio-git ver org/proyecto` (y por MCP, `push_mirror`) dice lo mismo que la página: el último envío, el fallo, cuándo se reintenta y qué etiquetas de versión no se pusieron y por qué. Lo ve quien ve la página.
