#!/bin/sh
# Instala Diálogo para tu usuario, sin permisos de administrador. Para quitarlo: ./instalar.sh quitar
set -e
cd "$(dirname "$0")"
D="$HOME/.local"
if [ "$1" = quitar ]; then
  rm -f "$D/bin/dialogo" "$D/share/applications/dialogo.desktop" "$D/share/icons/hicolor/scalable/apps/dialogo.svg"
  echo "Diálogo quitado. Tus conversaciones y modelos siguen en ${XDG_DATA_HOME:-$D/share}/dialogo"
  exit
fi
mkdir -p "$D/bin" "$D/share/applications" "$D/share/icons/hicolor/scalable/apps"
install -m 755 dialogo "$D/bin/dialogo"
cp icono.svg "$D/share/icons/hicolor/scalable/apps/dialogo.svg"
cat > "$D/share/applications/dialogo.desktop" <<F
[Desktop Entry]
Type=Application
Name=Diálogo
Comment=Dos agentes de IA que conversan y aprenden uno del otro
Exec="$D/bin/dialogo"
Icon=dialogo
Terminal=false
Categories=Utility;
F
echo "Instalado. Ábrelo desde el menú de aplicaciones o con: $D/bin/dialogo"
