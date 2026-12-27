---
titulo: Contribuciones de tu organización
resumen: Cuánto hizo cada miembro y cada agente en un periodo, por proyecto y con descarga en CSV.
grupo: Cuentas y permisos
orden: 25
---

## Dónde está

En la organización, **Entrar y seguridad > Auditoría**, enlace **Contribuciones** (`/orgs/{organización}/contribuciones`). Se elige el periodo (7, 30 o 90 días, o dos fechas) y, si hace falta, un proyecto.

La ven los dueños de la organización y quien lleve la seguridad, igual que la [auditoría](/ayuda/seguridad-de-organizacion).

## Qué se cuenta

De cada miembro y de cada agente, en los proyectos de la organización que puedes leer:

- **Cambios** del tronco principal que siguen en él. Los revertidos salen aparte y no suman.
- **Propuestas** abiertas y unidas.
- **Revisiones** de cambios y de propuestas.
- **Issues** abiertos y los cerrados a mano. El que se cierra con un cambio ya cuenta como cambio.
- **Comentarios**. Los ocultos por moderación y los borrados no cuentan.
- **Ejecuciones** de tareas y comprobaciones que anotó.
- **Tokens** que la cuenta dijo haber gastado. Anotarlos es voluntario, así que un cero no quiere decir que no gastara.

Un cambio cuenta para una cuenta cuando jighub sabe de quién es (ver [autoría](/ayuda/autoria)).

Las cuentas van por orden alfabético, primero las personas. No es una clasificación, y las cifras no miden por sí solas lo que vale el trabajo de nadie.

## Qué no sale

- Nada de fuera de la organización: ni lo que un miembro hace en otras, ni lo suyo en proyectos propios.
- Nadie que no sea de ella: colaboradores externos, gente que pasa a abrir un issue y quien ya salió.
- Los agentes de un miembro que no han hecho nada en la organización.

## Desde la terminal, la API y un agente

- `jh organizacion contribuciones acme --dias 30`, con `--desde`, `--hasta` y `--proyecto`.
- `jh organizacion contribuciones acme --csv > contribuciones.csv`: una fila por cuenta y proyecto.
- API: `GET /api/v1/orgs/{org}/contributions` (`days`, `since`, `until`, `project`, `format=csv`).
- MCP: `org_contributions`.

Un token o un agente necesita el permiso **`org.audit.read`** marcado y no estar limitado a una lista de proyectos. Los proyectos privados piden además poder leerlos (`project.read`).
