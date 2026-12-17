#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Toggle System Proxy
# @raycast.mode compact

# Optional parameters:
# @raycast.icon 🌐
# @raycast.packageName Miko

if /usr/local/bin/miko sysproxy status | /usr/bin/grep -q "ON"; then
  OUT="$(/usr/local/bin/miko sysproxy off 2>&1)"
else
  OUT="$(/usr/local/bin/miko sysproxy on 2>&1)"
fi
FIRST="$(echo "$OUT" | /usr/bin/head -n 1 | /usr/bin/tr '"' "'")"
echo "$FIRST"
/usr/bin/osascript -e "display notification \"$FIRST\" with title \"Miko System Proxy\""
