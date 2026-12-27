---
titulo: Usar jighub sin dejar git
resumen: Sigue trabajando en git, sube lo nuevo con una orden y baja con otra lo que se hizo en jighub.
grupo: Empezar
orden: 11
---

Puedes probar jighub sin cambiar cómo trabajas: confirmas en git como siempre y, cuando quieras, subes lo nuevo o bajas lo que entró en jighub. Tu repositorio y tu GitHub o GitLab quedan como están. Hacen falta `git`, `jig` (con `jig login` hecho) y [`{{terminal}}`](/ayuda/terminal), y que tu jighub reciba a `jig` por red.

## Subir

```sh
{{terminal}} subir .
```

La primera vez crea el proyecto en tu espacio personal, privado, con el nombre de la carpeta, y sube la historia de la rama principal (`main` o `master`; para otra, `--rama`). Antes mira los topes: si algo no cabe, no crea nada y dice qué hacer. `--dueno`, `--nombre`, `--visibilidad` y `--rama` cambian lo de por omisión.

Las siguientes veces, la misma orden manda solo las confirmaciones nuevas y dice cuántas, al mismo proyecto y desde la misma rama (queda apuntado dentro de `.git`). Si estás en otra rama, no la sube sin que la nombres con `--rama`. Para que lo haga tu CI sin que nadie se acuerde, mira [Mantener jighub al día desde git](/ayuda/git-al-dia).

Para mirar sin subir nada:

```sh
{{terminal}} subir . --estado
```

Si tienes varios repositorios en una carpeta, `{{terminal}} subir-varios ~/code` enseña qué subiría de cada uno y qué no cabe, sin crear nada; con `--si` los sube todos. Lo cuenta entero la ayuda «Traer un repositorio de tu computadora».

## Bajar lo que se hizo en jighub

```sh
{{terminal}} bajar . --git
```

Sin `--git`, `{{terminal}} bajar CARPETA` no toca git: baja el proyecto a una carpeta de jig, o la pone al día si ya lo es.

Alguien, o un agente, puede haber entrado cambios en jighub. `{{terminal}} bajar --git` los pone como confirmaciones nuevas encima de tu rama, con su autor y su mensaje. No reescribe ninguna confirmación tuya, así que después puedes hacer `git push` a tu GitHub o GitLab como siempre.

No toca nada, y te dice qué hacer, en estos casos:

- **Tienes cambios sin confirmar.** Confírmalos, o apártalos con `git stash push` y recupéralos con `git stash pop`.
- **Los dos cambiasteis las mismas líneas.** Dice en qué archivos y da el `git cherry-pick -x` para juntarlo a mano. Deja la opción `-x`: con ella `{{terminal}}` sabe que ese cambio ya está en jighub.
- **Estás en otra rama** que la que subiste.

`{{terminal}} bajar . --git --estado` solo dice qué hay nuevo en cada lado. Para hacerlo, deja la historia de jighub en `jighub/main` (`git log jighub/main`) sin mover tus ramas. Hace falta git 2.38 o posterior.

## Si los dos lados avanzaron

`{{terminal}} subir` no fuerza nada: enseña qué hay nuevo en cada lado. Primero se baja y después se sube:

```sh
{{terminal}} bajar . --git
{{terminal}} subir .
```

Al subir, tus confirmaciones entran en jighub encima de lo que ya había, con su mensaje. Tu repositorio no cambia. Si resolviste algún choque a mano y ya no encajan una a una, entran juntas como un solo cambio, y la orden lo dice.

## Sacar la historia en git

`jig --server DIRECCION --project PROYECTO git export CARPETA` deja en esa carpeta un repositorio git con el tronco principal, una confirmación por cada cambio. Repetirlo solo añade lo nuevo. Con `--push REMOTO` además lo envía a otro git con tus credenciales, sin forzar.

Si prefieres que el proyecto lo envíe solo, mira [Enviar el código a otro git](/ayuda/espejo-saliente).

## Lo que no se puede

- jighub no es un servidor git: no puedes hacer `git push` ni `git clone` contra su dirección.
- Nada es automático desde tu lado: lo que envíes a GitHub no llega a jighub hasta que repitas `{{terminal}} subir`, y lo de jighub no llega a tu git hasta que hagas `{{terminal}} bajar --git`.
- No se sobrescribe historia. Si rehaces confirmaciones que ya subiste, la subida se rechaza.
- Sube una rama, al tronco principal. Las etiquetas de git no viajan con el código. Donde se puede migrar desde GitHub, sus etiquetas llegan al traer las versiones.
- Cada fusión entra como un solo cambio.
- Los identificadores de `git export` no son los tuyos: en jighub la historia empieza en el proyecto vacío. Por eso se usa `{{terminal}} bajar --git` y no `git pull` ni `git merge` con esa historia.
- Los submódulos se omiten (al bajar, los tuyos no se tocan). De Git LFS solo llegan los punteros.
- Un proyecto que exige revisión no admite subidas de historia.
- Las pull requests y los issues no vienen con el código. Más en [De GitHub a jighub](/ayuda/de-github-a-jighub).
