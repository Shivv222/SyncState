variable "project" {
  description = "Name prefix for every resource."
  type        = string
  default     = "statesync"
}

variable "aws_region" {
  description = "Region to deploy to, e.g. ap-south-1 (Mumbai) or me-central-1 (UAE)."
  type        = string
  default     = "ap-south-1"
}

variable "github_repo" {
  description = "GitHub repository allowed to deploy, as owner/name. Leave empty to skip the GitHub deploy role."
  type        = string
  default     = ""
}

variable "create_github_oidc_provider" {
  description = "Create the GitHub OIDC provider. Set false if your AWS account already has one (only one is allowed per account)."
  type        = bool
  default     = true
}

variable "auth_mode" {
  description = "cognito = real sign-in with Amazon Cognito; demo = no sign-in, private random session per browser."
  type        = string
  default     = "cognito"
  validation {
    condition     = contains(["cognito", "demo"], var.auth_mode)
    error_message = "auth_mode must be cognito or demo."
  }
}

variable "cognito_self_signup" {
  description = "Let visitors create their own account on the sign-in page. False = only admins add users."
  type        = bool
  default     = true
}

variable "extra_callback_urls" {
  description = "More sign-in return URLs, e.g. [\"https://13-235-10-20.sslip.io/\"] for the EC2 option."
  type        = list(string)
  default     = []
}

variable "image_tag" {
  description = "Container image tag the ECS service runs. The deploy workflow pushes :latest and forces a new deployment."
  type        = string
  default     = "latest"
}

variable "task_cpu" {
  type    = number
  default = 256
}

variable "task_memory" {
  type    = number
  default = 512
}

variable "db_instance_class" {
  description = "RDS size. db.t4g.micro is free-tier eligible for 12 months on new accounts."
  type        = string
  default     = "db.t4g.micro"
}

variable "db_multi_az" {
  description = "Standby database in a second zone (production). Doubles the database cost."
  type        = bool
  default     = false
}

variable "db_deletion_protection" {
  description = "Block terraform destroy from deleting the database. Turn on for real data."
  type        = bool
  default     = false
}

variable "action_latency_ms" {
  description = "Simulated depot response time for Dispatch / Notify driver, so the demo can show 'Sent · no reply yet'."
  type        = number
  default     = 1500
}

variable "alarm_email" {
  description = "Email for CloudWatch alarms (confirm the subscription email). Empty = no notifications."
  type        = string
  default     = ""
}

variable "log_retention_days" {
  type    = number
  default = 30
}
