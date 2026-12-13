package overview

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/ingogascher/go-service-kit/overview/mermaid"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// layers are the layers of the service map in their order; a service without layer label is a helper.
var layers = []string{"öffentlicher Eingang", "Gateway", "Services", "Datenbanken", "Broker", "Observability", "Hilfsdienste"}

const helperLayer = "Hilfsdienste"

// gapGatewayWithoutOverview stands instead of the HTTP flows when the gateway has no generated overview.
const gapGatewayWithoutOverview = "Lücke: Gateway ohne Übersicht"

// umbrellaModel is what the overview of the umbrella reads: profile, submodules, Compose, the generated overviews
// of the submodules and the registry of the contract — never the code of a service.
type umbrellaModel struct {
	profile  profile
	subs     []submodule
	compose  compose
	modules  []builtModule // submodules a service of the Compose is built from, by name
	registry rabbitmqsetup.Registry
}

// builtModule is a submodule a service of the Compose is built from, with its generated overview.
type builtModule struct {
	name     string
	sub      submodule
	overview serviceOverview
	layer    string
}

func readUmbrella(fsys fs.FS, root string, src Sources) (umbrellaModel, error) {
	m := umbrellaModel{profile: readProfile(fsys), subs: readSubmodules(fsys)}
	if err := requireCheckedOut(fsys, m.subs); err != nil {
		return m, err
	}
	c, err := readCompose(src.Compose, root)
	if err != nil {
		return m, err
	}
	m.compose = c
	for _, s := range m.subs {
		// The contract repository is a submodule of its own: its registry lies at schemas/ of the submodule.
		if file := path.Join(s.path, "schemas", registryFile); len(m.registry.Events) == 0 {
			if m.registry, err = readRegistry(fsys, file); err != nil {
				return m, err
			}
		}
		if layer, built := m.builtFrom(s.path); built {
			m.modules = append(m.modules, builtModule{name: path.Base(s.path), sub: s,
				overview: readServiceOverview(fsys, s.path), layer: layer})
		}
	}
	sort.Slice(m.modules, func(i, j int) bool { return m.modules[i].name < m.modules[j].name })
	return m, nil
}

// builtFrom: a service of the Compose is built from dir; its layer.
func (m umbrellaModel) builtFrom(dir string) (string, bool) {
	for _, name := range sortedKeys(m.compose.Services) {
		s := m.compose.Services[name]
		if s.Build != nil && s.Build.Context == dir {
			return s.Labels[layerLabel], true
		}
	}
	return "", false
}

func layerOf(s composeService) string {
	if l := s.Labels[layerLabel]; l != "" {
		return l
	}
	return helperLayer
}

func layerRank(layer string) int {
	for i, l := range layers {
		if l == layer {
			return i
		}
	}
	return len(layers)
}

// serviceMapPage: the services by layer with image, named volumes and start dependencies; the networks as groups; below
// a short profile per service built from a submodule. No value of the configuration (environment, ports).
func serviceMapPage(m umbrellaModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Service Map\n\n%s Quelle: das Compose des Haupt-Repos ohne Dev-Overlay, alle Profile. %s\n\n",
		generatedNote, "Gestrichelt: ein Dienst hinter einem Compose-Profil.")
	b.WriteString("## Dienste\n\n" + joinBlocks(servicesChart(m.compose)) + "\n\n")
	b.WriteString("## Netze\n\n")
	if chart := networksChart(m.compose); len(chart.Nodes) > 0 {
		b.WriteString(joinBlocks(chart) + "\n\n")
	} else {
		b.WriteString(none + "\n\n")
	}
	b.WriteString("## Kurzprofile\n\n")
	if len(m.modules) == 0 {
		b.WriteString(none + "\n")
	}
	for _, mod := range m.modules {
		b.WriteString(shortProfile(mod))
	}
	return b.String()
}

func servicesChart(c compose) mermaid.Flowchart {
	names := sortedKeys(c.Services)
	sort.SliceStable(names, func(i, j int) bool {
		return layerRank(layerOf(c.Services[names[i]])) < layerRank(layerOf(c.Services[names[j]]))
	})
	chart := mermaid.Flowchart{}
	id := map[string]string{}
	for i, name := range names {
		id[name] = fmt.Sprintf("n%d", i+1)
	}
	volumes := map[string]string{}
	for _, name := range names {
		s := c.Services[name]
		chart.Nodes = append(chart.Nodes, mermaid.Node{ID: id[name], Label: serviceLabel(name, s), Group: layerOf(s),
			Dashed: len(s.Profiles) > 0})
		for _, dep := range sortedKeys(s.DependsOn) {
			if id[dep] != "" {
				chart.Edges = append(chart.Edges, mermaid.Edge{From: id[name], To: id[dep]})
			}
		}
		for _, v := range s.Volumes {
			// Only a named volume is a data store. Without interpolation a bind mount whose host path is a variable
			// (`${DIR:-/var/x}:/x`) reads as type volume too — it is not declared at the top level.
			if _, named := c.Volumes[v.Source]; v.Type == "volume" && named {
				if volumes[v.Source] == "" {
					volumes[v.Source] = fmt.Sprintf("v%d", len(volumes)+1)
				}
				chart.Edges = append(chart.Edges, mermaid.Edge{From: id[name], To: volumes[v.Source], Undirected: true})
			}
		}
	}
	for _, v := range sortedKeys(volumes) {
		chart.Nodes = append(chart.Nodes, mermaid.Node{ID: volumes[v], Label: v, Shape: mermaid.Cylinder})
	}
	return chart
}

// serviceLabel: name, image (or the directory it is built from) and the profile behind which it starts.
func serviceLabel(name string, s composeService) string {
	label := name + "<br/>" + s.Image
	if s.Image == "" && s.Build != nil {
		label = name + "<br/>gebaut aus " + s.Build.Context
	}
	if len(s.Profiles) > 0 {
		label += "<br/>Profil: " + strings.Join(s.Profiles, ", ")
	}
	return label
}

func networksChart(c compose) mermaid.Flowchart {
	members := map[string][]string{}
	for _, name := range sortedKeys(c.Services) {
		for _, n := range sortedKeys(c.Services[name].Networks) {
			members[n] = append(members[n], name)
		}
	}
	chart := mermaid.Flowchart{Direction: "LR"}
	for _, network := range sortedKeys(members) {
		for _, name := range members[network] {
			chart.Nodes = append(chart.Nodes, mermaid.Node{ID: fmt.Sprintf("k%d", len(chart.Nodes)+1), Label: name,
				Group: "Netz " + network})
		}
	}
	return chart
}

// shortProfile: sentence, slices and database of a service, with a link to its overview on its main branch.
func shortProfile(mod builtModule) string {
	o := mod.overview
	if !o.exists {
		return fmt.Sprintf("<details>\n<summary><b>%s</b> — keine Übersicht</summary>\n\nkeine Übersicht\n\n</details>\n\n", mod.name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<details>\n<summary><b>%s</b> — %s</summary>\n\n", mod.name, o.purpose)
	if !o.gateway {
		fmt.Fprintf(&b, "- Slices: %s\n", listOr(o.slices))
		if o.database {
			b.WriteString("- Datenbank: ja\n")
		} else {
			b.WriteString("- Datenbank: keine\n")
		}
	}
	if url := mod.sub.blobURL(overviewDir + "/" + readmePage); url != "" {
		fmt.Fprintf(&b, "- [Übersicht von %s](%s)\n", mod.name, url)
	} else {
		fmt.Fprintf(&b, "- Übersicht: `%s/%s/%s` im Repo des Service\n", mod.sub.path, overviewDir, readmePage)
	}
	b.WriteString("\n</details>\n\n")
	return b.String()
}

// dataFlowsPage: HTTP from the entrance through the gateway, events through RabbitMQ, each service to its database.
func dataFlowsPage(m umbrellaModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Datenflüsse\n\n%s\n\n## HTTP\n\n", generatedNote)
	if gw, ok := m.gateway(); ok {
		b.WriteString(chartOrNone(httpChart(gw)) + "\n\n")
	} else {
		b.WriteString(gapGatewayWithoutOverview + "\n\n")
	}
	b.WriteString("## Events\n\nLaut Registry des Vertrags, über RabbitMQ.\n\n" + chartOrNone(eventChart(m.registry)) + "\n\n")
	b.WriteString("## Datenbanken\n\n" + chartOrNone(databaseChart(m.modules)) + "\n")
	return b.String()
}

func chartOrNone(c mermaid.Flowchart) string {
	if len(c.Edges) == 0 {
		return none
	}
	return joinBlocks(c)
}

// gateway is the module of the service in the layer Gateway, if it has a generated overview.
func (m umbrellaModel) gateway() (builtModule, bool) {
	for _, mod := range m.modules {
		if mod.layer == "Gateway" && mod.overview.exists {
			return mod, true
		}
	}
	return builtModule{}, false
}

func httpChart(gw builtModule) mermaid.Flowchart {
	c := mermaid.Flowchart{Direction: "LR", Nodes: []mermaid.Node{{ID: "in", Label: "Eingang"}, {ID: "gw", Label: gw.name}}}
	c.Edges = append(c.Edges, mermaid.Edge{From: "in", To: "gw"})
	for i, target := range gw.overview.upstream {
		id := fmt.Sprintf("u%d", i+1)
		c.Nodes = append(c.Nodes, mermaid.Node{ID: id, Label: target})
		c.Edges = append(c.Edges, mermaid.Edge{From: "gw", To: id})
	}
	return c
}

func eventChart(r rabbitmqsetup.Registry) mermaid.Flowchart {
	sent, received := map[string][]string{}, map[string][]string{}
	for _, name := range sortedKeys(r.Events) {
		e := r.Events[name]
		sent[e.Publisher] = append(sent[e.Publisher], name)
		for _, consumer := range e.Consumers {
			received[consumer] = append(received[consumer], name)
		}
	}
	c := mermaid.Flowchart{Direction: "LR", Nodes: []mermaid.Node{{ID: "mq", Label: "RabbitMQ"}}}
	for i, publisher := range sortedKeys(sent) {
		id := fmt.Sprintf("p%d", i+1)
		c.Nodes = append(c.Nodes, mermaid.Node{ID: id, Label: publisher})
		c.Edges = append(c.Edges, mermaid.Edge{From: id, To: "mq", Label: strings.Join(sent[publisher], ", ")})
	}
	for i, consumer := range sortedKeys(received) {
		id := fmt.Sprintf("c%d", i+1)
		c.Nodes = append(c.Nodes, mermaid.Node{ID: id, Label: consumer})
		c.Edges = append(c.Edges, mermaid.Edge{From: "mq", To: id, Label: strings.Join(received[consumer], ", ")})
	}
	return c
}

func databaseChart(modules []builtModule) mermaid.Flowchart {
	c := mermaid.Flowchart{Direction: "LR"}
	for i, mod := range modules {
		if !mod.overview.database {
			continue
		}
		id := fmt.Sprintf("s%d", i+1)
		c.Nodes = append(c.Nodes, mermaid.Node{ID: id, Label: mod.name},
			mermaid.Node{ID: id + "db", Label: "Datenbank von " + mod.name, Shape: mermaid.Cylinder})
		c.Edges = append(c.Edges, mermaid.Edge{From: id, To: id + "db"})
	}
	return c
}
