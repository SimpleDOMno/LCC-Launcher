#!/bin/bash
# T-1001 (D-51): runs one Hex & Haggle world server and turns SIGTERM / SIGINT into a clean stop.
# Godot 4.7.2 on Linux ends a headless process on SIGTERM at once (no save, no END to the clients; measured on update-server
# 2026-11-16). The game stops cleanly when <save dir>/stop.request appears (ServerRuntime polls it every second: saves,
# ends the session, exits 0), so this wrapper writes that file on a signal and waits for the game to exit.
#   tools/server/hh-server.sh <server binary> --server --world=<id> --worlds-root=<dir> [--save-dir=<dir>] [game args...]
# systemd: ExecStart=.../hh-server.sh ...; KillMode=mixed or the default control-group with TimeoutStopSec=45.
set -u
bin=$1; shift
world="world1"; root=""; save=""
for a in "$@"; do
  case "$a" in
    --world=*) world=${a#--world=} ;;
    --worlds-root=*) root=${a#--worlds-root=} ;;
    --save-dir=*) save=${a#--save-dir=} ;;
  esac
done
if [ -z "$save" ]; then
  if [ -z "$root" ]; then echo "hh-server.sh: pass --worlds-root=<dir> or --save-dir=<dir>" >&2; exit 2; fi
  save="$root/$world"
fi
mkdir -p "$save"
"$bin" --headless -- "$@" &
child=$!
stopping=0
watch=""
stop() {
  [ $stopping = 1 ] && return
  stopping=1
  echo "hh-server.sh: signal -> $save/stop.request"
  : > "$save/stop.request"
  ( sleep 40; kill -0 $child 2>/dev/null && { echo "hh-server.sh: no clean stop after 40 s, killing $child" >&2; kill -KILL $child; } ) &
  watch=$!
}
trap stop TERM INT
code=0
while true; do
  wait $child
  code=$?
  # wait returns >128 when a trapped signal interrupted it; the child still runs then: wait again for its real exit code
  if [ $code -gt 128 ] && kill -0 $child 2>/dev/null && [ -z "$(ps -o stat= -p $child | grep Z)" ]; then continue; fi
  break
done
[ -n "$watch" ] && kill $watch 2>/dev/null
exit $code
