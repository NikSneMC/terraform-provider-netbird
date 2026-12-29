//go:build e2e

package provider

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/netbirdio/netbird/shared/management/http/api"
)

func TestExitNodeLifecycle(t *testing.T) {
	testE2E(t)
	peer := testPeerID(t, "peer1")
	name := "egress-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlpha)
	const addr = "netbird_exit_node.test"
	var id string
	get := func(ctx context.Context, id string) (*api.ExitNode, error) {
		return exitNodeRequest(ctx, testClient(), http.MethodGet, id, nil)
	}
	config := func(auto bool) string {
		return fmt.Sprintf(`
resource "netbird_exit_node" "test" {
  name = %q
  enabled = true
  auto_apply = %t
  peers = [{ peer_id = %q, metric = 100, enabled = true }]
}
data "netbird_exit_node" "test" {
  id = netbird_exit_node.test.id
}`, name, auto, peer)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testEnsureManagementRunning(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testCheckGone(get, &id),
		Steps: []resource.TestStep{
			{Config: config(false), Check: resource.ComposeAggregateTestCheckFunc(testRecordID(addr, &id), resource.TestCheckResourceAttr("data."+addr, "auto_apply", "false"), resource.TestCheckResourceAttr(addr, "peers.0.peer_id", peer))},
			{Config: config(true), Check: resource.TestCheckResourceAttr("data."+addr, "auto_apply", "true")},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
		},
	})
}
