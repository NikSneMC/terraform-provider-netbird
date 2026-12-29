// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/int32validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	netbird "github.com/netbirdio/netbird/shared/management/client/rest"
	"github.com/netbirdio/netbird/shared/management/http/api"
)

var _ resource.ResourceWithImportState = &ExitNode{}

type ExitNode struct{ client *netbird.Client }

type exitNodeModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	AutoApply   types.Bool   `tfsdk:"auto_apply"`
	Peers       types.List   `tfsdk:"peers"`
}

type exitNodePeerModel struct {
	PeerID  types.String `tfsdk:"peer_id"`
	Enabled types.Bool   `tfsdk:"enabled"`
	Metric  types.Int32  `tfsdk:"metric"`
}

func NewExitNode() resource.Resource { return &ExitNode{} }

func (r *ExitNode) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_exit_node"
}

func (r *ExitNode) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*netbird.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider client", fmt.Sprintf("Expected *rest.Client, got %T", req.ProviderData))
		return
	}
	r.client = client
}

func (r *ExitNode) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Manage a NetBird exit node (management 0.86 or newer). Grant access with a single-rule policy targeting this exit node. Deleting the node also deletes policies targeting it.", Attributes: map[string]schema.Attribute{
		"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "Exit node ID.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"name":        schema.StringAttribute{Required: true, MarkdownDescription: "Name shown to clients.", Validators: []validator.String{stringvalidator.LengthBetween(1, 40)}},
		"description": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Exit node description."},
		"enabled":     schema.BoolAttribute{Required: true, MarkdownDescription: "Whether to distribute this exit node."},
		"auto_apply":  schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Select this exit node automatically on authorized clients. Defaults to true."},
		"peers": schema.ListNestedAttribute{Required: true, MarkdownDescription: "Routing peers. Each peer can belong to only one exit node.", Validators: []validator.List{listvalidator.SizeAtLeast(1)}, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"peer_id": schema.StringAttribute{Required: true, MarkdownDescription: "Routing peer ID.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}},
			"metric":  schema.Int32Attribute{Required: true, MarkdownDescription: "Routing priority from 1 to 9999. Lower values take priority.", Validators: []validator.Int32{int32validator.Between(1, 9999)}},
			"enabled": schema.BoolAttribute{Required: true, MarkdownDescription: "Whether this peer routes traffic."},
		}}},
	}}
}

func exitNodeTerraformToAPI(ctx context.Context, data exitNodeModel) (api.ExitNodeRequest, diag.Diagnostics) {
	var peers []exitNodePeerModel
	d := data.Peers.ElementsAs(ctx, &peers, false)
	node := api.ExitNodeRequest{Name: data.Name.ValueString(), Description: data.Description.ValueStringPointer(), Enabled: data.Enabled.ValueBool(), AutoApply: data.AutoApply.ValueBoolPointer()}
	seen := make(map[string]bool, len(peers))
	for i, p := range peers {
		id := p.PeerID.ValueString()
		if seen[id] {
			d.AddAttributeError(path.Root("peers").AtListIndex(i).AtName("peer_id"), "Duplicate routing peer", "Each peer may appear only once in an exit node.")
			continue
		}
		seen[id] = true
		node.Peers = append(node.Peers, api.ExitNodePeer{PeerId: id, Enabled: p.Enabled.ValueBool(), Metric: int(p.Metric.ValueInt32())})
	}
	return node, d
}

func exitNodeAPIToTerraform(ctx context.Context, node *api.ExitNode, data *exitNodeModel) diag.Diagnostics {
	data.ID = types.StringValue(node.Id)
	data.Name = types.StringValue(node.Name)
	data.Enabled = types.BoolValue(node.Enabled)
	data.AutoApply = types.BoolValue(node.AutoApply)
	data.Description = types.StringValue("")
	if node.Description != nil {
		data.Description = types.StringValue(*node.Description)
	}
	peers := make([]exitNodePeerModel, len(node.Peers))
	for i, p := range node.Peers {
		peers[i] = exitNodePeerModel{PeerID: types.StringValue(p.PeerId), Enabled: types.BoolValue(p.Enabled), Metric: types.Int32Value(int32(p.Metric))}
	}
	element := types.ObjectType{AttrTypes: map[string]attr.Type{"peer_id": types.StringType, "enabled": types.BoolType, "metric": types.Int32Type}}
	current, d := types.ListValueFrom(ctx, element, peers)
	if d.HasError() {
		return d
	}
	ordered, diags := sortedList(ctx, data.Peers, current)
	data.Peers = ordered
	d.Append(diags...)
	return d
}

func exitNodeRequest(ctx context.Context, client *netbird.Client, method, id string, input *api.ExitNodeRequest) (*api.ExitNode, error) {
	endpoint := "/api/exit-nodes"
	if method != http.MethodPost {
		if id == "" || id == "." || id == ".." {
			return nil, fmt.Errorf("invalid exit node ID")
		}
		endpoint += "/" + url.PathEscape(id)
	}
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	res, err := client.NewRequest(ctx, method, endpoint, body, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if method == http.MethodDelete {
		return nil, nil
	}
	var node api.ExitNode
	if err := json.NewDecoder(res.Body).Decode(&node); err != nil {
		return nil, fmt.Errorf("decode exit node: %w", err)
	}
	if node.Id == "" || (id != "" && node.Id != id) {
		return nil, fmt.Errorf("unexpected exit node ID in response")
	}
	return &node, nil
}

func (r *ExitNode) save(ctx context.Context, method string, plan tfsdk.Plan, state *tfsdk.State, d *diag.Diagnostics) {
	var data exitNodeModel
	d.Append(plan.Get(ctx, &data)...)
	if d.HasError() {
		return
	}
	input, diags := exitNodeTerraformToAPI(ctx, data)
	d.Append(diags...)
	if d.HasError() {
		return
	}
	node, err := exitNodeRequest(ctx, r.client, method, data.ID.ValueString(), &input)
	if err != nil {
		d.AddError("Error saving exit node", err.Error())
		return
	}
	d.Append(exitNodeAPIToTerraform(ctx, node, &data)...)
	if !d.HasError() {
		d.Append(state.Set(ctx, &data)...)
	}
}

func (r *ExitNode) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.save(ctx, http.MethodPost, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *ExitNode) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.save(ctx, http.MethodPut, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *ExitNode) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data exitNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	node, err := exitNodeRequest(ctx, r.client, http.MethodGet, data.ID.ValueString(), nil)
	if netbird.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading exit node", err.Error())
		return
	}
	resp.Diagnostics.Append(exitNodeAPIToTerraform(ctx, node, &data)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *ExitNode) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := exitNodeRequest(ctx, r.client, http.MethodDelete, id.ValueString(), nil); err != nil && !netbird.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting exit node", err.Error())
	}
}

func (r *ExitNode) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
