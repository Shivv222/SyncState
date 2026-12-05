#!/usr/bin/env bash
# Upload the built web app (web/dist) to S3 and refresh CloudFront.
#   ./scripts/upload-web.sh <bucket> <cloudfront-distribution-id>
set -euo pipefail
bucket=${1:?bucket}
dist_id=${2:?cloudfront distribution id}
cd "$(dirname "$0")/../web/dist"

# 1. Content-hashed files first, so the new index.html never points at
#    something that isn't there yet. Old ones are kept for open tabs.
aws s3 sync assets "s3://$bucket/assets" --cache-control "public,max-age=31536000,immutable"

# 2. The engine, with the right type (browsers need it to stream-compile).
aws s3 cp engine.wasm "s3://$bucket/engine.wasm" --content-type application/wasm --cache-control no-cache

# 3. Everything with a fixed name (index.html, sw.js, wasm_exec.js, icons…):
#    always revalidated, so no device keeps running old rules.
#    (--delete skips excluded paths, so assets/ and engine.wasm stay.)
aws s3 sync . "s3://$bucket" --exclude "assets/*" --exclude "engine.wasm" --cache-control no-cache --delete

aws cloudfront create-invalidation --distribution-id "$dist_id" --paths "/*" --query Invalidation.Id --output text
echo "web app uploaded to s3://$bucket"
