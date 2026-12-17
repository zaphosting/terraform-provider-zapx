package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/zaphosting/zapx-go/zapx"
)

// Acceptance tests order a REAL vServer. They only run with TF_ACC=1,
// ZAPX_TOKEN and ZAPX_ENDPOINT, and refuse the production endpoint unless
// ZAPX_ACC_ALLOW_PRODUCTION=1 is set. Use an account in Stripe test mode.
func accPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("ZAPX_TOKEN") == "" || os.Getenv("ZAPX_ENDPOINT") == "" {
		t.Fatal("ZAPX_TOKEN and ZAPX_ENDPOINT must be set for acceptance tests")
	}
	ep := strings.TrimRight(os.Getenv("ZAPX_ENDPOINT"), "/")
	if (ep == zapx.DefaultEndpoint || strings.Contains(ep, "://zap-hosting.com")) && os.Getenv("ZAPX_ACC_ALLOW_PRODUCTION") != "1" {
		t.Fatal("refusing to order a real vServer on zap-hosting.com; set ZAPX_ACC_ALLOW_PRODUCTION=1 to allow it")
	}
}

func accClient() *zapx.Client {
	return zapx.NewClient(zapx.WithToken(os.Getenv("ZAPX_TOKEN")), zapx.WithEndpoint(os.Getenv("ZAPX_ENDPOINT")))
}

func accEnv(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func TestAccVServerFull(t *testing.T) {
	plan := accEnv("ZAPX_ACC_PLAN", "vps-4gb")
	region := accEnv("ZAPX_ACC_REGION", "de-egh")
	pub1 := accEnv("ZAPX_ACC_PUBKEY1", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHcLoVqsnI2hvu3mY0y4E9QWbY1dBZB6Vb5w2bQwYbRl tf-acc-1")
	pub2 := accEnv("ZAPX_ACC_PUBKEY2", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMOhcbZ0Ijd8lJqL6mSQb8AIhfqBhzP1+Om5bdq6V1y4 tf-acc-2")

	common := fmt.Sprintf(`
data "zapx_regions" "all" {}
data "zapx_plans" "vps" {}
data "zapx_vserver_templates" "debian12" { name_regex = "^Debian 12 EN" }
data "zapx_vserver_templates" "debian13" { name_regex = "^Debian 13 - EN" }

resource "zapx_ssh_key" "one" {
  name       = "tf-acc-one"
  public_key = %q
}
resource "zapx_ssh_key" "two" {
  name       = "tf-acc-two"
  public_key = %q
}
`, pub1, pub2)

	vserver := func(name, host, tplRef, extra string) string {
		return fmt.Sprintf(`
resource "zapx_vserver" "test" {
  plan          = %q
  billing_cycle = "monthly"
  region        = %q
  template_id   = data.zapx_vserver_templates.%s.templates[0].id
  name          = %q
  hostname      = %q
  reinstall_on_template_change = true
  request_immediate_start      = true
  %s
}
`, plan, region, tplRef, name, host, extra)
	}
	fw1 := `
resource "zapx_vserver_firewall" "test" {
  vserver_id = zapx_vserver.test.id
  rules = [
    { direction = "in", action = "ACCEPT", macro = "SSH", comment = "tf ssh" },
    { direction = "in", action = "ACCEPT", protocol = "tcp", destination_port = "443", comment = "tf https" },
  ]
}
`
	fw2 := `
resource "zapx_vserver_firewall" "test" {
  vserver_id = zapx_vserver.test.id
  policy_in  = "DROP"
  rules = [
    { direction = "in", action = "ACCEPT", macro = "SSH", source = "0.0.0.0/0", comment = "tf ssh" },
    { direction = "in", action = "ACCEPT", protocol = "tcp", destination_port = "80:443", comment = "tf web" },
    { direction = "in", action = "ACCEPT", protocol = "icmp", comment = "tf ping" },
  ]
}
`
	lookup := `
data "zapx_vserver" "by_number" { numeric_id = zapx_vserver.test.numeric_id }
`
	var orderedID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accPreCheck(t) },
		ProtoV6ProviderFactories: testProviders,
		Steps: []resource.TestStep{
			{
				Config: common + vserver("tf acc", "tf-acc", "debian12", "ssh_keys = [zapx_ssh_key.one.id]") + fw1,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.test", "status", "running"),
					resource.TestCheckResourceAttrSet("zapx_vserver.test", "ipv4_address"),
					resource.TestCheckResourceAttrSet("zapx_vserver.test", "order_id"),
					resource.TestCheckResourceAttr("zapx_vserver.test", "plan", plan),
					resource.TestCheckResourceAttr("zapx_vserver.test", "hostname", "tf-acc"),
					resource.TestCheckResourceAttr("zapx_vserver.test", "ssh_keys.#", "1"),
					resource.TestCheckResourceAttr("zapx_vserver.test", "cancellation_pending", "false"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.#", "2"),
					resource.TestCheckResourceAttrSet("data.zapx_regions.all", "regions.0.slug"),
					resource.TestCheckResourceAttrSet("data.zapx_plans.vps", "plans.0.slug"),
					func(s *terraform.State) error {
						orderedID = s.RootModule().Resources["zapx_vserver.test"].Primary.ID
						t.Logf("ordered vServer %s", orderedID)
						return nil
					},
				),
			},
			// Rename, new hostname, firewall with DROP policy and changed rules,
			// SSH keys handed over from the ssh_keys attribute to an assignment.
			{
				Config: common + vserver("tf acc renamed", "tf-acc-2", "debian12", "") + fw2 + lookup + `
resource "zapx_vserver_ssh_key_assignment" "two" {
  vserver_id = zapx_vserver.test.id
  ssh_key_id = zapx_ssh_key.two.id
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver.test", "name", "tf acc renamed"),
					resource.TestCheckResourceAttr("zapx_vserver.test", "hostname", "tf-acc-2"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "policy_in", "DROP"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.#", "3"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.1.destination_port", "80:443"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.2.protocol", "icmp"),
					resource.TestCheckResourceAttrPair("data.zapx_vserver.by_number", "id", "zapx_vserver.test", "id"),
					resource.TestCheckResourceAttr("data.zapx_vserver.by_number", "name", "tf acc renamed"),
					// Booked values as reported by the API.
					resource.TestCheckResourceAttr("data.zapx_vserver.by_number", "plan", plan),
					resource.TestCheckResourceAttr("data.zapx_vserver.by_number", "billing_cycle", "monthly"),
					resource.TestCheckResourceAttr("data.zapx_vserver.by_number", "region", region),
					resource.TestCheckResourceAttrPair("data.zapx_vserver.by_number", "template_id", "zapx_vserver.test", "template_id"),
					func(*terraform.State) error {
						keys, err := accClient().SSHKeys.ListAssigned(context.Background(), orderedID)
						if err != nil {
							return err
						}
						if len(keys) != 2 {
							return fmt.Errorf("expected 2 assigned keys, got %d", len(keys))
						}
						return nil
					},
				),
			},
			{ResourceName: "zapx_vserver.test", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"order_id", "timeouts", "status", "ssh_keys", "reinstall_on_template_change", "request_immediate_start"}},
			{ResourceName: "zapx_ssh_key.one", ImportState: true, ImportStateVerify: true},
			{ResourceName: "zapx_vserver_firewall.test", ImportState: true, ImportStateVerify: true},
			{ResourceName: "zapx_vserver_ssh_key_assignment.two", ImportState: true, ImportStateVerify: true},
			// Template change with reinstall_on_template_change = true reinstalls in place.
			{
				Config: common + vserver("tf acc renamed", "tf-acc-2", "debian13", "") + fw2 + lookup + `
resource "zapx_vserver_ssh_key_assignment" "two" {
  vserver_id = zapx_vserver.test.id
  ssh_key_id = zapx_ssh_key.two.id
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("zapx_vserver.test", "template_id", "data.zapx_vserver_templates.debian13", "templates.0.id"),
					resource.TestCheckResourceAttr("zapx_vserver.test", "status", "running"),
					// keep_firewall_on_reinstall defaults to true.
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.#", "3"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "policy_in", "DROP"),
					func(s *terraform.State) error {
						if id := s.RootModule().Resources["zapx_vserver.test"].Primary.ID; id != orderedID {
							return fmt.Errorf("vServer was replaced (%s -> %s), expected an in-place reinstall", orderedID, id)
						}
						return nil
					},
				),
			},
			// keep_firewall_on_reinstall = false: the reinstall removes all rules,
			// zapx_vserver_firewall shows the difference and sets them again.
			{
				Config:             common + vserver("tf acc renamed", "tf-acc-2", "debian12", "keep_firewall_on_reinstall = false") + fw2,
				ExpectNonEmptyPlan: true,
				Check: func(*terraform.State) error {
					fw, err := accClient().Firewall.Get(context.Background(), orderedID)
					if err != nil {
						return err
					}
					if len(fw.Rules) != 0 || fw.Options.PolicyIn != "ACCEPT" {
						return fmt.Errorf("firewall was not reset: %d rules, policy_in %s", len(fw.Rules), fw.Options.PolicyIn)
					}
					return nil
				},
			},
			{
				Config: common + vserver("tf acc renamed", "tf-acc-2", "debian12", "keep_firewall_on_reinstall = false") + fw2,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "rules.#", "3"),
					resource.TestCheckResourceAttr("zapx_vserver_firewall.test", "policy_in", "DROP"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if orderedID == "" {
				return nil
			}
			b, err := accClient().VServers.Billing(context.Background(), orderedID)
			if err != nil {
				return err
			}
			if !b.Cancellation.Pending {
				return fmt.Errorf("vServer %s is not cancelled after destroy", orderedID)
			}
			t.Logf("vServer %s cancelled to %v", orderedID, deref(b.Cancellation.EffectiveAt))
			return nil
		},
	})
}
