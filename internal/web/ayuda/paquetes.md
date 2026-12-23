---
titulo: Paquetes
resumen: Publicar e instalar paquetes npm y archivos desde un proyecto.
grupo: Conceptos de jig en la web
orden: 17
---

Un proyecto publica **paquetes** y otros los instalan. Hay dos formatos: npm y archivos sueltos. El nombre lleva la organización (`@organización/nombre`) y cada versión dice de qué proyecto y de qué `@N` salió.

Los de un proyecto están en **Tronco, Paquetes**. Los de toda la organización, en su pestaña **Paquetes**.

## Las órdenes de tu instalación

`jh paquete como organizacion/proyecto` escribe lo que hay que copiar para publicar e instalar, con la dirección de esta instalación, y dice si tu token puede publicar. Por MCP, `list_packages` con `how=true`. `jh paquete ver` y `get_package` dan además la orden para instalar la última versión.

## El token

Crea un token en tus ajustes, en Tokens. Para instalar basta **Instalar paquetes**; para publicar hace falta **Publicar y retirar paquetes**. Un token que solo lee nunca publica, y el de land tampoco. Guárdalo en la variable `JIGHUB_TOKEN`, no en un archivo del proyecto.

## Publicar desde CI

No guardes ningún token en la CI. En la identidad de CI del proyecto crea una política con el permiso **Publicar y retirar paquetes** y, en el trabajo, cambia su identidad por un token que vive minutos. Es el ejemplo que da la propia política, con una línea más, `audience`:

```
TOKEN=$(curl -sSf https://tu-jighub/oauth/token \
  -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
  -d subject_token_type=urn:ietf:params:oauth:token-type:jwt \
  -d audience=https://tu-jighub/registry \
  -d jighub_org=organizacion -d jighub_project=mi-proyecto \
  --data-urlencode "subject_token=$OIDC" | jq -r .access_token)
export JIGHUB_TOKEN=$TOKEN
```

Ese token solo sirve para los paquetes de ese proyecto, y solo publica si la política lo permite.

## npm

En `.npmrc` (cambia la dirección y la organización):

```
@organizacion:registry=https://tu-jighub/registry/npm/
//tu-jighub/registry/npm/:_authToken=${JIGHUB_TOKEN}
```

En `package.json`:

```
{ "name": "@organizacion/mi-paquete", "version": "1.0.0",
  "jighub": { "project": "mi-proyecto" } }
```

Después, `npm publish`, `npm install @organizacion/mi-paquete` y `npm dist-tag`. Sin `"jighub"`, vale un `repository` que apunte al proyecto, o que el paquete se llame como él. Con `"tx": 12` dentro de `"jighub"` dices de qué cambio sale; si no, se anota la punta del momento de publicar.

## Archivos

```
curl -f -X PUT -H "Authorization: Bearer $JIGHUB_TOKEN" --data-binary @app.tar.gz \
  "https://tu-jighub/registry/generic/organizacion/proyecto/nombre/1.0.0/app.tar.gz?tx=12"
```

Cada versión lleva un archivo. Con la cabecera `X-Checksum-Sha256` jighub comprueba que llegó entero.

Para llevarte los de un proyecto: `jh paquete bajar organizacion/proyecto --en carpeta` baja el archivo de cada versión vigente, comprueba su SHA-256 y los deja en `formato/nombre/versión/`. Repetirla solo baja lo que falta. Con `--paquete nombre`, solo ese; con `--version 1.2.0` (o una etiqueta, como `latest`), solo esa.

## Versiones

Una versión publicada **no se sobrescribe**. Quien mantiene el proyecto puede **retirarla**: se borra el archivo y queda la marca de que ese número ya se usó, para siempre. También puede pedir que se conserven solo las últimas; las que tienen etiqueta no se tocan.

**Lo que quita un agente no se borra: va a la papelera del proyecto.** La versión deja de ofrecerse (`latest` pasa a otra y npm la marca como desaconsejada), pero quien la nombra por su número o su etiqueta la sigue bajando, y el número sigue gastado. Se restaura con `jh quitado` (o la API y MCP); eliminarla para siempre es de una persona. 
**Publicar tampoco borra.** Con un tope de versiones, las que sobran al publicar van a esa misma papelera, publique un agente o una persona. Se restauran igual, y con una etiqueta se quedan; sin ella, la siguiente publicación las vuelve a mandar allí. Mientras están en la papelera siguen ocupando espacio.

Al guardar el número de versiones a conservar, las que sobren en ese momento se borran para siempre si lo hace una persona; si lo baja un agente, van a la papelera. Por eso, con el número que fijó una persona, un agente no puede quitar ni mover una etiqueta si con eso una versión quedaría fuera del tope.

Con npm: `npm unpublish @organizacion/mi-paquete@1.0.0`. Para archivos: `DELETE` sobre la dirección sin el nombre del archivo.

## Quién los ve

Los mismos que ven el proyecto. Si el proyecto es privado, a quien no puede verlo se le responde como si el paquete no existiera.

Si la administración de la instalación cierra un proyecto (por moderación o al suspender su cuenta), sus paquetes no se sirven ni se aceptan, tampoco a sus miembros.
