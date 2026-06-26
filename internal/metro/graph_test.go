package metro

import "testing"

func TestGraphLoadsLargeStationDirectory(t *testing.T) {
	graph, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if len(graph.Stations()) < 240 {
		t.Fatalf("expected expanded station directory, got %d", len(graph.Stations()))
	}
}

func TestGraphFindsTransferAndNearbyStation(t *testing.T) {
	graph, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if distance, ok := graph.Distance("Динамо", "Петровский парк", 1); !ok || distance != 1 {
		t.Fatalf("Динамо -> Петровский парк must be a direct graph transfer, got distance=%d ok=%t", distance, ok)
	}
	if distance, ok := graph.Distance("Курская", "Римская", 2); !ok || distance != 2 {
		t.Fatalf("Курская -> Римская must be found in 2 hops, got distance=%d ok=%t", distance, ok)
	}
}
