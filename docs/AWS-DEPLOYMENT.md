# StateSync Web on AWS: how it was deployed, step by step

This is the record of how the live showcase was put on AWS, and everything
needed to run, update, fix, or rebuild it later.

**Live link:** https://15-207-55-186.sslip.io
**Code:** https://github.com/Shivv222/StateSync
**AWS region:** Asia Pacific (Mumbai), `ap-south-1`

---

## Contents

1. [The big picture](#1-the-big-picture)
2. [What you need before starting](#2-what-you-need-before-starting)
3. [Step 1: Put the code on GitHub](#3-step-1-put-the-code-on-github)
4. [Step 2: Launch the EC2 server](#4-step-2-launch-the-ec2-server)
5. [Step 3: Work out the link](#5-step-3-work-out-the-link)
6. [Step 4: Check that it works](#6-step-4-check-that-it-works)
7. [What happens inside the server (explained)](#7-what-happens-inside-the-server-explained)
8. [The files that make this work](#8-the-files-that-make-this-work)
9. [Everyday tasks](#9-everyday-tasks)
10. [Troubleshooting](#10-troubleshooting)
11. [Costs](#11-costs)
12. [Shutting it down](#12-shutting-it-down)
13. [Security notes](#13-security-notes)
14. [The bigger "production" design (not used for the showcase)](#14-the-bigger-production-design-not-used-for-the-showcase)
15. [Glossary](#15-glossary)

---

## 1. The big picture

The whole app runs on **one small virtual computer in AWS** (an *EC2 instance*).
Inside it, three programs run as Docker containers:

```
 Visitor's browser (laptop / phone / tablet)
        │  https://15-207-55-186.sslip.io
        ▼
 ┌──────────────── EC2 instance (Amazon Linux 2023) ────────────────┐
 │                                                                   │
 │  Caddy  (ports 80 + 443)                                          │
 │    • gets a free HTTPS certificate from Let's Encrypt             │
 │    • passes every request on to the app                           │
 │        │                                                          │
 │        ▼                                                          │
 │  app  (Go server, port 8080, not exposed to the internet)         │
 │    • serves the React web app (HTML, JS, the WASM engine)         │
 │    • /ws: live sync between devices (WebSocket)                   │
 │    • /api/*: dispatch actions, history, etc.                      │
 │        │                                                          │
 │        ▼                                                          │
 │  db  (PostgreSQL 16, not exposed to the internet)                 │
 │    • stores every change, snapshots, devices, action ledger       │
 │    • data lives in a Docker volume, so it survives restarts       │
 └───────────────────────────────────────────────────────────────────┘
```

**Why this design for a showcase:**

| Choice | Reason |
|---|---|
| One EC2 server | Cheapest and simplest. Free for 12 months on a new AWS account |
| Docker Compose | One command starts all three programs, the same way every time |
| Caddy | Gets and renews HTTPS certificates by itself, with no setup |
| sslip.io address | A free web address made from the IP. No domain to buy |
| No sign-in (`AUTH_MODE=demo`) | Anyone can play straight away. Each browser gets its own private session |

**HTTPS is required**, not just nice to have: the app's offline mode (service
worker) and the browser crypto it uses only work on `https://` pages.

---

## 2. What you need before starting

- An **AWS account**, signed in to the console at https://console.aws.amazon.com
- A **GitHub account** with the code pushed to a **public** repository
  (the server downloads the code from GitHub, without a password)
- About 15 minutes

No software needs to be installed on your own computer for this deployment.

---

## 3. Step 1: Put the code on GitHub

The server gets the code by running `git clone` on the repository, so the code
must be on GitHub first.

From the project folder on your computer:

```bash
cd F:\SHIVPLACEMENT
git remote add origin https://github.com/Shivv222/StateSync.git   # done once
git push -u origin main
```

Check: open https://github.com/Shivv222/StateSync and you should see the files.

> The repository must stay **public**, or the server can't download it.
> (For a private repo you would need a deploy key. Not covered here.)

---

## 4. Step 2: Launch the EC2 server

1. Sign in to the AWS console.
2. **Top-right corner:** choose the region **Asia Pacific (Mumbai) ap-south-1**.
   (Any region works. Mumbai is closest for users in India.)
3. Search for **EC2** in the top search bar and open it.
4. Click **Launch instance** (orange button).
5. Fill in the form:

| Section | What to choose | Why |
|---|---|---|
| **Name** | `statesync` | Just a label |
| **Application and OS Images** | **Amazon Linux 2023** (the default, "Free tier eligible") | The setup script is written for this system |
| **Instance type** | `t3.micro` (free tier) or `t3.small` (builds faster, small cost) | 1 GB of memory is enough to run the app. The script adds swap space so it can also build it |
| **Key pair (login)** | *Proceed without a key pair* | We log in through the browser (EC2 Instance Connect) instead |
| **Network settings** | ✅ **Allow HTTPS traffic from the internet**<br>✅ **Allow HTTP traffic from the internet**<br>(SSH can stay as it is) | 443 = the website. 80 = needed by Let's Encrypt to issue the certificate, then redirects to HTTPS |
| **Configure storage** | **16 GiB** gp3 | Room for Docker images and the database (8 GiB fills up during the build) |
| **Advanced details → User data** (at the very bottom) | Paste the **entire** contents of [`deploy/ec2/user-data.sh`](../deploy/ec2/user-data.sh) | This script sets up everything automatically on first boot |

6. Click **Launch instance**.

That's all the clicking. The server now sets itself up; see
[section 7](#7-what-happens-inside-the-server-explained) for exactly what it does.

---

## 5. Step 3: Work out the link

1. EC2 → **Instances** (left menu) → click the `statesync` instance.
2. In the details panel, copy the **Public IPv4 address**. Ours is `15.207.55.186`.
3. Replace every dot with a dash, put `https://` in front and `.sslip.io` after it:

```
15.207.55.186   →   https://15-207-55-186.sslip.io
```

**What is sslip.io?** A free public service: any name like
`15-207-55-186.sslip.io` automatically points to the IP `15.207.55.186`. That
gives the server a real web address, so Let's Encrypt can issue an HTTPS
certificate for it, without buying a domain.

The server also writes the link to a file; see [section 9](#9-everyday-tasks).

---

## 6. Step 4: Check that it works

The **first start takes about 10 minutes** (on `t3.micro`): the server installs
Docker, downloads the code, and builds the app. Until then the page won't load.

Check from any browser:

| Open this | Expected |
|---|---|
| `https://15-207-55-186.sslip.io/healthz` | `ok` |
| `https://15-207-55-186.sslip.io/api/config` | `{"auth":"demo"}` |
| `https://15-207-55-186.sslip.io/` | The StateSync app |

Or from a terminal:

```bash
curl https://15-207-55-186.sslip.io/healthz
```

On our deployment all three checks passed, and the full automated demo test
(`node web/e2e/demo.mjs https://15-207-55-186.sslip.io`) passed every step:
offline editing, handoff to another device, conflict resolution, a dispatch
request lost and safely retried, timeline rewind, and opening with no network.

---

## 7. What happens inside the server (explained)

### 7.1 First boot: `user-data.sh`

AWS runs the *User data* script **once**, as the administrator (root), the
first time the instance starts. Everything it prints goes to
`/var/log/statesync-setup.log`. In order, it:

| # | What it does | Why |
|---|---|---|
| 1 | `dnf install -y docker git` | Installs Docker (runs the containers) and Git (downloads the code) |
| 2 | `systemctl enable --now docker` | Starts Docker now and on every boot |
| 3 | Downloads the **Docker Compose** and **Buildx** plugins | Amazon Linux doesn't ship them. Compose starts the three containers together; Buildx builds images |
| 4 | Creates a **2 GB swap file** | Spare memory on disk. A 1 GB instance would run out of memory while building the app |
| 5 | `git clone https://github.com/Shivv222/StateSync.git /opt/statesync` | Puts the code in `/opt/statesync` |
| 6 | Creates a **systemd service** `statesync.service` | So the app starts again by itself after every reboot |
| 7 | `systemctl enable --now statesync.service` | Starts the app now. This runs `start.sh` |

### 7.2 Every boot: `start.sh`

[`deploy/ec2/start.sh`](../deploy/ec2/start.sh) runs on every boot (through the
systemd service), and also by hand when updating:

1. Creates `deploy/ec2/.env` (settings file) if it doesn't exist.
2. **Database password:** the first time, generates a random 48-character
   password (`openssl rand -hex 24`) and saves it in `.env`. It is kept after that.
3. **Address:** asks AWS for the instance's current public IP (through the
   *instance metadata service* at `169.254.169.254`, which only the instance
   itself can reach), and writes `DOMAIN=15-207-55-186.sslip.io` into `.env`.
   It does this on every boot, so the link stays right even if the IP changes.
4. Runs `docker compose up -d --build`, which builds the app image and starts
   (or updates) the three containers.
5. Saves the link to `/opt/statesync-url.txt`.

### 7.3 Building the app image: `Dockerfile`

[`Dockerfile`](../Dockerfile) builds in three stages:

| Stage | Base image | What it produces |
|---|---|---|
| 1. Go | `golang:1.25-alpine` | The Go server binary, plus the shared rules engine compiled to WebAssembly (`engine.wasm`) for the browser |
| 2. Web | `node:20-alpine` | The React app (`npm run build`), with `engine.wasm` included so the browser runs the same rules as the server |
| 3. Runtime | `distroless/static` | A tiny final image with only the server binary and the built web app. Runs as a non-root user |

### 7.4 Running the containers: `compose.yml`

[`deploy/ec2/compose.yml`](../deploy/ec2/compose.yml) defines:

| Container | Image | Settings that matter |
|---|---|---|
| `db` | `postgres:16-alpine` | Password from `.env`. Data in the `pgdata` volume. Not reachable from the internet |
| `app` | built from the `Dockerfile` | `DATABASE_URL` points at `db`. `AUTH_MODE=demo` (no sign-in). `ALLOWED_ORIGINS` = the domain (WebSocket security check). `LAN_DISCOVERY=off` |
| `caddy` | `caddy:2-alpine` | The only container with open ports (80, 443). Certificates stored in the `caddy_data` volume |

All three have `restart: unless-stopped`: if one crashes, Docker restarts it.

### 7.5 HTTPS: `Caddyfile`

```
{$DOMAIN} {
	encode zstd gzip
	reverse_proxy app:8080
}
```

- `{$DOMAIN}` is replaced with `15-207-55-186.sslip.io`.
- On first start, Caddy asks **Let's Encrypt** for a certificate. Let's Encrypt
  checks that the name really points at this server (over port 80), then issues it.
- Caddy renews it automatically before it expires (every ~60 days).
- `encode` compresses responses. `reverse_proxy` hands requests to the Go server.
- Plain `http://` visits are redirected to `https://` (the `308` response).

### 7.6 Timeline of a first start (approximate, t3.micro)

| Time | What's happening |
|---|---|
| 0:00 | Instance boots, user-data starts |
| ~1:00 | Docker, Compose, swap ready. Code cloned |
| ~1:30 | Image build starts: Go server and WASM engine |
| ~5:00 | Web app build (npm install + vite build) |
| ~9:00 | Containers start. Postgres creates its tables. Caddy gets the certificate |
| ~10:00 | Site live at the https link |

---

## 8. The files that make this work

| File | Role |
|---|---|
| [`deploy/ec2/user-data.sh`](../deploy/ec2/user-data.sh) | First-boot setup, pasted into EC2 "User data" |
| [`deploy/ec2/start.sh`](../deploy/ec2/start.sh) | Works out the address, makes the password, builds and starts everything |
| [`deploy/ec2/compose.yml`](../deploy/ec2/compose.yml) | The three containers and their settings |
| [`deploy/ec2/Caddyfile`](../deploy/ec2/Caddyfile) | HTTPS + forwarding to the app |
| [`deploy/ec2/.env.example`](../deploy/ec2/.env.example) | Example of the settings file (the real `.env` exists only on the server) |
| [`Dockerfile`](../Dockerfile) | How the app image is built |
| [`.dockerignore`](../.dockerignore) | Files left out of the image build (node_modules, infra, etc.) |

**Where things are on the server:**

| Path | Contents |
|---|---|
| `/opt/statesync` | The code (a git checkout) |
| `/opt/statesync/deploy/ec2/.env` | Real settings: `DOMAIN`, `POSTGRES_PASSWORD`. **Secret, never commit it** |
| `/opt/statesync-url.txt` | The current link |
| `/var/log/statesync-setup.log` | Output of the first-boot setup |
| `/etc/systemd/system/statesync.service` | Starts the app on boot |

---

## 9. Everyday tasks

### Open a terminal on the server (no SSH key needed)

EC2 → Instances → select `statesync` → **Connect** → tab **EC2 Instance Connect**
→ **Connect**. A terminal opens in the browser, signed in as `ec2-user`.
Use `sudo` in front of commands that change things.

### See the current link

```bash
cat /opt/statesync-url.txt
```

### Deploy new code (after `git push` from your computer)

```bash
cd /opt/statesync && sudo git pull && sudo deploy/ec2/start.sh
```

This rebuilds the app and restarts only what changed (a few minutes on
t3.micro). Open apps show *Offline* for a moment and then sync by themselves,
because the app is built to survive exactly that.

### Is everything running?

```bash
cd /opt/statesync/deploy/ec2
sudo docker compose ps                  # all three should be "running" / "healthy"
sudo docker compose logs --tail 50 app  # server logs
sudo docker compose logs --tail 50 caddy
```

### Restart everything

```bash
sudo systemctl restart statesync     # or: sudo reboot
```

### Back up the database

```bash
cd /opt/statesync/deploy/ec2
sudo docker compose exec -T db pg_dump -U statesync statesync > ~/statesync-backup.sql
```

Restore into a fresh server:

```bash
sudo docker compose exec -T db psql -U statesync statesync < ~/statesync-backup.sql
```

### Wipe all demo data and start clean

```bash
cd /opt/statesync/deploy/ec2
sudo docker compose down
sudo docker volume rm ec2_pgdata
sudo ./start.sh
```

### Keep the same link forever (Elastic IP)

The public IP changes if the instance is **Stopped and Started** (a reboot
keeps it). To pin it:

1. EC2 → **Elastic IPs** (left menu, under Network & Security) → **Allocate Elastic IP address** → Allocate.
2. Select it → **Actions → Associate Elastic IP address** → choose the `statesync` instance → Associate.
3. On the server, run `sudo /opt/statesync/deploy/ec2/start.sh` (it picks up the new IP).
4. The new link is the Elastic IP with dashes + `.sslip.io`.

> An Elastic IP is free while attached to a running instance, but costs money
> while unattached. Release it if you delete the instance.

### Use your own domain instead of sslip.io

1. At your domain provider, add an **A record**, e.g. `app.example.com` → the server's IP.
2. On the server:

```bash
cd /opt/statesync/deploy/ec2
sudo sed -i '/^DOMAIN=/d' .env
echo -e "DOMAIN=app.example.com\nCUSTOM_DOMAIN=1" | sudo tee -a .env
sudo ./start.sh
```

`CUSTOM_DOMAIN=1` tells `start.sh` not to replace the domain with the sslip.io name.

---

## 10. Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| Page doesn't load at all, minutes after launch | Still building (first start ≈ 10 min) | Wait. Check progress: `sudo tail -f /var/log/statesync-setup.log` |
| Still nothing after 20 minutes | Setup failed | Read `/var/log/statesync-setup.log`, then `sudo journalctl -u statesync --no-pager \| tail -50` |
| Browser says the connection is refused or times out | Security group doesn't allow 80/443 | EC2 → instance → **Security** tab → security group → **Edit inbound rules** → add HTTP (80) and HTTPS (443) from `0.0.0.0/0` |
| Certificate warning for the first minute or two | Caddy is still getting the certificate | Wait and reload. If it persists: `sudo docker compose logs caddy` |
| Link stopped working after Stop/Start | New public IP, so a new link | Use the new IP, or `cat /opt/statesync-url.txt`. Attach an Elastic IP to avoid this |
| `git clone` failed in the setup log | Repository private or renamed | Make it public, then on the server: `sudo git clone https://github.com/Shivv222/StateSync.git /opt/statesync && sudo systemctl restart statesync` |
| Build stopped with "killed" / out of memory | Not enough memory | Check swap is on: `swapon --show`. Or change the instance type to `t3.small` (Stop → Actions → Instance settings → Change instance type → Start) |
| Disk full | Old Docker images | `sudo docker system prune -af` (keeps volumes, i.e. the database) |
| New code not showing after an update | The browser's offline cache shows the old version once | Reload the page once more, or hard refresh (Ctrl+Shift+R) |
| App says *Offline* all the time | The app container is down | `sudo docker compose ps` and `sudo docker compose logs app` |

---

## 11. Costs

| Item | Free tier (first 12 months, new account) | After free tier (Mumbai, approx.) |
|---|---|---|
| EC2 `t3.micro` running 24/7 | 750 hours/month free | ≈ US$8/month |
| 16 GiB gp3 disk | 30 GB free | ≈ US$1.5/month |
| Public IPv4 address | 750 hours/month free | ≈ US$3.6/month |
| Data transfer out | 100 GB/month free | US$0.11/GB after that |
| sslip.io, Let's Encrypt, GitHub | Free | Free |

To avoid surprises: **Billing → Budgets → Create budget** (for example
US$5/month), which sends an email when spending approaches it.

---

## 12. Shutting it down

| Goal | Action | Result |
|---|---|---|
| Pause for a while | EC2 → instance → **Instance state → Stop** | No compute charge (disk still billed, ≈ $1.5/month). Data kept. **The IP and link change** on Start, unless you use an Elastic IP |
| Remove completely | **Instance state → Terminate** | Everything is deleted, including the database. Charges stop |

After terminating, also release any **Elastic IP** (EC2 → Elastic IPs → Release),
or it keeps costing money.

---

## 13. Security notes

- **Only ports 80 and 443 should be open to the internet** (22 for SSH can be
  removed; EC2 Instance Connect works without it from the console in most
  regions). The database and the Go server are not reachable from outside;
  only Caddy is.
- **No sign-in (demo mode):** each browser gets a random private session id.
  Anyone who has a session's link (the QR code / "Use another device" link)
  can open that session. Fine for a showcase; **don't enter real data**.
- The database password is random and stored only in `.env` on the server.
- HTTPS certificates are real (Let's Encrypt) and renewed automatically.
- The app container runs as a non-root user on a minimal ("distroless") image.
- To turn on real accounts later, set `AUTH_MODE=cognito` and the `COGNITO_*`
  values in `.env` (see [DEPLOY.md](../DEPLOY.md) and the main README).

---

## 14. The bigger "production" design (not used for the showcase)

The problem statement describes a fuller AWS architecture. It is written as
Terraform in [`infra/terraform`](../infra/terraform), with a guide in
[DEPLOY.md](../DEPLOY.md). It was **not** used for the live showcase, but it is
ready and validated:

| Part | Showcase (live) | Production design (Terraform) |
|---|---|---|
| Web address + HTTPS | Caddy + sslip.io | CloudFront |
| Web app files | Served by the Go server | S3 bucket behind CloudFront |
| Go server | Docker on one EC2 | ECS Fargate behind a load balancer, image in ECR |
| Database | Postgres container | RDS PostgreSQL (private, encrypted, backups) |
| Sign-in | None (demo) | Amazon Cognito |
| Monitoring | Container logs | CloudWatch dashboard (sync latency, restore time, conflict rate) + alarms |
| Deploys | `git pull && start.sh` | GitHub Actions with an AWS role (no stored keys) |
| Cost | Free tier / ≈ $8–13 per month | ≈ $45–60 per month |

Good talking point for interviews: *"The showcase runs on one EC2 server with
Docker Compose and automatic HTTPS. The production design is in Terraform:
CloudFront, Fargate, RDS, Cognito and a CloudWatch dashboard for sync latency,
restore time and conflict rate."*

---

## 15. Glossary

| Term | Meaning |
|---|---|
| **AWS** | Amazon Web Services, the cloud provider |
| **Region** | A group of AWS data centres in one area, e.g. Mumbai (`ap-south-1`) |
| **EC2 / instance** | A virtual computer rented from AWS |
| **AMI** | The operating system image the instance starts from (here Amazon Linux 2023) |
| **Instance type** | The instance's size (CPU, memory), e.g. `t3.micro` = 2 vCPU, 1 GB |
| **Security group** | The instance's firewall: which ports are open to whom |
| **User data** | A script AWS runs automatically on the instance's first boot |
| **Public IPv4** | The instance's internet address. Changes on Stop/Start |
| **Elastic IP** | A fixed public IP you keep until you release it |
| **EC2 Instance Connect** | Open a terminal on the instance from the AWS console, in the browser |
| **Docker / container** | Packages a program with everything it needs, so it runs the same anywhere |
| **Docker image** | The packaged program. A *container* is a running copy of it |
| **Docker Compose** | Starts several containers together from one file (`compose.yml`) |
| **Volume** | Storage Docker keeps outside the container, so data survives restarts and updates |
| **systemd service** | Linux's way to start a program on boot and keep track of it |
| **Swap** | Disk space used as extra (slow) memory when real memory runs out |
| **Caddy** | Web server that handles HTTPS automatically |
| **Reverse proxy** | A server that receives requests and passes them to another program (Caddy → Go server) |
| **Let's Encrypt** | Free, automated provider of HTTPS certificates |
| **sslip.io** | Free service that turns `1-2-3-4.sslip.io` into the IP `1.2.3.4` |
| **WebSocket** | A connection that stays open, so the server can push changes to devices instantly |
| **Service worker** | Browser feature that lets the app open and work with no internet; needs HTTPS |
| **Free tier** | AWS's free allowance for the first 12 months of a new account |
