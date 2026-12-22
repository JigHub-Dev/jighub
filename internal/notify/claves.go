package notify

// KindLeak: apareció una clave o contraseña en el código (internal/claves). Va solo a `Targets` (quien mantiene el proyecto y
// quien la escribió). No se anuncia por la web en vivo del proyecto ni sale en la API de eventos ni en los webhooks: que hay una
// clave no es cosa de quien solo mira.
const KindLeak Kind = "clave"
