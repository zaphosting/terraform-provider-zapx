data "zapx_regions" "vps" {}

output "region_slugs" {
  value = [for r in data.zapx_regions.vps.regions : r.slug]
}
