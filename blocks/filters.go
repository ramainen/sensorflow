package blocks

import (
	"math"
	"sort"

	"github.com/ramainen/sensorflow"
)

// --- Hysteresis ---

type HysteresisBlock struct {
	threshold float64
	lastValue float64
	firstRun  bool
}

// Hysteresis обновляет значение только если изменение превысило порог.
func Hysteresis(threshold float64) *HysteresisBlock {
	return &HysteresisBlock{
		threshold: threshold,
		firstRun:  true,
	}
}

func (b *HysteresisBlock) Process(s sensorflow.State) sensorflow.State {
	if b.firstRun {
		b.lastValue = s.Value
		b.firstRun = false
		s.Changed = true
		return s
	}

	delta := math.Abs(s.Value - b.lastValue)

	if delta > b.threshold {
		b.lastValue = s.Value
		s.Changed = true
	} else {
		s.Value = b.lastValue
		s.Changed = false
	}
	return s
}

// --- Sliding Window (Moving Average) ---

type SlidingWindowBlock struct {
	size   int
	buffer []float64
	head   int
	filled bool
	sum    float64
}

// SlidingWindow сглаживает сигнал методом скользящего среднего.
// size - количество семплов для усреднения.
// Добавляет латенси, но делает сигнал очень плавным.
func SlidingWindow(size int) *SlidingWindowBlock {
	return &SlidingWindowBlock{
		size:   size,
		buffer: make([]float64, size),
	}
}

func (b *SlidingWindowBlock) Process(s sensorflow.State) sensorflow.State {
	// Вычитаем старое значение, которое сейчас перезапишем
	b.sum -= b.buffer[b.head]

	// Записываем новое
	b.buffer[b.head] = s.Value
	b.sum += s.Value

	// Двигаем индекс
	b.head++
	if b.head >= b.size {
		b.head = 0
		b.filled = true
	}

	// Считаем среднее
	count := b.size
	if !b.filled {
		count = b.head // Пока буфер не полон, делим на реальное число элементов
	}

	if count > 0 {
		s.Value = b.sum / float64(count)
	}

	return s
}

// --- Jitter Filter (Bitmask) ---

type JitterFilterBlock struct {
	mask int
}

// JitterFilter обнуляет младшие биты в сыром значении (Raw).
// bits - количество бит, которые считаются шумом (например, 2 или 3).
// ВАЖНО: Должен стоять в начале цепочки, пока Value еще близко к Raw.
func JitterFilter(bits int) *JitterFilterBlock {
	// Пример: bits=2 -> mask = ...111100
	return &JitterFilterBlock{
		mask: ^((1 << bits) - 1),
	}
}

func (b *JitterFilterBlock) Process(s sensorflow.State) sensorflow.State {
	// Применяем маску к integer значению
	val := int(s.Value)
	val = val & b.mask
	s.Value = float64(val)
	return s
}

// --- Median Filter (Spike Killer) ---

type MedianFilterBlock struct {
	size   int
	buffer []float64
	head   int
}

// MedianFilter убирает случайные выбросы (spikes), выбирая медианное значение из окна.
// Отлично подходит как самый первый фильтр перед любой математикой.
// size - размер окна (обычно 3 или 5). Нечетные числа работают лучше.
func MedianFilter(size int) *MedianFilterBlock {
	if size < 3 {
		size = 3
	}
	return &MedianFilterBlock{
		size:   size,
		buffer: make([]float64, size), // Заполнен нулями по умолчанию
	}
}

func (b *MedianFilterBlock) Process(s sensorflow.State) sensorflow.State {
	// Записываем в циклический буфер
	b.buffer[b.head] = s.Value
	b.head = (b.head + 1) % b.size

	// Создаем копию для сортировки, чтобы не ломать порядок в основном буфере
	// (Для малых окон типа 3-5 это очень быстро и не нагружает GC, т.к. стек)
	sorted := make([]float64, b.size)
	copy(sorted, b.buffer)
	sort.Float64s(sorted)

	// Берем середину
	s.Value = sorted[b.size/2]
	return s
}

// --- One Euro Filter (Adaptive) ---

type OneEuroFilterBlock struct {
	minCutoff float64 // Минимальная частота среза (для покоя)
	beta      float64 // Коэффициент скорости (для движения)
	dCutoff   float64 // Частота среза для вычисления скорости

	lastValue float64
	lastRate  float64
	lastTime  int64
	firstRun  bool
}

// OneEuroFilter — адаптивный фильтр, который убирает дрожание в покое,
// но мгновенно реагирует на быстрые движения.
// minCutoff: 1.0 (чем меньше, тем плавнее в покое)
// beta: 0.007 (чем больше, тем отзывчивее на скорости)
func OneEuroFilter(minCutoff, beta float64) *OneEuroFilterBlock {
	return &OneEuroFilterBlock{
		minCutoff: minCutoff,
		beta:      beta,
		dCutoff:   1.0, // Стандартное значение для фильтрации производной
		firstRun:  true,
	}
}

func (b *OneEuroFilterBlock) Process(s sensorflow.State) sensorflow.State {
	t := s.Timestamp

	if b.firstRun {
		b.lastValue = s.Value
		b.lastRate = 0
		b.lastTime = t
		b.firstRun = false
		return s
	}

	// Вычисляем dt в секундах
	dt := float64(t-b.lastTime) / 1_000_000_000.0 // наносекунды -> секунды
	if dt <= 0 {
		return s // Защита от дублей времени
	}

	// Алгоритм фильтрации
	// 1. Вычисляем скорость изменения (dx/dt)
	dx := (s.Value - b.lastValue) / dt

	// 2. Фильтруем саму скорость (чтобы не дергалась)
	alphaD := alpha(b.dCutoff, dt)
	edx := lerp(b.lastRate, dx, alphaD)

	// 3. Используем скорость для вычисления частоты среза основного сигнала
	// Если скорость большая -> cutoff растет -> фильтр пропускает всё (низкая латенси)
	// Если скорость 0 -> cutoff = minCutoff -> сильная фильтрация (нет дрожания)
	cutoff := b.minCutoff + b.beta*math.Abs(edx)

	// 4. Фильтруем основное значение
	alphaX := alpha(cutoff, dt)
	filteredVal := lerp(b.lastValue, s.Value, alphaX)

	// Сохраняем состояние
	b.lastValue = filteredVal
	b.lastRate = edx
	b.lastTime = t

	s.Value = filteredVal
	return s
}

// Вспомогательные функции для 1 Euro
func alpha(cutoff, dt float64) float64 {
	tau := 1.0 / (2.0 * math.Pi * cutoff)
	return 1.0 / (1.0 + tau/dt)
}

func lerp(a, b, f float64) float64 {
	return a + f*(b-a)
}
