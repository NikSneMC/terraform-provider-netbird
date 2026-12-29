// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	netbird "github.com/netbirdio/netbird/shared/management/client/rest"
)

type ExitNodeDataSource struct{ client *netbird.Client }

func NewExitNodeDataSource() datasource.DataSource { return &ExitNodeDataSource{} }

func (d *ExitNodeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_exit_node"
}

func (d *ExitNodeDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*netbird.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider client", fmt.Sprintf("Expected *rest.Client, got %T", req.ProviderData))
		return
	}
	d.client = client
}

func (d *ExitNodeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read an exit node by ID.", Attributes: map[string]schema.Attribute{
		"id":          schema.StringAttribute{Required: true, MarkdownDescription: "Exit node ID."},
		"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Name shown to clients."},
		"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Exit node description."},
		"enabled":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether to distribute this exit node."},
		"auto_apply":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether authorized clients select this exit node automatically."},
		"peers": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Routing peers.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"peer_id": schema.StringAttribute{Computed: true, MarkdownDescription: "Routing peer ID."},
			"metric":  schema.Int32Attribute{Computed: true, MarkdownDescription: "Routing priority."},
			"enabled": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this peer routes traffic."},
		}}},
	}}
}

func (d *ExitNodeDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data exitNodeModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	node, err := exitNodeRequest(ctx, d.client, http.MethodGet, data.ID.ValueString(), nil)
	if err != nil {
		resp.Diagnostics.AddError("Error reading exit node", err.Error())
		return
	}
	resp.Diagnostics.Append(exitNodeAPIToTerraform(ctx, node, &data)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}
