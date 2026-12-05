# Put StateSync online (one EC2 server, ~5 minutes of clicking)

One small server runs everything: Caddy (free HTTPS) → Go server (API, WebSocket, app) → Postgres.
No sign-in: every visitor gets their own private session to play in, and
**Use another device** in the app gives a QR code to continue on a phone or tablet.

Cost: free for 12 months on a new AWS account (`t3.micro`/`t2.micro` free tier), otherwise about US$8–10/month.

## 1. Launch the server

AWS console → **EC2** → **Launch instance**:

| Setting | Value |
|---|---|
| Name | `statesync` |
| Image | **Amazon Linux 2023** (the default) |
| Instance type | `t3.micro` (free tier) or `t3.small` (builds faster) |
| Key pair | *Proceed without a key pair* is fine (or create one if you want SSH) |
| Network settings | tick **Allow HTTPS traffic from the internet** and **Allow HTTP traffic from the internet** |
| Storage | 16 GiB |
| Advanced details → **User data** | paste the whole of [`user-data.sh`](user-data.sh) |

Click **Launch instance**.

## 2. Get the link

Open the instance and copy its **Public IPv4 address**, e.g. `13.235.10.20`.
Your link is that address with dashes, plus `.sslip.io`:

```
https://13-235-10-20.sslip.io
```

The first start takes **about 10 minutes** (it builds the app on the server; less
on `t3.small`). Until then the page doesn't load. That's normal.

Share the link. Anyone can open it on a laptop, phone or tablet.

## Updating after you push new code

EC2 → select the instance → **Connect** → **EC2 Instance Connect** → Connect, then:

```bash
cd /opt/statesync && sudo git pull && sudo deploy/ec2/start.sh
```

## If something is wrong

In the same browser terminal (**Connect → EC2 Instance Connect**):

```bash
sudo tail -50 /var/log/statesync-setup.log                         # first-boot setup
sudo docker compose -f /opt/statesync/deploy/ec2/compose.yml ps     # is it running?
sudo docker compose -f /opt/statesync/deploy/ec2/compose.yml logs --tail 50 caddy app
cat /opt/statesync-url.txt                                          # the link
```

- **Link stopped working after Stop/Start:** the public IP changed, and so did the
  link. Check the new IP (or `cat /opt/statesync-url.txt`). To keep one IP
  forever: EC2 → **Elastic IPs** → Allocate → Associate with the instance, then
  `sudo /opt/statesync/deploy/ec2/start.sh`.
- **Certificate error for a few minutes on first start:** Caddy is still getting the
  HTTPS certificate. Wait a minute and reload.

## Own domain (optional)

Point an `A` record at the server's IP, then on the server:

```bash
cd /opt/statesync/deploy/ec2
sudo sed -i '/^DOMAIN=/d' .env
echo -e "DOMAIN=app.example.com\nCUSTOM_DOMAIN=1" | sudo tee -a .env
sudo ./start.sh
```
