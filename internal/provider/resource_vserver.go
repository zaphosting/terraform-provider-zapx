package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/zaphosting/zapx-go/zapx"
)

const (
	defaultCreateTimeout = 30 * time.Minute
	defaultUpdateTimeout = 30 * time.Minute
	defaultDeleteTimeout = 5 * time.Minute

	// pendingOrderPrefix marks a state id of a vServer whose order was placed
	// but whose vServer did not exist yet when waiting stopped.
	pendingOrderPrefix = "order:"
)

var (
	_ resource.Resource                = (*vserverResource)(nil)
	_ resource.ResourceWithConfigure   = (*vserverResource)(nil)
	_ resource.ResourceWithImportState = (*vserverResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*vserverResource)(nil)
)

// NewVServerResource returns the zapx_vserver resource.
func NewVServerResource() resource.Resource { return &vserverResource{} }

type vserverResource struct{ client *zapx.Client }

type vserverModel struct {
	ID                        types.String   `tfsdk:"id"`
	NumericID                 types.Int64    `tfsdk:"numeric_id"`
	Plan                      types.String   `tfsdk:"plan"`
	BillingCycle              types.String   `tfsdk:"billing_cycle"`
	Region                    types.String   `tfsdk:"region"`
	TemplateID                types.String   `tfsdk:"template_id"`
	ReinstallOnTemplateChange types.Bool     `tfsdk:"reinstall_on_template_change"`
	KeepFirewallOnReinstall   types.Bool     `tfsdk:"keep_firewall_on_reinstall"`
	Name                      types.String   `tfsdk:"name"`
	Hostname                  types.String   `tfsdk:"hostname"`
	RequestImmediateStart     types.Bool     `tfsdk:"request_immediate_start"`
	SSHKeys                   types.Set      `tfsdk:"ssh_keys"`
	Status                    types.String   `tfsdk:"status"`
	IPv4                      types.String   `tfsdk:"ipv4_address"`
	IPv6Address               types.String   `tfsdk:"ipv6_address"`
	IPv6Prefix                types.String   `tfsdk:"ipv6_prefix"`
	TemplateName              types.String   `tfsdk:"template_name"`
	IsWindows                 types.Bool     `tfsdk:"is_windows"`
	Cores                     types.Int64    `tfsdk:"cores"`
	MemoryMB                  types.Int64    `tfsdk:"memory_mb"`
	DiskGB                    types.Int64    `tfsdk:"disk_gb"`
	OrderID                   types.String   `tfsdk:"order_id"`
	CancellationPending       types.Bool     `tfsdk:"cancellation_pending"`
	CancellationEffectiveAt   types.String   `tfsdk:"cancellation_effective_at"`
	CurrentPeriodEnd          types.String   `tfsdk:"current_period_end"`
	Timeouts                  timeouts.Value `tfsdk:"timeouts"`
}

func (r *vserverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vserver"
}

func (r *vserverResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepComputed := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Orders and manages a ZapX vServer.\n\n" +
			"~> **Creating this resource places a paid order.** The price is shown as a warning during `terraform plan`. " +
			"The order is charged to the default payment method of the account; payments that need confirmation in the browser (3-D Secure) cannot be completed through the API.\n\n" +
			"~> **Destroying this resource cancels the vServer to the end of its current term.** The vServer keeps running until " +
			"`cancellation_effective_at` and is then removed by ZAP-Hosting; it disappears from the Terraform state right away. " +
			"There is no immediate deletion and no refund for the rest of the term. A cancellation can be withdrawn in the dashboard (or with `zapx vserver revoke-cancel`) until it takes effect.\n\n" +
			"Changing `plan`, `billing_cycle` or `region` replaces the vServer: a **new** vServer is ordered and the old one is cancelled to the end of its term (both are billed until then). " +
			"Changing `template_id` reinstalls the operating system only when `reinstall_on_template_change` is `true`; otherwise the plan fails. " +
			"A reinstall keeps the vServer firewall unless `keep_firewall_on_reinstall` is `false`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "ID of the vServer.",
				Computed:            true,
				PlanModifiers:       keepComputed,
			},
			"numeric_id": schema.Int64Attribute{
				MarkdownDescription: "Number of the vServer as shown in the dashboard.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"plan": schema.StringAttribute{
				MarkdownDescription: "Plan slug, e.g. `vps-4gb` (see the `zapx_plans` data source). Changing it replaces the vServer.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{replaceIfChanged()},
			},
			"billing_cycle": schema.StringAttribute{
				MarkdownDescription: "Billing cycle: `3-day`, `monthly`, `quarterly`, `semi-annual` or `annual`. Which cycles a plan offers is listed by the `zapx_plans` data source. Changing it replaces the vServer.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{replaceIfChanged()},
				Validators: []validator.String{stringvalidator.OneOf(zapx.BillingCycle3Day, zapx.BillingCycleMonthly,
					zapx.BillingCycleQuarterly, zapx.BillingCycleSemiAnnual, zapx.BillingCycleAnnual)},
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "Region slug, e.g. `de-egh` (see the `zapx_regions` data source). Changing it replaces the vServer.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{replaceIfChanged()},
			},
			"template_id": schema.StringAttribute{
				MarkdownDescription: "ID of the operating system template (see the `zapx_vserver_templates` data source). " +
					"A change reinstalls the vServer and deletes all data and snapshots on it; it is only applied when `reinstall_on_template_change` is `true`.",
				Required: true,
			},
			"reinstall_on_template_change": schema.BoolAttribute{
				MarkdownDescription: "Allow Terraform to reinstall the operating system when `template_id` changes. Default `false`: a template change fails the plan.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"keep_firewall_on_reinstall": schema.BoolAttribute{
				MarkdownDescription: "Keep the firewall (rules, IP sets and policies) when the operating system is reinstalled. Default `true`. " +
					"With `false`, a reinstall removes all rules and **allows all traffic** until the firewall is configured again; a `zapx_vserver_firewall` resource sets its rules again on the next apply.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name in the dashboard (2-80 characters). Defaults to a generic name chosen by ZapX.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       keepComputed,
				Validators:          []validator.String{stringvalidator.LengthBetween(2, 80)},
			},
			"hostname": schema.StringAttribute{
				MarkdownDescription: "Hostname of the operating system (letters, digits, hyphens; dots allowed on Linux). Defaults to a name chosen by ZapX.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       keepComputed,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 64)},
			},
			"request_immediate_start": schema.BoolAttribute{
				MarkdownDescription: "Your declaration for the right of withdrawal: \"" + zapx.ImmediateStartDeclaration + "\" " +
					"Most paid orders are refused without it, so set it to `true` if you agree. Only used when the vServer is ordered. Default `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"ssh_keys": schema.SetAttribute{
				MarkdownDescription: "IDs of account SSH keys (`zapx_ssh_key`) assigned to the vServer (Linux only). An apply waits until the keys are on the server, so a login works afterwards. When set, Terraform manages the complete list of assigned keys. " +
					"Do not combine with `zapx_vserver_ssh_key_assignment` for the same vServer.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Current state (`running`, `stopped`, `installing`, `reinstalling`, ...).",
				Computed:            true,
			},
			"ipv4_address": schema.StringAttribute{
				MarkdownDescription: "Primary IPv4 address.",
				Computed:            true,
				PlanModifiers:       keepComputed,
			},
			"ipv6_address": schema.StringAttribute{
				MarkdownDescription: "First IPv6 address of the assigned prefix.",
				Computed:            true,
				PlanModifiers:       keepComputed,
			},
			"ipv6_prefix": schema.StringAttribute{
				MarkdownDescription: "Assigned IPv6 prefix.",
				Computed:            true,
				PlanModifiers:       keepComputed,
			},
			"template_name": schema.StringAttribute{
				MarkdownDescription: "Display name of the installed template.",
				Computed:            true,
			},
			"is_windows": schema.BoolAttribute{
				MarkdownDescription: "Whether a Windows template is installed.",
				Computed:            true,
			},
			"cores":     schema.Int64Attribute{MarkdownDescription: "CPU cores.", Computed: true},
			"memory_mb": schema.Int64Attribute{MarkdownDescription: "Memory in MB.", Computed: true},
			"disk_gb":   schema.Int64Attribute{MarkdownDescription: "Disk size in GB.", Computed: true},
			"order_id": schema.StringAttribute{
				MarkdownDescription: "ID of the order that created the vServer (empty for imported vServers).",
				Computed:            true,
				PlanModifiers:       keepComputed,
			},
			"cancellation_pending": schema.BoolAttribute{
				MarkdownDescription: "Whether the vServer is cancelled to the end of its term (e.g. in the dashboard).",
				Computed:            true,
			},
			"cancellation_effective_at": schema.StringAttribute{
				MarkdownDescription: "When a pending cancellation takes effect (RFC 3339).",
				Computed:            true,
			},
			"current_period_end": schema.StringAttribute{
				MarkdownDescription: "End of the current term (RFC 3339).",
				Computed:            true,
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *vserverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *vserverModel) orderRequest(ctx context.Context) zapx.OrderRequest {
	req := zapx.VServerOrder(m.Plan.ValueString(), m.BillingCycle.ValueString(), m.Region.ValueString(),
		m.TemplateID.ValueString(), m.Name.ValueString(), m.Hostname.ValueString())
	req.RequestImmediateStart = m.RequestImmediateStart.ValueBool()
	return req
}

func formatCents(cents int64, currency string) string {
	return fmt.Sprintf("%d.%02d %s", cents/100, cents%100, strings.ToUpper(currency))
}

// changed reports whether a booked value differs from the state. A value the
// state does not know (ZapX has no slug for it, see read) is adopted from the
// configuration instead of replacing or reinstalling the vServer.
func changed(state, plan types.String) bool {
	return state.ValueString() != "" && !plan.Equal(state)
}

// replaceIfChanged replaces the vServer only when the booked value is known.
func replaceIfChanged() planmodifier.String {
	const desc = "Changing this value orders a new vServer and cancels the old one."
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = changed(req.StateValue, req.PlanValue)
	}, desc, desc)
}

// ModifyPlan prices new vServers, blocks template changes without consent and
// warns about replacements.
func (r *vserverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}
	var plan vserverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	creating := req.State.Raw.IsNull()
	var state vserverModel
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		replace := changed(state.Plan, plan.Plan) || changed(state.BillingCycle, plan.BillingCycle) || changed(state.Region, plan.Region)
		if replace {
			creating = true
			resp.Diagnostics.AddWarning("vServer will be replaced",
				fmt.Sprintf("Changing plan, billing_cycle or region orders a NEW vServer and cancels vServer %s to the end of its term. "+
					"The old vServer keeps running (and stays billed) until then and its data is not copied.", state.ID.ValueString()))
		} else if !plan.TemplateID.IsUnknown() && changed(state.TemplateID, plan.TemplateID) && !plan.ReinstallOnTemplateChange.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("template_id"), "Template change needs a reinstall",
				fmt.Sprintf("template_id changes from %q to %q. This reinstalls vServer %s and deletes all data and snapshots on it. "+
					"Set reinstall_on_template_change = true to allow it, or revert template_id.",
					state.TemplateID.ValueString(), plan.TemplateID.ValueString(), state.ID.ValueString()))
			return
		}
	}
	if !creating {
		return
	}
	// name and hostname are optional for the price; unknown ones count as unset.
	for _, v := range []types.String{plan.Plan, plan.BillingCycle, plan.Region, plan.TemplateID} {
		if v.IsUnknown() {
			return
		}
	}
	pv, err := r.client.Orders.Preview(ctx, plan.orderRequest(ctx))
	if err != nil {
		// A 4xx answer means the order itself is invalid (unknown plan,
		// region, template ...): fail the plan instead of the apply.
		if e, ok := zapx.AsError(err); ok && e.StatusCode >= 400 && e.StatusCode < 500 &&
			e.StatusCode != 401 && e.StatusCode != 403 && e.StatusCode != 429 {
			resp.Diagnostics.AddError("The vServer order would be rejected", errorText(err))
			return
		}
		resp.Diagnostics.AddWarning("Could not price the vServer order", errorText(err))
		return
	}
	if !pv.Allowed {
		var reasons []string
		for _, b := range pv.BlockingReasons {
			reasons = append(reasons, b.String())
		}
		resp.Diagnostics.AddError("The vServer order would be rejected", "ZapX refuses this order: "+strings.Join(reasons, "; "))
		return
	}
	note := ""
	if pv.RecurringNote != nil && *pv.RecurringNote != "" {
		note = " " + *pv.RecurringNote
	}
	if !plan.RequestImmediateStart.IsUnknown() && !plan.RequestImmediateStart.ValueBool() {
		note += " The order may be refused because request_immediate_start is not set (right of withdrawal)."
	}
	resp.Diagnostics.AddWarning("Paid vServer order",
		fmt.Sprintf("Applying this plan orders a %s vServer (%s, %s) for %s, charged to the account's default payment method.%s",
			plan.Plan.ValueString(), plan.BillingCycle.ValueString(), plan.Region.ValueString(), formatCents(pv.TotalCents, pv.Currency), note))
}

func (r *vserverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vserverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, defaultCreateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	orderReq := plan.orderRequest(ctx)
	pv, err := r.client.Orders.Preview(ctx, orderReq)
	if err != nil {
		apiError(&resp.Diagnostics, "Order preview failed", err)
		return
	}
	if !pv.Allowed {
		var reasons []string
		for _, b := range pv.BlockingReasons {
			reasons = append(reasons, b.String())
		}
		resp.Diagnostics.AddError("The vServer order was rejected", strings.Join(reasons, "; "))
		return
	}

	key := zapx.NewIdempotencyKey()
	tflog.Info(ctx, "ordering vServer", map[string]any{"plan": orderReq.PlanSlug, "region": orderReq.RegionSlug, "total_cents": pv.TotalCents})
	var order *zapx.OrderResult
	// One retry with the same idempotency key on a transport error: ZapX
	// returns the first order instead of creating a second one.
	for attempt := 0; attempt < 2; attempt++ {
		order, err = r.client.Orders.Create(ctx, orderReq, key)
		if err == nil || order != nil {
			break
		}
		if _, ok := zapx.AsError(err); ok {
			break
		}
	}
	if err != nil {
		if order != nil && order.OrderID != "" {
			resp.Diagnostics.AddError("Order needs attention",
				fmt.Sprintf("Order %s was placed but cannot be completed through the API: %s. Check the order in the ZapX dashboard.", order.OrderID, err))
			return
		}
		if zapx.IsErrorCode(err, zapx.ErrorCodeImmediateStartRequired) {
			resp.Diagnostics.AddAttributeError(path.Root("request_immediate_start"), "The order needs your declaration",
				"Nothing was ordered or charged. Set request_immediate_start = true if you agree to: \""+zapx.ImmediateStartDeclaration+"\"")
			return
		}
		apiError(&resp.Diagnostics, "Ordering the vServer failed", err)
		return
	}
	plan.OrderID = types.StringValue(order.OrderID)

	id, _, err := r.client.Orders.WaitForResource(ctx, order.OrderID, "vserver")
	if err != nil {
		// Keep the order in the state so the next refresh can pick up the vServer.
		plan.ID = types.StringValue(pendingOrderPrefix + order.OrderID)
		r.fillUnknown(&plan)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("vServer not created yet",
			fmt.Sprintf("Order %s was placed, but its vServer did not appear in time: %s. "+
				"The resource is saved as tainted; run `terraform refresh` once the vServer exists, then `terraform untaint` to keep it.", order.OrderID, err))
		return
	}
	plan.ID = types.StringValue(id)

	if _, err := r.client.VServers.WaitUntilReady(ctx, id); err != nil {
		r.fillUnknown(&plan)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("vServer did not become ready",
			fmt.Sprintf("vServer %s (order %s) was created but is not running yet: %s. It is saved as tainted; "+
				"check it in the dashboard and run `terraform untaint` if it is fine.", id, order.OrderID, err))
		return
	}

	desired := setStrings(ctx, plan.SSHKeys, &resp.Diagnostics)
	if len(desired) > 0 {
		if err := r.syncSSHKeys(ctx, id, desired, nil, &resp.Diagnostics); err != nil {
			r.fillUnknown(&plan)
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			apiError(&resp.Diagnostics, "Assigning SSH keys failed", err)
			return
		}
	}

	resp.Diagnostics.Append(r.read(ctx, &plan, false, false)...)
	if resp.Diagnostics.HasError() {
		r.fillUnknown(&plan)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// fillUnknown replaces unknown computed values so a partial state can be saved.
func (r *vserverResource) fillUnknown(m *vserverModel) {
	for _, s := range []*types.String{&m.Name, &m.Hostname, &m.Status, &m.IPv4, &m.IPv6Address, &m.IPv6Prefix, &m.TemplateName,
		&m.OrderID, &m.CancellationEffectiveAt, &m.CurrentPeriodEnd} {
		if s.IsUnknown() {
			*s = types.StringNull()
		}
	}
	for _, i := range []*types.Int64{&m.NumericID, &m.Cores, &m.MemoryMB, &m.DiskGB} {
		if i.IsUnknown() {
			*i = types.Int64Null()
		}
	}
	for _, b := range []*types.Bool{&m.IsWindows, &m.CancellationPending} {
		if b.IsUnknown() {
			*b = types.BoolNull()
		}
	}
}

func setStrings(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	var out []string
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	sort.Strings(out)
	return out
}

// syncSSHKeys assigns missing keys, assigns keys again that ZapX could not
// install, removes the others and waits until the keys are on the vServer. A key
// that cannot be installed is only a warning: an error would taint a new
// vServer, and the next apply would order another one.
func (r *vserverResource) syncSSHKeys(ctx context.Context, id string, desired []string, current []zapx.SSHKeyAssignment, diags *diag.Diagnostics) error {
	want := map[string]bool{}
	for _, k := range desired {
		want[k] = true
	}
	have := map[string]bool{}
	for _, a := range current {
		have[assignmentKeyID(a)] = a.DeployState != zapx.SSHKeyFailed
	}
	for _, k := range desired {
		if have[k] {
			continue
		}
		op, err := r.client.SSHKeys.Assign(ctx, id, k)
		if err != nil {
			return fmt.Errorf("assign SSH key %s: %w", k, err)
		}
		if _, err := r.client.Jobs.Wait(ctx, op); err != nil {
			return fmt.Errorf("assign SSH key %s: %w", k, err)
		}
	}
	for _, a := range current {
		k := assignmentKeyID(a)
		if want[k] {
			continue
		}
		op, err := r.client.SSHKeys.Unassign(ctx, id, k)
		if err != nil && !isNotFound(err) {
			return fmt.Errorf("remove SSH key %s: %w", k, err)
		}
		if _, err := r.client.Jobs.Wait(ctx, op); err != nil {
			return fmt.Errorf("remove SSH key %s: %w", k, err)
		}
	}
	if len(desired) > 0 {
		if err := waitForSSHKeys(ctx, r.client, id, desired...); err != nil {
			diags.AddWarning("SSH key not installed on the vServer yet", sshKeyWaitText(err))
		}
	}
	return nil
}

// sshKeyIDs returns the sorted ids of assigned keys. Without includeFailed,
// keys that ZapX could not install are left out, so that the next apply assigns
// them again.
func sshKeyIDs(list []zapx.SSHKeyAssignment, includeFailed bool) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		if includeFailed || a.DeployState != zapx.SSHKeyFailed {
			out = append(out, assignmentKeyID(a))
		}
	}
	sort.Strings(out)
	return out
}

// resolvePendingOrder turns an "order:<id>" state id into the vServer id once it exists.
func (r *vserverResource) resolvePendingOrder(ctx context.Context, m *vserverModel) (bool, error) {
	id := m.ID.ValueString()
	if !strings.HasPrefix(id, pendingOrderPrefix) {
		return true, nil
	}
	o, err := r.client.Orders.Get(ctx, strings.TrimPrefix(id, pendingOrderPrefix))
	if err != nil {
		return false, err
	}
	if rid := o.ResourceID("vserver"); rid != "" {
		m.ID = types.StringValue(rid)
		return true, nil
	}
	if o.Failed() {
		return false, fmt.Errorf("order %s ended with status %q without a vServer", o.ID, o.Status)
	}
	return false, nil
}

// read fills m from the API. With refresh (Read, import), the booked plan,
// billing cycle, region and template of the API replace the values in m;
// without it (after create and update) they only fill empty fields.
func (r *vserverResource) read(ctx context.Context, m *vserverModel, refresh, importing bool) diag.Diagnostics {
	var diags diag.Diagnostics
	id := m.ID.ValueString()
	v, err := r.client.VServers.Get(ctx, id)
	if err != nil {
		diags.AddError("Reading vServer failed", errorText(err))
		return diags
	}
	m.NumericID = types.Int64Value(v.NumericID)
	m.Name = types.StringValue(v.Name)
	m.Status = types.StringValue(v.Status)
	m.IPv4 = strOrNull(v.PrimaryIP)
	m.IPv6Address = strOrNull(v.IPv6Address)
	m.IPv6Prefix = strOrNull(v.IPv6Prefix)
	m.TemplateName = strOrNull(v.Template)
	if v.IsWindows != nil {
		m.IsWindows = types.BoolValue(*v.IsWindows)
	} else {
		m.IsWindows = types.BoolNull()
	}

	cfg, err := r.client.VServers.Config(ctx, id)
	if err != nil {
		diags.AddError("Reading vServer config failed", errorText(err))
		return diags
	}
	m.Hostname = strOrNullV(cfg.Hostname)
	m.Cores = intOrNull(cfg.Resources.Cores)
	m.MemoryMB = intOrNull(cfg.Resources.MemoryMB)
	m.DiskGB = intOrNull(cfg.Resources.DiskGB)

	b, err := r.client.VServers.Billing(ctx, id)
	if err != nil {
		diags.AddWarning("Reading vServer billing failed", errorText(err))
		m.CancellationPending = types.BoolNull()
		m.CancellationEffectiveAt = types.StringNull()
		m.CurrentPeriodEnd = types.StringNull()
	} else {
		m.CancellationPending = types.BoolValue(b.Cancellation.Pending)
		m.CancellationEffectiveAt = strOrNull(b.Cancellation.EffectiveAt)
		if b.Subscription != nil {
			m.CurrentPeriodEnd = strOrNull(b.Subscription.CurrentPeriodEnd)
		} else {
			m.CurrentPeriodEnd = types.StringNull()
		}
	}

	// The booked plan, cycle, region and template. A null value means ZapX has
	// no matching slug (e.g. the booked price is no longer sold): keep ours.
	for _, f := range []struct {
		field *types.String
		api   *string
		name  string
	}{
		{&m.Plan, v.PlanSlug, "plan"},
		{&m.BillingCycle, v.BillingCycleSlug, "billing_cycle"},
		{&m.Region, v.RegionSlug, "region"},
		{&m.TemplateID, v.TemplateID, "template_id"},
	} {
		if f.api == nil || *f.api == "" || f.field.ValueString() == *f.api {
			continue
		}
		if unset := f.field.ValueString() == ""; !unset {
			if !refresh {
				continue // the result of an apply must match the configuration
			}
			if f.name != "template_id" {
				diags.AddWarning(fmt.Sprintf("%s of vServer %s changed outside Terraform", f.name, id),
					fmt.Sprintf("%s was %q and is now %q. Update your configuration to the new value; otherwise the next apply orders a new vServer and cancels this one.",
						f.name, f.field.ValueString(), *f.api))
			}
		}
		*f.field = types.StringValue(*f.api)
	}

	if importing || !m.SSHKeys.IsNull() {
		list, err := r.client.SSHKeys.ListAssigned(ctx, id)
		// The result of an apply must match the configuration, so only a
		// refresh reports keys that could not be installed as missing.
		drift := refresh && !importing
		keys := sshKeyIDs(list, !drift)
		if drift && len(keys) < len(list) {
			diags.AddWarning("SSH key not installed on the vServer",
				fmt.Sprintf("ZapX could not write %d assigned SSH key(s) to vServer %s. Make sure the vServer is running; the next apply assigns them again.", len(list)-len(keys), id))
		}
		if err != nil {
			diags.AddWarning("Reading assigned SSH keys failed", errorText(err))
		} else if importing && len(keys) == 0 {
			m.SSHKeys = types.SetNull(types.StringType)
		} else {
			vals := make([]attr.Value, len(keys))
			for i, k := range keys {
				vals[i] = types.StringValue(k)
			}
			m.SSHKeys = types.SetValueMust(types.StringType, vals)
		}
	}
	if m.ReinstallOnTemplateChange.IsNull() || m.ReinstallOnTemplateChange.IsUnknown() {
		m.ReinstallOnTemplateChange = types.BoolValue(false)
	}
	if m.KeepFirewallOnReinstall.IsNull() || m.KeepFirewallOnReinstall.IsUnknown() {
		m.KeepFirewallOnReinstall = types.BoolValue(true)
	}
	if m.RequestImmediateStart.IsNull() || m.RequestImmediateStart.IsUnknown() {
		m.RequestImmediateStart = types.BoolValue(false)
	}
	if m.OrderID.IsUnknown() {
		m.OrderID = types.StringNull()
	}
	return diags
}

func (r *vserverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vserverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ok, err := r.resolvePendingOrder(ctx, &state)
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		apiError(&resp.Diagnostics, "Reading the pending order failed", err)
		return
	}
	if !ok {
		resp.Diagnostics.AddWarning("vServer not created yet", "The order "+strings.TrimPrefix(state.ID.ValueString(), pendingOrderPrefix)+" has no vServer yet.")
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	diags := r.read(ctx, &state, true, false)
	if diags.HasError() {
		if _, err := r.client.VServers.Get(ctx, state.ID.ValueString()); isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
	}
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(errorStateWarning(state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vserverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vserverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, defaultUpdateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := state.ID.ValueString()
	plan.ID = state.ID

	if changed(state.TemplateID, plan.TemplateID) {
		if !plan.ReinstallOnTemplateChange.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("template_id"), "Template change needs a reinstall",
				"Set reinstall_on_template_change = true to allow reinstalling the vServer.")
			return
		}
		tflog.Warn(ctx, "reinstalling vServer", map[string]any{"id": id, "template_id": plan.TemplateID.ValueString()})
		op, err := r.client.VServers.Reinstall(ctx, id, zapx.ReinstallOptions{
			TemplateID: plan.TemplateID.ValueString(), ResetFirewall: !plan.KeepFirewallOnReinstall.ValueBool()})
		if err != nil {
			apiError(&resp.Diagnostics, "Reinstalling the vServer failed", err)
			return
		}
		if _, err := r.client.Jobs.Wait(ctx, op); err != nil {
			apiError(&resp.Diagnostics, "Reinstalling the vServer failed", err)
			r.saveActualState(ctx, &state, resp)
			return
		}
		if _, err := r.client.VServers.WaitUntilReady(ctx, id); err != nil {
			apiError(&resp.Diagnostics, "Waiting for the reinstalled vServer failed", err)
			r.saveActualState(ctx, &state, resp)
			return
		}
	}
	if !plan.Name.IsUnknown() && !plan.Name.Equal(state.Name) && plan.Name.ValueString() != "" {
		if err := r.client.VServers.Rename(ctx, id, plan.Name.ValueString()); err != nil {
			apiError(&resp.Diagnostics, "Renaming the vServer failed", err)
			return
		}
	}
	if !plan.Hostname.IsUnknown() && !plan.Hostname.Equal(state.Hostname) && plan.Hostname.ValueString() != "" {
		h := plan.Hostname.ValueString()
		if err := r.client.VServers.UpdateConfig(ctx, id, zapx.VServerConfigPatch{Hostname: &h}); err != nil {
			apiError(&resp.Diagnostics, "Changing the hostname failed", err)
			return
		}
	}
	if !plan.SSHKeys.IsNull() && !plan.SSHKeys.IsUnknown() {
		current, err := r.client.SSHKeys.ListAssigned(ctx, id)
		if err != nil {
			apiError(&resp.Diagnostics, "Reading assigned SSH keys failed", err)
			return
		}
		if err := r.syncSSHKeys(ctx, id, setStrings(ctx, plan.SSHKeys, &resp.Diagnostics), current, &resp.Diagnostics); err != nil {
			apiError(&resp.Diagnostics, "Updating SSH keys failed", err)
			return
		}
	}
	plan.OrderID = state.OrderID
	resp.Diagnostics.Append(r.read(ctx, &plan, false, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// saveActualState stores what the API reports after a reinstall that ZapX
// accepted but that did not finish: the vServer may now be in `error` with the
// new template on record, and the state must show that instead of the old
// values. Errors while reading are ignored (the old state is kept).
func (r *vserverResource) saveActualState(ctx context.Context, state *vserverModel, resp *resource.UpdateResponse) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	actual := *state
	if diags := r.read(rctx, &actual, true, false); diags.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(rctx, &actual)...)
	resp.Diagnostics.Append(errorStateWarning(actual)...)
}

// errorStateWarning warns about a vServer in the `error` state: ZapX refuses
// changes to it (reinstall, power, ...) until support has fixed it, and a plan
// without changes would otherwise hide that.
func errorStateWarning(m vserverModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if m.Status.ValueString() != "error" {
		return diags
	}
	diags.AddWarning("vServer is in an error state",
		fmt.Sprintf("vServer %s (%s) reports status \"error\", e.g. after a failed reinstall. ZapX refuses most changes to it "+
			"until it is fixed. Please contact ZAP-Hosting support.", m.Name.ValueString(), m.ID.ValueString()))
	return diags
}

func (r *vserverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vserverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, defaultDeleteTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ok, err := r.resolvePendingOrder(ctx, &state)
	if err != nil && !isNotFound(err) {
		apiError(&resp.Diagnostics, "Reading the pending order failed", err)
		return
	}
	if !ok {
		resp.Diagnostics.AddWarning("Nothing to cancel",
			"The order "+strings.TrimPrefix(state.ID.ValueString(), pendingOrderPrefix)+" has no vServer. Check it in the ZapX dashboard.")
		return
	}
	id := state.ID.ValueString()
	b, err := r.client.VServers.Billing(ctx, id)
	if err != nil {
		if isNotFound(err) {
			return
		}
		apiError(&resp.Diagnostics, "Reading the vServer billing failed", err)
		return
	}
	if b.Cancellation.Pending {
		resp.Diagnostics.AddWarning("vServer was already cancelled",
			fmt.Sprintf("vServer %s is already cancelled to %s; it was removed from the Terraform state.", id, deref(b.Cancellation.EffectiveAt)))
		return
	}
	b, err = r.client.VServers.Cancel(ctx, id, nil)
	if err != nil {
		if isNotFound(err) {
			return
		}
		apiError(&resp.Diagnostics, "Cancelling the vServer failed", err)
		return
	}
	resp.Diagnostics.AddWarning("vServer cancelled to the end of its term",
		fmt.Sprintf("vServer %s (%s) is cancelled and keeps running until %s; then ZAP-Hosting removes it. "+
			"It was removed from the Terraform state. To keep it, withdraw the cancellation in the dashboard and import it again.",
			id, state.Name.ValueString(), deref(b.Cancellation.EffectiveAt)))
}

func deref(p *string) string {
	if p == nil || *p == "" {
		return "the end of the term"
	}
	return *p
}

func (r *vserverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	v, err := r.client.VServers.GetByIDOrName(ctx, req.ID)
	if err != nil {
		apiError(&resp.Diagnostics, "Importing the vServer failed", err)
		return
	}
	m := vserverModel{
		ID:                        types.StringValue(v.ID),
		Plan:                      types.StringNull(),
		BillingCycle:              types.StringNull(),
		Region:                    types.StringNull(),
		TemplateID:                types.StringNull(),
		ReinstallOnTemplateChange: types.BoolValue(false),
		KeepFirewallOnReinstall:   types.BoolValue(true),
		RequestImmediateStart:     types.BoolValue(false),
		SSHKeys:                   types.SetNull(types.StringType),
		OrderID:                   types.StringNull(),
		Timeouts:                  timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{"create": types.StringType, "update": types.StringType, "delete": types.StringType})},
	}
	resp.Diagnostics.Append(r.read(ctx, &m, true, true)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, f := range map[string]types.String{"plan": m.Plan, "billing_cycle": m.BillingCycle, "region": m.Region, "template_id": m.TemplateID} {
		if f.IsNull() || f.ValueString() == "" {
			resp.Diagnostics.AddWarning("Imported vServer is missing "+name,
				fmt.Sprintf("ZapX reports no %s for this vServer, e.g. because the booked price is no longer sold. "+
					"The value from your configuration is stored with the next apply; the vServer is not changed by that.", name))
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
