package city

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"sort"

	"github.com/RayLSun/shendu/internal/domain"
)

const (
	palaceWidth  = 23.0
	palaceDepth  = 20.0
	palaceHeight = 17.0

	minPalaceGap = 16.0
	palaceBuffer = 40.0
	roadGap      = 3.0
	firstRing    = 44.0
	ringGap      = 22.0
	maxRing      = 8
)

var archetypes = []string{
	"oriental_mixed_tower",
	"multi_tier_pagoda",
	"courtyard_office",
	"gate_tower",
	"warehouse_longhouse",
	"garden_pavilion",
}

type footprint struct {
	width  float64
	depth  float64
	height float64
}

// Build turns task semantics into a deterministic city. Buildings are ordered
// by creation time before placement: when a new task appears later it cannot
// move an existing building. The hash only selects candidate lots; collision
// probing never reorders existing buildings.
func Build(tasks []domain.Task, floorCounts map[string]int) domain.City {
	return BuildWithDependencies(tasks, floorCounts, nil)
}

// BuildWithDependencies is Build plus semantic task dependency edges. The
// dependency map is kept as an explicit input so city generation never queries
// storage and remains deterministic in tests and future consumers.
func BuildWithDependencies(tasks []domain.Task, floorCounts map[string]int, dependencyMap map[string][]string) domain.City {
	ordered := append([]domain.Task(nil), tasks...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left := ordered[i].CreatedAt
		right := ordered[j].CreatedAt
		if left.IsZero() {
			left = ordered[i].UpdatedAt
		}
		if right.IsZero() {
			right = ordered[j].UpdatedAt
		}
		if !left.Equal(right) {
			return left.Before(right)
		}
		return ordered[i].ID < ordered[j].ID
	})

	palace := domain.CityPalace{
		Name:   "神都宫",
		X:      0,
		Z:      0,
		Width:  palaceWidth,
		Depth:  palaceDepth,
		Height: palaceHeight,
	}
	placed := make([]domain.CityTask, 0, len(ordered))
	for _, task := range ordered {
		fp := footprintFor(task)
		x, z := findLot(task, fp, placed)
		dependencies := normalizeDependencies(task.ID, dependencyMap[task.ID])
		placed = append(placed, domain.CityTask{
			ID:           task.ID,
			Title:        task.Title,
			Status:       task.Status,
			District:     fallback(task.District, "technology"),
			Archetype:    archetypeFor(task),
			Priority:     fallback(task.Priority, "medium"),
			Progress:     clamp(task.Progress),
			Floors:       max(floorCounts[task.ID], 1),
			Width:        fp.width,
			Depth:        fp.depth,
			Height:       fp.height,
			X:            round(x),
			Z:            round(z),
			IsLandmark:   task.Scale == "landmark" || task.Priority == "critical",
			Dependencies: dependencies,
		})
	}
	return domain.City{Palace: palace, Buildings: placed, Buffer: palaceBuffer}
}

func footprintFor(task domain.Task) footprint {
	switch task.Scale {
	case "landmark":
		return footprint{width: 7.8, depth: 6.6, height: 12.8}
	case "large":
		return footprint{width: 8.8, depth: 6.2, height: 10.8}
	case "small":
		return footprint{width: 6.2, depth: 5.8, height: 6.4}
	default:
		return footprint{width: 7.6, depth: 7.0, height: 10.0}
	}
}

func archetypeFor(task domain.Task) string {
	if task.Scale == "landmark" {
		return "oriental_mixed_tower"
	}
	sum := sha256.Sum256([]byte(task.ID + "|" + task.Title + "|" + task.District))
	return archetypes[int(sum[0])%len(archetypes)]
}

func findLot(task domain.Task, fp footprint, placed []domain.CityTask) (float64, float64) {
	hash := sha256.Sum256([]byte(task.ID + "|" + task.Title + "|" + fallback(task.District, "technology")))
	preferredSlot := binary.BigEndian.Uint32(hash[0:4])
	baseRing := ringForPlacement(len(placed))

	for probe := 0; probe < 512; probe++ {
		ring := (baseRing + probe/max(1, slotsForRing(baseRing))) % (maxRing + 1)
		capacity := slotsForRing(ring)
		slot := int((uint64(preferredSlot) + uint64(probe)) % uint64(capacity))
		angle := 2 * math.Pi * (float64(slot) + 0.37*float64(ring)) / float64(capacity)
		radius := firstRing + float64(ring)*ringGap
		x := math.Cos(angle) * radius
		z := math.Sin(angle) * radius
		if lotFits(x, z, fp, placed) {
			return x, z
		}
	}

	// The fallback stays deterministic and can only be reached by an extremely
	// large workspace. It keeps growing the outer ring instead of moving any
	// existing building.
	for ring := maxRing + 1; ; ring++ {
		capacity := slotsForRing(ring)
		for slot := 0; slot < capacity; slot++ {
			angle := 2 * math.Pi * float64(slot) / float64(capacity)
			radius := firstRing + float64(ring)*ringGap
			x := math.Cos(angle) * radius
			z := math.Sin(angle) * radius
			if lotFits(x, z, fp, placed) {
				return x, z
			}
		}
	}
}

func ringForPlacement(placed int) int {
	for ring := 0; ring <= maxRing; ring++ {
		capacity := slotsForRing(ring)
		if placed < capacity {
			return ring
		}
		placed -= capacity
	}
	return maxRing
}

func slotsForRing(ring int) int {
	radius := firstRing + float64(ring)*ringGap
	return max(12, int(2*math.Pi*radius/36))
}

func lotFits(x, z float64, fp footprint, placed []domain.CityTask) bool {
	requiredGap := 2 * math.Max(fp.width, fp.depth)
	if requiredGap < minPalaceGap {
		requiredGap = minPalaceGap
	}
	if rectGap(x, z, fp.width, fp.depth, 0, 0, palaceWidth, palaceDepth) < requiredGap {
		return false
	}
	for _, other := range placed {
		if rectGap(x, z, fp.width, fp.depth, other.X, other.Z, other.Width, other.Depth) < roadGap {
			return false
		}
	}
	return true
}

func rectGap(x1, z1, w1, d1, x2, z2, w2, d2 float64) float64 {
	dx := math.Abs(x1-x2) - (w1+w2)/2
	dz := math.Abs(z1-z2) - (d1+d2)/2
	if dx < 0 {
		dx = 0
	}
	if dz < 0 {
		dz = 0
	}
	return math.Hypot(dx, dz)
}

func normalizeDependencies(taskID string, dependencies []string) []string {
	seen := make(map[string]struct{}, len(dependencies))
	result := make([]string, 0, len(dependencies))
	for _, dependency := range dependencies {
		if dependency == "" || dependency == taskID {
			continue
		}
		if _, exists := seen[dependency]; exists {
			continue
		}
		seen[dependency] = struct{}{}
		result = append(result, dependency)
	}
	sort.Strings(result)
	return result
}

func clamp(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func fallback(value, defaultValue string) string {
	if value == "" {
		return defaultValue
	}
	return value
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func round(value float64) float64 {
	return math.Round(value*100) / 100
}
