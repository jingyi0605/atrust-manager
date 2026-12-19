package backend

import (
	"net"
	"sort"
	"strings"
)

// RouteTable 返回所有节点（实例）当前下发的路由表，并标注跨节点冲突项。
func (a *App) RouteTable() []NodeRoutes {
	a.mu.RLock()
	type nodeTmp struct {
		cfg  ServerConfig
		inst *Instance
	}
	nodes := make([]nodeTmp, 0, len(a.configs))
	for _, c := range a.configs {
		nodes = append(nodes, nodeTmp{cfg: c, inst: a.instances[c.ID]})
	}
	a.mu.RUnlock()

	out := make([]NodeRoutes, 0, len(nodes))
	for _, n := range nodes {
		nr := NodeRoutes{ID: n.cfg.ID, Name: n.cfg.Name, Host: n.cfg.Host}
		if n.inst != nil {
			nr.Phase = n.inst.State().Phase
			for _, r := range n.inst.Routes() {
				nr.Routes = append(nr.Routes, RouteView{
					Type: r.Type, Target: r.Target, PortMin: r.PortMin, PortMax: r.PortMax, Protocol: r.Protocol,
				})
			}
		}
		sort.SliceStable(nr.Routes, func(i, j int) bool {
			if nr.Routes[i].Type != nr.Routes[j].Type {
				return nr.Routes[i].Type < nr.Routes[j].Type
			}
			return nr.Routes[i].Target < nr.Routes[j].Target
		})
		out = append(out, nr)
	}
	markRouteConflicts(out)
	return out
}

type routeRef struct {
	node       int
	idx        int
	hasIP      bool
	start, end uint32
	domain     string
	proto      string
	portMin    int
	portMax    int
}

func markRouteConflicts(nodes []NodeRoutes) {
	refs := make([]routeRef, 0)
	for ni := range nodes {
		for ri := range nodes[ni].Routes {
			r := nodes[ni].Routes[ri]
			ref := routeRef{node: ni, idx: ri, proto: strings.ToLower(r.Protocol), portMin: r.PortMin, portMax: r.PortMax}
			if r.Type == "domain" {
				ref.domain = strings.ToLower(r.Target)
			} else if s, e, ok := routeInterval(r); ok {
				ref.hasIP, ref.start, ref.end = true, s, e
			}
			refs = append(refs, ref)
		}
	}

	for i := 0; i < len(refs); i++ {
		for j := i + 1; j < len(refs); j++ {
			x, y := refs[i], refs[j]
			if x.node == y.node {
				continue
			}
			if !portsOverlap(x, y) || !protoCompatible(x.proto, y.proto) {
				continue
			}
			conflict := false
			if x.domain != "" || y.domain != "" {
				if x.domain != "" && x.domain == y.domain {
					conflict = true
				}
			} else if x.hasIP && y.hasIP {
				if x.start <= y.end && y.start <= x.end {
					conflict = true
				}
			}
			if conflict {
				markOne(&nodes[x.node].Routes[x.idx], nodes[y.node].Name)
				markOne(&nodes[y.node].Routes[y.idx], nodes[x.node].Name)
			}
		}
	}

	for ni := range nodes {
		cnt := 0
		for _, r := range nodes[ni].Routes {
			if r.Conflict {
				cnt++
			}
		}
		nodes[ni].ConflictCount = cnt
	}
}

func markOne(r *RouteView, otherNode string) {
	r.Conflict = true
	for _, n := range r.ConflictWith {
		if n == otherNode {
			return
		}
	}
	r.ConflictWith = append(r.ConflictWith, otherNode)
}

func portsOverlap(a, b routeRef) bool {
	return a.portMin <= b.portMax && b.portMin <= a.portMax
}

func protoCompatible(a, b string) bool {
	return a == b || a == "all" || b == "all" || a == "" || b == ""
}

func routeInterval(r RouteView) (uint32, uint32, bool) {
	switch r.Type {
	case "cidr":
		_, ipnet, err := net.ParseCIDR(r.Target)
		if err != nil {
			return 0, 0, false
		}
		ip := ipnet.IP.To4()
		if ip == nil || len(ipnet.Mask) != 4 {
			return 0, 0, false
		}
		start := ip4ToUint32(ip)
		end := start | (^ip4ToUint32(net.IP(ipnet.Mask)))
		return start, end, true
	case "ip":
		ip := net.ParseIP(r.Target).To4()
		if ip == nil {
			return 0, 0, false
		}
		v := ip4ToUint32(ip)
		return v, v, true
	case "range":
		parts := strings.SplitN(r.Target, "~", 2)
		if len(parts) != 2 {
			return 0, 0, false
		}
		a := net.ParseIP(strings.TrimSpace(parts[0])).To4()
		b := net.ParseIP(strings.TrimSpace(parts[1])).To4()
		if a == nil || b == nil {
			return 0, 0, false
		}
		return ip4ToUint32(a), ip4ToUint32(b), true
	}
	return 0, 0, false
}

func ip4ToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}
