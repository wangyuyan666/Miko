#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Mihomo Status
# @raycast.mode silent

# Optional parameters:
# @raycast.icon 📊
# @raycast.packageName Miko

STATUS="$(/usr/local/bin/miko status 2>&1)"
API="$(echo "$STATUS" | /usr/bin/awk -F'Mihomo API:[[:space:]]*' '/^Mihomo API:/{print $2}')"
PROF="$(echo "$STATUS" | /usr/bin/awk -F'Active Profile:[[:space:]]*' '/^Active Profile:/{print $2}')"
TUN="$(/usr/local/bin/miko tun status 2>&1 | /usr/bin/awk '{print $NF}')"
SP="$(/usr/local/bin/miko sysproxy status 2>&1 | /usr/bin/awk '{print $NF}')"

if echo "$API" | /usr/bin/grep -q "^online"; then
  VER="$(echo "$API" | /usr/bin/sed -E 's/^online \(([^)]+)\).*/\1/')"
  SUB="🟢 Online · ${VER}"
else
  SUB="🔴 Offline"
fi

if [ "$TUN" = "ON" ]; then TUN_ICON="🟢"; else TUN_ICON="⚪"; fi
if [ "$SP" = "ON" ]; then SP_ICON="🟢"; else SP_ICON="⚪"; fi

BODY="Profile: ${PROF:-none} · TUN ${TUN_ICON} · Proxy ${SP_ICON}"
/usr/bin/osascript -e "display notification \"${BODY}\" with title \"Miko\" subtitle \"${SUB}\""
