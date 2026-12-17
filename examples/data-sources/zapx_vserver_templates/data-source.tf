data "zapx_vserver_templates" "ubuntu" {
  name_regex = "^Ubuntu 24.04 EN"
}

output "ubuntu_template_id" {
  value = data.zapx_vserver_templates.ubuntu.templates[0].id
}
