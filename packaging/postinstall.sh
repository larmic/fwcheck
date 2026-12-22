#!/bin/sh
# Lets systemd see new or changed units. The timer is never enabled here: when fwcheck starts
# testing is the decision of the person (systemctl enable --now fwcheck.timer).
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
fi
