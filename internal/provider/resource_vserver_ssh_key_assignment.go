package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

var (
	_ resource.Resource                = (*sshKeyAssignmentResource)(nil)
	_ resource.ResourceWithConfigure   = (*sshKeyAssignmentResource)(nil)
	_ resource.ResourceWithImportState = (*sshKeyAssignmentResource)(nil)
)

// NewVServerSSHKeyAssignmentResource returns the zapx_vserver_ssh_key_assignment resource.
func NewVServerSSHKeyAssignmentResource() resource.Resource { return &sshKeyAssignmentResource{} }

type sshKeyAssignmentResource struct{ client *zapx.Client }

type sshKeyAssignmentModel struct {
	ID        types.String `tfsdk:"id"`
	VServerID types.String `tfsdk:"vserver_id"`
	SSHKeyID  types.String `tfsdk:"ssh_key_id"`
}

func (r *sshKeyAssignmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vserver_ssh_key_assignment"
}

func (r *sshKeyAssignmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Assigns one account SSH key to a Linux vServer (the key is written to the server's `authorized_keys`). " +
			"Use it for vServers that are not managed by Terraform or when keys come from different modules. " +
			"Do not combine with the `ssh_keys` attribute of `zapx_vserver` for the same vServer.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "`<vserver_id>/<ssh_key_id>`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vserver_id": schema.StringAttribute{MarkdownDescription: "ID of the vServer.", Required: true, PlanModifiers: replace},
			"ssh_key_id": schema.StringAttribute{MarkdownDescription: "ID of the account SSH key.", Required: true, PlanModifiers: replace},
		},
	}
}

func (r *sshKeyAssignmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *sshKeyAssignmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vs, key := plan.VServerID.ValueString(), plan.SSHKeyID.ValueString()
	op, err := r.client.SSHKeys.Assign(ctx, vs, key)
	if err != nil {
		apiError(&resp.Diagnostics, "Assigning the SSH key failed", err)
		return
	}
	if _, err := r.client.Jobs.Wait(ctx, op); err != nil {
		apiError(&resp.Diagnostics, "Assigning the SSH key failed", err)
		return
	}
	plan.ID = types.StringValue(vs + "/" + key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if err := waitForSSHKeys(ctx, r.client, vs, key); err != nil {
		// Saved first: an error taints only the assignment, so the next apply
		// assigns the key again.
		var de *zapx.SSHKeyDeployError
		if errors.As(err, &de) {
			resp.Diagnostics.AddError("SSH key not installed on the vServer", sshKeyWaitText(err))
			return
		}
		resp.Diagnostics.AddWarning("SSH key not installed on the vServer yet", sshKeyWaitText(err))
	}
}

func (r *sshKeyAssignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	list, err := r.client.SSHKeys.ListAssigned(ctx, state.VServerID.ValueString())
	if err != nil {
		if isNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		apiError(&resp.Diagnostics, "Reading assigned SSH keys failed", err)
		return
	}
	for _, a := range list {
		if a.SSHKeyID == state.SSHKeyID.ValueString() || a.ID == state.SSHKeyID.ValueString() {
			if a.DeployState == zapx.SSHKeyFailed {
				resp.Diagnostics.AddWarning("SSH key not installed on the vServer",
					fmt.Sprintf("ZapX could not write SSH key %s to vServer %s. Make sure the vServer is running, then assign the key again with `terraform apply -replace` for this assignment.",
						state.SSHKeyID.ValueString(), state.VServerID.ValueString()))
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *sshKeyAssignmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// All attributes force replacement.
	var plan sshKeyAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyAssignmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	op, err := r.client.SSHKeys.Unassign(ctx, state.VServerID.ValueString(), state.SSHKeyID.ValueString())
	if err != nil {
		if isNotFound(err) {
			return
		}
		apiError(&resp.Diagnostics, "Removing the SSH key from the vServer failed", err)
		return
	}
	if _, err := r.client.Jobs.Wait(ctx, op); err != nil {
		apiError(&resp.Diagnostics, "Removing the SSH key from the vServer failed", err)
	}
}

func (r *sshKeyAssignmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError("Invalid import id", "Use <vserver_id>/<ssh_key_id>.")
		return
	}
	m := sshKeyAssignmentModel{ID: types.StringValue(req.ID), VServerID: types.StringValue(parts[0]), SSHKeyID: types.StringValue(parts[1])}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
