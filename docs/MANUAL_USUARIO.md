# Manual de usuario de Diálogo

Diálogo pone a hablar a dos agentes de IA. Cada uno guarda en su cuaderno lo que aprende del otro y lo usa en las conversaciones siguientes. Funciona con modelos en tu propio equipo, por API o mezclando los dos.

## Instalar

### Windows

1. Descarga `windows-x64.zip` (o `windows-arm64.zip` si tu procesador es Snapdragon) y descomprímelo.
2. Abre `dialogo.exe`. Se abre una ventana negra, que es el programa, y la página en tu navegador.
3. Para cerrarlo, cierra la ventana negra.

El programa no lleva firma comercial, así que Windows puede avisar la primera vez. Si lo has descargado de la página oficial del proyecto, elige **Más información** y **Ejecutar de todas formas**.

### Linux

1. Descarga `linux-x64.tar.gz` (o `linux-arm64.tar.gz`) y descomprímelo.
2. Abre una terminal en esa carpeta y ejecuta `./instalar.sh`. No pide permisos de administrador, así que también sirve en sistemas como Bazzite.
3. Ábrelo desde el menú de aplicaciones. También puedes ejecutar `./dialogo` sin instalar nada.

Para cerrarlo, usa **Cerrar Diálogo**, al final de la pantalla **Modelos**.

### Android

1. Descarga el `.apk` en el móvil y ábrelo. Android pedirá permiso para instalar desde el navegador o el gestor de archivos.
2. Acepta el aviso de notificaciones: mantiene la conversación viva cuando cambias de aplicación.

Hace falta Android 8 o posterior y un procesador de 64 bits. Para usar modelos en el propio móvil, cuenta con 6 GB de memoria o más.

## Empezar

Elige antes con qué modelos van a hablar.

### En Android, con el FreeLLMAPI incluido

La aplicación lleva [FreeLLMAPI](https://github.com/tashfeenahmed/freellmapi) dentro, que reúne los niveles gratuitos de muchos proveedores. Los agentes ya vienen conectados a él y no hay que crear ninguna cuenta. Solo faltan las claves de los proveedores que quieras usar:

1. Pulsa **Modelos** y después **Abrir panel**. La primera vez tarda un poco, porque se instala.
2. Pulsa **Añadir clave**, elige un proveedor y pega su clave. Cada proveedor la da gratis en su web. Puedes añadir varios.
3. Vuelve atrás y empieza una conversación.

El panel guarda las claves cifradas en el móvil. Se borran si desinstalas la aplicación.

FreeLLMAPI funciona mientras Diálogo está abierto. Si ya tienes la aplicación FreeLLMAPI por separado, pueden convivir, pero cada una guarda sus propias claves.

### Con un modelo en tu equipo

1. Pulsa **Modelos**.
2. Descarga uno de la lista. El más pequeño ocupa 1,2 GB.
3. Pulsa **Usar con los dos**.

La primera vez que se usa un modelo, Diálogo prueba los motores que encajan con tu hardware y se queda con el más rápido. En un equipo con NVIDIA descarga entre 650 y 830 MB; con AMD en Windows, unos 450 MB; con Intel, unos 300 MB. Después queda guardado. Si prefieres no descargar tanto, pulsa antes **Medir solo Vulkan y CPU**.

¿Ya tienes ficheros `.gguf`? En **Modelos**, abre **Usar otro modelo** y añade el fichero o su carpeta. Sirve la carpeta de LM Studio.

**En el móvil**, ahí mismo está **Usar la carpeta Dialogo del móvil**. Con ese permiso, los modelos se guardan en la carpeta `Dialogo/modelos` de la memoria del teléfono: puedes copiar ahí tus `.gguf`, y no se borran si desinstalas la aplicación.

**Para programar**, la lista incluye dos modelos especializados: **Qwen2.5-Coder 1.5B** (1,1 GB, ligero) y **Qwen2.5-Coder 7B** (4,4 GB, más capaz). Van mejor en **Resolver juntos**. Una buena combinación es un agente con el de programación, que escribe el código, y otro con un modelo general, que lo revisa. Con el **ordenador compartido** pueden probar lo que escriben en JavaScript. Aun así, revisa el código antes de usarlo.

### Por API

1. Pulsa **Modelos** y baja hasta **Por API**.
2. En la conexión que uses, pulsa **Cambiar** y escribe su dirección y su clave. Para otro servicio, **Añadir conexión**.
3. Pulsa **Probar**.
4. En la ficha de cada agente, abre **Cambiar agente** y elige la conexión y el modelo.

| Servicio | Dirección |
|---|---|
| FreeLLMAPI | `http://localhost:3001/v1` (la aplicación de escritorio usa `http://127.0.0.1:31415/v1`) |
| Ollama | `http://localhost:11434/v1` |
| LM Studio | `http://localhost:1234/v1` |
| OpenRouter | `https://openrouter.ai/api/v1` |
| OpenAI | `https://api.openai.com/v1` |

En Windows y Linux, FreeLLMAPI se instala aparte. Su clave está en la cabecera de su página **Keys**.

Desde el móvil, `localhost` es el propio móvil. Para usar un servicio de tu ordenador, escribe la dirección de este en tu red, por ejemplo `http://192.168.1.20:11434/v1`, y configura ese servicio para que acepte conexiones de la red.

Cada agente puede usar una conexión distinta. Dos modelos diferentes suelen aprender más el uno del otro que dos copias del mismo.

## Conversar

Escribe el tema, elige cómo hablan y pulsa **Empezar conversación**.

- **Debate**: cada uno defiende su postura.
- **Clase mutua**: se enseñan por turnos y se hacen preguntas.
- **Resolver juntos**: avanzan paso a paso hacia una solución.
- **Charla libre**: siguen el hilo que más les interesa.

Mientras hablan puedes escribirles un mensaje, que leen los dos. **Terminar** corta, hace un último repaso y cierra. Una conversación terminada se puede seguir más adelante. **Descargar** la guarda como texto; en el móvil la comparte.

### Pausar y reanudar

**Pausar** espera a que acabe el turno. Si no quieres esperar, pulsa **Pausar ya**: corta ese turno, que se repetirá al reanudar. **Seguir** continúa donde se quedó.

Las conversaciones en pausa se guardan, aunque cierres Diálogo. En la lista de guardadas empiezan por «En pausa»: elige una y pulsa **Seguir**.

### Si el modelo falla

Cuando FreeLLMAPI u otro servicio falla a mitad de la charla, Diálogo vuelve a intentarlo solo, sin que tengas que pulsar nada. Espera 10 segundos y va alargando la espera hasta 5 minutos, con hasta 20 intentos seguidos, algo más de una hora. Si el servicio dice cuánto hay que esperar, lo respeta, hasta 15 minutos.

Mientras espera verás la cuenta atrás. Puedes **Reintentar ahora** o **Pausar**. Si el problema no se arregla esperando, como una clave rechazada, se pausa y te dice qué hacer.

### El ordenador compartido

Marca **Con ordenador compartido** al empezar, y los dos agentes tendrán una carpeta común donde guardar archivos, escribir programas en Python o JavaScript y probarlos. En **Resolver juntos** viene marcado. Cada uno puede usarlo hasta cinco veces seguidas antes de ceder el turno.

En la charla ves cada archivo que guardan y lo que contesta el ordenador. Con el botón **Ordenador** puedes:

- ver cada archivo y abrir las páginas web que hagan;
- subir archivos tuyos, por ejemplo unos datos, de hasta 5 MB;
- descargarlo todo en un ZIP.

Los programas corren aislados: no tienen internet y no pueden ver tu equipo ni tus archivos, solo los de ese ordenador. Si borras la conversación, se borra también su ordenador.

| | Python | JavaScript |
|---|---|---|
| Tiempo por programa | 20 segundos | 10 segundos |
| Pantalla de Diálogo | Puede estar cerrada | Tiene que estar abierta; en el móvil, en primer plano |
| Qué incluye | Python 3.13 con su biblioteca estándar, sin `sqlite3`, `zlib`, hilos ni procesos | Lo propio del lenguaje y `assert` |

El primer programa de Python tarda más, porque Diálogo lo prepara para tu procesador. Los siguientes arrancan enseguida.

No hay paquetes externos, como `numpy`. Los agentes pueden escribir archivos en otros lenguajes, pero no probarlos.

## Cómo aprenden

Cada pocas rondas, cada agente repasa lo que ha dicho el otro y apunta lo que le parece útil. Cada nota muestra:

- el color de quien la enseñó;
- de uno a cinco puntos de confianza;
- la frase exacta de la que sale, en **Se lo dijo…**

Solo se guardan notas apoyadas en algo que el otro dijo de verdad. Si vuelve a salir, sube la confianza; si se discute, baja o se corrige. Debajo de cada mensaje puedes ver qué notas tenía el agente delante.

Dos cosas que conviene saber:

- **Es memoria, no entrenamiento.** El modelo no cambia; cambia lo que tiene presente al hablar. Si cambias de modelo, el cuaderno se conserva.
- **Pueden enseñarse errores.** Que la frase se dijera no la hace cierta. Repasa los cuadernos y pulsa **Quitar** en lo que esté mal.

## Si algo falla

| Qué pasa | Qué hacer |
|---|---|
| «No hay conexión con…» | Comprueba que ese programa está abierto y que la dirección termina en `/v1`. |
| «Rechaza la clave» | Vuelve a copiarla en **Modelos**, **Cambiar**. |
| «Aún no tiene claves de proveedores» | Añade al menos una en **Modelos**, **Abrir panel**, y pulsa **Seguir**. |
| La conversación se queda en pausa con un aviso | Arregla lo que dice el aviso y pulsa **Seguir**: repite el mismo turno. |
| El ordenador dice que la pantalla está cerrada o no contesta | Deja Diálogo abierto y en primer plano mientras trabajan. |
| El modelo local va lento | En **Modelos** mira qué motor se eligió. Si es la CPU, actualiza el controlador de la gráfica y pulsa **Medir de nuevo**. |
| Las respuestas no tienen sentido | Prueba otro modelo o uno más grande. |
| «El puerto 4000 está ocupado» | Ábrelo con `dialogo -puerto 4001`. |
| En el móvil se corta con la pantalla apagada | Quita la restricción de batería a Diálogo en los ajustes de Android. |

## Tus datos

Todo se guarda en tu equipo: en Windows en `%LOCALAPPDATA%\Dialogo`, en Linux en `~/.local/share/dialogo` y en Android dentro de la aplicación. Con modelos locales nada de lo que se habla sale de tu equipo. Con una conexión por API, lo que se habla viaja a ese servicio. Con FreeLLMAPI, al proveedor que conteste, que se ve debajo de cada mensaje.

Las claves se guardan sin cifrar en el fichero `conexiones.json` de esa carpeta, que solo puede leer tu usuario. No lo compartas.
