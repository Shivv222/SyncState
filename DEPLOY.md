# Deploying StateSync Web to AWS

This guide sets up the production design from the problem statement:

```
Browser ──HTTPS──► CloudFront ──► S3 (React app, offline-ready)
                        │
                        └─ /api/*, /ws ──► ALB ──► ECS Fargate (Go sync server)
                                                        │
                                   RDS PostgreSQL ◄─────┤
                                   Cognito (sign-in)    │
                                   CloudWatch (logs, metrics, dashboard, alarms)
```

Everything is in [`infra/terraform`](infra/terraform). It needs no domain name:
CloudFront's `https://dxxxx.cloudfront.net` address is used. Expect about
**15–20 minutes** for the first `terraform apply` (RDS and CloudFront are slow
to create) and roughly **US$45–60/month** while it runs. Run `terraform destroy`
when you're done.

For a cheaper always-on demo (one EC2 instance, ~US$8–10/month) see
[`deploy/ec2`](deploy/ec2/README.md) instead.

---

## 0. What you need

| Tool | Check | Install (Windows) |
|---|---|---|
| AWS account + CLI signed in | `aws sts get-caller-identity` | `aws configure` (or `aws configure sso`) with an admin user |
| Terraform ≥ 1.6 | `terraform version` | `winget install Hashicorp.Terraform` |
| Git + GitHub CLI | `gh auth status` | `gh auth login` |
| Docker Desktop (only for deploying without GitHub) | `docker info` | start Docker Desktop |

## 1. Put the code on GitHub

```bash
cd F:/SHIVPLACEMENT
gh repo create statesync-web --private --source . --push
```

The **ci** workflow runs on every push: Go tests, the convergence simulation,
the web build, the end-to-end demo in Chromium, and `terraform validate`.

## 2. Create the AWS infrastructure

```bash
cd infra/terraform
cp terraform.tfvars.example terraform.tfvars
```

Edit `terraform.tfvars`:

```hcl
aws_region  = "ap-south-1"                     # region close to you
github_repo = "<your-github-user>/statesync-web"
alarm_email = "you@example.com"                 # optional
```

If your AWS account already has a GitHub OIDC provider (from another project),
also set `create_github_oidc_provider = false`.

```bash
terraform init
terraform apply        # review the plan, type "yes"
```

When it finishes it prints `app_url`, `dashboard_url` and more. The server
won't be healthy yet: its image isn't pushed. That is the next step.

## 3. First deploy

### Option A: GitHub Actions (recommended)

Give the deploy workflow the names it needs. Terraform prints the command:

```bash
terraform output -raw github_variables_command | bash
```

Then in GitHub: **Settings → Environments → New environment → `production`**
(you can add yourself as a required reviewer there). Then either push to `main`
or run it by hand:

```bash
gh workflow run deploy
gh run watch
```

The workflow builds the image, pushes it to ECR, rolls out ECS, waits until it's
healthy, builds the web app, uploads it to S3, refreshes CloudFront and checks
`/healthz`. It signs in to AWS with OIDC, so no AWS keys are stored in GitHub.

### Option B: from your machine

With Docker Desktop running, in Git Bash:

```bash
cd F:/SHIVPLACEMENT
./scripts/deploy.sh
```

## 4. Try it

1. Open `app_url` (`terraform output app_url`) on the laptop.
2. **Sign in or create an account.** Cognito emails a verification code.
3. Open the same address on the tablet and sign in with the **same account**.
   (**Use another device** in the app shows a QR code.)
4. Run the demo: plan a trip, cut the laptop's internet (⚡ Simulate problems),
   continue on the tablet, reconnect, resolve the conflict, dispatch.
5. On a phone or tablet, use **Add to Home Screen**: it then opens with no network.

To add users yourself (for example with `cognito_self_signup = false`):

```bash
aws cognito-idp admin-create-user --user-pool-id $(terraform output -raw cognito_user_pool_id) \
  --username someone@example.com --user-attributes Name=email,Value=someone@example.com Name=email_verified,Value=true
```

## 5. Watch it

- **Dashboard:** `terraform output dashboard_url`. It shows sync latency (p50/p95,
  measured by browsers), restore time, conflict rate, operations, connected
  devices, load balancer, ECS and RDS. Custom metrics show up a minute or two
  after the first use.
- **Logs:** CloudWatch → Log groups → `/ecs/statesync`, or
  `aws logs tail /ecs/statesync --follow`.
- **Alarms:** slow sync (p95 > 1 s), no healthy server, 5xx errors. They email
  `alarm_email` once you confirm the subscription email.

## 6. Updating

Push to `main`. After **ci** passes, **deploy** ships it. During the roll-out the
server is down for about a minute. That is on purpose: only one task may own a
user's sync room. Open apps show *Offline* and sync by themselves afterwards, so
nobody loses work.

## 7. Tearing down

```bash
cd infra/terraform
terraform destroy
```

This deletes everything, **including the database**. Set
`db_deletion_protection = true` before you keep real data.

---

## Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `terraform apply` fails on `aws_iam_openid_connect_provider` "already exists" | set `create_github_oidc_provider = false` |
| App loads but stays *Offline* | the ECS task isn't healthy yet. Check `aws ecs describe-services --cluster statesync --services statesync` and the logs. Before the first deploy there is no image |
| `CannotPullContainerError` in ECS events | no image pushed yet: run step 3 |
| Sign-in page says `redirect_mismatch` | the address isn't in the Cognito callback URLs. Add it with `extra_callback_urls` and apply |
| Changes not visible after a deploy | the service worker updates in the background: reload once more, or hard refresh (Ctrl+Shift+R) |
| 403 `forbidden` from the `…elb.amazonaws.com` address | expected: the load balancer only answers CloudFront. Use `app_url` |
| `deploy` workflow: `Not authorized to perform sts:AssumeRoleWithWebIdentity` | `github_repo` in tfvars must match the repo exactly, and the job must run on `main` or in the `production` environment |

## What Terraform creates

| File | Resources |
|---|---|
| [network.tf](infra/terraform/network.tf) | VPC over 2 zones, public subnets (ALB, tasks), private subnets (RDS), security groups (ALB only from CloudFront; tasks only from ALB; DB only from tasks) |
| [frontend.tf](infra/terraform/frontend.tf) | private S3 bucket, CloudFront with origin access control, SPA routing function, `/api/*` + `/ws` routed to the ALB uncached |
| [backend.tf](infra/terraform/backend.tf) | ECR repository, ALB (accepts only requests carrying CloudFront's secret header), ECS cluster, task definition, service, log group, IAM roles |
| [database.tf](infra/terraform/database.tf) | RDS PostgreSQL 16 (encrypted, TLS enforced, 7-day backups), password in Secrets Manager |
| [auth.tf](infra/terraform/auth.tf) | Cognito user pool, hosted sign-in domain, public app client (code + PKCE) |
| [monitoring.tf](infra/terraform/monitoring.tf) | CloudWatch dashboard, alarms, optional SNS email |
| [github.tf](infra/terraform/github.tf) | GitHub OIDC provider and a deploy role limited to this repo's `main` branch |
