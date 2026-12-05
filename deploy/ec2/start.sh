#!/bin/bash
# Build and start the app. The address is made from this instance's public IP:
#   13.235.10.20 → https://13-235-10-20.sslip.io  (free, HTTPS via Let's Encrypt)
# Set DOMAIN in .env yourself to use your own domain instead.
set -euo pipefail
cd "$(dirname "$0")"

touch .env
if ! grep -q '^POSTGRES_PASSWORD=' .env; then
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" >> .env
fi
if ! grep -q '^CUSTOM_DOMAIN=1' .env; then
  token=$(curl -sfX PUT http://169.254.169.254/latest/api/token -H "X-aws-ec2-metadata-token-ttl-seconds: 60")
  ip=$(curl -sf -H "X-aws-ec2-metadata-token: $token" http://169.254.169.254/latest/meta-data/public-ipv4)
  sed -i '/^DOMAIN=/d' .env
  echo "DOMAIN=${ip//./-}.sslip.io" >> .env
fi

docker compose up -d --build
domain=$(grep '^DOMAIN=' .env | cut -d= -f2)
echo "https://$domain/" | tee /opt/statesync-url.txt
