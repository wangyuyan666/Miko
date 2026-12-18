#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Toggle System Proxy
# @raycast.mode silent

# Optional parameters:
# @raycast.icon 🌐
# @raycast.packageName Miko

if /usr/local/bin/miko sysproxy status | /usr/bin/grep -q "ON"; then
  OUT="$(/usr/local/bin/miko sysproxy off 2>&1)"
  CODE=$?
  SUB="⚪ System Proxy Disabled"
  BODY="macOS system proxy turned off"
else
  OUT="$(/usr/local/bin/miko sysproxy on 2>&1)"
  CODE=$?
  SUB="🟢 System Proxy Enabled"
  BODY="macOS HTTP/HTTPS/SOCKS proxy active"
fi

if [ $CODE -ne 0 ]; then
  SUB="❌ System Proxy Failed"
  BODY="$(echo "$OUT" | /usr/bin/head -n 1 | /usr/bin/tr '"' "'" | /usr/bin/cut -c 1-120)"
fi

/usr/bin/osascript -e "display notification \"${BODY}\" with title \"Miko\" subtitle \"${SUB}\""
