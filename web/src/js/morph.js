// Idiomorph se registra como extensión «morph» sobre el htmx global (htmx.js se evalúa antes).
import { Idiomorph } from 'idiomorph/dist/idiomorph-ext.esm.js'
import { conservaIsla, sueltaPeticiones } from './navegacion.js'
import { conservaVisto } from './visto.js'

// Una isla montada es dueña de su DOM: si la página nueva la repite con la misma fuente, el morph no la toca. Lo mismo un
// diagrama ya dibujado (islands/diagrama.js) cuyo texto no cambió: tocarlo volvería a cargar su marco.
// Lo que la persona desplegó (<details data-recuerda>) no se cierra con la actualización en vivo.
const texto = (figura) => figura.querySelector('code.language-mermaid')?.textContent
const conservaDiagrama = (viejo, nuevo) => Boolean(viejo.dataset?.diagrama) && nuevo.classList.contains('diagrama') && texto(viejo) === texto(nuevo)
Idiomorph.defaults.callbacks.beforeAttributeUpdated = (atributo, nodo) => !(atributo === 'open' && nodo.hasAttribute('data-recuerda'))
Idiomorph.defaults.callbacks.beforeNodeMorphed = (viejo, nuevo) => !conservaIsla(viejo, nuevo) && !conservaDiagrama(viejo, nuevo) && !conservaVisto(viejo, nuevo)
Idiomorph.defaults.callbacks.afterNodeMorphed = (viejo) => sueltaPeticiones(viejo, window.htmx)
