package demo

import (
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/hw-offload/vyview/internal/vyosconfig"
)

var lenses = []Destination{
	{"/", "Overview", "icon-overview"}, {"/internet", "WAN", "icon-internet"},
	{"/clients", "Hosts", "icon-clients"}, {"/logs", "Logs", "icon-logs"},
}

// These map existing operational views, not the inventory of configuration roots.
var rootPages = map[string][]string{
	"interfaces": {"/interfaces", "/vpn/wireguard", "/topology"},
	"system":     {"/system", "/system/cpu", "/system/memory", "/system/storage", "/system/os", "/system/thermals", "/system/offload"},
	"firewall":   {"/firewall"}, "protocols": {"/routing"}, "service": {"/services"}, "qos": {"/qos"},
	"container": {ContainersPath},
}

func branchChildren(n *vyosconfig.Node) []*vyosconfig.Node {
	if n == nil {
		return nil
	}
	var children []*vyosconfig.Node
	for _, c := range n.Children {
		if c.Block && !c.Redacted && c.Name != "" {
			children = append(children, c)
		}
	}
	slices.SortFunc(children, func(a, b *vyosconfig.Node) int { return strings.Compare(a.Name, b.Name) })
	return children
}

// A tagged node such as "ethernet eth0" is one branch, not two path components.
func resolveBranch(root *vyosconfig.Node, wanted string) (selected *vyosconfig.Node, node, parent string) {
	selected = root
	for rest := wanted; rest != "" && selected != nil; {
		var next *vyosconfig.Node
		for _, c := range selected.Children {
			if c.Block && !c.Redacted && (rest == c.Name || strings.HasPrefix(rest, c.Name+" ")) {
				if next == nil || len(c.Name) > len(next.Name) {
					next = c
				}
			}
		}
		if next == nil {
			break
		}
		parent, selected = node, next
		node = strings.TrimSpace(node + " " + next.Name)
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, next.Name), " ")
	}
	return
}

func inferredNode(route string, root *vyosconfig.Node) string {
	if strings.HasPrefix(route, ContainersPath+"/") {
		return "container"
	}
	if route == "/conntrack" || route == "/dataplane" || route == "/offload" {
		return "system"
	}
	if strings.HasPrefix(route, "/interfaces/") {
		name := strings.TrimPrefix(route, "/interfaces/")
		interfaces, selected, _ := resolveBranch(root, "interfaces")
		if selected == "interfaces" {
			for _, child := range branchChildren(interfaces) {
				_, tag, _ := strings.Cut(child.Name, " ")
				if tag == name {
					return "interfaces " + child.Name
				}
				if suffix, ok := strings.CutPrefix(name, tag+"."); ok && tag != "" {
					_, n, _ := resolveBranch(root, "interfaces "+child.Name+" vif "+suffix)
					if strings.HasSuffix(n, " vif "+suffix) {
						return n
					}
				}
			}
		}
		return "interfaces"
	}
	for rootName, routes := range rootPages {
		if slices.Contains(routes, route) {
			return rootName
		}
	}
	return ""
}

func (s *Shell) buildNavigation(route string, meta ShellMeta) {
	link := func(route string, pairs ...string) string {
		return viewURLMode(meta.Live, route, s.Scenario, s.RangeID, append(pairs, "scoutTheme", s.Theme)...)
	}
	root := meta.Config
	rootViews := func(p string) []Tab {
		if p == route || len(meta.RootSections[p]) < 2 {
			return nil // the current page supplies its scoped links in pageView
		}
		var tabs []Tab
		for _, sec := range meta.RootSections[p] {
			if !sec.Root {
				tabs = append(tabs, Tab{Title: sec.Title, Href: link(p, "tab", sec.ID), Icon: subviewIcon(sec.ID)})
			}
		}
		return tabs
	}
	s.ConfigUnavailable = root == nil
	wanted := meta.SelectedNode
	if wanted == "" {
		wanted = inferredNode(route, root)
	}
	roots := make(map[string]bool)
	for _, branch := range branchChildren(root) {
		roots[branch.Name] = true
	}
	for name, available := range meta.RuntimeRoots {
		if available {
			roots[name] = true
		}
	}
	selected, node, parent := resolveBranch(root, wanted)
	if route != "/config" && node == "" && roots[wanted] {
		node, selected = wanted, nil
	}
	s.MissingNode = meta.SelectedNode != "" && node != meta.SelectedNode
	s.Node = node
	s.ParentURL = link("/tree", "node", parent)
	if route == "/config" {
		s.ParentURL = link("/config", "node", parent)
	}
	s.SearchURL = link("/search", "node", node)
	if selected != nil && node != "" {
		s.SavedConfigURL = link("/config", "node", node)
	}
	for _, lens := range lenses {
		item := NavItem{Title: strings.ToLower(lens.Title), Icon: lens.Icon, Href: link(lens.Path), Current: route == lens.Path}
		s.Mobile = append(s.Mobile, item)
		s.Rail = append(s.Rail, NavSection{Title: item.Title, Icon: item.Icon, Href: item.Href, Primary: item.Current, Subviews: rootViews(lens.Path)})
	}
	s.Mobile = append(s.Mobile, NavItem{Title: "more", Href: link("/tree"), Current: route == "/tree" || route == "/config"})
	items := make(map[string]Destination)
	for _, d := range destinations {
		if !meta.HiddenPaths[d.Path] {
			items[d.Path] = d
		}
	}
	var names []string
	for name := range roots {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		icon := "icon-configuration"
		entry := NavSection{Title: strings.ToLower(name), Href: link("/tree", "node", name), TreeRoot: true}
		var views []NavItem
		var viewPaths []string
		for _, p := range rootPages[name] {
			if d, ok := items[p]; ok {
				viewPaths = append(viewPaths, p)
				if len(views) == 0 {
					icon = d.Icon
				}
				viewHref := link(p)
				if route != "/config" && strings.HasPrefix(node, name+" ") {
					viewHref = link(p, "node", node)
				}
				current := route == p || (p == ContainersPath && strings.HasPrefix(route, ContainersPath+"/"))
				views = append(views, NavItem{Title: strings.ToLower(d.Title), Href: viewHref, Icon: d.Icon, Current: current})
			}
		}
		entry.Icon = icon
		entry.Items = views
		entry.Current = route != "/config" && (node == name || strings.HasPrefix(node, name+" "))
		entry.Open = entry.Current
		entry.Primary = entry.Current && node == name && route == "/tree"
		if name == "interfaces" {
			inventory, ok := items["/interfaces"]
			if !ok {
				continue
			}
			entry.Href, entry.Icon, entry.Primary = link(inventory.Path), inventory.Icon, route == inventory.Path
			entry.Items = nil
			if topology, ok := items["/topology"]; ok {
				entry.Items = append(entry.Items, NavItem{Title: strings.ToLower(topology.Title), Href: link(topology.Path), Icon: topology.Icon, Current: route == topology.Path})
			}
			var ifNames []string
			for ifName, available := range meta.Interfaces {
				if available {
					ifNames = append(ifNames, ifName)
				}
			}
			slices.Sort(ifNames)
			for _, ifName := range ifNames {
				detail := "/interfaces/" + url.PathEscape(ifName)
				entry.Items = append(entry.Items, NavItem{Title: ifName, Href: link(detail), Icon: inventory.Icon, Current: route == detail})
			}
			for _, vip := range meta.InterfaceVirtualIPs {
				detail, err := url.PathUnescape(vip.Href)
				vip.Current = err == nil && route == detail
				vip.Href = link(vip.Href)
				entry.Items = append(entry.Items, vip)
			}
			if entry.Open {
				s.Views = entry.Items
			}
			s.Rail = append(s.Rail, entry)
			continue
		}
		if name == "system" && len(viewPaths) > 0 && viewPaths[0] == "/system" {
			entry.Href, entry.Primary = views[0].Href, views[0].Current
			entry.CollapsedLanding = true
			entry.Items = views[1:]
		}
		// A root with a single view is that view; its sections hang directly off the root.
		if len(views) == 1 {
			entry.Href, entry.Items, entry.Primary = views[0].Href, nil, views[0].Current
			entry.Current = entry.Current || entry.Primary
			entry.Open = entry.Current
			entry.Subviews = rootViews(viewPaths[0])
			if entry.Open {
				s.Views = views
			}
			s.Rail = append(s.Rail, entry)
			continue
		}
		if entry.Open {
			for _, child := range branchChildren(selected) {
				item := NavItem{Title: child.Name, Href: link("/tree", "node", node+" "+child.Name)}
				s.Branches = append(s.Branches, item)
			}
			s.Views = views
		}
		if len(views) > 0 {
			s.Rail = append(s.Rail, entry)
		}
	}
	tools := []NavSection{{Title: "configuration", Icon: "icon-configuration", Href: link("/config"), Primary: route == "/config", DividerBefore: true, Subviews: rootViews("/config")}}
	if d, ok := items["/ai-diagnostics"]; ok {
		tools = append(tools, NavSection{Title: strings.ToLower(d.Title), Icon: d.Icon, Href: link(d.Path), Primary: route == d.Path})
	}
	afterSystem := len(s.Rail)
	if i := slices.IndexFunc(s.Rail, func(entry NavSection) bool { return entry.TreeRoot && entry.Title == "system" }); i >= 0 {
		afterSystem = i + 1
	}
	s.Rail = slices.Insert(s.Rail, afterSystem, tools...)
	for _, p := range []string{"/config", "/ai-diagnostics", "/health", "/search", "/settings"} {
		if p == "/search" {
			s.Tools = append(s.Tools, NavItem{Title: "search", Href: s.SearchURL})
		} else if d, ok := items[p]; ok {
			s.Tools = append(s.Tools, NavItem{Title: strings.ToLower(d.Title), Href: link(p), Current: route == p})
		}
	}
	s.Rail = append(s.Rail, NavSection{Title: "settings", Href: link("/settings"), Icon: "icon-settings", Primary: route == "/settings", Dock: true})
}

// A deep link can open a page (such as Health) without a corresponding rail root.
func (s *Shell) placeSubviews(route, href string, views []Tab, landing bool) {
	for i := range s.Rail {
		if s.Rail[i].Primary || s.Rail[i].Current {
			s.Rail[i].Subviews = views
			s.Rail[i].Landing = landing && s.Rail[i].Primary
			return
		}
	}
	icon := "icon-records"
	for _, d := range destinations {
		if d.Path == route {
			icon = d.Icon
			break
		}
	}
	s.ContextSection = &NavSection{Title: path.Base(route), Href: href, Icon: icon, Primary: true, Landing: landing, Subviews: views}
}

// tabIcon is the icon of one child view. Offload lists its FDO ports by name.
func tabIcon(route, id string) string {
	if route != "/system/offload" && route != "/offload" {
		return subviewIcon(id)
	}
	switch id {
	case "flows":
		return "icon-connections"
	case "engine":
		return "icon-acceleration"
	case "cpu":
		return "icon-system"
	case "crypto":
		return "icon-shield"
	default:
		return "icon-ethernet"
	}
}

func subviewIcon(id string) string {
	switch id {
	case "overview":
		return "icon-overview"
	case "vitals", "status", "active":
		return "icon-health"
	case "bandwidth", "usage":
		return "icon-bandwidth"
	case "events", "outages":
		return "icon-events"
	case "counters":
		return "icon-counters"
	case "resources", "bman":
		return "icon-resources"
	case "storage":
		return "icon-storage"
	case "ntp":
		return "icon-clock"
	case "history":
		return "icon-history"
	case "config", "diff":
		return "icon-configuration"
	case "set":
		return "icon-command"
	case "tree":
		return "icon-tree"
	case "containers":
		return "icon-container"
	case "security", "zones":
		return "icon-shield"
	case "chain":
		return "icon-topology"
	case "chains":
		return "icon-firewall"
	case "link", "links":
		return "icon-link"
	case "optics":
		return "icon-plug"
	case "addresses", "network":
		return "icon-ethernet"
	case "dns":
		return "icon-internet"
	case "talkers":
		return "icon-bandwidth"
	case "dhcp", "leases", "neighbors":
		return "icon-clients"
	case "nodes", "paths":
		return "icon-topology"
	case "peers", "flows":
		return "icon-connections"
	case "routes", "fallbacks":
		return "icon-routing"
	case "translations":
		return "icon-nat"
	case "queues":
		return "icon-qos"
	case "tunnels":
		return "icon-vpn"
	case "offload", "flowtables":
		return "icon-acceleration"
	case "logs", "journal":
		return "icon-logs"
	case "probes", "results", "targets":
		return "icon-diagnostics"
	default:
		return "icon-records"
	}
}

func scopedConfigPage(shell Shell, meta ShellMeta) (Page, error) {
	n, found, _ := resolveBranch(meta.Config, shell.Node)
	if n == nil || found != shell.Node {
		return Page{}, ErrNotFound
	}
	scoped := *n
	scoped.Name = found
	lines, commands := vyosconfig.Flatten(&vyosconfig.Node{Children: []*vyosconfig.Node{&scoped}})
	// Export only display-safe fields, never secret comparison tags or parser internals.
	values := make(map[string][]string)
	for _, line := range lines {
		values[line.Path] = append(values[line.Path], line.Value)
	}
	raw, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return Page{}, err
	}
	return Page{
		Path: "/config", Title: "Configuration", Description: "Saved configuration for the selected branch.",
		Source: "Redacted saved configuration", ConfigTree: ConfigNodes(n.Children, found),
		SetBlock: commands, SnapshotJSON: string(raw),
		Sections: []Section{{ID: "tree", Title: "Tree"}, {ID: "set", Title: "Set commands"}},
	}, nil
}
