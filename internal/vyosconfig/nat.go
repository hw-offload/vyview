package vyosconfig

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// NATRule summarizes one configured `nat`, `nat66` or `nat64` rule.
type NATRule struct {
	Root        string // "nat", "nat66" or "nat64"
	Kind        string // "Destination", "Static" or "Source", in packet order
	ID          string
	Interface   string
	Protocol    string
	Source      string
	Destination string
	Translation string
	Description string
	Disabled    bool
	Exclude     bool
}

// Family names the translation: VyOS's plain `nat` branch is IPv4 only.
func (r NATRule) Family() string {
	if r.Root == "nat" {
		return "NAT44"
	}
	return strings.ToUpper(r.Root)
}

// ExtractNATRules lists the configured nat, nat66 and nat64 rules by kind and
// rule number. VyOS has no NAT46 configuration.
func ExtractNATRules(root *Node) []NATRule {
	var out []NATRule
	for _, name := range []string{"nat", "nat66", "nat64"} {
		nat := findChild(root, name)
		for _, kind := range []string{"Destination", "Static", "Source"} {
			start := len(out)
			if branch := findChild(nat, strings.ToLower(kind)); branch != nil {
				for _, n := range branch.Children {
					if id, ok := strings.CutPrefix(n.Name, "rule "); ok {
						out = append(out, natRule(name, kind, id, n))
					}
				}
			}
			// VyOS evaluates rules by number, whatever order the file has.
			slices.SortStableFunc(out[start:], func(a, b NATRule) int {
				x, _ := strconv.Atoi(a.ID)
				y, _ := strconv.Atoi(b.ID)
				return cmp.Compare(x, y)
			})
		}
	}
	return out
}

func natRule(root, kind, id string, n *Node) NATRule {
	r := NATRule{
		Root: root, Kind: kind, ID: id,
		Interface:   "any",
		Protocol:    cmp.Or(childValue(n, "protocol"), "all"),
		Source:      natEndpoint(findChild(n, "source")),
		Destination: natEndpoint(findChild(n, "destination")),
		Description: childValue(n, "description"),
		Disabled:    findChild(n, "disable") != nil,
		Exclude:     findChild(n, "exclude") != nil,
	}
	for _, name := range []string{"inbound-interface", "outbound-interface"} {
		iface := findChild(n, name)
		if iface == nil {
			continue
		}
		// Static rules hold the name itself; the others hold a name or group node.
		if group := childValue(iface, "group"); group != "" {
			r.Interface = "group " + group
		} else {
			r.Interface = cmp.Or(iface.Value, childValue(iface, "name"), r.Interface)
		}
	}
	if root == "nat64" {
		r.Protocol, r.Translation = nat64Pools(findChild(n, "translation"))
		if mark := childValue(findChild(n, "match"), "mark"); mark != "" {
			r.Source += " mark " + mark
		}
		return r
	}
	r.Translation = natTranslation(n, r.Exclude)
	return r
}

// nat64Pools joins the protocols and IPv4 addresses of a nat64 rule, which
// translates to numbered pools instead of one address.
func nat64Pools(tr *Node) (protocol, translation string) {
	var protocols, pools []string
	if tr != nil {
		for _, p := range tr.Children {
			if !strings.HasPrefix(p.Name, "pool ") {
				continue
			}
			if protocol := findChild(p, "protocol"); protocol != nil {
				for _, c := range protocol.Children { // valueless nodes: tcp, udp, icmp
					if !slices.Contains(protocols, c.Name) {
						protocols = append(protocols, c.Name)
					}
				}
			}
			text := cmp.Or(childValue(p, "address"), p.Name)
			if port := childValue(p, "port"); port != "" {
				text += " port " + port
			}
			if findChild(p, "disable") != nil {
				text += " (disabled)"
			}
			pools = append(pools, text)
		}
	}
	return cmp.Or(strings.Join(protocols, ", "), "all"), cmp.Or(strings.Join(pools, ", "), "—")
}

// natEndpoint renders a source or destination match, such as "192.0.2.0/24 port 80".
func natEndpoint(n *Node) string {
	if n == nil {
		return "any"
	}
	var parts []string
	for _, key := range []string{"address", "prefix", "fqdn"} {
		if v := childValue(n, key); v != "" {
			parts = append(parts, v)
		}
	}
	if groups := findChild(n, "group"); groups != nil {
		for _, g := range groups.Children {
			if g.Value != "" {
				parts = append(parts, g.Name+" "+g.Value)
			}
		}
	}
	if port := childValue(n, "port"); port != "" {
		parts = append(parts, "port "+port)
	}
	if len(parts) == 0 {
		return "any"
	}
	return strings.Join(parts, " ")
}

func natTranslation(rule *Node, exclude bool) string {
	if exclude {
		return "not translated"
	}
	var parts []string
	tr := findChild(rule, "translation")
	if addr := childValue(tr, "address"); addr != "" {
		parts = append(parts, addr)
	}
	if port := childValue(tr, "port"); port != "" {
		parts = append(parts, "port "+port)
	}
	if redirect := findChild(tr, "redirect"); redirect != nil {
		text := "redirect to the router"
		if port := childValue(redirect, "port"); port != "" {
			text = "redirect to port " + port
		}
		parts = append(parts, text)
	}
	if lb := findChild(rule, "load-balance"); lb != nil {
		var backends []string
		for _, b := range lb.Children {
			if addr, ok := strings.CutPrefix(b.Name, "backend "); ok {
				backends = append(backends, addr)
			}
		}
		if len(backends) > 0 {
			parts = append(parts, "balance "+strings.Join(backends, ", "))
		}
	}
	return cmp.Or(strings.Join(parts, " "), "—")
}

func childValue(n *Node, name string) string {
	if c := findChild(n, name); c != nil {
		return c.Value
	}
	return ""
}

// HostMapping is one `system static-host-mapping host-name` entry.
type HostMapping struct {
	Name      string
	Addresses []string
	Aliases   []string
}

// ExtractHostMappings lists the locally defined host names in configuration order.
func ExtractHostMappings(root *Node) []HostMapping {
	mapping := findChild(findChild(root, "system"), "static-host-mapping")
	if mapping == nil {
		return nil
	}
	var out []HostMapping
	for _, n := range mapping.Children {
		name, ok := strings.CutPrefix(n.Name, "host-name ")
		if !ok {
			continue
		}
		h := HostMapping{Name: name}
		for _, c := range n.Children {
			switch {
			case c.Value == "":
			case c.Name == "inet":
				h.Addresses = append(h.Addresses, c.Value)
			case c.Name == "alias":
				h.Aliases = append(h.Aliases, c.Value)
			}
		}
		out = append(out, h)
	}
	return out
}
