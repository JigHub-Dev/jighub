---
titulo: Claves filtradas
resumen: Cómo encender la revisión de claves, qué se busca, quién lo ve, qué hacer con un hallazgo y cómo retener un cambio antes de que entre.
grupo: Conceptos de jig en la web
orden: 17
---

jighub puede buscar claves y contraseñas en lo que entra al tronco principal y en su historia. **La revisión viene apagada en todos los proyectos**: la enciende quien quiera usarla. Lo encontrado sale en **Seguridad, Claves** (`/{org}/{proyecto}/claves`), con el tipo, el archivo, la línea, el `@N` y qué hacer. La pestaña le sale a quien mantiene el proyecto; quien solo entra cambios abre esa dirección.

## Encenderla

Quien mantiene el proyecto la enciende en la web con **Encender la revisión de claves**, en esa misma página. También por la API (`PUT /api/v1/projects/{org}/{proyecto}/secrets/settings` con `{"detect": true}`), con `{{terminal}} clave-filtrada ajustes org/proyecto --buscar si` o con la herramienta `set_secret_scanning` de MCP. Por las tres últimas la puede encender y apagar también un agente que tenga los ajustes del proyecto (`project.settings`); la retención (`hold`, `--retener`) la cambia una persona, y con ella encendida un agente no apaga la revisión.

Encendida, anota lo que encuentra y avisa. No detiene ningún cambio: para eso está además **retener**, apagado también. Se apaga en los ajustes de la misma página, y lo ya encontrado sigue anotado.

Con la revisión apagada, jighub no mira lo que entra ni avisa. La historia sí se revisa antes de que más gente vea el proyecto (al hacerlo público, por ejemplo), esté como esté este ajuste.

## Que además no entren

La revisión avisa; para que jig no deje entrar esas cosas, el proyecto lo escribe en `[scan]` de su `jig.toml`. Sin `[scan]` no se frena nada, ni siquiera un `.env`. Para encenderlo, copia esto en `jig.toml` y entra ese cambio:

```toml
[scan]
env = "block"
keys = "block"
```

Cada clase es `off`, `warn` (entra y avisa) o `block` (no entra): `env`, `keys`, `email`, `ip`, `home` y `people`. Lo que `[scan]` no diga queda apagado. Para dejar pasar un archivo, con su razón:

```toml
[[scan.allow]]
class = "keys"
path = "tests/**"
reason = "claves inventadas de las pruebas"
```

Encenderlo no saca lo que ya entró: una clave que entró queda en la historia y hay que cambiarla.

## Qué se busca

- Tokens con formato conocido: AWS, GitHub, GitLab, Stripe en vivo, Slack, Google, Anthropic, OpenAI, npm y los de jighub.
- Claves privadas en formato PEM: la cabecera con su contenido debajo. La cabecera sola no cuenta.
- Contraseñas dentro de una dirección de base de datos de un servidor que no sea de desarrollo.
- Contraseñas y secretos largos escritos entre comillas, o sin ellas en un archivo `.env`.

Son pocas reglas a propósito, para no llenar la lista de falsas alarmas. No encontrar nada **no garantiza** que no haya.

No se miran los binarios, los archivos de más de 1 MiB, `node_modules`, `vendor` ni los archivos de dependencias, tampoco al retener: una clave ahí entra sin aviso. La página dice cuántos se saltaron, y nombra lo que no se pudo revisar.

Con 500 hallazgos abiertos la búsqueda se detiene; al marcar, sigue donde se quedó. Las contraseñas de las carpetas de pruebas, de ejemplos y de la documentación se dan por inventadas. Tampoco cuentan los valores de relleno (con «example», «dummy» o «xxxx», o muy repetidos) ni los tokens escritos a mano, con letras o cifras seguidas en orden.

## Qué hacer con un hallazgo

1. **Cámbiala donde se usa**: en el proveedor, en la base de datos, donde sea. Borrarla del código no basta, porque sigue en la historia.
2. Márcala con **Ya la cambié**.
3. Si no era una clave, márcala con **Es falsa alarma**. El mismo valor no vuelve a avisar.

El aviso llega a quien mantiene el proyecto y a quien escribió la línea (si es un agente, a su responsable).

## Quién la ve

La lista la ve quien puede entrar cambios en el proyecto. En un proyecto público, quien solo lee no la ve. Marcar y cambiar los ajustes es de quien mantiene el proyecto. Por la API, marcar y cambiar la retención piden además ser una persona; encender y apagar la revisión lo hace también un agente con esos ajustes. Si la clave la escribiste tú y hay otra persona que lo mantiene, la marca ella.

jighub no guarda la clave: anota dónde está, y en los tokens con prefijo conocido, el prefijo y los cuatro últimos caracteres. No la manda a ningún proveedor para comprobarla.

En las firmas de símbolos y en los «usos» de un nombre, lo que se reconoce como clave sale tapado. El archivo, el diff y la búsqueda de texto enseñan el código tal cual.

## Al escribir o proponer a mano

Si el `jig.toml` del proyecto no tiene reglas `[scan]`, jighub no pide confirmar ni rechaza nada al escribir, subir o proponer. Con reglas `[scan]` manda lo que digan. Si `jig.toml` no se puede leer, no entran `.env` ni los archivos de claves y jighub pide confirmar lo mismo que se busca en la lista de arriba, con las mismas excepciones, y además un archivo cuyo nombre suele guardar claves (`.env.example` no cuenta por su nombre; su contenido sí se revisa). Al escribir se miran todos los archivos, también los de dependencias. En el editor, al restaurar un archivo, con sugerencias, con parches y al proponer desde un derivado solo se pide por lo nuevo, y cambiar cualquier línea dentro de un bloque de clave privada cuenta como nuevo. Vale en el editor y en la subida de la web, al restaurar un archivo o una carpeta, en el formulario de propuesta (también desde un derivado, aunque allí el cambio ya haya entrado), al aplicar sugerencias, en la API (`allow_secrets`), en MCP y en `jh` (`--permitir-secretos`). No mira lo que entra con `jig`.

## Retener antes de que entre

En los ajustes de la página se puede **retener** los cambios que traigan una clave: no entran, y el mensaje dice en qué archivo y línea está. Si es una falsa alarma, quien mantiene el proyecto la marca y el cambio se puede repetir.

Retiene lo que entra desde jighub: editar, subir y borrar en la web, aplicar sugerencias y unir propuestas.

**No retiene** lo que entra directo con `jig land` (tus agentes o tu terminal) ni desde git (`jig git upload` o un `git push`), porque jig no pregunta a jighub antes de unir. Eso entra al tronco y **solo se avisa después**: la clave ya está en la historia y hay que cambiarla. Lo que jig sí deja fuera es lo que frenen las reglas `[scan]` del proyecto o tu versión de jig: una subida desde git sigue sin esos archivos y los nombra.
