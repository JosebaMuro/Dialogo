#!/usr/bin/env bash
# Construye todo en salida/. Uso: ./construir.sh [escritorio] [android]   (sin nada, todo)
# Escritorio: hacen falta Go y Python 3. Android: además aapt, apksigner, zipalign, dalvik-exchange,
# libandroid-23-java, binutils-aarch64-linux-gnu y un JDK (paquetes de Debian o Ubuntu), y unzip y python3-pil para los iconos.
set -euo pipefail
cd "$(dirname "$0")"
V=$(sed -n 's/^const version = "\(.*\)"/\1/p' main.go)
M=$(sed -n 's/^const versionMotor = "\(.*\)"/\1/p' paquetes.go)
que="${*:-escritorio android}"
mkdir -p salida/motor
# Python aislado para el ordenador compartido: va dentro del ejecutable
PV=3.13.17 PW=24 PS=ceec2512d4bf2d2377a4791603e9879329c9b6aa0e7514a19ef827cdefe3b274
f=salida/motor/python-$PV-wasi_sdk-$PW.zip
[ -f "$f" ] || curl -fL -o "$f" "https://github.com/brettcannon/cpython-wasi-build/releases/download/v$PV/python-$PV-wasi_sdk-$PW.zip"
echo "$PS  $f" | sha256sum -c --quiet
python3 python/preparar.py "$f" python/python.zip
compilar() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags="-s -w" -o "$3" .; }

if [[ $que == *escritorio* ]]; then
  for x in windows/amd64/x64/.exe windows/arm64/arm64/.exe linux/amd64/x64/ linux/arm64/arm64/; do
    IFS=/ read -r so arq nombre ext <<<"$x"
    d="salida/Dialogo-$V-$so-$nombre"
    rm -rf "$d" "$d.zip" "$d.tar.gz"; mkdir -p "$d"
    compilar "$so" "$arq" "$d/dialogo$ext"
    cp docs/MANUAL_USUARIO.md LICENSE TERCEROS.md "$d/"
    if [ "$so" = linux ]; then
      cp linux/instalar.sh web/icono.svg "$d/"
      tar -C salida --owner=0 --group=0 -czf "$d.tar.gz" "$(basename "$d")"
    else (cd salida && python3 -m zipfile -c "$(basename "$d").zip" "$(basename "$d")"); fi
    rm -rf "$d"
  done
fi

if [[ $que == *android* ]]; then
  T=salida/apk; rm -rf $T; mkdir -p $T/{gen,clases,raiz/lib/arm64-v8a,raiz/assets/motor} salida/motor
  SDK=${ANDROID_JAR:-/usr/lib/android-sdk/platforms/android-23/android.jar}
  L=$T/raiz/lib/arm64-v8a
  # 1. Motor oficial de llama.cpp: dos compilaciones, una general para CPU y otra para Snapdragon (GPU y NPU)
  # Sumas publicadas en la página de la versión b13344
  declare -A SUMA=([android-arm64]=12697a46b5230743b311845b4918b451f79ce04538f514d3836c91212c2b1e48
                   [android-arm64-snapdragon]=91c3d8b42433c04b9c2945194fd2fb1836231cbd88137b175e0ffe9b50072c54)
  for x in android-arm64:cpu android-arm64-snapdragon:snapdragon; do
    p=${x%:*} n=${x#*:}; f=llama-$M-bin-$p.tar.gz
    [ -f "salida/motor/$f" ] || curl -fL -o "salida/motor/$f" "https://github.com/ggml-org/llama.cpp/releases/download/$M/$f"
    echo "${SUMA[$p]}  salida/motor/$f" | sha256sum -c --quiet
    rm -rf $T/x; mkdir -p $T/x "$T/raiz/assets/motor/$n"; tar -C $T/x -xzf "salida/motor/$f"
    cp "$(find $T/x -name llama-server -type f)" "$L/libmotor_$n.so"
    find $T/x -name '*.so' ! -name 'libllama-*-impl.so' -exec cp {} "$T/raiz/assets/motor/$n/" \;
    cp "$(find $T/x -name libllama-server-impl.so)" "$T/raiz/assets/motor/$n/"
    for s in "$T/raiz/assets/motor/$n"/*.so "$L/libmotor_$n.so"; do
      case $s in *libggml-htp*) continue;; esac   # código del procesador Hexagon, va firmado: no se toca
      aarch64-linux-gnu-strip --strip-unneeded "$s"
    done
  done
  rm -rf $T/x
  # 2. FreeLLMAPI y Node para Android, tal como los publica el proyecto Freellmapi-apk
  FV=0.16.55-android.2 FS=b1429339c97d45371aa5b4cbfb047776d8c450100ceebc04d966b1cd65d25035
  f=FreeLLMAPI-$FV-arm64-v8a.apk
  [ -f "salida/motor/$f" ] || curl -fL -o "salida/motor/$f" "https://github.com/JosebaMuro/Freellmapi-apk/releases/download/v$FV/$f"
  echo "$FS  salida/motor/$f" | sha256sum -c --quiet
  rm -rf salida/freellmapi; mkdir -p salida/freellmapi $T/f
  unzip -q "salida/motor/$f" 'assets/*' 'lib/arm64-v8a/*' -d $T/f
  cp $T/f/assets/{server.zip,server.version,cacert.pem} salida/freellmapi/
  cp $T/f/assets/nodelibs/arm64-v8a.txt salida/freellmapi/nodelibs.txt
  cp -r salida/freellmapi $T/raiz/assets/freellmapi
  cp $T/f/lib/arm64-v8a/{libnode_exec,libtx_*}.so "$L/"
  rm -rf $T/f
  # 3. El programa
  compilar android arm64 "$L/libdialogo.so"
  # 4. La aplicación
  python3 android/iconos.py
  aapt package -f -m -J $T/gen -M android/AndroidManifest.xml -S android/res -I "$SDK"
  javac -nowarn -Xlint:-options -source 8 -target 8 -encoding UTF-8 -bootclasspath "$SDK" -d $T/clases $(find android/src $T/gen -name '*.java')
  dalvik-exchange --dex --min-sdk-version=26 --output=$T/raiz/classes.dex $T/clases
  aapt package -f -M android/AndroidManifest.xml -S android/res -I "$SDK" -0 arsc -F $T/base.apk
  (cd $T/raiz && aapt add ../base.apk $(find . -type f | sed 's|^\./||') >/dev/null)
  zipalign -f -p 4 $T/base.apk $T/alineada.apk
  # 5. Firma. La clave se crea la primera vez: guárdala, sin ella no se puede actualizar la aplicación instalada.
  K=android/firma; mkdir -p $K
  if [ ! -f $K/dialogo.jks ]; then
    head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > $K/clave.txt
    keytool -genkeypair -keystore $K/dialogo.jks -storepass:file $K/clave.txt -alias dialogo -keyalg RSA -keysize 3072 -validity 10000 -dname "CN=Dialogo" 2>/dev/null
  fi
  apksigner sign --ks $K/dialogo.jks --ks-pass file:$K/clave.txt --out "salida/Dialogo-$V-android.apk" $T/alineada.apk
  apksigner verify "salida/Dialogo-$V-android.apk"
  rm -rf $T salida/*.idsig
fi
ls -la salida
