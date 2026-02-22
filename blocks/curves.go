package blocks

import (
	"math"

	"github.com/ramainen/sensorflow"
)

type CurveFunc func(float64) float64

type CurveBlock struct {
	fn CurveFunc
}

// Curve применяет математическую функцию к значению.
func Curve(fn CurveFunc) *CurveBlock {
	return &CurveBlock{fn: fn}
}

func (b *CurveBlock) Process(s sensorflow.State) sensorflow.State {
	s.Value = b.fn(s.Value)
	return s
}

// --- Пресеты ---

func Linear(x float64) float64 { return x }

func EaseInQuad(x float64) float64 { return x * x }

func EaseOutQuad(x float64) float64 { return 1 - (1-x)*(1-x) }

func Exponential(x float64) float64 {
	if x <= 0 {
		return 0
	}
	// Пример экспоненты
	return math.Pow(x, 3)
}
