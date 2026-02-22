package main

import (
	"fmt"
	"time"

	"github.com/ramainen/sensorflow"
	"github.com/ramainen/sensorflow/blocks"
)

// SynthControls — это структура, описывающая все физические органы управления синтезатора.
// В реальном приложении этот объект живет все время работы программы.
type SynthControls struct {
	// 8 энкодеров (крутилок): Value 0.0-1.0
	Knobs [8]*sensorflow.Pipeline

	// 8 пэдов: Value 0.0-1.0 + Velocity
	Pads [8]*sensorflow.Pipeline

	// 88 клавиш: сложная физика с Velocity и триггерами
	Keys [88]*sensorflow.Pipeline
}

// NewSynthControls инициализирует все пайплайны.
// Это "фабрика", которая создает сотни независимых процессоров сигналов.
func NewSynthControls() *SynthControls {
	synth := &SynthControls{}

	// --- 1. Настройка Крутилок (Knobs) ---
	// Простая логика: убрать шум и нормализовать
	knobConfig := []sensorflow.Block{
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		blocks.Hysteresis(0.005), // Фильтр 0.5% (чтобы цифры не дрожали)
	}

	for i := 0; i < 8; i++ {
		// ВАЖНО: New создает новый экземпляр памяти для каждого канала
		synth.Knobs[i] = sensorflow.New(knobConfig...)
	}

	// --- 2. Настройка Клавиш (Keys) ---
	// Сложная логика: кривые, физика молоточка, замер скорости
	keyConfig := []sensorflow.Block{
		blocks.Clamp(100, 15000),         // Отсекаем мертвые зоны железа
		blocks.Normalize(100, 15000),     // 0..1
		blocks.Curve(blocks.EaseOutQuad), // Экспонента (ощущение "тяжести")
		blocks.Kinematics(blocks.KeyPhysics{
			ActivationPoint: 0.5, // Срабатывает на середине хода
			ResetPoint:      0.4, // Отпускает чуть ниже (гистерезис)
			VelocityStart:   0.1, // Начинаем замерять скорость почти сразу
		}),
	}

	for i := 0; i < 88; i++ {
		synth.Keys[i] = sensorflow.New(keyConfig...)
	}

	return synth
}

// HandleIncomingData эмулирует прием данных из шины (USB/Serial/SPI).
// sensorType: 0=Knob, 1=Key (для простоты примера)
// index: номер датчика
// rawValue: сырое значение
func (s *SynthControls) HandleIncomingData(sensorType int, index int, rawValue int) {

	switch sensorType {
	case 0: // Knobs
		if index >= len(s.Knobs) {
			return
		}

		state := s.Knobs[index].Process(rawValue)

		// Для крутилок нам важно только изменение значения
		if state.Changed {
			fmt.Printf("[Knob #%d] %.2f\n", index, state.Value)
			// SendToEngine(ParamCutoff, state.Value)
		}

	case 1: // Keys
		if index >= len(s.Keys) {
			return
		}

		state := s.Keys[index].Process(rawValue)

		// Для клавиш важны события (Events)
		if state.JustPressed {
			fmt.Printf("🎹 Key #%d ON  | Vel: %.2f\n", index, state.Velocity)
			// SoundEngine.NoteOn(index, state.Velocity)
		}
		if state.JustReleased {
			fmt.Printf("🔇 Key #%d OFF\n", index)
			// SoundEngine.NoteOff(index)
		}
	}
}

func main() {
	fmt.Println("=== SensorFlow Architecture Demo ===")

	// 1. Инициализация всей "грядки" датчиков
	synth := NewSynthControls()
	fmt.Println("Hardware initialized: 8 Knobs, 8 Pads, 88 Keys active.")

	// 2. Эмуляция потока данных
	fmt.Println("\n--- Simulation Start ---")

	// Сценарий 1: Пользователь крутит ручку #3
	fmt.Println("\n> User rotates Knob 3:")
	synth.HandleIncomingData(0, 3, 0)     // min
	synth.HandleIncomingData(0, 3, 50)    // шум (игнор)
	synth.HandleIncomingData(0, 3, 8000)  // поворот
	synth.HandleIncomingData(0, 3, 16384) // max

	// Сценарий 2: Пользователь резко нажимает клавишу #42 (Ля первой октавы)
	fmt.Println("\n> User strikes Key 42:")
	// Эмулируем задержку во времени для расчета Velocity

	// Касание
	synth.HandleIncomingData(1, 42, 200)
	time.Sleep(2 * time.Millisecond)

	// Полхода
	synth.HandleIncomingData(1, 42, 8000)
	time.Sleep(5 * time.Millisecond) // Быстрый удар!

	// Дно (нажатие)
	synth.HandleIncomingData(1, 42, 16000)

	// Сценарий 3: Медленное отпускание клавиши
	fmt.Println("\n> User releases Key 42:")
	time.Sleep(100 * time.Millisecond)
	synth.HandleIncomingData(1, 42, 10000) // Еще держим
	synth.HandleIncomingData(1, 42, 6000)  // Точка сброса (ResetPoint)
	synth.HandleIncomingData(1, 42, 0)     // Полностью отпустили
}
