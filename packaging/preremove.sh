#!/bin/sh
# On removal (not on an upgrade) the timer stops: nothing is left to run. deb passes "remove",
# rpm the number of versions left, 0.
set -e
case "${1:-}" in
  remove | purge | 0)
    if [ -d /run/systemd/system ]; then
      systemctl disable --now fwcheck.timer >/dev/null 2>&1 || true
    fi
    ;;
esac
