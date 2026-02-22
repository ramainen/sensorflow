package main

import (
	"fmt"
	"time"

	"github.com/ramainen/sensorflow"
	"github.com/ramainen/sensorflow/blocks"
)

func main() {
	fmt.Println("--- SensorFlow Demo ---")

	// Создаем пайплайн для клавиши пианино
	// Вход: 0-16384 (14 бит)
	key := sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(100, 16000),     // Немного обрезаем края аппаратно
		blocks.DeadZone(0.05, 0.05),      // Мертвые зоны 5%
		blocks.Curve(blocks.EaseOutQuad), // Кривая отклика
		blocks.Kinematics(blocks.KeyPhysics{
			ActivationPoint: 0.7, // Срабатывает на 70%
			ResetPoint:      0.6, // Отпускает на 60%
			VelocityStart:   0.2, // Замер скорости с 20%
		}),
	)

	// Эмулируем данные во времени
	inputs := []int{
		0, 50, 100, // Шум в начале
		2000, 4000, 8000, 12000, 16000, // Резкий удар
		16000, 16000, // Удержание
		10000, 9000, 5000, 0, // Отпускание
	}

	for _, val := range inputs {
		time.Sleep(10 * time.Millisecond) // Эмуляция времени цикла

		state := key.Process(val)

		// Вывод
		if state.JustPressed {
			fmt.Printf("🎹 NOTE ON!  (Vel: %.2f)\n", state.Velocity)
		} else if state.JustReleased {
			fmt.Println("🔇 NOTE OFF")
		} else {
			fmt.Printf("Raw: %5d -> %.2f\n", val, state.Value)
		}
	}
}
