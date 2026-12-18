#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Sync Mihomo Config
# @raycast.mode silent

# Optional parameters:
# @raycast.icon 🔄
# @raycast.packageName Miko

OUT="$(/usr/local/bin/miko sync 2>&1)"
CODE=$?

if [ $CODE -eq 0 ]; then
  PROF="$(echo "$OUT" | /usr/bin/head -n 1 | /usr/bin/sed -E 's/^Profile "([^"]+)".*/\1/')"
  if echo "$OUT" | /usr/bin/grep -q "unchanged"; then
    SUB="✅ Up to Date"
    BODY="Profile '${PROF:-default}' has no changes"
  else
    SUB="✅ Config Synced"
    BODY="Profile '${PROF:-default}' updated & hot-reloaded"
  fi
else
  SUB="❌ Sync Failed"
  ERR_LINE="$(echo "$OUT" | /usr/bin/grep -i 'level=error' | /usr/bin/tail -n 1 | /usr/bin/sed -E 's/.*msg="([^"]+)".*/\1/')"
  if [ -z "$ERR_LINE" ]; then
    ERR_LINE="$(echo "$OUT" | /usr/bin/head -n 1)"
  fi
  BODY="$(echo "$ERR_LINE" | /usr/bin/tr '"' "'" | /usr/bin/cut -c 1-120)"
fi

/usr/bin/osascript -e "display notification \"${BODY}\" with title \"Miko\" subtitle \"${SUB}\""
