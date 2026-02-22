package sensorflow

import "time"

// State представляет собой мгновенный снимок состояния датчика.
// Этот объект передается по цепочке блоков, изменяясь на каждом шаге.
type State struct {
	Raw       int     // Исходное "грязное" значение (обычно 0-16384)
	Value     float64 // Текущее нормализованное значение (обычно 0.0 - 1.0)
	Timestamp int64   // Время снятия показаний (Unix Nano)

	// Флаги событий и логики
	IsPressed    bool    // Находится ли датчик в состоянии "Нажато" (логический уровень)
	JustPressed  bool    // Событие: переход из False в True в этом тике
	JustReleased bool    // Событие: переход из True в False в этом тике
	Velocity     float64 // Скорость нажатия (0.0 - 1.0), вычисляется блоком Kinematics
	Changed      bool    // Флаг: изменилось ли значение Value по сравнению с прошлым тиком
}

// Block — это интерфейс любого обработчика в цепочке.
// Он принимает состояние и возвращает модифицированное состояние.
type Block interface {
	Process(s State) State
}

// Pipeline — это цепочка блоков обработки.
type Pipeline struct {
	blocks []Block
}

// New создает новый пайплайн с заданным набором блоков.
func New(blocks ...Block) *Pipeline {
	return &Pipeline{
		blocks: blocks,
	}
}

// Process прогоняет сырое значение через все блоки.
func (p *Pipeline) Process(raw int) State {
	// Инициализируем начальное состояние
	state := State{
		Raw:       raw,
		Value:     float64(raw), // По умолчанию Value равно Raw
		Timestamp: time.Now().UnixNano(),
	}

	// Прогоняем через цепочку
	for _, block := range p.blocks {
		state = block.Process(state)
	}

	return state
}
