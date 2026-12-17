data "zapx_vserver" "game" {
  numeric_id = 326
}

output "game_ip" {
  value = data.zapx_vserver.game.ipv4_address
}
