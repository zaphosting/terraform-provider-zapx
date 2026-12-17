data "zapx_vserver" "existing" {
  name = "game-host"
}

resource "zapx_ssh_key" "ci" {
  name       = "ci-deploy"
  public_key = var.ci_public_key
}

resource "zapx_vserver_ssh_key_assignment" "ci" {
  vserver_id = data.zapx_vserver.existing.id
  ssh_key_id = zapx_ssh_key.ci.id
}
