#!/bin/bash

# Required parameters:
# @raycast.schemaVersion 1
# @raycast.title Toggle Mihomo TUN
# @raycast.mode silent

# Optional parameters:
# @raycast.icon 🛡️
# @raycast.packageName Miko

if /usr/local/bin/miko tun status | /usr/bin/grep -q "ON"; then
  OUT="$(/usr/local/bin/miko tun off 2>&1)"
  CODE=$?
  SUB="⚪ TUN Disabled"
  BODY="Transparent proxy off · System DNS restored"
else
  OUT="$(/usr/local/bin/miko tun on 2>&1)"
  CODE=$?
  SUB="🟢 TUN Enabled"
  BODY="Transparent proxy active · DNS → 198.18.0.2"
fi

if [ $CODE -ne 0 ]; then
  SUB="❌ TUN Toggle Failed"
  BODY="$(echo "$OUT" | /usr/bin/head -n 1 | /usr/bin/tr '"' "'" | /usr/bin/cut -c 1-120)"
fi

/usr/bin/osascript -e "display notification \"${BODY}\" with title \"Miko\" subtitle \"${SUB}\""
