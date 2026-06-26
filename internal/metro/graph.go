package metro

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"metrofind/internal/domain"
)

//go:embed data/moscow_metro_graph.json
var defaultGraphJSON []byte

type sourceMeta struct {
	Title        string `json:"title"`
	OfficialMap  string `json:"official_map"`
	SnapshotDate string `json:"snapshot_date"`
	Scope        string `json:"scope"`
}

type line struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Circular bool       `json:"circular"`
	Stations []string   `json:"stations"`
	Branches [][]string `json:"branches"`
}

type graphFile struct {
	Source    sourceMeta `json:"source"`
	Lines     []line     `json:"lines"`
	Transfers [][]string `json:"transfers"`
}

// Graph stores the metro scheme in memory. PostgreSQL is deliberately not used
// for calculating station proximity during a search request.
type Graph struct {
	stations  map[string]domain.Station
	adjacency map[string]map[string]struct{}
}

func LoadDefault() (*Graph, error) {
	var raw graphFile
	if err := json.Unmarshal(defaultGraphJSON, &raw); err != nil {
		return nil, fmt.Errorf("parse metro graph: %w", err)
	}
	if len(raw.Lines) == 0 {
		return nil, fmt.Errorf("metro graph is empty")
	}

	g := &Graph{
		stations:  make(map[string]domain.Station),
		adjacency: make(map[string]map[string]struct{}),
	}
	for _, metroLine := range raw.Lines {
		if strings.TrimSpace(metroLine.Name) == "" || len(metroLine.Stations) == 0 {
			return nil, fmt.Errorf("invalid line in graph")
		}
		if err := g.addPath(metroLine.Name, metroLine.Stations, metroLine.Circular); err != nil {
			return nil, err
		}
		for _, branch := range metroLine.Branches {
			if err := g.addPath(metroLine.Name, branch, false); err != nil {
				return nil, err
			}
		}
	}
	for _, transfer := range raw.Transfers {
		if len(transfer) != 2 {
			return nil, fmt.Errorf("invalid transfer in graph")
		}
		if err := g.addEdge(transfer[0], transfer[1]); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func (g *Graph) Stations() []domain.Station {
	stations := make([]domain.Station, 0, len(g.stations))
	for _, station := range g.stations {
		stations = append(stations, station)
	}
	sort.Slice(stations, func(i, j int) bool { return stations[i].Name < stations[j].Name })
	return stations
}

func (g *Graph) HasStation(name string) bool {
	_, ok := g.stations[normalize(name)]
	return ok
}

func (g *Graph) CanonicalName(name string) (string, bool) {
	station, ok := g.stations[normalize(name)]
	return station.Name, ok
}

// NearbyStations returns the source station plus stations reachable within maxHops.
// One hop is a ride to the next station or a transfer edge.
func (g *Graph) NearbyStations(name string, maxHops int) ([]string, error) {
	key := normalize(name)
	if _, ok := g.stations[key]; !ok {
		return nil, fmt.Errorf("station %q is not present in graph", name)
	}
	if maxHops < 0 {
		return nil, fmt.Errorf("max hops cannot be negative")
	}

	type state struct {
		key  string
		hops int
	}
	queue := []state{{key: key, hops: 0}}
	seen := map[string]struct{}{key: {}}
	result := make([]string, 0)

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		result = append(result, g.stations[current.key].Name)
		if current.hops >= maxHops {
			continue
		}
		for next := range g.adjacency[current.key] {
			if _, exists := seen[next]; exists {
				continue
			}
			seen[next] = struct{}{}
			queue = append(queue, state{key: next, hops: current.hops + 1})
		}
	}
	sort.Strings(result)
	return result, nil
}

// Distance returns the shortest number of hops between stations, limited by maxHops.
func (g *Graph) Distance(from, to string, maxHops int) (int, bool) {
	fromKey, toKey := normalize(from), normalize(to)
	if _, ok := g.stations[fromKey]; !ok {
		return 0, false
	}
	if _, ok := g.stations[toKey]; !ok {
		return 0, false
	}
	if fromKey == toKey {
		return 0, true
	}
	if maxHops < 1 {
		return 0, false
	}

	type state struct {
		key  string
		hops int
	}
	queue := []state{{key: fromKey}}
	seen := map[string]struct{}{fromKey: {}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.hops >= maxHops {
			continue
		}
		for next := range g.adjacency[current.key] {
			if next == toKey {
				return current.hops + 1, true
			}
			if _, exists := seen[next]; exists {
				continue
			}
			seen[next] = struct{}{}
			queue = append(queue, state{key: next, hops: current.hops + 1})
		}
	}
	return 0, false
}

func (g *Graph) addPath(lineName string, stations []string, circular bool) error {
	for _, station := range stations {
		if err := g.addStation(station, lineName); err != nil {
			return err
		}
	}
	for i := 1; i < len(stations); i++ {
		if err := g.addEdge(stations[i-1], stations[i]); err != nil {
			return err
		}
	}
	if circular && len(stations) > 2 {
		return g.addEdge(stations[0], stations[len(stations)-1])
	}
	return nil
}

func (g *Graph) addStation(name, lineName string) error {
	key := normalize(name)
	if key == "" {
		return fmt.Errorf("empty station name")
	}
	if existing, ok := g.stations[key]; ok {
		lines := strings.Split(existing.LineName, " / ")
		for _, value := range lines {
			if value == strings.TrimSpace(lineName) {
				return nil
			}
		}
		lines = append(lines, strings.TrimSpace(lineName))
		sort.Strings(lines)
		existing.LineName = strings.Join(lines, " / ")
		g.stations[key] = existing
		return nil
	}
	g.stations[key] = domain.Station{Name: strings.TrimSpace(name), LineName: strings.TrimSpace(lineName)}
	g.adjacency[key] = make(map[string]struct{})
	return nil
}

func (g *Graph) addEdge(left, right string) error {
	leftKey, rightKey := normalize(left), normalize(right)
	if leftKey == "" || rightKey == "" {
		return fmt.Errorf("empty graph edge")
	}
	if _, ok := g.stations[leftKey]; !ok {
		return fmt.Errorf("station %q is not declared", left)
	}
	if _, ok := g.stations[rightKey]; !ok {
		return fmt.Errorf("station %q is not declared", right)
	}
	if leftKey == rightKey {
		return nil
	}
	g.adjacency[leftKey][rightKey] = struct{}{}
	g.adjacency[rightKey][leftKey] = struct{}{}
	return nil
}

func normalize(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.Map(func(r rune) rune {
		if r == 'ё' {
			return 'е'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || r == '-' {
			return r
		}
		return ' '
	}, value)
	return strings.Join(strings.Fields(value), " ")
}
