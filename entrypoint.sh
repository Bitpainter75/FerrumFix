#!/bin/sh
# Start im Container: das Plugin läuft als der Benutzer mit PUID und PGID (Vorgabe 1000), auf
# einem Synology etwa die Nummern des eigenen Kontos. Das Skript läuft als root, legt den
# Datenordner an, gibt ihn diesem Benutzer und startet das Plugin dann ohne root. Den Ordner der
# Downloads (oft eine Freigabe des NAS) fasst es nie an, es prüft nur, ob er beschreibbar ist.
set -eu

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
case "$PUID$PGID" in
  *[!0-9]*) echo "ferrumfix: PUID and PGID must be numbers" >&2; exit 2 ;;
esac

data="${FERRUMFIX_DATA:-/data}"
if [ "$(id -u)" = "0" ]; then
  if [ "$PUID" = "0" ]; then
    echo "ferrumfix: refusing to run as root, set PUID to an ordinary user" >&2
    exit 2
  fi
  mkdir -p "$data"
  if [ "$(stat -c %u:%g "$data")" != "$PUID:$PGID" ] || [ -n "$(find "$data" -mindepth 1 -maxdepth 1 \( \! -user "$PUID" -o \! -group "$PGID" \) -print -quit)" ]; then
    echo "ferrumfix: giving $data to $PUID:$PGID"
    chown -R "$PUID:$PGID" "$data"
  fi
  if ! su-exec "$PUID:$PGID" sh -c 'test -w "$1" && test -x "$1"' _ "$data"; then
    echo "ferrumfix: $data is not writable for $PUID:$PGID; check the folder permissions on the host (on a Synology also the ACL of the shared folder)" >&2
    exit 1
  fi
  downloads="${FERRUMFIX_DOWNLOADS:-/downloads}"
  mkdir -p "$downloads"
  if ! su-exec "$PUID:$PGID" sh -c 'test -w "$1" && test -x "$1"' _ "$downloads"; then
    echo "ferrumfix: $downloads is not writable for $PUID:$PGID; give that user write access to the folder on the host" >&2
    exit 1
  fi
  exec su-exec "$PUID:$PGID" "$@"
fi
exec "$@"
