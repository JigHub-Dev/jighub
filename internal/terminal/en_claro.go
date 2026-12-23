package terminal

import "jighub/internal/enclaro"

// Los códigos del servidor dichos en español (internal/enclaro). Con --json salen como llegan.

// enClaro dice en masculino un código conocido; lo demás sale como llegó, limpio.
func enClaro(s string) string { return linea(enclaro.M(s)) }

// enClaraF es enClaro para lo femenino (propuesta, discusión, versión, tarea...).
func enClaraF(s string) string { return linea(enclaro.F(s)) }

// enClaroRol es el rol de un listado: el valor que se escribe y su nombre.
func enClaroRol(s string) string { return linea(enclaro.Rol(s)) }

// enClaroVisibilidad es la visibilidad: el valor que se escribe y su nombre.
func enClaroVisibilidad(s string) string { return linea(enclaro.Visibilidad(s)) }
