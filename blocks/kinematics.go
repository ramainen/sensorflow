package blocks

import "github.com/ramainen/sensorflow"

type KeyPhysics struct {
	ActivationPoint float64 // Точка срабатывания (0.0-1.0)
	ResetPoint      float64 // Точка отпускания (обычно ниже Activation)
	VelocityStart   float64 // Точка начала замера времени удара
}

// DefaultPiano — стандартный пресет для взвешенной клавиатуры.
var DefaultPiano = KeyPhysics{
	ActivationPoint: 0.5,
	ResetPoint:      0.45,
	VelocityStart:   0.15,
}

type KinematicsBlock struct {
	cfg KeyPhysics

	isPressed     bool
	velocityStart int64
}

func Kinematics(cfg KeyPhysics) *KinematicsBlock {
	return &KinematicsBlock{cfg: cfg}
}

func (b *KinematicsBlock) Process(s sensorflow.State) sensorflow.State {
	// 1. Логика Velocity
	if s.Value >= b.cfg.VelocityStart && b.velocityStart == 0 && !b.isPressed {
		b.velocityStart = s.Timestamp
	}
	if s.Value < b.cfg.VelocityStart {
		b.velocityStart = 0
	}

	// 2. Логика Schmitt Trigger для нажатия
	if !b.isPressed {
		if s.Value >= b.cfg.ActivationPoint {
			b.isPressed = true
			s.IsPressed = true
			s.JustPressed = true

			if b.velocityStart != 0 {
				delta := s.Timestamp - b.velocityStart
				ms := float64(delta) / 1_000_000.0

				// 10мс = макс (1.0), 200мс = мин (0.0)
				vel := 1.0 - (ms-10.0)/190.0

				if vel > 1.0 {
					vel = 1.0
				}
				if vel < 0.01 {
					vel = 0.01
				}
				s.Velocity = vel
			} else {
				s.Velocity = 0.5
			}
		}
	} else {
		if s.Value <= b.cfg.ResetPoint {
			b.isPressed = false
			s.IsPressed = false
			s.JustReleased = true
			b.velocityStart = 0
		} else {
			s.IsPressed = true
		}
	}

	return s
}
