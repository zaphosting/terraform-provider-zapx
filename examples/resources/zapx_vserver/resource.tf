data "zapx_vserver_templates" "debian" {
  name_regex = "^Debian 12 EN"
}

resource "zapx_ssh_key" "me" {
  name       = "laptop"
  public_key = file("~/.ssh/id_ed25519.pub")
}

# Ordering this resource costs money. Destroying it cancels the vServer to the
# end of its term (it keeps running until then).
resource "zapx_vserver" "web" {
  plan          = "vps-4gb"
  billing_cycle = "monthly"
  region        = "de-egh"
  template_id   = data.zapx_vserver_templates.debian.templates[0].id
  name          = "web-1"
  hostname      = "web-1.example.com"
  ssh_keys      = [zapx_ssh_key.me.id]

  # Right of withdrawal: you ask for an immediate start of the service (see the
  # attribute description). Most orders are refused without it.
  request_immediate_start = true

  # Allow Terraform to reinstall the OS when template_id changes.
  reinstall_on_template_change = false

  timeouts = {
    create = "45m"
  }
}

output "web_ip" {
  value = zapx_vserver.web.ipv4_address
}
