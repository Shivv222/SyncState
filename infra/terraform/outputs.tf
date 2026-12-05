output "app_url" {
  description = "Open this on the laptop and the tablet."
  value       = local.app_url
}

output "dashboard_url" {
  value = "https://${var.aws_region}.console.aws.amazon.com/cloudwatch/home?region=${var.aws_region}#dashboards/dashboard/${aws_cloudwatch_dashboard.main.dashboard_name}"
}

output "ecr_repository_url" {
  value = aws_ecr_repository.server.repository_url
}

output "web_bucket" {
  value = aws_s3_bucket.web.bucket
}

output "cloudfront_distribution_id" {
  value = aws_cloudfront_distribution.main.id
}

output "ecs_cluster" {
  value = aws_ecs_cluster.main.name
}

output "ecs_service" {
  value = aws_ecs_service.server.name
}

output "cognito_user_pool_id" {
  value = aws_cognito_user_pool.main.id
}

output "cognito_sign_in_domain" {
  value = "${aws_cognito_user_pool_domain.main.domain}.auth.${var.aws_region}.amazoncognito.com"
}

output "github_deploy_role_arn" {
  value = local.github_enabled ? aws_iam_role.github_deploy[0].arn : ""
}

# Paste this to configure the GitHub deploy workflow (needs the gh CLI).
output "github_variables_command" {
  value = !local.github_enabled ? "set github_repo to enable GitHub deploys" : join(" && ", [
    "gh variable set AWS_REGION --repo ${var.github_repo} --body ${var.aws_region}",
    "gh variable set AWS_ROLE_ARN --repo ${var.github_repo} --body ${aws_iam_role.github_deploy[0].arn}",
    "gh variable set ECR_REPOSITORY_URL --repo ${var.github_repo} --body ${aws_ecr_repository.server.repository_url}",
    "gh variable set ECS_CLUSTER --repo ${var.github_repo} --body ${aws_ecs_cluster.main.name}",
    "gh variable set ECS_SERVICE --repo ${var.github_repo} --body ${aws_ecs_service.server.name}",
    "gh variable set WEB_BUCKET --repo ${var.github_repo} --body ${aws_s3_bucket.web.bucket}",
    "gh variable set CLOUDFRONT_ID --repo ${var.github_repo} --body ${aws_cloudfront_distribution.main.id}",
  ])
}
