// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	netbird "github.com/netbirdio/netbird/shared/management/client/rest"
	"github.com/netbirdio/netbird/shared/management/http/api"
)

func TestExitNodeRoundTrip(t *testing.T) {
	ctx := t.Context()
	node := api.ExitNode{Id: "example", Name: "Example", Enabled: true, Peers: []api.ExitNodePeer{{PeerId: "a", Metric: 10, Enabled: true}, {PeerId: "b", Metric: 20, Enabled: false}}}
	var model exitNodeModel
	if d := exitNodeAPIToTerraform(ctx, &node, &model); d.HasError() {
		t.Fatal(d)
	}
	elements := model.Peers.Elements()
	elements[0], elements[1] = elements[1], elements[0]
	prior := types.ListValueMust(model.Peers.ElementType(ctx), elements)
	model.Peers = prior
	node.Peers[0], node.Peers[1] = node.Peers[1], node.Peers[0]
	if d := exitNodeAPIToTerraform(ctx, &node, &model); d.HasError() || !model.Peers.Equal(prior) {
		t.Fatalf("peer ordering changed: %v", d)
	}
	req, d := exitNodeTerraformToAPI(ctx, model)
	if d.HasError() || req.AutoApply == nil || *req.AutoApply || !req.Enabled || req.Name != node.Name || len(req.Peers) != 2 || req.Peers[0].PeerId != "a" || req.Peers[1].Metric != 20 || req.Peers[1].Enabled {
		t.Fatalf("unexpected mapping: %+v %v", req, d)
	}
	node.Peers[1] = node.Peers[0]
	if d := exitNodeAPIToTerraform(ctx, &node, &model); d.HasError() {
		t.Fatal(d)
	}
	if _, d := exitNodeTerraformToAPI(ctx, model); !d.HasError() {
		t.Fatal("accepted duplicate peers")
	}
}

func TestExitNodeRequest(t *testing.T) {
	ctx := t.Context()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			id := "example"
			want := "/api/exit-nodes/example"
			if method == http.MethodPost {
				id = ""
				want = "/api/exit-nodes"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method || r.URL.Path != want {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if method == http.MethodPost || method == http.MethodPut {
					var req api.ExitNodeRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AutoApply == nil || *req.AutoApply {
						t.Errorf("expected explicit false auto_apply: %+v, %v", req, err)
					}
				}
				if method == http.MethodDelete {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_, _ = w.Write([]byte(`{"id":"example","name":"Example"}`))
			}))
			defer server.Close()
			var input *api.ExitNodeRequest
			if method == http.MethodPost || method == http.MethodPut {
				input = &api.ExitNodeRequest{AutoApply: types.BoolValue(false).ValueBoolPointer()}
			}
			node, err := exitNodeRequest(ctx, netbird.New(server.URL, "test"), method, id, input)
			if err != nil || (method != http.MethodDelete && (node == nil || node.Name != "Example")) {
				t.Fatalf("unexpected response: %v, %v", node, err)
			}
		})
	}
}
