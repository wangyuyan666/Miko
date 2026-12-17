#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Mihomo Status
# @raycast.mode compact

# Optional parameters:
# @raycast.icon 📊
# @raycast.packageName Miko

STATUS="$(/usr/local/bin/miko status 2>&1)"
API="$(echo "$STATUS" | /usr/bin/awk -F'Mihomo API:[[:space:]]*' '/^Mihomo API:/{print $2}')"
PROF="$(echo "$STATUS" | /usr/bin/awk -F'Active Profile:[[:space:]]*' '/^Active Profile:/{print $2}')"
TUN="$(/usr/local/bin/miko tun status 2>&1 | /usr/bin/awk '{print $NF}')"
SP="$(/usr/local/bin/miko sysproxy status 2>&1 | /usr/bin/awk '{print $NF}')"

MSG="API: ${API:-unknown} | Profile: ${PROF:-none} | TUN: ${TUN:-?} | SysProxy: ${SP:-?}"
echo "$MSG"
/usr/bin/osascript -e "display notification \"$MSG\" with title \"Miko Status\""
