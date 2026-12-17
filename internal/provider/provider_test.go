package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var testProviders = map[string]func() (tfprotov6.ProviderServer, error){
	"zapx": providerserver.NewProtocol6WithError(New("test")()),
}

func providerBlock(endpoint string) string {
	return fmt.Sprintf(`
provider "zapx" {
  token         = "zapx_test"
  endpoint      = %q
  poll_interval = "500ms"
}
`, endpoint)
}

func TestUnitVServerLifecycle(t *testing.T) {
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" && os.Getenv("TF_ACC") == "" {
		t.Skip("needs a terraform binary (set TF_ACC_TERRAFORM_PATH)")
	}
	f := newFakeAPI(t)
	base := providerBlock(f.srv.URL)
	cfg := func(name, tpl string, reinstall bool, rules string) string {
		return base + fmt.Sprintf(`
resource "zapx_ssh_key" "k" {
  name       = "unit"
  public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIUnitTest unit@test"
}

resource "zapx_vserver" "v" {
  plan          = "vps-4gb"
  billing_cycle = "monthly"
  region        = "de-egh"
  template_id   = %q
  name          = %q
  hostname      = "unit-host"
  request_immediate_start = true
  ssh_keys      = [zapx_ssh_key.k.id]
  reinstall_on_template_change = %t
}

resource "zapx_vserver_firewall" "fw" {
  vserver_id = zapx_vserver.v.id
  policy_in  = "DROP"
  rules = [%s]
}
`, tpl, name, reinstall, rules)
	}
	ssh := `{ direction = "in", action = "ACCEPT", macro = "SSH", source = "203.0.113.0/24", comment = "ssh" }`
	web := `{ direction = "in", action = "ACCEPT", protocol = "tcp", destination_port = "443" }`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{
				Config: cfg("unit one", fakeTemplateDebian, false, ssh+","+web),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "status", "running"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "ipv4_address", "192.0.2.10"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "ssh_keys.#", "1"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "hostname", "unit-host"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.#", "2"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.0.macro", "SSH"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.1.destination_port", "443"),
				),
			},
			// Rename, reorder rules (the SSH rule becomes second: rebuild path).
			{
				Config: cfg("unit two", fakeTemplateDebian, false, web+","+ssh),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "name", "unit two"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.0.protocol", "tcp"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.1.macro", "SSH"),
					func(*terraform.State) error {
						if f.orderCount != 1 {
							return fmt.Errorf("expected 1 order, got %d", f.orderCount)
						}
						return nil
					},
				),
			},
			// Template change without consent fails the plan.
			{
				Config:      cfg("unit two", fakeTemplateUbuntu, false, web+","+ssh),
				ExpectError: regexp.MustCompile("Template change needs a reinstall"),
			},
			// With consent it reinstalls in place; the key is assigned
			// again and the firewall is kept, so the plan stays empty.
			{
				Config: cfg("unit two", fakeTemplateUbuntu, true, web+","+ssh),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "template_name", "Ubuntu 24.04 EN - 64bit"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.#", "2"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "policy_in", "DROP"),
				),
			},
			{
				Config: cfg("unit two", fakeTemplateUbuntu, true, web),
				Check:  resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.#", "1"),
			},
			{
				ResourceName:            "zapx_vserver.v",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"order_id", "reinstall_on_template_change", "request_immediate_start", "timeouts", "status"},
			},
			{
				ResourceName:      "zapx_ssh_key.k",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
		CheckDestroy: func(*terraform.State) error {
			for id := range f.vservers {
				if !f.cancelled[id] {
					return fmt.Errorf("vServer %s was not cancelled", id)
				}
			}
			if len(f.keys) != 0 {
				return fmt.Errorf("%d SSH keys left", len(f.keys))
			}
			return nil
		},
	})
}

// lone vServer configuration for the tests below.
func vserverConfig(endpoint, plan, tpl, extra string) string {
	return providerBlock(endpoint) + fmt.Sprintf(`
resource "zapx_vserver" "v" {
  plan          = %q
  billing_cycle = "monthly"
  region        = "de-egh"
  template_id   = %q
  name          = "unit"
  hostname      = "unit-host"
  request_immediate_start = true
  %s
}
`, plan, tpl, extra)
}

func needTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" && os.Getenv("TF_ACC") == "" {
		t.Skip("needs a terraform binary (set TF_ACC_TERRAFORM_PATH)")
	}
}

func (f *fakeAPI) expectOrders(want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if f.orderCount != want {
			return fmt.Errorf("expected %d orders, got %d", want, f.orderCount)
		}
		return nil
	}
}

// keep_firewall_on_reinstall = false resets the firewall; zapx_vserver_firewall
// shows the missing rules and sets them again with the next apply.
func TestUnitReinstallResetsFirewallOnRequest(t *testing.T) {
	needTerraform(t)
	f := newFakeAPI(t)
	fw := `
resource "zapx_vserver_firewall" "fw" {
  vserver_id = zapx_vserver.v.id
  policy_in  = "DROP"
  rules      = [{ direction = "in", action = "ACCEPT", macro = "SSH" }]
}
`
	opts := "reinstall_on_template_change = true\n  keep_firewall_on_reinstall = false"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, opts) + fw},
			{Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateUbuntu, opts) + fw, ExpectNonEmptyPlan: true},
			{
				Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateUbuntu, opts) + fw,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "rules.#", "1"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.fw", "policy_in", "DROP"),
					f.expectOrders(1),
				),
			},
		},
	})
}

// A failed reinstall fails the apply and stores what the API reports
// afterwards (status error, new template), so a later plan does not show
// stale values.
func TestUnitFailedReinstallKeepsActualState(t *testing.T) {
	needTerraform(t)
	f := newFakeAPI(t)
	opts := "reinstall_on_template_change = true"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, opts)},
			{
				Config:      vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateBroken, opts),
				ExpectError: regexp.MustCompile(`Reinstalling the vServer failed`),
			},
			{
				Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateBroken, opts),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "status", "error"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "template_id", fakeTemplateBroken),
					f.expectOrders(1),
				),
			},
		},
	})
}

// A plan changed in the dashboard shows up as a replacement; updating the
// configuration resolves it without a new order.
func TestUnitPlanChangedOutsideTerraform(t *testing.T) {
	needTerraform(t)
	f := newFakeAPI(t)
	setPlan := func(slug any) func() {
		return func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, v := range f.vservers {
				v["planSlug"] = slug
			}
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{Config: vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, "")},
			{
				PreConfig:          setPlan("vps-8gb"),
				Config:             vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, ""),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: vserverConfig(f.srv.URL, "vps-8gb", fakeTemplateDebian, ""),
				Check:  resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("zapx_vserver.v", "plan", "vps-8gb"), f.expectOrders(1)),
			},
			// The booked price is no longer sold: the known value stays.
			{
				PreConfig: setPlan(nil),
				Config:    vserverConfig(f.srv.URL, "vps-8gb", fakeTemplateDebian, ""),
				PlanOnly:  true,
			},
		},
	})
}

// Importing a vServer without plan and template slugs adopts the configured
// values; nothing is ordered, replaced or reinstalled.
func TestUnitImportWithoutSlugs(t *testing.T) {
	needTerraform(t)
	f := newFakeAPI(t)
	f.vservers["vsold"] = map[string]any{"id": "vsold", "numericId": 1, "name": "unit", "status": "running", "template": "Old OS",
		"templateId": nil, "planSlug": nil, "billingCycleSlug": nil, "regionSlug": "de-egh", "isWindows": false, "primaryIp": "192.0.2.11", "source": "owner"}
	f.configs["vsold"] = map[string]any{"hostname": "unit-host", "resources": map[string]any{"cores": 1, "memoryMb": 1024, "diskGb": 10}}
	f.firewalls["vsold"] = &fakeFirewall{Options: map[string]any{"enable": true, "policyIn": "ACCEPT", "policyOut": "ACCEPT"}}
	cfg := vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, "")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{Config: cfg, ResourceName: "zapx_vserver.v", ImportState: true, ImportStateId: "vsold", ImportStatePersist: true},
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "id", "vsold"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "plan", "vps-4gb"),
					resource.TestCheckResourceAttr("zapx_vserver.v", "template_name", "Old OS"),
					f.expectOrders(0),
				),
			},
		},
	})
}

// Without the declaration nothing is ordered and the error names the attribute.
func TestUnitOrderNeedsImmediateStart(t *testing.T) {
	needTerraform(t)
	f := newFakeAPI(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{{
			Config:      strings.Replace(vserverConfig(f.srv.URL, "vps-4gb", fakeTemplateDebian, ""), "request_immediate_start = true", "", 1),
			ExpectError: regexp.MustCompile("request_immediate_start = true"),
		}},
	})
	if f.orderCount != 0 {
		t.Fatalf("%d orders placed", f.orderCount)
	}
}

// A key that ZapX cannot install must not fail the apply (the new vServer would
// be tainted and ordered again); the next apply assigns it once more.
func TestUnitSSHKeyNotInstalled(t *testing.T) {
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" && os.Getenv("TF_ACC") == "" {
		t.Skip("needs a terraform binary (set TF_ACC_TERRAFORM_PATH)")
	}
	f := newFakeAPI(t)
	f.keyScript = []string{"pending", "failed"}
	cfg := providerBlock(f.srv.URL) + `
resource "zapx_ssh_key" "k" {
  name       = "unit"
  public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIUnitTest unit@test"
}

resource "zapx_vserver" "v" {
  plan                    = "vps-4gb"
  billing_cycle           = "monthly"
  region                  = "de-egh"
  template_id             = "tpl-debian12"
  name                    = "keys"
  request_immediate_start = true
  ssh_keys                = [zapx_ssh_key.k.id]
}
`
	counts := func(orders, assigns int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if f.orderCount != orders || f.assignCount != assigns {
				return fmt.Errorf("expected %d orders and %d assignments, got %d and %d", orders, assigns, f.orderCount, f.assignCount)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{
				Config:             cfg,
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "ssh_keys.#", "1"), counts(1, 1)),
			},
			{
				PreConfig: func() { f.keyScript = []string{"pending", "pending", "applied"} },
				Config:    cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.v", "ssh_keys.#", "1"), counts(1, 2)),
			},
		},
	})
}
