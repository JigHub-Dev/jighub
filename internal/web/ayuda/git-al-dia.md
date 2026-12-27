---
titulo: Mantener jighub al día desde git
resumen: Que tu CI, o tu propio «git push», suban a jighub lo nuevo sin que nadie se acuerde.
grupo: Empezar
orden: 12
---

Si sigues trabajando en git, jighub se pone al día con `{{terminal}} subir` (ver [Usar jighub sin dejar git](/ayuda/usar-sin-dejar-git)). Aquí están las recetas para que lo haga tu propio `git push` o tu CI. jighub no se conecta a tu repositorio ni ejecuta nada tuyo: todo sale de la máquina que sube.

## Desde tu máquina, con cada git push

Lo más corto si subes tú: ya subido el repositorio una vez con `{{terminal}} subir .`,

```sh
{{terminal}} gancho instalar
```

Desde entonces, cada `git push` a un remoto con nombre deja en segundo plano un `{{terminal}} subir` de la rama que subiste, con tu sesión de `{{terminal}}` y de `jig`. `{{terminal}} gancho quitar` lo quita.

- El push no espera ni falla por esto. La subida empieza cuando tu copia ve la rama en el remoto (hasta 10 minutos): si git rechaza el push, no se sube nada.
- Lo que pase queda en `.git/jighub/gancho.log`. Si la subida falla (por ejemplo, porque en jighub hay cambios que tu rama no tiene), el siguiente `git push` lo avisa.
- Es un gancho `pre-push` de ese repositorio en esa máquina: no viaja con él, y cada persona instala el suyo.
- No pisa un `pre-push` que ya tengas, ni escribe en la carpeta de `core.hooksPath` (husky y parecidos): en los dos casos te da la línea para añadirla tú.
- Mezclar en la web de tu servidor de git no pasa por tu máquina: para eso, el CI.

## Con tu CI: antes, una vez

1. **El proyecto.** Súbelo una vez con `{{terminal}} subir .` desde tu máquina, o créalo en [Nuevo proyecto](/nuevo) marcando **Voy a subir un repositorio que ya tengo**. El CI no crea proyectos: así un nombre mal escrito falla en vez de crear otro.
2. **Un agente para el CI**, en [Ajustes, Agentes](/ajustes/agentes) o en **Agentes > Agentes** de la organización, con rol de contribuidor en ese proyecto. Ver [Agentes y responsables](/ayuda/agentes).
3. **Un token de ese agente**, desde su página, con `project.read` y `project.land` y limitado a ese proyecto. Se enseña una sola vez: guárdalo como secreto del CI. Vence (30 días si no dices otra cosa, 90 como mucho): jighub avisa antes, y hay que cambiar el secreto.

No hace falta `{{terminal}} entrar` ni `jig login` en el CI, ni aprobar nada en el navegador en cada corrida.

## GitHub Actions

Guarda el token en el secreto `JIGHUB_TOKEN` del repositorio y pon este archivo en `.github/workflows/jighub.yml`:

```yaml
name: jighub
on:
  push:
    branches: [main]
concurrency:
  group: jighub
jobs:
  subir:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: Instalar jig y {{terminal}}
        run: |
          curl -fsSL https://jighub.ejemplo.com/install.sh | sh
          curl -fsSL https://jighub.ejemplo.com/jh/install.sh | sh
      - name: Subir a jighub
        env:
          JH_SERVIDOR: https://jighub.ejemplo.com
          JH_TOKEN: ${{ secrets.JIGHUB_TOKEN }}
        run: |
          "$HOME/.local/bin/{{terminal}}" subir . --ci --dueno mi-organizacion --nombre mi-proyecto --rama main
```

`fetch-depth: 0` hace falta: con un clon superficial no se puede subir.

## GitLab CI

En Settings, CI/CD, Variables, crea `JH_TOKEN` con el token, oculta (masked) y protegida. Luego añade a `.gitlab-ci.yml`:

```yaml
jighub:
  image: debian:stable-slim
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  resource_group: jighub
  variables:
    GIT_DEPTH: "0"
    JH_SERVIDOR: https://jighub.ejemplo.com
  before_script:
    - apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git
    - curl -fsSL https://jighub.ejemplo.com/install.sh | sh
    - curl -fsSL https://jighub.ejemplo.com/jh/install.sh | sh
  script:
    - git checkout -B "$CI_COMMIT_BRANCH"
    - '"$HOME/.local/bin/{{terminal}}" subir . --ci --dueno mi-organizacion --nombre mi-proyecto --rama "$CI_COMMIT_BRANCH"'
```

GitLab deja el repositorio sin ninguna rama puesta: por eso el `git checkout -B`.

## Otro CI

Cambia `jighub.ejemplo.com`, la organización y el proyecto por los tuyos. Los dos instaladores solo responden si tu instalación reparte `jig` y `{{terminal}}`; si no, instálalos en la imagen del CI de otra forma (`{{terminal}}` se compila con Go, ver [jighub desde la terminal](/ayuda/terminal)). Hace falta además `git` 2.31 o posterior.

- `--ci` pide `--dueno`, `--nombre` y el servidor (`--servidor` o la variable `JH_SERVIDOR`).
- El token va en `JH_TOKEN`, o en un archivo cuya ruta esté en `JH_TOKEN_FILE`. No hay opción para escribirlo en la orden.
- `{{terminal}}` no lo imprime ni lo guarda, y ni `git` ni `jig` lo reciben. A `jig` le da un token de 5 minutos, solo para ese proyecto y atado a una clave que se borra al terminar.
- No pregunta nada. `--json` da el resultado como datos y `--estado` solo mira, sin subir.

## Cómo termina

| Salida | Qué pasó |
|---|---|
| 0 | Subido, o no había nada que subir |
| 2 | La orden está mal escrita o le falta el destino o el servidor |
| 3 | No hay token, o venció o se revocó |
| 4 | El agente o su token no pueden subir a ese proyecto (también si el proyecto exige revisión) |
| 5 | El proyecto no existe o el token no lo ve |
| 6 | Choca: hay cambios hechos en jighub que tu rama no tiene y tú traes otros, el proyecto tiene otro contenido u otra visibilidad |
| 7 | No cabe en los topes, o `jig` rechazó la subida |
| 8 | El servidor o la red |
| 1 | Otro fallo, como que falte `jig` |

Con un 6, alguien tiene que juntar las dos historias desde su máquina: `{{terminal}} bajar . --git`, `git push` y la siguiente corrida sube. No se fuerza nada.

Mientras el proyecto está vacío, si es interno o público hay que decirlo: `--visibilidad internal` o `--visibilidad public`.
