#!/usr/bin/env bash
# In địa chỉ Cloudflare quick tunnel hiện tại của ML (điền vào ML_SERVICE_URL trên Render).
set -euo pipefail
cd "$(dirname "$0")"
url=$(docker compose --profile tunnel logs tunnel 2>&1 | grep -oE 'https://[a-z0-9-]+\.trycloudflare\.com' | grep -v '//api\.' | tail -1 || true)
if [ -z "$url" ]; then
  echo "Chưa thấy địa chỉ tunnel. Bật bằng: docker compose --profile tunnel up -d tunnel" >&2
  exit 1
fi
echo "$url"
