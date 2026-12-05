#!/usr/bin/env bash
# Deploy from your own machine (no GitHub needed), after `terraform apply`.
# Needs: AWS CLI signed in, Docker running, Go and Node installed.
#   ./scripts/deploy.sh
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tf() { terraform -chdir="$root/infra/terraform" output -raw "$1"; }

region=$(terraform -chdir="$root/infra/terraform" console <<<'var.aws_region' | tr -d '"')
repo=$(tf ecr_repository_url)
cluster=$(tf ecs_cluster)
service=$(tf ecs_service)
bucket=$(tf web_bucket)
dist=$(tf cloudfront_distribution_id)
tag=$(git -C "$root" rev-parse --short HEAD 2>/dev/null || date +%s)

echo "==> Signing in to ECR ($region)"
aws ecr get-login-password --region "$region" | docker login --username AWS --password-stdin "${repo%%/*}"

echo "==> Building and pushing the server image ($tag)"
docker build --platform linux/amd64 -t "$repo:latest" -t "$repo:$tag" "$root"
docker push "$repo:$tag"
docker push "$repo:latest"

echo "==> Rolling out the server"
aws ecs update-service --region "$region" --cluster "$cluster" --service "$service" --force-new-deployment > /dev/null
aws ecs wait services-stable --region "$region" --cluster "$cluster" --services "$service"

echo "==> Building the web app"
(cd "$root/web" && npm ci && npm run wasm && npm run build)

echo "==> Uploading the web app"
"$root/scripts/upload-web.sh" "$bucket" "$dist"

echo
echo "Done: $(tf app_url)"
