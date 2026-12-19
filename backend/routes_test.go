package backend

import "testing"

func TestParseRouteLines(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1", Name: "n1"}, "x", t.TempDir(), nil)
	i.mu.Lock()
	i.maybeParseRoute("2026/11/13 10:00:00 Parsing resource...")
	i.maybeParseRoute("2026/11/13 10:00:00 Add CIDR: 10.13.0.0/16 (10.13.0.0 ~ 10.13.255.255), Port range: 1 ~ 65535, [tcp]")
	i.maybeParseRoute("2026/11/13 10:00:00 Add IP: 10.10.1.10, Port range: 1 ~ 65535, [tcp]")
	i.maybeParseRoute("2026/11/13 10:00:00 Add IP range: 10.0.0.1 ~ 10.0.0.9, Port range: 1 ~ 65535, [all]")
	i.maybeParseRoute("2026/11/13 10:00:00 Add domain: foo.example.com, Port range: 443 ~ 443, [tcp]")
	i.mu.Unlock()

	routes := i.Routes()
	if len(routes) != 4 {
		t.Fatalf("got %d routes, want 4: %+v", len(routes), routes)
	}
	if routes[0].Type != "cidr" || routes[0].Target != "10.13.0.0/16" || routes[0].PortMax != 65535 || routes[0].Protocol != "tcp" {
		t.Fatalf("cidr parsed wrong: %+v", routes[0])
	}
	if routes[1].Type != "ip" || routes[1].Target != "10.10.1.10" {
		t.Fatalf("ip parsed wrong: %+v", routes[1])
	}
	if routes[2].Type != "range" || routes[2].Target != "10.0.0.1 ~ 10.0.0.9" {
		t.Fatalf("range parsed wrong: %+v", routes[2])
	}
	if routes[3].Type != "domain" || routes[3].Target != "foo.example.com" {
		t.Fatalf("domain parsed wrong: %+v", routes[3])
	}

	// Parsing resource 再次出现应清空
	i.mu.Lock()
	i.maybeParseRoute("Parsing resource...")
	i.mu.Unlock()
	if len(i.Routes()) != 0 {
		t.Fatalf("routes should reset on 'Parsing resource'")
	}
}

func TestRouteConflicts(t *testing.T) {
	nodes := []NodeRoutes{
		{ID: "a", Name: "A", Routes: []RouteView{
			{Type: "cidr", Target: "10.0.0.0/24", PortMin: 1, PortMax: 65535, Protocol: "tcp"},
			{Type: "domain", Target: "shared.example.com", PortMin: 443, PortMax: 443, Protocol: "tcp"},
		}},
		{ID: "b", Name: "B", Routes: []RouteView{
			{Type: "ip", Target: "10.0.0.5", PortMin: 1, PortMax: 65535, Protocol: "all"}, // 与 A 的 /24 重叠
			{Type: "domain", Target: "shared.example.com", PortMin: 443, PortMax: 443, Protocol: "tcp"},
			{Type: "cidr", Target: "192.168.0.0/24", PortMin: 1, PortMax: 65535, Protocol: "tcp"}, // 无冲突
		}},
	}
	markRouteConflicts(nodes)
	if !nodes[0].Routes[0].Conflict || !nodes[1].Routes[0].Conflict {
		t.Fatalf("overlapping CIDR/IP should conflict")
	}
	if !nodes[0].Routes[1].Conflict || !nodes[1].Routes[1].Conflict {
		t.Fatalf("same domain should conflict")
	}
	if nodes[1].Routes[2].Conflict {
		t.Fatalf("non-overlapping should not conflict")
	}
	if nodes[0].ConflictCount != 2 || nodes[1].ConflictCount != 2 {
		t.Fatalf("conflict counts: A=%d B=%d", nodes[0].ConflictCount, nodes[1].ConflictCount)
	}
}
