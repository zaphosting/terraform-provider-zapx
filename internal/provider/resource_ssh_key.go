package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

var (
	_ resource.Resource                = (*sshKeyResource)(nil)
	_ resource.ResourceWithConfigure   = (*sshKeyResource)(nil)
	_ resource.ResourceWithImportState = (*sshKeyResource)(nil)
)

// NewSSHKeyResource returns the zapx_ssh_key resource.
func NewSSHKeyResource() resource.Resource { return &sshKeyResource{} }

type sshKeyResource struct{ client *zapx.Client }

type sshKeyModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Fingerprint types.String `tfsdk:"fingerprint"`
	KeyType     types.String `tfsdk:"key_type"`
	Comment     types.String `tfsdk:"comment"`
	IsDefault   types.Bool   `tfsdk:"is_default"`
	CreatedAt   types.String `tfsdk:"created_at"`
}

func (r *sshKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SSH public key stored on the ZapX account. Assign it to vServers with the `ssh_keys` attribute of `zapx_vserver` " +
			"or with `zapx_vserver_ssh_key_assignment`. Needs a type-wide `vserver` grant (`vserver.access.manage`) on the token.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{MarkdownDescription: "ID of the key.", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the key.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"public_key": schema.StringAttribute{
				MarkdownDescription: "Public key in OpenSSH format, e.g. the content of `~/.ssh/id_ed25519.pub`.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{publicKeyNormalize{}},
			},
			"fingerprint": schema.StringAttribute{MarkdownDescription: "Fingerprint of the key.", Computed: true},
			"key_type":    schema.StringAttribute{MarkdownDescription: "Key type, e.g. `ssh-ed25519`.", Computed: true},
			"comment":     schema.StringAttribute{MarkdownDescription: "Comment part of the public key.", Computed: true},
			"is_default":  schema.BoolAttribute{MarkdownDescription: "Whether this is the default key of the account.", Computed: true},
			"created_at":  schema.StringAttribute{MarkdownDescription: "Creation time (RFC 3339).", Computed: true, PlanModifiers: keep},
		},
	}
}

// publicKeyNormalize suppresses diffs that only differ in surrounding whitespace.
type publicKeyNormalize struct{}

func (publicKeyNormalize) Description(context.Context) string {
	return "ignores leading and trailing whitespace of the public key"
}
func (m publicKeyNormalize) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (publicKeyNormalize) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.PlanValue.IsUnknown() || req.PlanValue.IsNull() {
		return
	}
	if strings.TrimSpace(req.StateValue.ValueString()) == strings.TrimSpace(req.PlanValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

func (r *sshKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *sshKeyModel) fill(k *zapx.SSHKey, keepPublicKey bool) {
	m.ID = types.StringValue(k.ID)
	m.Name = types.StringValue(k.Name)
	if !keepPublicKey || m.PublicKey.IsNull() || strings.TrimSpace(m.PublicKey.ValueString()) != strings.TrimSpace(k.PublicKey) {
		m.PublicKey = types.StringValue(k.PublicKey)
	}
	m.Fingerprint = strOrNullV(k.Fingerprint)
	m.KeyType = strOrNullV(k.KeyType)
	m.Comment = strOrNullV(k.Comment)
	m.IsDefault = types.BoolValue(k.IsDefault)
	m.CreatedAt = strOrNullV(k.CreatedAt)
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.client.SSHKeys.Create(ctx, plan.Name.ValueString(), strings.TrimSpace(plan.PublicKey.ValueString()))
	if err != nil {
		apiError(&resp.Diagnostics, "Creating the SSH key failed", err)
		return
	}
	plan.fill(k, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.client.SSHKeys.Get(ctx, state.ID.ValueString())
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		apiError(&resp.Diagnostics, "Reading the SSH key failed", err)
		return
	}
	state.fill(k, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *sshKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, pub := "", ""
	if !plan.Name.Equal(state.Name) {
		name = plan.Name.ValueString()
	}
	if strings.TrimSpace(plan.PublicKey.ValueString()) != strings.TrimSpace(state.PublicKey.ValueString()) {
		pub = strings.TrimSpace(plan.PublicKey.ValueString())
	}
	k, err := r.client.SSHKeys.Update(ctx, state.ID.ValueString(), name, pub)
	if err != nil {
		apiError(&resp.Diagnostics, "Updating the SSH key failed", err)
		return
	}
	plan.fill(k, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SSHKeys.Delete(ctx, state.ID.ValueString()); err != nil && !isNotFound(err) {
		apiError(&resp.Diagnostics, "Deleting the SSH key failed", err)
	}
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	keys, err := r.client.SSHKeys.List(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "Importing the SSH key failed", err)
		return
	}
	var hits []zapx.SSHKey
	for _, k := range keys {
		if k.ID == req.ID || k.Fingerprint == req.ID {
			hits = []zapx.SSHKey{k}
			break
		}
		if k.Name == req.ID {
			hits = append(hits, k)
		}
	}
	if len(hits) != 1 {
		resp.Diagnostics.AddError("SSH key not found", "Import by key id, fingerprint or a unique name; found "+itoa(len(hits))+" keys for "+req.ID+".")
		return
	}
	var m sshKeyModel
	m.fill(&hits[0], false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
