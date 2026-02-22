package sensorflow_test

import (
	"testing"

	"github.com/ramainen/sensorflow"
	"github.com/ramainen/sensorflow/blocks"
)

func TestPipeline_BasicKnob(t *testing.T) {
	// Сценарий: Потенциометр с шумом
	knob := sensorflow.New(
		blocks.Clamp(0, 100),
		blocks.Normalize(0, 100), // 0-100 -> 0.0-1.0
		blocks.Hysteresis(0.05),  // Порог 5%
	)

	tests := []struct {
		input    int
		expected float64
	}{
		{0, 0.0},   // Старт
		{2, 0.0},   // Шум (2%) - должно остаться 0.0
		{4, 0.0},   // Шум (4%) - все еще меньше порога 5%
		{10, 0.1},  // Реальный сдвиг (10%) - должно стать 0.1
		{12, 0.1},  // Шум вокруг 10 - должно остаться 0.1
		{105, 1.0}, // Clamp работает (больше 100)
	}

	for _, tt := range tests {
		state := knob.Process(tt.input)
		if state.Value != tt.expected {
			t.Errorf("Input %d: expected %.2f, got %.2f", tt.input, tt.expected, state.Value)
		}
	}
}

func TestPipeline_KeyEvents(t *testing.T) {
	// Сценарий: Клавиша с гистерезисом включения
	key := sensorflow.New(
		blocks.Normalize(0, 1000),
		blocks.Kinematics(blocks.KeyPhysics{
			ActivationPoint: 0.8, // Вкл на 800
			ResetPoint:      0.5, // Выкл на 500
			VelocityStart:   0.1,
		}),
	)

	// 1. Медленно нажимаем
	s1 := key.Process(100)
	if s1.IsPressed {
		t.Error("Should not be pressed at 100")
	}

	s2 := key.Process(700)
	if s2.IsPressed {
		t.Error("Should not be pressed at 700 (Threshold 800)")
	}

	s3 := key.Process(850)
	if !s3.JustPressed {
		t.Error("Should trigger JustPressed at 850")
	}
	if !s3.IsPressed {
		t.Error("Should be IsPressed at 850")
	}

	// 2. Отпускаем, но не до конца (эффект дребезга или неполного отпускания)
	s4 := key.Process(600)
	if !s4.IsPressed {
		t.Error("Should stay pressed at 600 (Reset point is 500)")
	}
	if s4.JustReleased {
		t.Error("Should NOT trigger JustReleased at 600")
	}

	// 3. Отпускаем полностью
	s5 := key.Process(400)
	if !s5.JustReleased {
		t.Error("Should trigger JustReleased at 400")
	}
	if s5.IsPressed {
		t.Error("Should not be pressed at 400")
	}
}
