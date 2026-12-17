# Terraform Provider for ZapX (ZAP-Hosting)

Manage [ZAP-Hosting](https://zap-hosting.com) vServers as code: order and cancel
vServers, manage SSH keys and the vServer firewall, and import existing servers.

The provider uses the ZapX customer API (`/api/v1`) through the Go library
[`github.com/zaphosting/zapx-go`](https://github.com/zaphosting/zapx-go).

> **Ordering costs money.** Applying a new `zapx_vserver` places a real order
> that is charged to the default payment method of your account. Destroying it
> **cancels the vServer to the end of its current term**; it keeps running until
> then and is not refunded.

## Quick start

```hcl
terraform {
  required_providers {
    zapx = { source = "zaphosting/zapx" }
  }
}

provider "zapx" {} # token from ZAPX_TOKEN

data "zapx_vserver_templates" "debian" {
  name_regex = "^Debian 12 EN"
}

resource "zapx_ssh_key" "me" {
  name       = "laptop"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "zapx_vserver" "web" {
  plan          = "vps-4gb"
  billing_cycle = "monthly"
  region        = "de-egh"
  template_id   = data.zapx_vserver_templates.debian.templates[0].id
  name          = "web-1"
  ssh_keys      = [zapx_ssh_key.me.id]

  # Right of withdrawal: you ask for an immediate start of the service.
  # Most orders are refused without it.
  request_immediate_start = true
}

resource "zapx_vserver_firewall" "web" {
  vserver_id = zapx_vserver.web.id
  policy_in  = "DROP"
  rules = [
    { direction = "in", action = "ACCEPT", macro = "SSH" },
    { direction = "in", action = "ACCEPT", protocol = "tcp", destination_port = "80:443" },
  ]
}

output "ip" { value = zapx_vserver.web.ipv4_address }
```

```sh
export ZAPX_TOKEN=zapx_...   # dashboard: Settings -> API Access
terraform init
terraform plan               # shows the price of every new vServer as a warning
terraform apply
```

The token needs the account permissions `orders.view` and `orders.create` plus a
type-wide `vserver` grant (all vServer permissions). API access needs an active
ZapX Pass (any tier).

## Resources and data sources

| Name | What it does |
|---|---|
| `zapx_vserver` | Orders a vServer (price check, idempotent order, waits until it runs with an IP). Rename, hostname, SSH keys and (opt-in) OS reinstall in place. Destroy = cancellation to the end of the term. |
| `zapx_ssh_key` | SSH public key on the account. |
| `zapx_vserver_ssh_key_assignment` | Assigns one account key to a vServer (for servers not managed by Terraform). |
| `zapx_vserver_firewall` | Complete firewall of a vServer: enabled flag, policies, ordered rule list. |
| `zapx_regions`, `zapx_plans`, `zapx_vserver_templates` | Catalog for building orders. |
| `zapx_vserver` (data source) | Looks up an existing vServer by id, dashboard number or name. |

Full documentation: [`docs/`](docs/index.md).

### Behaviour worth knowing

- **Replacement:** changing `plan`, `billing_cycle` or `region` orders a *new*
  vServer and cancels the old one to the end of its term (both are billed until
  then, data is not copied). The plan shows a warning.
- **Reinstall:** changing `template_id` fails the plan unless
  `reinstall_on_template_change = true`; then the OS is reinstalled in place and
  all data and snapshots on the server are lost. The firewall is kept; set
  `keep_firewall_on_reinstall = false` to remove all rules (allows all traffic).
- **Import:** `terraform import zapx_vserver.web <id | dashboard number | name>`.
  Plan, billing cycle, region and template are read from the API. If ZapX no
  longer sells the booked price, `plan` is empty after the import and the value
  from your configuration is stored without replacing the server.
- **Changes in the dashboard:** a plan, cycle or region changed outside
  Terraform shows up in `terraform plan` with a warning. Update your
  configuration, otherwise the next apply orders a new vServer.
- **Failed waits:** if the order is placed but the vServer is not ready within
  the create timeout (default 30 minutes), the resource is saved as tainted.
  Check the server, then `terraform untaint` it instead of letting Terraform
  replace it.

## Development

```sh
go build ./...
go test ./...                                   # unit tests, no network
TF_ACC_TERRAFORM_PATH=$(which terraform) go test ./internal/provider -run TestUnit
go generate ./...                               # regenerate docs/
```

Acceptance tests order a **real, paid** vServer and cancel it again:

```sh
TF_ACC=1 ZAPX_ACC_ALLOW_PRODUCTION=1 ZAPX_ENDPOINT=https://zap-hosting.com ZAPX_TOKEN=zapx_... \
  go test ./internal/provider -run TestAcc -v -timeout 60m
```

Without `ZAPX_ACC_ALLOW_PRODUCTION=1` they refuse to run against zap-hosting.com.

Local use without the registry (`~/.terraformrc`):

```hcl
provider_installation {
  dev_overrides { "zaphosting/zapx" = "/path/to/go/bin" }
  direct {}
}
```

## Help

GitHub issues are disabled for this repository. For bugs, questions and feature requests, contact the ZAP-Hosting support: https://zap-hosting.com/support (after login). Never share API tokens. Security vulnerabilities can be reported privately via "Report a vulnerability" in the Security tab of this repository.

## License

Mozilla Public License 2.0, see [LICENSE](LICENSE). Copyright ZAP-Hosting GmbH.
The Go library [`zapx-go`](https://github.com/zaphosting/zapx-go) and the
[`zapx` CLI](https://github.com/zaphosting/zapx-cli) are MIT licensed.
