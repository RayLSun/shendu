package city

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func TestPalaceIsCentered(t *testing.T) {
	result := Build(nil, nil)
	if result.Palace.X != 0 || result.Palace.Z != 0 {
		t.Fatalf("palace must be centered: %+v", result.Palace)
	}
	if result.Palace.Width <= 0 || result.Palace.Depth <= 0 {
		t.Fatalf("palace footprint must be positive: %+v", result.Palace)
	}
}

func TestEveryBuildingKeepsDoubleWidthPalaceBuffer(t *testing.T) {
	tasks := make([]domain.Task, 0, 120)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 120; i++ {
		scale := []string{"small", "standard", "large", "landmark"}[i%4]
		tasks = append(tasks, domain.Task{
			ID:        fmt.Sprintf("task-%03d", i),
			Title:     fmt.Sprintf("Task %03d", i),
			Status:    domain.TaskStatusActive,
			District:  []string{"technology", "research", "content", "private", "storage"}[i%5],
			Scale:     scale,
			Progress:  i % 101,
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	result := Build(tasks, nil)
	for _, building := range result.Buildings {
		gap := rectGap(building.X, building.Z, building.Width, building.Depth,
			result.Palace.X, result.Palace.Z, result.Palace.Width, result.Palace.Depth)
		required := 2 * math.Max(building.Width, building.Depth)
		if gap < required {
			t.Fatalf("building %s gap %.2f < required %.2f", building.ID, gap, required)
		}
	}
}

func TestBuildingsDoNotOverlap(t *testing.T) {
	tasks := make([]domain.Task, 0, 80)
	base := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 80; i++ {
		tasks = append(tasks, domain.Task{
			ID:        fmt.Sprintf("overlap-%02d", i),
			Title:     "Same title",
			Status:    domain.TaskStatusReady,
			District:  "research",
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	result := Build(tasks, nil)
	for i := range result.Buildings {
		for j := i + 1; j < len(result.Buildings); j++ {
			a, b := result.Buildings[i], result.Buildings[j]
			gap := rectGap(a.X, a.Z, a.Width, a.Depth, b.X, b.Z, b.Width, b.Depth)
			if gap < roadGap {
				t.Fatalf("buildings %s and %s overlap: gap %.2f", a.ID, b.ID, gap)
			}
		}
	}
}

func TestAddingLaterTaskDoesNotMoveExistingBuildings(t *testing.T) {
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	first := []domain.Task{
		{ID: "a", Title: "Alpha", Status: domain.TaskStatusActive, District: "technology", CreatedAt: base},
		{ID: "b", Title: "Beta", Status: domain.TaskStatusReady, District: "research", CreatedAt: base.Add(time.Minute)},
	}
	before := Build(first, nil)
	after := Build(append(first, domain.Task{
		ID: "c", Title: "Gamma", Status: domain.TaskStatusPlanned, District: "content", CreatedAt: base.Add(2 * time.Minute),
	}), nil)

	positions := map[string]domain.CityTask{}
	for _, building := range before.Buildings {
		positions[building.ID] = building
	}
	for _, building := range after.Buildings {
		old, exists := positions[building.ID]
		if !exists {
			continue
		}
		if old.X != building.X || old.Z != building.Z {
			t.Fatalf("existing building %s moved from (%v,%v) to (%v,%v)", building.ID, old.X, old.Z, building.X, building.Z)
		}
	}
}

func TestLandmarkUsesLandmarkTower(t *testing.T) {
	result := Build([]domain.Task{{
		ID:        "landmark",
		Title:     "神都 v1.0",
		Scale:     "landmark",
		Status:    domain.TaskStatusActive,
		CreatedAt: time.Now(),
	}}, map[string]int{"landmark": 6})
	if got := result.Buildings[0].Archetype; got != "oriental_mixed_tower" {
		t.Fatalf("landmark archetype = %q", got)
	}
	if result.Buildings[0].Floors != 6 {
		t.Fatalf("floors = %d", result.Buildings[0].Floors)
	}
}

func TestDependencyEdgesAreNormalized(t *testing.T) {
	task := domain.Task{
		ID: "main", Title: "主任务", Status: domain.TaskStatusActive,
		District: "technology", CreatedAt: time.Now(),
	}
	result := BuildWithDependencies([]domain.Task{task}, nil, map[string][]string{
		"main": {"dep-c", "dep-a", "dep-c", "", "main", "dep-b", "dep-a"},
	})
	got := result.Buildings[0].Dependencies
	want := []string{"dep-a", "dep-b", "dep-c"}
	if len(got) != len(want) {
		t.Fatalf("dependencies = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("dependencies = %v, want %v", got, want)
		}
	}
}

func TestEmptyDependenciesAreOmitted(t *testing.T) {
	task := domain.Task{
		ID: "empty", Title: "空依赖", Status: domain.TaskStatusReady,
		District: "research", CreatedAt: time.Now(),
	}
	result := BuildWithDependencies([]domain.Task{task}, nil, map[string][]string{
		"empty": {"", "empty"},
	})
	if len(result.Buildings[0].Dependencies) != 0 {
		t.Fatalf("dependencies = %v, want none", result.Buildings[0].Dependencies)
	}
}

func TestBuildIsCompletelyDeterministic(t *testing.T) {
	base := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	tasks := make([]domain.Task, 0, 24)
	dependencies := make(map[string][]string)
	for i := 0; i < 24; i++ {
		id := fmt.Sprintf("det-%02d", i)
		tasks = append(tasks, domain.Task{
			ID: id, Title: fmt.Sprintf("Deterministic %02d", i),
			Status: domain.TaskStatusActive, District: []string{"technology", "research", "content", "private", "storage"}[i%5],
			Scale: []string{"small", "standard", "large"}[i%3], Progress: i * 3,
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
		if i > 0 {
			dependencies[id] = []string{fmt.Sprintf("det-%02d", i-1), fmt.Sprintf("det-%02d", i-1)}
		}
	}

	first := BuildWithDependencies(tasks, nil, dependencies)
	for run := 0; run < 5; run++ {
		next := BuildWithDependencies(tasks, nil, dependencies)
		if !reflect.DeepEqual(first, next) {
			t.Fatalf("run %d differs from first deterministic layout", run)
		}
	}
}

func TestBuildingRoadClearance(t *testing.T) {
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	tasks := make([]domain.Task, 0, 90)
	for i := 0; i < 90; i++ {
		tasks = append(tasks, domain.Task{
			ID: fmt.Sprintf("road-%02d", i), Title: fmt.Sprintf("Road %02d", i),
			Status: domain.TaskStatusReview, District: "storage",
			Scale:     []string{"small", "standard", "large", "landmark"}[i%4],
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	result := Build(tasks, nil)
	for i := range result.Buildings {
		for j := i + 1; j < len(result.Buildings); j++ {
			a, b := result.Buildings[i], result.Buildings[j]
			gap := rectGap(a.X, a.Z, a.Width, a.Depth, b.X, b.Z, b.Width, b.Depth)
			if gap+0.001 < roadGap {
				t.Fatalf("buildings %s and %s have road gap %.3f, want at least %.3f", a.ID, b.ID, gap, roadGap)
			}
		}
	}
}
