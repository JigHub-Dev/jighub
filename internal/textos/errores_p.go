package textos

// Lo que se dice cuando algo no se pudo leer y antes se presentaba como «no hay».
var (
	ErrPPersonasSinLeer = t("Couldn’t read how many people use it", "No se pudo leer cuántas personas la usan")
	ErrPAutorizadaSin   = t("It couldn’t be read how many people have authorized it. Reload the page before deciding anything about it.", "No se pudo leer cuántas personas la tienen autorizada. Vuelve a cargar la página antes de decidir nada sobre ella.")
	ErrPPerderanSin     = t("It couldn’t be read how many people will lose access: some may be using it.", "No se pudo leer cuántas personas perderán el acceso: puede haber quien la esté usando.")
)
