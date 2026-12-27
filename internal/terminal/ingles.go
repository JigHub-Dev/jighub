package terminal

// La ayuda y la salida normal de jh están escritas en español; a quien no tiene el sistema en español se le dicen en inglés.
// Se cambia la forma de cada frase antes de rellenarla: lo que viene de los datos no se toca. Los nombres de las órdenes, sus
// opciones, los valores que aceptan y las claves de --json son los mismos en los dos idiomas.

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	salidaIngles = map[string]string{} // la frase en español, tal como está en la orden
	ayudaIngles  = map[string]string{} // por la ruta de la orden
)

// enIngles apunta las frases de un archivo, cada una en inglés y en español.
func enIngles(pares [][2]string) {
	for _, f := range pares {
		salidaIngles[f[1]] = f[0]
	}
}

func ayudasEnIngles(m map[string]string) { maps.Copy(ayudaIngles, m) }

// tr es la frase en el idioma de quien llama; sin pareja en inglés sale como está.
func (p *peticion) tr(es string) string {
	if p.ingles {
		if en, ok := salidaIngles[es]; ok {
			return en
		}
	}
	return es
}

// enIdioma traduce al imprimirlo lo que se arma en español lejos de quien lo dice (avisos de «jh subir»), con las formas de
// errores_ingles.go.
func (p *peticion) enIdioma(s string) string {
	if p.ingles {
		return errorEnIngles(s)
	}
	return s
}

// enUnidad traduce una cantidad con su unidad («30 días») o la frase que dice que no hay tope.
func (p *peticion) enUnidad(s string) string {
	n, unidad, hay := strings.Cut(s, " ")
	if _, err := strconv.Atoi(n); hay && err == nil {
		return n + " " + p.tr(unidad)
	}
	return p.tr(s)
}

// ayudaDeOrden es la ayuda de la orden en el idioma de quien llama.
func (p *peticion) ayudaDeOrden(o orden) string {
	if p.ingles {
		if en, ok := ayudaIngles[o.ruta]; ok {
			if strings.HasSuffix(o.ayuda, ayudaAvance) {
				en += p.tr(ayudaAvance)
			}
			return en
		}
	}
	return o.ayuda
}

// enSuIdioma es la orden con lo que se enseña de ella en el idioma de quien llama.
func (p *peticion) enSuIdioma(o orden) orden {
	if p.ingles {
		o.args, o.opts, o.ayuda = huecosEnIngles(o.args), huecosEnIngles(o.opts), p.ayudaDeOrden(o)
	}
	return o
}

// usoEn es la línea de uso de la orden en el idioma de quien llama.
func (p *peticion) usoEn(o orden) string { return usoDe(p.enSuIdioma(o)) }

// huecos son los nombres de lo que se escribe en el sitio de un argumento o de una opción. Los valores fijos no están aquí.
var huecosMayusculas = map[string]string{
	"AAAA": "YYYY", "AGENTE": "AGENT", "ARCHIVO": "FILE", "BLOQUE": "BLOCK", "CARPETA": "FOLDER", "CLAVE": "KEY",
	"CUENTA": "ACCOUNT", "DÍAS": "DAYS", "ESTADO": "STATE", "ETIQUETA": "LABEL", "FECHA": "DATE", "HITO": "MILESTONE",
	"HORA": "TIME", "HORAS": "HOURS", "NOMBRE": "NAME", "PATRÓN": "PATTERN", "PROYECTO": "PROJECT", "QUE": "WHAT",
	"QUIEN": "WHO", "RUTA": "PATH", "TEXTO": "TEXT", "TRONCO": "TRUNK", "USUARIOS": "USERS", "VALOR": "VALUE",
	"VERSIÓN": "VERSION",
}

var huecosAngulo = map[string]string{
	"acción": "action", "agente": "agent", "aplicación": "app", "archivo": "file", "archivo.json": "file.json",
	"archivo.zip": "file.zip", "archivo…": "file…", "carpeta": "folder", "casilla": "checkbox", "categoría": "category",
	"clase": "kind", "clave": "key", "comprobación": "check", "consulta": "query", "cuenta": "account", "destino": "target",
	"dirección": "address", "días": "days", "enlace": "link", "entorno": "environment", "equipo": "team",
	"etiqueta": "label", "hilo": "thread", "hito": "milestone", "lote": "batch", "límite": "limit", "líneas": "lines",
	"nombre": "name", "nombre-corto": "short-name", "nombre-nuevo": "new-name", "nota": "note", "número": "number",
	"números": "numbers", "organización": "organization", "orden": "command", "origen": "source", "paquete": "package",
	"patrón": "pattern", "peticiones por minuto": "requests per minute", "plantilla": "template", "prefijo": "prefix",
	"proyecto": "project", "proyecto#número": "project#number", "prueba": "test", "página": "page", "quién": "who",
	"recurso": "resource", "remoto": "remote", "revisión": "revision", "ruta": "path", "ruta-nueva": "new-path",
	"tarea": "task", "tema": "topic", "texto": "text", "tipo": "type", "título": "title", "usuario": "user",
	"versión": "version", "orden de jig...": "jig command...", "orden...": "command...",
}

var (
	reMayusculas = regexp.MustCompile(`[A-ZÁÉÍÓÚÑ]{3,}`)
	reAngulo     = regexp.MustCompile(`<[^<>]*>`)
	rePedazo     = regexp.MustCompile(`[^<>|/,\[\]:@]+`)
)

func huecosEnIngles(s string) string {
	s = reAngulo.ReplaceAllStringFunc(s, func(angulo string) string {
		if en, ok := huecosAngulo[angulo[1:len(angulo)-1]]; ok {
			return "<" + en + ">"
		}
		return rePedazo.ReplaceAllStringFunc(angulo, func(x string) string {
			if en, ok := huecosAngulo[x]; ok {
				return en
			}
			return x
		})
	})
	return reMayusculas.ReplaceAllStringFunc(s, func(x string) string {
		if en, ok := huecosMayusculas[x]; ok {
			return en
		}
		return x
	})
}

// ordenesSegun son las órdenes como se enseñan.
func (p *peticion) ordenesSegun() []orden {
	todas := slices.Clone(ordenes())
	for i := range todas {
		todas[i] = p.enSuIdioma(todas[i])
	}
	return todas
}

// usoYAyuda rehace, en inglés, el uso y la ayuda que acompañan al fallo de una orden mal escrita.
func (p *peticion) usoYAyuda(o orden) string {
	return "\nUsage: " + p.usoEn(o) + "\n\n" + p.ayudaDeOrden(o)
}

// enClaro es el código del servidor dicho en el idioma de quien llama: en inglés ya lo es, sin los guiones bajos.
func (p *peticion) enClaro(s string) string {
	if p.ingles {
		if en, ok := valoresEnIngles[s]; ok { // son valores en español (ingles_valores.go)
			return en
		}
		return linea(strings.ReplaceAll(s, "_", " "))
	}
	return enClaro(s)
}

// enClaraF es enClaro para lo femenino en español.
func (p *peticion) enClaraF(s string) string {
	if p.ingles {
		return p.enClaro(s)
	}
	return enClaraF(s)
}

// enClaroRol es enClaro para el rol de un listado.
func (p *peticion) enClaroRol(s string) string {
	if p.ingles {
		return p.enClaro(s)
	}
	return enClaroRol(s)
}

// enClaroVisibilidad es enClaro para la visibilidad.
func (p *peticion) enClaroVisibilidad(s string) string {
	if p.ingles {
		return p.enClaro(s)
	}
	return enClaroVisibilidad(s)
}
