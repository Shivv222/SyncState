# CloudWatch dashboard: sync lag, restore time, conflict rate (from the
# server's Embedded Metric Format log lines), plus load balancer, ECS and RDS.

locals {
  ns   = "StateSync"
  dim  = ["Service", var.project]
  alb  = aws_lb.main.arn_suffix
  tg   = aws_lb_target_group.server.arn_suffix
  rdid = aws_db_instance.main.identifier

  metric_widgets = [
    {
      title = "Sync latency (ms) · device → server → device"
      metrics = [
        [local.ns, "SyncLatencyMsP95", local.dim[0], local.dim[1], { label = "p95 (browser-measured)" }],
        [local.ns, "SyncLatencyMsP50", local.dim[0], local.dim[1], { label = "p50 (browser-measured)" }],
        [local.ns, "ServerApplyMsP95", local.dim[0], local.dim[1], { label = "p95 server validate+merge+store" }],
      ]
      stat = "Maximum"
    },
    {
      title = "Restore time (ms)"
      metrics = [
        [local.ns, "RestoreMsP95", local.dim[0], local.dim[1], { label = "p95 page start → usable (browser)" }],
        [local.ns, "RestoreMsP50", local.dim[0], local.dim[1], { label = "p50 page start → usable (browser)" }],
        [local.ns, "ServerRestoreMsP95", local.dim[0], local.dim[1], { label = "p95 server snapshot + replay" }],
      ]
      stat = "Maximum"
    },
    {
      title = "Conflict rate (%)"
      metrics = [
        [local.ns, "ConflictRate", local.dim[0], local.dim[1], { label = "conflicts / ops" }],
      ]
      stat = "Average"
    },
    {
      title = "Operations per minute"
      metrics = [
        [local.ns, "OpsApplied", local.dim[0], local.dim[1], { label = "applied" }],
        [local.ns, "OpsConflict", local.dim[0], local.dim[1], { label = "conflict" }],
        [local.ns, "OpsRejected", local.dim[0], local.dim[1], { label = "rejected (rules / permissions)" }],
        [local.ns, "ActionsServed", local.dim[0], local.dim[1], { label = "dispatch / notify requests" }],
      ]
      stat = "Sum"
    },
    {
      title = "Connected devices"
      metrics = [
        [local.ns, "Connections", local.dim[0], local.dim[1], { label = "open WebSockets" }],
      ]
      stat = "Maximum"
    },
    {
      title = "Load balancer"
      metrics = [
        ["AWS/ApplicationELB", "RequestCount", "LoadBalancer", local.alb, { stat = "Sum", label = "requests" }],
        ["AWS/ApplicationELB", "HTTPCode_Target_5XX_Count", "LoadBalancer", local.alb, { stat = "Sum", label = "5xx from server" }],
        ["AWS/ApplicationELB", "HealthyHostCount", "TargetGroup", local.tg, "LoadBalancer", local.alb, { stat = "Minimum", label = "healthy tasks" }],
      ]
      stat = "Sum"
    },
    {
      title = "Sync server (ECS)"
      metrics = [
        ["AWS/ECS", "CPUUtilization", "ClusterName", aws_ecs_cluster.main.name, "ServiceName", aws_ecs_service.server.name, { label = "CPU %" }],
        ["AWS/ECS", "MemoryUtilization", "ClusterName", aws_ecs_cluster.main.name, "ServiceName", aws_ecs_service.server.name, { label = "memory %" }],
      ]
      stat = "Average"
    },
    {
      title = "Database (RDS)"
      metrics = [
        ["AWS/RDS", "CPUUtilization", "DBInstanceIdentifier", local.rdid, { label = "CPU %" }],
        ["AWS/RDS", "DatabaseConnections", "DBInstanceIdentifier", local.rdid, { label = "connections" }],
      ]
      stat = "Average"
    },
  ]
}

resource "aws_cloudwatch_dashboard" "main" {
  dashboard_name = var.project
  dashboard_body = jsonencode({
    widgets = [for i, w in local.metric_widgets : {
      type   = "metric"
      x      = (i % 2) * 12
      y      = floor(i / 2) * 6
      width  = 12
      height = 6
      properties = {
        title   = w.title
        metrics = w.metrics
        stat    = w.stat
        period  = 60
        region  = var.aws_region
        view    = "timeSeries"
        stacked = false
      }
    }]
  })
}

# ---- alarms --------------------------------------------------------------------

resource "aws_sns_topic" "alarms" {
  count = var.alarm_email == "" ? 0 : 1
  name  = "${var.project}-alarms"
}

resource "aws_sns_topic_subscription" "email" {
  count     = var.alarm_email == "" ? 0 : 1
  topic_arn = aws_sns_topic.alarms[0].arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

locals {
  alarm_actions = var.alarm_email == "" ? [] : [aws_sns_topic.alarms[0].arn]
}

resource "aws_cloudwatch_metric_alarm" "sync_slow" {
  alarm_name          = "${var.project}-sync-latency-p95"
  alarm_description   = "Devices see each other's changes slowly (p95 > 1 s for 5 minutes)."
  namespace           = local.ns
  metric_name         = "SyncLatencyMsP95"
  dimensions          = { Service = var.project }
  statistic           = "Maximum"
  period              = 60
  evaluation_periods  = 5
  threshold           = 1000
  comparison_operator = "GreaterThanThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = local.alarm_actions
  ok_actions          = local.alarm_actions
}

resource "aws_cloudwatch_metric_alarm" "server_down" {
  alarm_name          = "${var.project}-no-healthy-server"
  alarm_description   = "No healthy sync server behind the load balancer for 3 minutes (apps keep working offline)."
  namespace           = "AWS/ApplicationELB"
  metric_name         = "HealthyHostCount"
  dimensions          = { TargetGroup = local.tg, LoadBalancer = local.alb }
  statistic           = "Minimum"
  period              = 60
  evaluation_periods  = 3
  threshold           = 1
  comparison_operator = "LessThanThreshold"
  treat_missing_data  = "breaching"
  alarm_actions       = local.alarm_actions
  ok_actions          = local.alarm_actions
}

resource "aws_cloudwatch_metric_alarm" "errors_5xx" {
  alarm_name          = "${var.project}-server-5xx"
  alarm_description   = "The sync server is returning errors."
  namespace           = "AWS/ApplicationELB"
  metric_name         = "HTTPCode_Target_5XX_Count"
  dimensions          = { LoadBalancer = local.alb }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = 10
  comparison_operator = "GreaterThanThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = local.alarm_actions
}
