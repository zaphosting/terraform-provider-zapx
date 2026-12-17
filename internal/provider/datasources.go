package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

// ---------- zapx_regions ----------

// NewRegionsDataSource returns the zapx_regions data source.
func NewRegionsDataSource() datasource.DataSource { return &regionsDS{} }

type regionsDS struct{ client *zapx.Client }

type regionModel struct {
	Slug        types.String `tfsdk:"slug"`
	Name        types.String `tfsdk:"name"`
	DisplayName types.String `tfsdk:"display_name"`
	Country     types.String `tfsdk:"country"`
}

type regionsModel struct {
	Product types.String  `tfsdk:"product"`
	Regions []regionModel `tfsdk:"regions"`
}

func (d *regionsDS) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_regions"
}

func (d *regionsDS) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Regions a product can be ordered in.",
		Attributes: map[string]schema.Attribute{
			"product": schema.StringAttribute{MarkdownDescription: "Product slug (default `vps`).", Optional: true},
			"regions": schema.ListNestedAttribute{
				MarkdownDescription: "Available regions.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"slug":         schema.StringAttribute{MarkdownDescription: "Region slug used in orders, e.g. `de-egh`.", Computed: true},
					"name":         schema.StringAttribute{MarkdownDescription: "Name.", Computed: true},
					"display_name": schema.StringAttribute{MarkdownDescription: "Display name.", Computed: true},
					"country":      schema.StringAttribute{MarkdownDescription: "ISO country code.", Computed: true},
				}},
			},
		},
	}
}

func (d *regionsDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *regionsDS) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m regionsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	product := m.Product.ValueString()
	if product == "" {
		product = zapx.ProductVServer
	}
	list, err := d.client.Catalog.Regions(ctx, product)
	if err != nil {
		apiError(&resp.Diagnostics, "Listing regions failed", err)
		return
	}
	m.Product = types.StringValue(product)
	m.Regions = make([]regionModel, 0, len(list))
	for _, r := range list {
		m.Regions = append(m.Regions, regionModel{
			Slug: types.StringValue(r.RegionSlug), Name: types.StringValue(r.Name),
			DisplayName: types.StringValue(r.DisplayName), Country: types.StringValue(r.Country),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------- zapx_plans ----------

// NewPlansDataSource returns the zapx_plans data source.
func NewPlansDataSource() datasource.DataSource { return &plansDS{} }

type plansDS struct{ client *zapx.Client }

type planModel struct {
	Slug          types.String   `tfsdk:"slug"`
	Name          types.String   `tfsdk:"name"`
	PriceCents    types.Int64    `tfsdk:"price_cents"`
	Currency      types.String   `tfsdk:"currency"`
	BillingCycles []types.String `tfsdk:"billing_cycles"`
	Cores         types.Int64    `tfsdk:"cores"`
	MemoryMB      types.Int64    `tfsdk:"memory_mb"`
	DiskGB        types.Int64    `tfsdk:"disk_gb"`
	BandwidthMbps types.Int64    `tfsdk:"bandwidth_mbps"`
}

type plansModel struct {
	Product types.String `tfsdk:"product"`
	Plans   []planModel  `tfsdk:"plans"`
}

func (d *plansDS) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plans"
}

func (d *plansDS) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Plans and prices of a product (default: vServers).",
		Attributes: map[string]schema.Attribute{
			"product": schema.StringAttribute{MarkdownDescription: "Product slug (default `vps`).", Optional: true},
			"plans": schema.ListNestedAttribute{
				MarkdownDescription: "Bookable plans, cheapest first.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"slug":           schema.StringAttribute{MarkdownDescription: "Plan slug used in orders, e.g. `vps-4gb`.", Computed: true},
					"name":           schema.StringAttribute{MarkdownDescription: "Name.", Computed: true},
					"price_cents":    schema.Int64Attribute{MarkdownDescription: "Price per billing period in cents (gross for consumers).", Computed: true},
					"currency":       schema.StringAttribute{MarkdownDescription: "Currency.", Computed: true},
					"billing_cycles": schema.ListAttribute{MarkdownDescription: "Billing cycle slugs.", Computed: true, ElementType: types.StringType},
					"cores":          schema.Int64Attribute{MarkdownDescription: "CPU cores.", Computed: true},
					"memory_mb":      schema.Int64Attribute{MarkdownDescription: "Memory in MB.", Computed: true},
					"disk_gb":        schema.Int64Attribute{MarkdownDescription: "Disk in GB.", Computed: true},
					"bandwidth_mbps": schema.Int64Attribute{MarkdownDescription: "Bandwidth in Mbit/s.", Computed: true},
				}},
			},
		},
	}
}

func (d *plansDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *plansDS) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m plansModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	product := m.Product.ValueString()
	if product == "" {
		product = zapx.ProductVServer
	}
	cat, err := d.client.Catalog.Plans(ctx, product, "")
	if err != nil {
		apiError(&resp.Diagnostics, "Listing plans failed", err)
		return
	}
	plans := append([]zapx.Plan(nil), cat.Plans...)
	sort.SliceStable(plans, func(i, j int) bool { return plans[i].AmountCents < plans[j].AmountCents })
	m.Product = types.StringValue(product)
	m.Plans = make([]planModel, 0, len(plans))
	for _, p := range plans {
		pm := planModel{
			Slug: types.StringValue(p.PlanSlug), Name: types.StringValue(p.Name), PriceCents: types.Int64Value(p.AmountCents),
			Currency: types.StringValue(p.Currency), Cores: intOrNull(p.Resources.CPUCores), MemoryMB: intOrNull(p.Resources.RAMMB),
			DiskGB: intOrNull(p.Resources.DiskGB), BandwidthMbps: intOrNull(p.Resources.BandwidthMbps),
			BillingCycles: []types.String{},
		}
		for _, c := range p.BillingCycles {
			pm.BillingCycles = append(pm.BillingCycles, types.StringValue(c.Slug))
		}
		m.Plans = append(m.Plans, pm)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------- zapx_vserver_templates ----------

// NewVServerTemplatesDataSource returns the zapx_vserver_templates data source.
func NewVServerTemplatesDataSource() datasource.DataSource { return &templatesDS{} }

type templatesDS struct{ client *zapx.Client }

type templateModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	OSType      types.String `tfsdk:"os_type"`
	IsWindows   types.Bool   `tfsdk:"is_windows"`
	Language    types.String `tfsdk:"language"`
	MinDiskGB   types.Int64  `tfsdk:"min_disk_gb"`
	IsEndOfLife types.Bool   `tfsdk:"is_end_of_life"`
}

type templatesModel struct {
	NameRegex types.String    `tfsdk:"name_regex"`
	Templates []templateModel `tfsdk:"templates"`
}

func (d *templatesDS) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vserver_templates"
}

func (d *templatesDS) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Operating system templates for ordering and reinstalling vServers. Needs `vserver.reinstall` on the token.",
		Attributes: map[string]schema.Attribute{
			"name_regex": schema.StringAttribute{MarkdownDescription: "Only return templates whose name matches this regular expression, e.g. `^Debian 12 EN`.", Optional: true},
			"templates": schema.ListNestedAttribute{
				MarkdownDescription: "Matching templates.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":             schema.StringAttribute{MarkdownDescription: "Template ID (use as `template_id`).", Computed: true},
					"name":           schema.StringAttribute{MarkdownDescription: "Display name.", Computed: true},
					"os_type":        schema.StringAttribute{MarkdownDescription: "OS type.", Computed: true},
					"is_windows":     schema.BoolAttribute{MarkdownDescription: "Windows template.", Computed: true},
					"language":       schema.StringAttribute{MarkdownDescription: "Language of the template.", Computed: true},
					"min_disk_gb":    schema.Int64Attribute{MarkdownDescription: "Minimum disk size in GB.", Computed: true},
					"is_end_of_life": schema.BoolAttribute{MarkdownDescription: "Template is end of life.", Computed: true},
				}},
			},
		},
	}
}

func (d *templatesDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *templatesDS) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m templatesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var re *regexp.Regexp
	if s := m.NameRegex.ValueString(); s != "" {
		var err error
		if re, err = regexp.Compile(s); err != nil {
			resp.Diagnostics.AddError("Invalid name_regex", err.Error())
			return
		}
	}
	list, err := d.client.Catalog.VServerTemplates(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "Listing templates failed", err)
		return
	}
	m.Templates = []templateModel{}
	for _, t := range list {
		if re != nil && !re.MatchString(t.DisplayName) {
			continue
		}
		m.Templates = append(m.Templates, templateModel{
			ID: types.StringValue(t.ID), Name: types.StringValue(t.DisplayName), OSType: strOrNullV(t.OSType),
			IsWindows: types.BoolValue(t.IsWindows), Language: strOrNullV(t.Language), MinDiskGB: intOrNull(t.MinDiskGB),
			IsEndOfLife: types.BoolValue(t.IsEndOfLife),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------- zapx_vserver ----------

// NewVServerDataSource returns the zapx_vserver data source.
func NewVServerDataSource() datasource.DataSource { return &vserverDS{} }

type vserverDS struct{ client *zapx.Client }

type vserverDSModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	NumericID    types.Int64  `tfsdk:"numeric_id"`
	Status       types.String `tfsdk:"status"`
	Hostname     types.String `tfsdk:"hostname"`
	IPv4         types.String `tfsdk:"ipv4_address"`
	IPv6Address  types.String `tfsdk:"ipv6_address"`
	IPv6Prefix   types.String `tfsdk:"ipv6_prefix"`
	TemplateID   types.String `tfsdk:"template_id"`
	TemplateName types.String `tfsdk:"template_name"`
	Plan         types.String `tfsdk:"plan"`
	BillingCycle types.String `tfsdk:"billing_cycle"`
	RegionSlug   types.String `tfsdk:"region"`
	Region       types.String `tfsdk:"region_name"`
	Cores        types.Int64  `tfsdk:"cores"`
	MemoryMB     types.Int64  `tfsdk:"memory_mb"`
	DiskGB       types.Int64  `tfsdk:"disk_gb"`
}

func (d *vserverDS) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vserver"
}

func (d *vserverDS) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up an existing vServer by `id`, dashboard number (`numeric_id`) or exact `name`.",
		Attributes: map[string]schema.Attribute{
			"id":            schema.StringAttribute{MarkdownDescription: "ID of the vServer.", Optional: true, Computed: true},
			"name":          schema.StringAttribute{MarkdownDescription: "Exact display name (must be unique).", Optional: true, Computed: true},
			"numeric_id":    schema.Int64Attribute{MarkdownDescription: "Dashboard number.", Optional: true, Computed: true},
			"status":        schema.StringAttribute{MarkdownDescription: "Current state.", Computed: true},
			"hostname":      schema.StringAttribute{MarkdownDescription: "Hostname.", Computed: true},
			"ipv4_address":  schema.StringAttribute{MarkdownDescription: "Primary IPv4 address.", Computed: true},
			"ipv6_address":  schema.StringAttribute{MarkdownDescription: "First IPv6 address.", Computed: true},
			"ipv6_prefix":   schema.StringAttribute{MarkdownDescription: "IPv6 prefix.", Computed: true},
			"template_id":   schema.StringAttribute{MarkdownDescription: "ID of the installed template.", Computed: true},
			"template_name": schema.StringAttribute{MarkdownDescription: "Installed template.", Computed: true},
			"plan":          schema.StringAttribute{MarkdownDescription: "Booked plan slug. Null when the booked price is no longer sold or the resources differ from the plan.", Computed: true},
			"billing_cycle": schema.StringAttribute{MarkdownDescription: "Booked billing cycle.", Computed: true},
			"region":        schema.StringAttribute{MarkdownDescription: "Region slug.", Computed: true},
			"region_name":   schema.StringAttribute{MarkdownDescription: "Region display name.", Computed: true},
			"cores":         schema.Int64Attribute{MarkdownDescription: "CPU cores.", Computed: true},
			"memory_mb":     schema.Int64Attribute{MarkdownDescription: "Memory in MB.", Computed: true},
			"disk_gb":       schema.Int64Attribute{MarkdownDescription: "Disk in GB.", Computed: true},
		},
	}
}

func (d *vserverDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *vserverDS) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m vserverDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ref := ""
	switch {
	case m.ID.ValueString() != "":
		ref = m.ID.ValueString()
	case !m.NumericID.IsNull() && !m.NumericID.IsUnknown():
		ref = fmt.Sprint(m.NumericID.ValueInt64())
	case m.Name.ValueString() != "":
		ref = m.Name.ValueString()
	default:
		resp.Diagnostics.AddError("Missing lookup key", "Set one of id, numeric_id or name.")
		return
	}
	v, err := d.client.VServers.GetByIDOrName(ctx, ref)
	if err != nil {
		apiError(&resp.Diagnostics, "Looking up the vServer failed", err)
		return
	}
	full, err := d.client.VServers.Get(ctx, v.ID)
	if err == nil {
		v = full
	}
	m.ID, m.Name, m.NumericID, m.Status = types.StringValue(v.ID), types.StringValue(v.Name), types.Int64Value(v.NumericID), types.StringValue(v.Status)
	m.IPv4, m.IPv6Address, m.IPv6Prefix, m.TemplateName = strOrNull(v.PrimaryIP), strOrNull(v.IPv6Address), strOrNull(v.IPv6Prefix), strOrNull(v.Template)
	m.Region, m.RegionSlug = strOrNull(v.RegionDisplayName), strOrNull(v.RegionSlug)
	m.Plan, m.BillingCycle, m.TemplateID = strOrNull(v.PlanSlug), strOrNull(v.BillingCycleSlug), strOrNull(v.TemplateID)
	m.Hostname, m.Cores, m.MemoryMB, m.DiskGB = types.StringNull(), types.Int64Null(), types.Int64Null(), types.Int64Null()
	if cfg, err := d.client.VServers.Config(ctx, v.ID); err == nil {
		m.Hostname = strOrNullV(cfg.Hostname)
		m.Cores, m.MemoryMB, m.DiskGB = intOrNull(cfg.Resources.Cores), intOrNull(cfg.Resources.MemoryMB), intOrNull(cfg.Resources.DiskGB)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
