# Manual técnico de Diálogo

Un único programa en Go que sirve la interfaz en `127.0.0.1` y coordina los modelos. Es el mismo código en Windows, Linux y Android; en Android lo acompaña una ventana mínima en Java.

## Piezas

| Fichero | Qué hace |
|---|---|
| `prompts.go` | Todo lo que se les dice a los agentes |
| `sesion.go` | Turnos, pausas, repasos y cierre |
| `memoria.go` | El cuaderno: recuperación y reglas para aceptar notas |
| `llm.go` | Cliente compatible con OpenAI, con streaming y reintentos |
| `motor.go` | Motor local: variantes, instalación, procesos y medición |
| `hardware.go` | Detección de CPU, GPU, NPU y bibliotecas |
| `paquetes.go` | Versión de llama.cpp fijada y SHA-256 de cada paquete |
| `modelos.go`, `descarga.go` | Catálogo, búsqueda de `.gguf` y descargas reanudables |
| `freellm.go` | FreeLLMAPI dentro del APK: instalación, arranque, cuenta y clave |
| `ordenador.go`, `web/ejecutor.html` | El ordenador compartido: archivos y ejecución aislada de JavaScript |
| `python.go`, `memfs.go`, `python/` | Python aislado y su disco en memoria |
| `almacen.go` | Ficheros JSON |
| `servidor.go`, `web/` | API HTTP, eventos en directo e interfaz |
| `android/` | Actividad, servicio en primer plano y recursos |

## Motor local

Usa `llama-server` de las compilaciones oficiales de llama.cpp, versión **b13344**.

1. **Detectar.** `hardware.go` averigua qué hay. `dialogo -hardware` lo muestra.
2. **Proponer.** `variantes()` devuelve las compilaciones que encajan.
3. **Instalar.** Se descargan, se comprueba su SHA-256 y se extraen. En Android ya vienen en el APK.
4. **Comprobar.** Con `--list-devices`, cada variante para GPU o NPU debe nombrar su dispositivo. Es necesario: una compilación CUDA sin GPU NVIDIA funciona con la CPU sin avisar.
5. **Medir.** Se leen y se escriben textos con el modelo elegido y se calcula cuánto costaría un turno típico (900 tokens leídos y 180 escritos). También se pregunta cuánto es 2 + 2: una variante que falla esa pregunta queda detrás de las que aciertan, aunque corra más.
6. **Usar.** Gana la primera. Si un día no arranca, se pasa a la siguiente. La medición se repite si cambian el hardware, el controlador, el modelo o la versión del motor.

| Sistema | Variantes, según lo que haya |
|---|---|
| Windows x64 | CUDA 13 o 12, ROCm, SYCL, OpenVINO (GPU y NPU), Vulkan, CPU |
| Windows ARM64 | CUDA 13, OpenCL para Adreno, Vulkan, CPU |
| Linux x64 | CUDA 13 o 12, ROCm*, SYCL*, OpenVINO (GPU y NPU), Vulkan, CPU |
| Linux ARM64 | CUDA 13, NPU Hexagon, OpenCL para Adreno, Vulkan, CPU |
| Android ARM64 | NPU Hexagon y GPU Adreno en Snapdragon, CPU en todos |

\* En Linux, los paquetes oficiales de ROCm y SYCL no traen el entorno del fabricante. Solo se proponen si encuentran `libamdhip64.so.7` o `libsycl.so.9`. Sin ellos se usa Vulkan, que cubre las mismas gráficas.

CUDA 13 exige un controlador con CUDA 13 y una GPU Turing o posterior (compute 7.5); las anteriores usan CUDA 12.

La compilación de CPU incluye bibliotecas para cada familia de procesador y llama.cpp carga la mejor: en ARM, desde armv8.0 hasta armv9.2. En Android se usan solo los núcleos rápidos, y se mide también con cuatro.

### Lo que no está acelerado

- **NPU de AMD (XDNA), MediaTek (APU), Google Tensor (TPU) y Samsung Exynos**: llama.cpp no publica compilaciones para ellas.
- **GPU Mali, Immortalis, Xclipse y PowerVR en Android**: las compilaciones oficiales para Android son CPU y Snapdragon. Esos móviles funcionan con la CPU.

### Arranque del motor

Escucha solo en `127.0.0.1`, en un puerto libre, con una clave aleatoria por arranque que se pasa por el entorno y no por la línea de órdenes. Dos huecos de contexto, uno por agente, conservan lo ya leído entre turnos: 8192 tokens cada uno, o 6144 en Android y en equipos con menos de 7 GB de memoria. Si los agentes usan modelos distintos y no caben a la vez, se alternan.

En los repasos, el motor local obliga al modelo a respetar un esquema JSON, así que hasta los más pequeños devuelven notas legibles.

### Catálogo

Está en `modelos.go`. Para añadir un modelo hace falta un `.gguf` en un solo fichero, con licencia abierta. Se prefiere `Q4_0`, que es el formato que mejor aprovechan las CPU ARM, la GPU Adreno y la NPU Hexagon. El Qwen2.5-Coder de 3B no está porque su licencia es solo para investigación.

## Aprendizaje

- Se repasa cada `repaso × 2` turnos y al terminar.
- Una nota nueva necesita una cita. Se acepta si al menos el 70 % de sus palabras significativas están en lo que dijo el otro. Esto comprueba la procedencia, no la verdad.
- Dos notas con un parecido de 0,65 o más son la misma: sube la confianza.
- `recordar()` elige hasta ocho notas por las palabras que comparten con la charla, ponderadas por rareza y confianza.
- Máximo de 300 notas por cuaderno. Sobran antes las menos fiables y más antiguas.
- Cada agente ve los últimos 16 mensajes, o menos si no caben.

## Pausas y reintentos

`Sesion.bucle()` envuelve cada turno y cada repaso en `intenta()`. Antes, `chat()` ya hace tres intentos rápidos; si aun así falla, `reintentar()` decide por el estado HTTP:

| Error | Qué hace |
|---|---|
| Sin conexión, 429, 5xx o tardanza | Hasta 20 intentos: 10 s, 20 s, 40 s… hasta 5 min. Respeta `Retry-After` hasta 15 min |
| 400, 404, 413, 422 | Hasta 3 intentos, porque FreeLLMAPI puede elegir otro modelo |
| 401, 403, falta de claves, motor local que no arranca | Pausa inmediata |

La cuenta se pone a cero con cada acierto. El estado es `reintentando` y `reintento` guarda cuándo toca, en milisegundos. `seguir` lo adelanta y `pausar` lo cancela. El FreeLLMAPI incluido en el APK se reinicia cada tres fallos si no contesta.

## Ordenador compartido

Los agentes lo usan con bloques de texto (`archivo`, `leer`, `ejecutar` y `borrar`) y no con llamadas a herramientas, que muchos modelos gratuitos y pequeños no admiten. Un mensaje que espera respuesta del ordenador lleva `paso` y no cuenta como turno; tras la respuesta sigue el mismo agente, hasta `maxPasos`.

**Archivos.** En `ordenadores/<conversación>`, con `os.Root`, que impide salir de la carpeta también a través de enlaces. Máximo 100 archivos y 5 MB en total; 200 KB por archivo si lo escribe un agente.

**Python.** CPython 3.13.17 compilado a WebAssembly ([cpython-wasi-build](https://github.com/brettcannon/cpython-wasi-build)), dentro de [wazero](https://wazero.io), que no necesita nada del sistema.

- No se le da ninguna carpeta. Ve un disco en memoria (`memfs.go`) con una copia de los archivos de la conversación; al terminar se guardan los cambios con las mismas reglas que los demás. No usa `WithDirMount` de wazero, que permite salir con `..`.
- Sin red, procesos, hilos ni variables de entorno.
- Corre en otro proceso del mismo ejecutable (`-ejecutar-python`, uso interno), que recibe el encargo por la entrada y se mata a los 20 segundos. Máximo 256 MB para el programa y 10 MB de disco mientras corre.
- La primera vez se traduce al procesador del equipo y se guarda en `python/` de la carpeta de datos, unos 20 MB. En el entorno de pruebas tardó 3,5 segundos y gastó unos 270 MB de memoria; después, 0,2 segundos. Si el sistema no deja ejecutar código traducido, se interpreta: es mucho más lento, y el límite sube a 90 segundos.
- `python/preparar.py` quita lo que no puede funcionar o no hace falta, y adapta `asyncio` para que no pida sockets. Si se compila sin `python/python.zip`, Diálogo funciona sin Python.

**JavaScript.** El servidor manda el evento `ejecutar` y espera 20 segundos a que una pantalla conteste en `POST /api/ejecuciones/{id}`. La pantalla abre un `iframe` con `sandbox="allow-scripts"`, que tiene un origen opaco, y dentro un Worker nuevo para cada programa. La política de `ejecutor.html` es `default-src 'none'`: sin red, sin almacenamiento y sin acceso a la API de Diálogo. A los 10 segundos se corta.

Dentro hay `console`, `require` de archivos propios, un `assert` básico, `leer` y `escribir`. No hay DOM en los programas. Las páginas `.html` se abren en el mismo tipo de marco, con sus `.js` y `.css` metidos dentro.

## FreeLLMAPI

Cada agente envía su propio `X-Session-Id`, y así FreeLLMAPI mantiene un modelo estable por agente. `X-Routed-Via` dice quién contestó y se muestra bajo cada mensaje. Los reintentos propios solo actúan cuando FreeLLMAPI agota su cadena.

### Dentro del APK

El APK lleva el servidor FreeLLMAPI 0.16.55 y Node.js 24.23.0 para Android, tomados del APK publicado por [Freellmapi-apk](https://github.com/JosebaMuro/Freellmapi-apk) (`v0.16.55-android.2`), con su SHA-256 fijado en `construir.sh`.

1. `nuevoFreeLLM()` solo se activa si encuentra `libnode_exec.so`; en Windows y Linux no existe.
2. El servidor se extrae a la carpeta de datos la primera vez y tras cada actualización. Las bibliotecas de Node se enlazan con su nombre original en cada arranque.
3. Arranca cuando un agente lo usa, al pedir la lista de modelos o al abrir el panel. Escucha en `127.0.0.1:3001`, o en un puerto libre si ese está ocupado.
4. Crea una cuenta con una contraseña aleatoria (`freellmapi/cuenta.json`), pide la clave unificada y la usa. La vuelve a pedir en cada turno, por si se cambia en el panel.
5. Si se cae, el siguiente turno lo levanta. Al cerrar recibe `SIGTERM` para guardar su base de datos.

No se usa el modo `FREEAPI_DESKTOP`, que abre sesión a cualquier programa del mismo equipo: en un móvil, otra aplicación podría entrar en el panel. La sesión se pasa solo a la pantalla del panel.

Para actualizar FreeLLMAPI, publica una versión nueva de Freellmapi-apk y cambia `FV` y `FS` en `construir.sh`.

## Opciones

| Opción | Variable | Por defecto |
|---|---|---|
| `-puerto` | `DIALOGO_PUERTO` | 4000 |
| `-host` | `DIALOGO_HOST` | 127.0.0.1 |
| `-datos` | `DIALOGO_DATOS` | Carpeta de datos del usuario |
| `-idioma` | `DIALOGO_IDIOMA` | español |
| `-sin-navegador` | `DIALOGO_SIN_NAVEGADOR` | |
| `-demo` | | Respuestas de guion, sin IA |
| `-hardware`, `-version` | | |
| | `FREELLMAPI_URL`, `FREELLMAPI_KEY` | Sustituyen a lo guardado en esa conexión |

## Seguridad

- No hay contraseña. Con `-host 0.0.0.0` cualquiera de tu red puede usarlo.
- Se rechazan las peticiones con otro `Origin` o que lleguen por un dominio ajeno.
- Las claves no se devuelven nunca a la interfaz. Si cambia el servidor de una conexión, su clave se borra.
- En Android, el servidor exige una ficha aleatoria: otras aplicaciones del móvil no pueden leerlo.
- Las descargas del motor se comprueban con un SHA-256 incluido en el programa. Las de Hugging Face, con el que publica en `X-Linked-Etag`, si lo da.

## Android

Android no permite ejecutar ficheros de la carpeta de datos. Por eso los ejecutables van como `lib*.so` en la carpeta que instala el sistema, y las bibliotecas del motor se extraen del APK a la carpeta de datos.

El servicio en primer plano lanza el programa y lee su salida: `@activo` y `@reposo` indican cuándo impedir que el móvil se duerma. Si la aplicación muere, se cierra la entrada del programa y este apaga el motor.

Se compila para API 23 con `targetSdk` 33 y `minSdk` 26. No está preparada para Google Play, que exige versiones más recientes.

## Construir

```
./construir.sh              # todo
./construir.sh escritorio   # hacen falta Go 1.24 o posterior y Python 3
./construir.sh android
```

Para Android, en Debian o Ubuntu: `apt install aapt apksigner zipalign dalvik-exchange libandroid-23-java binutils-aarch64-linux-gnu default-jdk-headless unzip python3-pil`.

La primera construcción crea la clave de firma en `android/firma/`, que Git ignora. Guárdala: sin ella no se puede actualizar una aplicación ya instalada.

### Actualizar Python

Cambia la versión y la suma en `construir.sh`, y `versionPython` en `python.go`. Ejecuta `go test -run Python -v`: comprueba, con archivos de prueba, que los programas no pueden salir de su disco.

### Actualizar llama.cpp

Cambia `versionMotor` y las sumas en `paquetes.go`, y las dos de Android en `construir.sh`. Están en `https://github.com/ggml-org/llama.cpp/releases/expanded_assets/<versión>`.

## Pruebas

```
go test -race ./...
```

Con los motores reales, que descargan bastante:

```
DIALOGO_PRUEBA_MODELO=/ruta/modelo.gguf DIALOGO_PRUEBA_GPU=amd,intel go test -run MotorReal -v -timeout 60m
```

El FreeLLMAPI del APK se prueba con el Node del equipo (22.13 o posterior), después de `./construir.sh android`:

```
DIALOGO_PRUEBA_FREELLM=$PWD/salida/freellmapi go test -run FreeLLMReal -v
```

### Qué se ha comprobado

| Comprobado | Sin comprobar |
|---|---|
| Python en Linux x64: trabajo normal, límites, y archivos de fuera, enlaces, red y procesos bloqueados | Python en un Windows y un móvil reales. Sí funciona con el `.exe` en Wine y con el programa de Android en emulación ARM |
| Programas JavaScript de los agentes en Chromium: cálculo, errores, bucles sin fin, y red, almacenamiento y API de Diálogo bloqueados | El ordenador compartido en el WebView de un móvil, y en Firefox |
| Reintentos, pausa inmediata y reanudación, con fallos simulados | Cortes reales de FreeLLMAPI con proveedores |
| Conversación completa en Linux x64 con el motor real, en CPU y en Vulkan por software | Velocidad con una GPU o NPU física |
| Instalación de los paquetes de CUDA, ROCm, SYCL y OpenVINO en Linux, y paso al siguiente motor cuando falta la gráfica | CUDA, ROCm, SYCL y OpenVINO ejecutando en su hardware |
| El programa de Android en emulación ARM | La aplicación completa en un móvil |
| El `.exe` en Wine: arranca, descarga el motor, mide, elige la CPU, genera texto y se cierra sin dejar procesos | Una conversación completa en Windows. En Wine generaba un token por segundo y no dio tiempo a acabarla |
| El servidor FreeLLMAPI del APK con Node de escritorio: instalación, cuenta, panel, conversación con respuestas simuladas, caída y cierre | El mismo servidor con el Node de Android dentro de esta aplicación. Ese Node y ese servidor sí se prueban en emulador en Freellmapi-apk |
| Conversación a través de FreeLLMAPI con respuestas simuladas | Calidad de la charla con modelos concretos |
