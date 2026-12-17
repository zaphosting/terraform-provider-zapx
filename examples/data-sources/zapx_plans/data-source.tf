data "zapx_plans" "vps" {}

# Cheapest plan with at least 8 GB memory.
locals {
  plan_8gb = [for p in data.zapx_plans.vps.plans : p.slug if p.memory_mb >= 8192][0]
}
