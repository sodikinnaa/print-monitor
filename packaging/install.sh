#!/bin/sh
# Pasang Print Monitor untuk user saat ini (tanpa sudo).
# Jalankan dari folder hasil ekstrak arsip: ./install.sh
# Hapus: ./install.sh --uninstall
set -e
DIR=$(cd "$(dirname "$0")" && pwd)
BIN="$HOME/.local/bin"
APPS="$HOME/.local/share/applications"
ICONS="$HOME/.local/share/icons/hicolor"

if [ "$1" = "--uninstall" ]; then
  rm -f "$BIN/print-monitor" "$APPS/print-monitor.desktop" "$ICONS/scalable/apps/print-monitor.svg"
  for s in 16 32 48 64 128 256 512; do rm -f "$ICONS/${s}x${s}/apps/print-monitor.png"; done
  echo "Print Monitor dihapus."
  exit 0
fi

mkdir -p "$BIN" "$APPS" "$ICONS/scalable/apps"
# cp ke file sementara lalu mv supaya aman walau aplikasi sedang berjalan
cp "$DIR/print-monitor" "$BIN/.print-monitor.new" && mv -f "$BIN/.print-monitor.new" "$BIN/print-monitor"
chmod 755 "$BIN/print-monitor"
sed "s#^Exec=.*#Exec=$BIN/print-monitor#" "$DIR/packaging/print-monitor.desktop" > "$APPS/print-monitor.desktop"
cp "$DIR/assets/logo.svg" "$ICONS/scalable/apps/print-monitor.svg"
for s in 16 32 48 64 128 256 512; do
  mkdir -p "$ICONS/${s}x${s}/apps"
  cp "$DIR/assets/icons/$s.png" "$ICONS/${s}x${s}/apps/print-monitor.png"
done
command -v gtk-update-icon-cache >/dev/null && gtk-update-icon-cache -f -t "$ICONS" >/dev/null 2>&1 || true
command -v update-desktop-database >/dev/null && update-desktop-database "$APPS" >/dev/null 2>&1 || true
echo "Print Monitor terpasang. Buka dari menu aplikasi atau jalankan: print-monitor"
