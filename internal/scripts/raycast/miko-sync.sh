#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Sync Mihomo Config
# @raycast.mode compact

# Optional parameters:
# @raycast.icon 🔄
# @raycast.packageName Miko

OUT="$(/usr/local/bin/miko sync 2>&1)"
FIRST="$(echo "$OUT" | /usr/bin/head -n 1 | /usr/bin/tr '"' "'")"
echo "$FIRST"
/usr/bin/osascript -e "display notification \"$FIRST\" with title \"Miko Sync\""
