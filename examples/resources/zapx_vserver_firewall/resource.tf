resource "zapx_vserver_firewall" "web" {
  vserver_id = zapx_vserver.web.id
  policy_in  = "DROP"

  rules = [
    { direction = "in", action = "ACCEPT", macro = "SSH", source = "203.0.113.0/24", comment = "office" },
    { direction = "in", action = "ACCEPT", protocol = "tcp", destination_port = "80:443", comment = "web" },
    { direction = "in", action = "ACCEPT", protocol = "icmp", comment = "ping" },
  ]
}
