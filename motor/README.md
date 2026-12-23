# motor: `jighubd`

El servidor que guarda los proyectos de jighub. El motor del tronco es la biblioteca de [jig](https://github.com/commonriskpro/jig), abierta solo para alojar: no crea carpetas de trabajo ni ejecuta comandos de ningún proyecto, que se prueban en runners. La red (personas, tokens, cuotas y avisos) está en `jighubd/src/net`. Licencia Apache-2.0, como el resto de jighub.

Ocupa el sitio de `jigd`: mismo hogar, socket, `jigd.toml` y argumentos (salvo `--dash`). `jighubd --version` imprime `jig @N`.

## Pendiente antes de poder compilarlo sin nada más

`Cargo.toml` nombra la etiqueta `243` de jig, que todavía no trae la biblioteca separada. Cuando salga la versión que la trae:

1. Poner su etiqueta en las cuatro líneas `jig-*` de `Cargo.toml`.
2. Compilar una vez sin `[patch]` y guardar el `Cargo.lock` en el proyecto.
3. `motor/comprobar.sh` debe pasar sin avisos.

## Compilar y probar mientras tanto

Con una exportación de jig fuera del proyecto:

```bash
jig export --project jig @294 /tmp/jig-294
motor/con-jig.sh /tmp/jig-294 build -j 3 --release
motor/con-jig.sh /tmp/jig-294 test -j 3 -- --test-threads=3
```

Con la versión ya publicada, basta `cargo build -j 3 --release --locked` dentro de `motor/`.

## Lo que aún no hace

- `health` no trae las secciones de red (topes cerca de llenarse, entradas de `[[net.limits.identity]]` que no casan, reloj atrasado): el motor de jig no deja que este programa las rellene.
- Un proyecto creado por el socket local nace con `server_exec` encendido; por la red, apagado. Aquí no ejecuta nada, pero cuenta si se vuelve a un `jigd` con `host_only = false`.
