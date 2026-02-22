package blocks

import (
	"math"

	"github.com/ramainen/sensorflow"
)

// --- Clamp ---
type ClampBlock struct {
	min, max int
}

func Clamp(min, max int) *ClampBlock {
	return &ClampBlock{min: min, max: max}
}
func (b *ClampBlock) Process(s sensorflow.State) sensorflow.State {
	val := int(s.Value)
	if val < b.min {
		val = b.min
	}
	if val > b.max {
		val = b.max
	}
	s.Value = float64(val)
	return s
}

// --- Normalize ---
type NormalizeBlock struct {
	min, max float64
}

func Normalize(min, max int) *NormalizeBlock {
	return &NormalizeBlock{min: float64(min), max: float64(max)}
}
func (b *NormalizeBlock) Process(s sensorflow.State) sensorflow.State {
	rangeSize := b.max - b.min
	if rangeSize == 0 {
		s.Value = 0
		return s
	}
	normalized := (s.Value - b.min) / rangeSize
	if normalized < 0 {
		normalized = 0
	}
	if normalized > 1 {
		normalized = 1
	}
	s.Value = normalized
	return s
}

// --- Scale (New) ---

type ScaleBlock struct {
	min, max float64
}

// Scale масштабирует нормализованное значение (0..1) в произвольный диапазон (min..max).
func Scale(min, max float64) *ScaleBlock {
	return &ScaleBlock{min: min, max: max}
}

func (b *ScaleBlock) Process(s sensorflow.State) sensorflow.State {
	// Lerp (Linear Interpolation)
	s.Value = b.min + s.Value*(b.max-b.min)
	return s
}

// --- Invert (New) ---

type InvertBlock struct{}

// Invert переворачивает значение (1.0 -> 0.0, 0.2 -> 0.8).
func Invert() *InvertBlock { return &InvertBlock{} }

func (b *InvertBlock) Process(s sensorflow.State) sensorflow.State {
	s.Value = 1.0 - s.Value
	return s
}

// --- DeadZone ---
type DeadZoneBlock struct {
	bottom, top float64
}

func DeadZone(bottom, top float64) *DeadZoneBlock {
	return &DeadZoneBlock{bottom: bottom, top: top}
}
func (b *DeadZoneBlock) Process(s sensorflow.State) sensorflow.State {
	if s.Value <= b.bottom {
		s.Value = 0
		return s
	}
	if s.Value >= (1.0 - b.top) {
		s.Value = 1
		return s
	}
	usefulRange := 1.0 - b.top - b.bottom
	s.Value = (s.Value - b.bottom) / usefulRange
	return s
}

// --- Quantize (New) ---

type QuantizeBlock struct {
	steps float64
}

// Quantize "примагничивает" значение к сетке шагов.
// steps - количество делений на всем диапазоне 0..1.
// Например, steps=360 превратит плавное 0.0-1.0 в 360 дискретных градусов.
// steps=12 превратит слайдер в переключатель нот (полутонов).
func Quantize(steps int) *QuantizeBlock {
	return &QuantizeBlock{steps: float64(steps)}
}

func (b *QuantizeBlock) Process(s sensorflow.State) sensorflow.State {
	// Формула: round(val * steps) / steps
	// 0.534 * 10 = 5.34 -> round -> 5.0 -> / 10 -> 0.5
	s.Value = math.Round(s.Value*b.steps) / b.steps
	return s
}
