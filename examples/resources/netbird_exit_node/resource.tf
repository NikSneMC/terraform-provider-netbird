resource "netbird_exit_node" "example" {
  name       = "Example egress"
  enabled    = true
  auto_apply = false
  peers = [{
    peer_id = var.routing_peer_id
    metric  = 100
    enabled = true
  }]
}
