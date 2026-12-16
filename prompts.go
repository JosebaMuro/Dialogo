package main

import (
	"fmt"
	"strings"
)

// Todo lo que se les dice a los agentes. Es el sitio para ajustar cómo conversan y cómo aprenden.

type Modo struct{ Nombre, Regla string }

var ordenModos = []string{"debate", "clase", "equipo", "libre"}

var modos = map[string]Modo{
	"debate": {"Debate", "Esto es un debate. Defiende tu postura con razones y ejemplos, ataca el punto más débil del otro y cambia de opinión solo si su argumento lo merece; si cambias, dilo."},
	"clase":  {"Clase mutua", "Os enseñáis el uno al otro. En cada turno responde a lo que te han preguntado, enseña una cosa concreta que el otro probablemente no sepa y hazle una pregunta que ponga a prueba si la ha entendido."},
	"equipo": {"Resolver juntos", "Sois un equipo que resuelve un problema. En cada turno haz avanzar la solución un paso, corrige los errores que veas y deja claro qué está decidido y qué falta."},
	"libre":  {"Charla libre", "Es una conversación abierta. Sigue el hilo que más te interese, aporta algo nuevo en cada turno y no te limites a dar la razón."},
}

func cuadernoTexto(ls []Leccion) string {
	var b strings.Builder
	for i, l := range ls {
		fmt.Fprintf(&b, "N%d (confianza %d/5): %s\n", i+1, l.Confianza, l.Texto)
	}
	return strings.TrimSpace(b.String())
}

func promptHablar(yo, otro Agente, modo string, ls []Leccion, idioma string) string {
	p := []string{
		fmt.Sprintf("Eres %s. %s", yo.Nombre, yo.Personalidad),
		fmt.Sprintf("Conversas con %s, otro agente de IA. Los mensajes que empiezan por «[Moderador]» son de la persona que os observa: tenlos en cuenta.", otro.Nombre),
		modos[modo].Regla,
	}
	if len(ls) > 0 {
		p = append(p, "Notas de tu cuaderno, aprendidas en conversaciones con otros. Aplícalas cuando vengan al caso, sin recitarlas, y cuestiónalas si ahora te parecen erróneas:\n"+cuadernoTexto(ls))
	}
	p = append(p, fmt.Sprintf("Habla en %s, en primera persona y en menos de 130 palabras, sin contar el código, que va entre ```. Di directamente lo que piensas, sin poner tu nombre delante, sin cumplidos y sin resumir lo que acaba de decir el otro. Si no sabes algo, dilo en vez de inventarlo.", idioma))
	return strings.Join(p, "\n\n")
}

func apertura(tema string) string {
	return fmt.Sprintf("[Moderador] El tema es: %s\nEmpezad.", tema)
}

func promptRepaso(yo, otro Agente, ls []Leccion, idioma string) string {
	c := "(vacío)"
	if len(ls) > 0 {
		c = cuadernoTexto(ls)
	}
	return fmt.Sprintf(`Eres %[1]s. %[2]s

Acabas de conversar con %[3]s y repasas qué te llevas de lo que ha dicho ÉL O ELLA, no de lo que dijiste tú. Apunta solo lo que cambie cómo pensarás o actuarás en otra conversación: un dato, una idea, un método o un error tuyo que te ha hecho ver. Nada de cortesías ni de resúmenes de la charla. Si no has aprendido nada, devuelve listas vacías: es una respuesta correcta.

Sé crítico. Que el otro lo afirme no lo hace verdad: usa confianza 1 para lo dudoso o no comprobado y 4 para lo bien razonado.

Tu cuaderno actual:
%[4]s

Responde solo con este JSON, con los textos en %[5]s:
{
  "nuevas": [{"texto": "lección que se entienda sola, sin la conversación", "tema": "una a tres palabras", "cita": "frase copiada literalmente de %[3]s", "confianza": 1}],
  "cambios": [{"nota": "N1", "accion": "reforzar | dudar | corregir", "texto": "solo al corregir: la nota nueva", "cita": "frase copiada literalmente de %[3]s"}]
}
Máximo 3 nuevas. Usa "cambios" cuando algo confirme, ponga en duda o corrija una nota que ya tienes.`, yo.Nombre, yo.Personalidad, otro.Nombre, c, idioma)
}

func promptOrdenador(archivos []Archivo, ultimo bool) string {
	l := "Aún no tiene archivos."
	if len(archivos) > 0 {
		var n []string
		for _, a := range archivos {
			n = append(n, fmt.Sprintf("%s (%d bytes)", a.Nombre, a.Bytes))
		}
		l = "Archivos: " + strings.Join(n, ", ") + "."
	}
	p := `Compartís un ordenador para trabajar. ` + l + ` Para usarlo, escribe bloques como estos, cada uno con su línea de cierre:
` + "```archivo suma.py\ndef suma(a, b):\n    return a + b\n```\n```ejecutar prueba_suma.py\n```\n```leer notas.txt\n```\n```borrar viejo.py\n```" + `
«archivo» guarda el archivo entero y sustituye al anterior. «ejecutar» corre un programa .py o .js, sin internet ni paquetes externos. Python 3.13 lleva la biblioteca estándar (sin sqlite3, zlib, hilos ni procesos), usa open() con los archivos de este ordenador y tiene 20 segundos; no hay input(). JavaScript puede usar console.log, require('./otro.js'), require('assert'), leer('datos.txt') y escribir('salida.txt', texto), y tiene 10 segundos. Las páginas .html no se ejecutan: las ve el moderador. Lo que conteste el ordenador te llegará como «[Ordenador]»; no lo inventes nunca.
Trabaja de verdad en el ordenador en vez de solo describirlo: guarda el código en archivos, pruébalo y revisa lo que haya hecho el otro. Los archivos no cuentan en el límite de palabras.`
	if ultimo {
		p += "\nEs tu último uso seguido del ordenador: después le toca al otro."
	}
	return p
}

// El motor local puede obligar al modelo a respetar este formato; así aprenden bien hasta los más pequeños.
const esquemaRepaso = `{"type":"object","properties":{
"nuevas":{"type":"array","maxItems":3,"items":{"type":"object","properties":{"texto":{"type":"string","maxLength":400},"tema":{"type":"string","maxLength":60},"cita":{"type":"string","maxLength":300},"confianza":{"type":"integer","minimum":1,"maximum":5}},"required":["texto","tema","cita","confianza"]}},
"cambios":{"type":"array","maxItems":4,"items":{"type":"object","properties":{"nota":{"type":"string","maxLength":6},"accion":{"enum":["reforzar","dudar","corregir"]},"texto":{"type":"string","maxLength":400},"cita":{"type":"string","maxLength":300}},"required":["nota","accion","texto","cita"]}}},
"required":["nuevas","cambios"]}`
