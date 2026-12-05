#!/bin/bash
# EC2 "User data" script: paste this whole file into
#   EC2 → Launch instance → Advanced details → User data
# on an Amazon Linux 2023 instance. It installs Docker, downloads the app,
# and starts it with HTTPS at https://<public-ip-with-dashes>.sslip.io
# Progress log on the instance: /var/log/statesync-setup.log
set -euxo pipefail
exec > /var/log/statesync-setup.log 2>&1

REPO=https://github.com/Shivv222/StateSync.git

dnf install -y docker git
systemctl enable --now docker

# Docker Compose + Buildx plugins (not packaged on Amazon Linux 2023).
mkdir -p /usr/local/lib/docker/cli-plugins
arch=$(uname -m)
curl -fsSL "https://github.com/docker/compose/releases/download/v2.29.7/docker-compose-linux-${arch}" \
  -o /usr/local/lib/docker/cli-plugins/docker-compose
bx=$([ "$arch" = "aarch64" ] && echo arm64 || echo amd64)
curl -fsSL "https://github.com/docker/buildx/releases/download/v0.17.1/buildx-v0.17.1.linux-${bx}" \
  -o /usr/local/lib/docker/cli-plugins/docker-buildx
chmod +x /usr/local/lib/docker/cli-plugins/*

# Swap, so a 1 GB free-tier instance can build the image.
if [ ! -f /swapfile ]; then
  dd if=/dev/zero of=/swapfile bs=1M count=2048
  chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
  echo '/swapfile swap swap defaults 0 0' >> /etc/fstab
fi

[ -d /opt/statesync ] || git clone "$REPO" /opt/statesync
chmod +x /opt/statesync/deploy/ec2/start.sh

# Start on every boot (the public IP, and so the link, can change after a stop/start).
cat > /etc/systemd/system/statesync.service <<'EOF'
[Unit]
Description=StateSync Web
After=docker.service network-online.target
Requires=docker.service
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
TimeoutStartSec=1800
ExecStart=/opt/statesync/deploy/ec2/start.sh

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now statesync.service
