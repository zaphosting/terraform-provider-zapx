// Package provider implements the ZapX Terraform provider.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

var _ provider.Provider = (*zapxProvider)(nil)

// New returns a provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &zapxProvider{version: version} }
}

type zapxProvider struct {
	version string
}

type providerModel struct {
	Token        types.String `tfsdk:"token"`
	Endpoint     types.String `tfsdk:"endpoint"`
	PollInterval types.String `tfsdk:"poll_interval"`
}

func (p *zapxProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "zapx"
	resp.Version = p.version
}

func (p *zapxProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The ZapX provider manages vServers of [ZAP-Hosting](https://zap-hosting.com) through the ZapX customer API (`/api/v1`): " +
			"ordering and cancelling vServers, SSH keys and the vServer firewall.\n\n" +
			"Create an API token in the ZapX dashboard under **Settings → API Access**. Ordering needs the account permissions " +
			"`orders.view` and `orders.create` plus a type-wide `vserver` grant on the token.\n\n" +
			"~> **Ordering costs money.** `terraform apply` on a new `zapx_vserver` places a real order that is charged to the default " +
			"payment method of the account. `terraform destroy` cancels the vServer to the end of its current term; it is not deleted " +
			"immediately and there is no refund for the remaining term.",
		Attributes: map[string]schema.Attribute{
			"token": schema.StringAttribute{
				MarkdownDescription: "ZapX API token (starts with `zapx_`), created in the dashboard under Settings -> API Access (needs an active ZapX Pass). Can also be set with the `ZAPX_TOKEN` environment variable.",
				Optional:            true,
				Sensitive:           true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Base URL of the API. Defaults to `ZAPX_ENDPOINT` or `https://zap-hosting.com`.",
				Optional:            true,
			},
			"poll_interval": schema.StringAttribute{
				MarkdownDescription: "Interval used when waiting for orders and operations, as a Go duration (default `3s`).",
				Optional:            true,
			},
		},
	}
}

func (p *zapxProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.Token.IsUnknown() || cfg.Endpoint.IsUnknown() {
		resp.Diagnostics.AddWarning("Provider configuration not known yet",
			"token or endpoint depend on values that are only known after apply; the provider cannot talk to the API during this plan.")
		return
	}
	token := os.Getenv("ZAPX_TOKEN")
	if v := cfg.Token.ValueString(); v != "" {
		token = v
	}
	endpoint := os.Getenv("ZAPX_ENDPOINT")
	if v := cfg.Endpoint.ValueString(); v != "" {
		endpoint = v
	}
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing API token",
			"Set the provider attribute \"token\" or the environment variable ZAPX_TOKEN to a ZapX API token.")
		return
	}
	opts := []zapx.ClientOption{zapx.WithToken(token), zapx.WithApplication("terraform-provider-zapx", p.version)}
	if endpoint != "" {
		opts = append(opts, zapx.WithEndpoint(endpoint))
	}
	if v := cfg.PollInterval.ValueString(); v != "" {
		d, err := parseDuration(v)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("poll_interval"), "Invalid poll_interval", err.Error())
			return
		}
		opts = append(opts, zapx.WithPollInterval(d))
	}
	client := zapx.NewClient(opts...)
	resp.ResourceData = client
	resp.DataSourceData = client
}

func (p *zapxProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewVServerResource,
		NewSSHKeyResource,
		NewVServerFirewallResource,
		NewVServerSSHKeyAssignmentResource,
	}
}

func (p *zapxProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewRegionsDataSource,
		NewPlansDataSource,
		NewVServerTemplatesDataSource,
		NewVServerDataSource,
	}
}
