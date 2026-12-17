package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

var (
	_ resource.Resource                = (*firewallResource)(nil)
	_ resource.ResourceWithConfigure   = (*firewallResource)(nil)
	_ resource.ResourceWithImportState = (*firewallResource)(nil)
)

// NewVServerFirewallResource returns the zapx_vserver_firewall resource.
func NewVServerFirewallResource() resource.Resource { return &firewallResource{} }

type firewallResource struct{ client *zapx.Client }

type firewallModel struct {
	ID        types.String `tfsdk:"id"`
	VServerID types.String `tfsdk:"vserver_id"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	PolicyIn  types.String `tfsdk:"policy_in"`
	PolicyOut types.String `tfsdk:"policy_out"`
	Rules     types.List   `tfsdk:"rules"`
}

type firewallRuleModel struct {
	Direction types.String `tfsdk:"direction"`
	Action    types.String `tfsdk:"action"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	Macro     types.String `tfsdk:"macro"`
	Protocol  types.String `tfsdk:"protocol"`
	Source    types.String `tfsdk:"source"`
	Dest      types.String `tfsdk:"destination"`
	Sport     types.String `tfsdk:"source_port"`
	Dport     types.String `tfsdk:"destination_port"`
	Comment   types.String `tfsdk:"comment"`
	Log       types.String `tfsdk:"log"`
}

var firewallRuleAttrTypes = map[string]attr.Type{
	"direction": types.StringType, "action": types.StringType, "enabled": types.BoolType, "macro": types.StringType,
	"protocol": types.StringType, "source": types.StringType, "destination": types.StringType, "source_port": types.StringType,
	"destination_port": types.StringType, "comment": types.StringType, "log": types.StringType,
}

func (r *firewallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vserver_firewall"
}

func (r *firewallResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	policies := []validator.String{stringvalidator.OneOf("ACCEPT", "DROP", "REJECT")}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the complete firewall of a vServer: the global options and the ordered rule list. " +
			"Rules that exist on the vServer but not in the configuration are removed. Rules are evaluated top to bottom; the first match wins. " +
			"Destroying this resource removes all rules and sets both policies to `ACCEPT` (the firewall itself stays enabled when ZapX locks it on).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `vserver_id`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vserver_id": schema.StringAttribute{
				MarkdownDescription: "ID of the vServer.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether the firewall is enabled (default `true`). ZapX can lock the firewall on; then `false` is rejected.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"policy_in": schema.StringAttribute{
				MarkdownDescription: "Default policy for incoming traffic that matches no rule: `ACCEPT` (default), `DROP` or `REJECT`. " +
					"With `DROP`, add an SSH rule first or you lock yourself out.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("ACCEPT"),
				Validators: policies,
			},
			"policy_out": schema.StringAttribute{
				MarkdownDescription: "Default policy for outgoing traffic: `ACCEPT` (default), `DROP` or `REJECT`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("ACCEPT"),
				Validators:          policies,
			},
			"rules": schema.ListNestedAttribute{
				MarkdownDescription: "Ordered list of rules (first match wins). Default: no rules.",
				Optional:            true,
				Computed:            true,
				Default:             listdefault.StaticValue(types.ListValueMust(types.ObjectType{AttrTypes: firewallRuleAttrTypes}, nil)),
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"direction": schema.StringAttribute{
							MarkdownDescription: "`in` or `out`.",
							Required:            true,
							Validators:          []validator.String{stringvalidator.OneOf("in", "out")},
						},
						"action": schema.StringAttribute{
							MarkdownDescription: "`ACCEPT`, `DROP` or `REJECT`.",
							Required:            true,
							Validators:          policies,
						},
						"enabled": schema.BoolAttribute{
							MarkdownDescription: "Whether the rule is active (default `true`).",
							Optional:            true,
							Computed:            true,
							Default:             booldefault.StaticBool(true),
						},
						"macro":            schema.StringAttribute{MarkdownDescription: "Predefined service such as `SSH`, `HTTP`, `HTTPS`, `DNS`. Replaces protocol and ports.", Optional: true},
						"protocol":         schema.StringAttribute{MarkdownDescription: "Protocol, e.g. `tcp`, `udp`, `icmp`.", Optional: true},
						"source":           schema.StringAttribute{MarkdownDescription: "Source address or CIDR, e.g. `203.0.113.0/24`.", Optional: true},
						"destination":      schema.StringAttribute{MarkdownDescription: "Destination address or CIDR.", Optional: true},
						"source_port":      schema.StringAttribute{MarkdownDescription: "Source port or range (`1024:65535`).", Optional: true},
						"destination_port": schema.StringAttribute{MarkdownDescription: "Destination port or range (`25565`, `8000:8100`).", Optional: true},
						"comment":          schema.StringAttribute{MarkdownDescription: "Free text.", Optional: true},
						"log": schema.StringAttribute{
							MarkdownDescription: "Log level for matches (`nolog` default, `info`, `warning`, ...).",
							Optional:            true,
							Computed:            true,
							Default:             stringdefault.StaticString("nolog"),
						},
					},
				},
			},
		},
	}
}

func (r *firewallResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m firewallRuleModel) toAPI() zapx.FirewallRule {
	en := zapx.FlexBool(m.Enabled.IsNull() || m.Enabled.IsUnknown() || m.Enabled.ValueBool())
	log := m.Log.ValueString()
	if log == "" {
		log = "nolog"
	}
	return zapx.FirewallRule{
		Type: m.Direction.ValueString(), Action: strings.ToUpper(m.Action.ValueString()), Enable: &en,
		Macro: m.Macro.ValueString(), Proto: m.Protocol.ValueString(), Source: m.Source.ValueString(), Dest: m.Dest.ValueString(),
		Sport: m.Sport.ValueString(), Dport: m.Dport.ValueString(), Comment: m.Comment.ValueString(), Log: log,
	}
}

func ruleFromAPI(r zapx.FirewallRule) firewallRuleModel {
	en := true
	if r.Enable != nil {
		en = bool(*r.Enable)
	}
	log := r.Log
	if log == "" {
		log = "nolog"
	}
	return firewallRuleModel{
		Direction: types.StringValue(r.Type), Action: types.StringValue(r.Action), Enabled: types.BoolValue(en),
		Macro: strOrNullV(r.Macro), Protocol: strOrNullV(r.Proto), Source: strOrNullV(r.Source), Dest: strOrNullV(r.Dest),
		Sport: strOrNullV(r.Sport), Dport: strOrNullV(r.Dport), Comment: strOrNullV(r.Comment), Log: types.StringValue(log),
	}
}

func sameRule(a, b zapx.FirewallRule) bool {
	ea, eb := a.Enable == nil || bool(*a.Enable), b.Enable == nil || bool(*b.Enable)
	la, lb := a.Log, b.Log
	if la == "" {
		la = "nolog"
	}
	if lb == "" {
		lb = "nolog"
	}
	return a.Type == b.Type && strings.EqualFold(a.Action, b.Action) && ea == eb && a.Macro == b.Macro &&
		strings.EqualFold(a.Proto, b.Proto) && a.Source == b.Source && a.Dest == b.Dest && a.Sport == b.Sport &&
		a.Dport == b.Dport && a.Comment == b.Comment && la == lb
}

func (r *firewallResource) apply(ctx context.Context, m *firewallModel) error {
	id := m.VServerID.ValueString()
	var desired []firewallRuleModel
	if !m.Rules.IsNull() && !m.Rules.IsUnknown() {
		if d := m.Rules.ElementsAs(ctx, &desired, false); d.HasError() {
			return fmt.Errorf("reading rules from the configuration failed")
		}
	}
	fw, err := r.client.Firewall.Get(ctx, id)
	if err != nil {
		return err
	}
	cur := fw.Rules
	// Rules up to rebuild are patched in place; from rebuild on, the rules are
	// deleted (bottom up, so positions above stay valid) and appended again in
	// order, because PATCH cannot clear a field and new rules always go to the bottom.
	rebuild := len(cur)
	if len(desired) < rebuild {
		rebuild = len(desired)
	}
	for i := 0; i < rebuild; i++ {
		want := desired[i].toAPI()
		if sameRule(cur[i], want) {
			continue
		}
		if !canPatch(cur[i], want) {
			rebuild = i
			break
		}
		if err := r.client.Firewall.UpdateRule(ctx, id, rulePos(cur[i], i), want); err != nil {
			return fmt.Errorf("update rule %d: %w", i+1, err)
		}
	}
	for i := len(cur) - 1; i >= rebuild; i-- {
		if err := r.client.Firewall.DeleteRule(ctx, id, rulePos(cur[i], i)); err != nil {
			return fmt.Errorf("delete rule %d: %w", i+1, err)
		}
	}
	for i := rebuild; i < len(desired); i++ {
		if err := r.client.Firewall.AddRule(ctx, id, desired[i].toAPI()); err != nil {
			return fmt.Errorf("add rule %d: %w", i+1, err)
		}
	}
	opts := zapx.FirewallOptions{Enable: m.Enabled.ValueBool(), PolicyIn: m.PolicyIn.ValueString(), PolicyOut: m.PolicyOut.ValueString()}
	if fw.Options.Enable != opts.Enable || fw.Options.PolicyIn != opts.PolicyIn || fw.Options.PolicyOut != opts.PolicyOut {
		if err := r.client.Firewall.SetOptions(ctx, id, opts); err != nil {
			return fmt.Errorf("set options: %w", err)
		}
	}
	// Verify the order: the API is expected to append, check it did.
	after, err := r.client.Firewall.Get(ctx, id)
	if err != nil {
		return err
	}
	if len(after.Rules) != len(desired) {
		return fmt.Errorf("the vServer has %d firewall rules after the update, expected %d", len(after.Rules), len(desired))
	}
	for i := range desired {
		if !sameRule(after.Rules[i], desired[i].toAPI()) {
			return fmt.Errorf("firewall rule %d differs after the update (got %+v)", i+1, after.Rules[i])
		}
	}
	return nil
}

// canPatch reports whether PATCH can turn rule a into b: every field set on a
// must also be set on b, because an omitted field is left unchanged.
func canPatch(a, b zapx.FirewallRule) bool {
	pairs := [][2]string{{a.Macro, b.Macro}, {a.Proto, b.Proto}, {a.Source, b.Source}, {a.Dest, b.Dest},
		{a.Sport, b.Sport}, {a.Dport, b.Dport}, {a.Comment, b.Comment}}
	for _, p := range pairs {
		if p[0] != "" && p[1] == "" {
			return false
		}
	}
	return true
}

// rulePos returns the position of a rule as reported by the API.
func rulePos(r zapx.FirewallRule, index int) int {
	if r.Pos != nil {
		return *r.Pos
	}
	return index + 1
}

func (r *firewallResource) read(ctx context.Context, m *firewallModel) error {
	fw, err := r.client.Firewall.Get(ctx, m.VServerID.ValueString())
	if err != nil {
		return err
	}
	m.ID = m.VServerID
	m.Enabled = types.BoolValue(fw.Options.Enable)
	m.PolicyIn = types.StringValue(fw.Options.PolicyIn)
	m.PolicyOut = types.StringValue(fw.Options.PolicyOut)
	rules := make([]firewallRuleModel, len(fw.Rules))
	for i, ru := range fw.Rules {
		rules[i] = ruleFromAPI(ru)
	}
	lv, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: firewallRuleAttrTypes}, rules)
	if d.HasError() {
		return fmt.Errorf("converting rules failed")
	}
	m.Rules = lv
	return nil
}

func (r *firewallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan); err != nil {
		apiError(&resp.Diagnostics, "Configuring the firewall failed", err)
		return
	}
	if err := r.read(ctx, &plan); err != nil {
		apiError(&resp.Diagnostics, "Reading the firewall failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &state); err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		apiError(&resp.Diagnostics, "Reading the firewall failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *firewallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan); err != nil {
		apiError(&resp.Diagnostics, "Updating the firewall failed", err)
		return
	}
	if err := r.read(ctx, &plan); err != nil {
		apiError(&resp.Diagnostics, "Reading the firewall failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fw, err := r.client.Firewall.Get(ctx, state.VServerID.ValueString())
	if err != nil {
		if isNotFound(err) {
			return
		}
		apiError(&resp.Diagnostics, "Reading the firewall failed", err)
		return
	}
	reset := firewallModel{
		VServerID: state.VServerID, Enabled: types.BoolValue(fw.Options.Enable || fw.FirewallEnabledLocked),
		PolicyIn: types.StringValue("ACCEPT"), PolicyOut: types.StringValue("ACCEPT"),
		Rules: types.ListValueMust(types.ObjectType{AttrTypes: firewallRuleAttrTypes}, nil),
	}
	if err := r.apply(ctx, &reset); err != nil && !isNotFound(err) {
		apiError(&resp.Diagnostics, "Resetting the firewall failed", err)
	}
}

func (r *firewallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	m := firewallModel{VServerID: types.StringValue(req.ID)}
	if err := r.read(ctx, &m); err != nil {
		apiError(&resp.Diagnostics, "Importing the firewall failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
