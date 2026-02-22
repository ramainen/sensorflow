package blocks

import "github.com/ramainen/sensorflow"

// --- Gate ---

type GateBlock struct {
	threshold float64
}

// Gate — простейший компаратор.
// Если значение выше порога — IsPressed = true.
func Gate(threshold float64) *GateBlock {
	return &GateBlock{threshold: threshold}
}

func (b *GateBlock) Process(s sensorflow.State) sensorflow.State {
	isPressed := s.Value >= b.threshold

	if isPressed != s.IsPressed {
		if isPressed {
			s.JustPressed = true
		} else {
			s.JustReleased = true
		}
	}
	s.IsPressed = isPressed
	return s
}

// --- Schmitt Trigger ---

type SchmittTriggerBlock struct {
	high, low float64
	state     bool
}

// SchmittTrigger реализует гистерезис переключения с фиксированными порогами.
// Включается при пересечении High, выключается только при падении ниже Low.
func SchmittTrigger(high, low float64) *SchmittTriggerBlock {
	return &SchmittTriggerBlock{
		high:  high,
		low:   low,
		state: false,
	}
}

func (b *SchmittTriggerBlock) Process(s sensorflow.State) sensorflow.State {
	if !b.state {
		// Ждем включения
		if s.Value >= b.high {
			b.state = true
			s.JustPressed = true
		}
	} else {
		// Ждем выключения
		if s.Value <= b.low {
			b.state = false
			s.JustReleased = true
		}
	}

	s.IsPressed = b.state
	return s
}

// --- Rapid Trigger (Dynamic Actuation) ---

type RapidTriggerBlock struct {
	sensitivity float64 // Расстояние (0.0-1.0), которое нужно пройти для переключения
	anchor      float64 // Плавающая точка отсчета (локальный экстремум)
	isPressed   bool
	hasValue    bool
}

// RapidTrigger реализует динамическую точку срабатывания.
// Клавиша срабатывает, если нажать ее глубже текущего минимума на sensitivity.
// Клавиша отпускается, если поднять палец выше текущего максимума на sensitivity.
//
// РЕКОМЕНДАЦИЯ: Этот блок очень чувствителен к шуму.
// Крайне желательно использовать его ПОСЛЕ фильтров стабилизации:
// blocks.MedianFilter(5) -> blocks.OneEuroFilter(...) -> blocks.RapidTrigger(0.01)
func RapidTrigger(sensitivity float64) *RapidTriggerBlock {
	return &RapidTriggerBlock{
		sensitivity: sensitivity,
	}
}

func (b *RapidTriggerBlock) Process(s sensorflow.State) sensorflow.State {
	// Инициализация якоря первым значением
	if !b.hasValue {
		b.anchor = s.Value
		b.hasValue = true
		s.IsPressed = false
		return s
	}

	if b.isPressed {
		// Состояние: НАЖАТО
		// Мы следим за тем, насколько глубоко ушел палец (обновляем максимум).
		// Если палец поднимается вверх (значение падает) относительно максимума — сбрасываем.

		if s.Value > b.anchor {
			// Палец идет глубже — "тянем" якорь вниз за собой
			b.anchor = s.Value
		} else if s.Value < b.anchor-b.sensitivity {
			// Палец поднялся достаточно высоко от нижней точки — ОТПУСКАЕМ
			b.isPressed = false
			s.JustReleased = true
			b.anchor = s.Value // Теперь якорь следит за минимумом (точкой возврата)
		}

	} else {
		// Состояние: ОТПУЩЕНО
		// Мы следим за тем, насколько высоко поднялся палец (обновляем минимум).
		// Если палец опускается вниз (значение растет) относительно минимума — нажимаем.

		if s.Value < b.anchor {
			// Палец идет выше — "тянем" якорь вверх за собой
			b.anchor = s.Value
		} else if s.Value > b.anchor+b.sensitivity {
			// Палец опустился достаточно глубоко от верхней точки — НАЖИМАЕМ
			b.isPressed = true
			s.JustPressed = true
			b.anchor = s.Value // Теперь якорь следит за максимумом (глубиной нажатия)
		}
	}

	s.IsPressed = b.isPressed
	return s
}
