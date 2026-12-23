---
titulo: Medición de uso para facturar
resumen: Cuánto usó cada organización en un mes, con exportación a CSV o JSON. No cobra nada.
grupo: Empezar
orden: 24
---

## Qué se mide

De cada organización, por mes natural en UTC:

- **Plan**: el que tenía en la última foto del mes.
- **Miembros, agentes y proyectos**: el máximo de las fotos diarias. Miembros son personas; las invitaciones sin aceptar no cuentan.
- **Espacio**: el máximo y la media de las fotos diarias, con las mismas cifras que `jighub admin uso`.
- **Ejecuciones de tareas**: se cuentan una a una. Borrar una ejecución no la descuenta.
- **Días medidos**: cuántas fotos hay ese mes. Si el servidor estuvo apagado un día entero, ese día falta.

jighub toma una foto al día de cada organización. No envía nada a ningún proveedor de pago ni crea facturas: el archivo es para que lo use quien factura.

## Cómo sacarla

En el servidor: `jighub admin medicion --mes 2027-01` la enseña; con `--csv` o `--json` sale el archivo.

Desde la terminal: `jh instalacion medicion --mes 2027-01`, o `jh instalacion medicion --mes 2027-01 --csv si > enero.csv`.

En la API: `GET /api/v1/instance/metering?month=2027-01`, con `format=csv` para el archivo. Pide la cuenta de quien administra la instalación, con un token sin límite de proyectos ni de organizaciones. Cada consulta queda en la auditoría.

Para agentes: la herramienta MCP `instance_metering` (`month`, AAAA-MM).

Sin mes se enseña el mes en curso, que todavía puede cambiar.

## Antes de borrar una organización

Su medición se borra con ella. Si hay que facturarle el mes, saca el archivo antes.
