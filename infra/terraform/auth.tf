# Amazon Cognito: hosted sign-in page, authorization code + PKCE, no client secret
# (a browser app can't keep one). The server verifies the ID token's signature.

resource "random_id" "cognito_domain" {
  byte_length = 3
}

resource "aws_cognito_user_pool" "main" {
  name = var.project

  username_attributes      = ["email"]
  auto_verified_attributes = ["email"]

  admin_create_user_config {
    allow_admin_create_user_only = !var.cognito_self_signup
  }

  password_policy {
    minimum_length    = 8
    require_lowercase = true
    require_numbers   = true
    require_symbols   = false
    require_uppercase = false
  }

  account_recovery_setting {
    recovery_mechanism {
      name     = "verified_email"
      priority = 1
    }
  }
}

resource "aws_cognito_user_pool_domain" "main" {
  domain       = "${var.project}-${random_id.cognito_domain.hex}"
  user_pool_id = aws_cognito_user_pool.main.id
}

locals {
  app_url = "https://${aws_cloudfront_distribution.main.domain_name}/"
  # The cloud app, plus local runs against the same pool.
  callback_urls = concat([local.app_url, "http://localhost:8080/", "http://localhost:5173/"], var.extra_callback_urls)
}

resource "aws_cognito_user_pool_client" "web" {
  name         = "${var.project}-web"
  user_pool_id = aws_cognito_user_pool.main.id

  generate_secret                      = false
  allowed_oauth_flows_user_pool_client = true
  allowed_oauth_flows                  = ["code"]
  allowed_oauth_scopes                 = ["openid", "email", "profile"]
  supported_identity_providers         = ["COGNITO"]
  callback_urls                        = local.callback_urls
  logout_urls                          = local.callback_urls

  # A dispatcher stays signed in for 30 days; ID tokens last 1 hour and are
  # refreshed in the background (or on reconnect after working offline).
  id_token_validity      = 60
  access_token_validity  = 60
  refresh_token_validity = 30
  token_validity_units {
    id_token      = "minutes"
    access_token  = "minutes"
    refresh_token = "days"
  }

  prevent_user_existence_errors = "ENABLED"
  explicit_auth_flows           = ["ALLOW_REFRESH_TOKEN_AUTH", "ALLOW_USER_SRP_AUTH"]
}
