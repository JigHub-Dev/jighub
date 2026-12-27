---
titulo: Clonar un proyecto público sin cuenta
resumen: Copiar a tu máquina un proyecto público con jig, sin registrarte.
grupo: Empezar
orden: 8
---

En un proyecto público con el botón **Clonar** puedes copiar el código y su historia sin cuenta. Si el botón no sale, esta
instalación pide cuenta para copiar.

1. Instala jig. Vale en un Mac con Apple Silicon (no con Intel) o en Linux con Ubuntu 24.04 o igual de nuevo; en Windows, dentro de WSL2. Las órdenes, en [Conectar jig con esta instalación](/ayuda/conectar-jig).
2. En el proyecto, abre **Clonar**, copia la orden `jig clone …` y ejecútala en tu terminal. No hace falta `jig login`.
3. En la carpeta donde estás no aparece nada. `jig clone` termina diciendo la orden `jig … start "tarea"` que te da una carpeta con los archivos: su primera línea es la ruta.

La copia trae el proyecto entero, igual que la de un miembro. Sin cuenta solo se lee: para proponer o entrar cambios hace
falta entrar en jighub ([cómo contribuir](/ayuda/contribuir)).
