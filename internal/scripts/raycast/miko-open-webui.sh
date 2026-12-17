#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Open Miko Panel
# @raycast.mode silent

# Optional parameters:
# @raycast.icon 🎛️
# @raycast.packageName Miko

if ! /usr/bin/curl -fsS --max-time 1 http://127.0.0.1:9099/api/status >/dev/null 2>&1; then
  /usr/local/bin/miko serve --daemon >/dev/null 2>&1 || true
  sleep 0.4
fi
/usr/bin/open "http://127.0.0.1:9099"
