package obs

// BackgroundErrors cuenta las pasadas fallidas de los bucles de fondo, por bucle (vivo = el Watcher que sondea jigd,
// mantenimiento = las tareas periódicas de cuentas). Una cifra que sube sin parar es una base o un jigd caídos: los bucles no
// se detienen, esperan con retroceso exponencial y siguen (docs/OBSERVABILIDAD.md, «Resiliencia»).
var BackgroundErrors = NewCounterVec("jighub_background_errors_total", "Pasadas fallidas de los bucles de fondo, por bucle.", "loop") // idioma: no: métricas

func init() { Default.Register(BackgroundErrors) }
