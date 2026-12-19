package backend

import "testing"

func TestBuildResourceURL(t *testing.T) {
	cases := []struct {
		kind       string
		target     string
		portMin    int
		portMax    int
		wantURL    string
		wantScheme string
		openable   bool
	}{
		{"domain", "oa.example.com", 1, 65535, "https://oa.example.com", "https", true},
		{"domain", "foo.example.com", 443, 443, "https://foo.example.com", "https", true},
		{"domain", "*.wild.example.com", 443, 443, "https://wild.example.com", "https", true},
		{"domain", "bar.example.com", 8080, 8080, "http://bar.example.com:8080", "http", true},
		{"ip", "192.168.1.10", 80, 80, "http://192.168.1.10", "http", true},
		{"ip", "192.168.1.10", 443, 443, "https://192.168.1.10", "https", true},
		{"ip", "192.168.1.10", 22, 22, "", "", false},
		{"domain", "db.example.com", 3306, 3306, "", "", false},
		{"cidr", "10.13.0.0/16", 1, 65535, "", "", false},
		{"range", "10.0.0.1 ~ 10.0.0.9", 1, 65535, "", "", false},
	}
	for _, c := range cases {
		scheme, _, u, openable, _ := buildResourceURL(c.kind, c.target, c.portMin, c.portMax)
		if openable != c.openable {
			t.Fatalf("%s %s: openable=%v want %v", c.kind, c.target, openable, c.openable)
		}
		if u != c.wantURL {
			t.Fatalf("%s %s: url=%q want %q", c.kind, c.target, u, c.wantURL)
		}
		if scheme != c.wantScheme {
			t.Fatalf("%s %s: scheme=%q want %q", c.kind, c.target, scheme, c.wantScheme)
		}
	}
}

func newTestInstance(id, name string, phase string, routes []RouteEntry) *Instance {
	i := NewInstance(ServerConfig{ID: id, Name: name}, "", "", nil)
	i.mu.Lock()
	i.state.Phase = phase
	i.routes = routes
	i.mu.Unlock()
	return i
}

func TestWorkbenchAggregatesRunningNodes(t *testing.T) {
	a := &App{
		configs: []ServerConfig{
			{ID: "a", Name: "Alpha", Host: "a.example.com"},
			{ID: "b", Name: "Beta", Host: "b.example.com"},
			{ID: "c", Name: "Gamma", Host: "c.example.com"},
		},
		instances: map[string]*Instance{},
	}
	a.instances["a"] = newTestInstance("a", "Alpha", "running", []RouteEntry{
		{Type: "domain", Target: "git.example.com", PortMin: 443, PortMax: 443, Protocol: "tcp"},
		{Type: "ip", Target: "192.168.1.10", PortMin: 22, PortMax: 22, Protocol: "tcp"},
		{Type: "cidr", Target: "10.0.0.0/24", PortMin: 1, PortMax: 65535, Protocol: "tcp"},
	})
	a.instances["b"] = newTestInstance("b", "Beta", "stopped", []RouteEntry{
		{Type: "domain", Target: "should.not.show", PortMin: 443, PortMax: 443, Protocol: "tcp"},
	})
	a.instances["c"] = newTestInstance("c", "Gamma", "starting", nil)

	wb := a.Workbench()
	if len(wb.Nodes) != 1 {
		t.Fatalf("nodes=%d want 1: %+v", len(wb.Nodes), wb.Nodes)
	}
	if wb.Nodes[0].Name != "Alpha" {
		t.Fatalf("node name=%q", wb.Nodes[0].Name)
	}
	if wb.Nodes[0].ResourceCount != 3 || wb.Nodes[0].OpenableCount != 1 {
		t.Fatalf("resource counts: %+v", wb.Nodes[0])
	}
	if len(wb.Resources) != 3 {
		t.Fatalf("resources=%d want 3", len(wb.Resources))
	}
	if wb.Resources[0].Openable != true || wb.Resources[0].URL != "https://git.example.com" {
		t.Fatalf("first resource should be openable git: %+v", wb.Resources[0])
	}
	if wb.ConnectingCount != 1 {
		t.Fatalf("connectingCount=%d want 1", wb.ConnectingCount)
	}
	if wb.ConfiguredCount != 3 {
		t.Fatalf("configuredCount=%d want 3", wb.ConfiguredCount)
	}
}

func TestOpenResourceRejectsBadURL(t *testing.T) {
	a := &App{instances: map[string]*Instance{}}
	for _, u := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "not a url"} {
		if err := a.OpenResource(u, "", false); err == nil {
			t.Fatalf("expected error for %q", u)
		}
	}
}
