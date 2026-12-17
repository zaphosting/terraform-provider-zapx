terraform {
  required_providers {
    zapx = {
      source = "zaphosting/zapx"
    }
  }
}

# Token from the ZapX dashboard (Settings -> API Access). Prefer the
# environment variable ZAPX_TOKEN over writing it into a file.
provider "zapx" {
  # token    = var.zapx_token
  # endpoint = "https://zap-hosting.com"
}
