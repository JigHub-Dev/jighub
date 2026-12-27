---
titulo: Llevarse los datos de una organización
resumen: Miembros, equipos, accesos, reglas y etiquetas en un archivo, y cómo llevarse además cada proyecto.
grupo: Cuentas y permisos
orden: 42
---

Los dueños pueden descargar en un JSON lo que es de la organización y no de un proyecto.

## Descargarlo

- **En la web:** en la organización, **General > Proyectos**, «Descargar los datos de la organización». Antes te pide confirmar que eres tú.
- **Con jh:** `jh org exportar mi-organizacion` (`--en carpeta`, `--secciones miembros,equipos`). Al aprobar la terminal (`jh entrar`) marca «Descargar los datos de tus organizaciones».
- **API:** `GET /api/v1/orgs/{org}/export`, con un token que lleve `org.export`.
- **Agentes:** la herramienta `export_organization`. Sin secciones dice cuántas filas tiene cada una.

Un agente puede hacerlo si su token lleva `org.export`, trabaja en la organización y quien responde por él es dueño.

## Qué trae

Datos de la organización, miembros, agentes suyos, equipos (con su reparto de revisiones), lista de proyectos con sus propiedades, quién tiene qué acceso a cada uno, roles propios, cargos, el tope de los agentes, si se exige aprobar tokens, las reglas de grupos del SSO (grupo, papel y equipo; nada de la conexión ni sus secretos), reglas, ajustes de los proyectos nuevos, propiedades, tipos de issue, etiquetas, referencias automáticas, dominios, redes permitidas, webhooks (solo el servidor de destino), colecciones, el anuncio, los enlaces, la presentación para miembros, los límites de interacción, las cuentas bloqueadas con su motivo y lo oculto o retirado de la organización con sus apelaciones, sin nombres.

Cada sección trae como mucho 20.000 filas; lo recortado se nombra en `recortado`.

## Qué no trae

Correos, contraseñas, tokens, llaves, secretos, direcciones completas de webhooks, facturación y auditoría (se descarga desde **Seguridad > Auditoría**, en los ajustes de la organización).

El código, los issues, las propuestas, la wiki, las discusiones y las versiones van en la exportación de cada proyecto: `jh proyecto exportar org/proyecto`, o en Ajustes > Espacio y borrado > Archivar, traspasar o borrar, «Exportar el proyecto».

Para llevarte todos de una vez: `jh org exportar-proyectos mi-organizacion --en carpeta`. Baja un zip por proyecto, de uno en uno; si se corta, repítela y sigue donde quedó. Al aprobar la terminal marca también el permiso de exportar proyectos.

## Mudarla a otra instalación

Vale en los dos sentidos, de la nube a una instalación propia y al revés.

1. En la de origen: `jh org exportar mi-organizacion --en mudanza` y `jh org exportar-proyectos mi-organizacion --en mudanza`.
   Si quieres la historia del código, pide ese proyecto en la web marcando la casilla y deja el zip en la carpeta con el nombre
   `proyecto-mi-organizacion-<proyecto>.zip`. Sin ella viaja la última versión de cada proyecto.
2. En la de destino, crea la organización en la web, entra con `jh entrar <dirección>` y entra también con `jig login` para
   subir el código.
3. `jh org importar mudanza mi-organizacion` dice qué haría. Con `--si` lo hace.

Monta la página de la organización, propiedades, referencias automáticas, equipos, ajustes de los proyectos nuevos y el
anuncio; y de cada proyecto, creado privado, el código, los issues con su conversación, la wiki con sus imágenes, las discusiones (con el autor como texto), los temas,
las propiedades y las secciones. Del `ajustes.json` de cada proyecto monta además la revisión de propuestas, los ajustes de troncos, los marcadores protegidos y las referencias automáticas: nunca afloja ni pisa lo que ya haya en el destino, y lo que no monta lo lista para hacerlo a mano. Los proyectos que ya existan no se tocan sin `--completar`, que sirve para seguir una
importación que quedó a medias.

Las versiones se montan si el zip del proyecto lleva la historia del código: cada una en el `@N` de aquí que guarda lo mismo, con sus notas, adjuntos (se comprueba su suma), la marca de preliminar y, si estaba retirada, su motivo. No salen webhooks ni avisos, no se pisa la que ya exista y una programada queda en borrador. Publicar así pide, además de poder entrar cambios, poder cambiar los ajustes del proyecto; sin eso quedan en borrador. Las de un tronco de versión y las que no cuadren con la historia se listan para hacerlas a mano.

El reparto de revisiones de cada equipo se pone solo donde no haya ninguno; si allí ya reparte de otra forma, se deja y se dice. No cambia quién puede revisar, aprobar ni unir.

No rehace miembros ni accesos (invita a la gente; con `--cuentas archivo`, una línea `origen=destino` por persona, las suma a
sus equipos), webhooks, secretos, etiquetas y tipos de la organización, roles propios, colecciones, dominios,
ni propuestas: al terminar lista lo que queda a mano y todo sigue en los archivos que bajaste. Los
issues entran como de la instalación de origen, sin firmar con cuentas de aquí.
