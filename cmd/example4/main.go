package main

import (
	"bufio"
	"fmt"
	"image/color"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	midi "gitlab.com/gomidi/midi/v2"
	_ "gitlab.com/gomidi/midi/v2/drivers/rtmididrv"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"github.com/ramainen/sensorflow"
	"github.com/ramainen/sensorflow/blocks"
	"go.bug.st/serial"
)

const (
	numButtons   = 64
	gridSize     = 8
	cellSize     = 72 // размер квадрата
	cellPad      = 8  // отступ между квадратами
	marginLeft   = 30
	marginTop    = 50
	screenWidth  = gridSize*(cellSize+cellPad) + marginLeft*2
	screenHeight = gridSize*(cellSize+cellPad) + marginTop + 40

	comPort  = "COM19"
	baudRate = 921600
)

const (
	peakHoldTicks = 40      // задержка на вершине (~0.67 сек при 60fps) перед началом падения
	peakGravity   = 0.00035 // ускорение падения (прибавляется к скорости каждый тик)
)

// Порог нажатия для MIDI Note ON/OFF
const midiNoteThreshold = 0.03

// Базовая нота для кнопки 0 (C2 = MIDI 36, как на Ableton Push/Launchpad)
const midiBaseNote = 36

var (
	buttonValues  [numButtons]float64 // 0.0–1.0 (нормализованное, плавное)
	peakValues    [numButtons]float64 // пиковые значения для falling peak indicator
	peakHold      [numButtons]int     // счётчик тиков удержания пика
	peakVelocity  [numButtons]float64 // текущая скорость падения (нарастает как гравитация)
	buttonPressed [numButtons]bool    // текущее состояние Note ON для каждой кнопки
	pipelines     [numButtons]*sensorflow.Pipeline
	valueMutex    sync.RWMutex

	midiSend func(msg midi.Message) error // функция отправки MIDI
	midiMu   sync.Mutex                   // защита midiSend

	fontFaceSmall *text.GoTextFace
)

// Инициализация MIDI — ищем loopMIDI порт, при отсутствии берём первый доступный
func initMIDI() {
	outs := midi.GetOutPorts()
	if len(outs) == 0 {
		log.Println("MIDI: нет доступных выходных портов")
		return
	}

	log.Println("MIDI: доступные выходные порты:")
	chosenIdx := 0
	for i, out := range outs {
		log.Printf("  - %s", out.String())
		name := strings.ToLower(out.String())
		if strings.Contains(name, "loopmidi") || strings.Contains(name, "loop midi") {
			chosenIdx = i
		}
	}

	chosen := outs[chosenIdx]
	send, err := midi.SendTo(chosen)
	if err != nil {
		log.Printf("MIDI: ошибка подключения к %s: %v", chosen.String(), err)
		return
	}
	midiMu.Lock()
	midiSend = send
	midiMu.Unlock()
	log.Printf("MIDI: подключён к \"%s\"", chosen.String())
}

// Отправляем MIDI сообщение (потокобезопасно)
func sendMIDI(msg midi.Message) {
	midiMu.Lock()
	fn := midiSend
	midiMu.Unlock()
	if fn == nil {
		return
	}
	if err := fn(msg); err != nil {
		log.Printf("MIDI send error: %v", err)
	}
}

// Инициализация пайплайнов для каждой кнопки
func initPipelines() {
	for i := 0; i < numButtons; i++ {
		pipelines[i] = sensorflow.New(
			//	blocks.MedianFilter(5), // убиваем одиночные спайки от датчиков Холла
			blocks.Clamp(0, 16383),
			blocks.Normalize(0, 16383),
			blocks.DeadZone(0.1, 0.1),
			blocks.Hysteresis(0.02), // убираем мелкий дребезг
		)
	}
}

// Интерполяция цвета по t (0.0–1.0)
func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

// Рисуем одну кнопку как вертикальный градиент-заполнение
func drawButton(screen *ebiten.Image, col, row int, value, peak float64) {
	x := float32(marginLeft + col*(cellSize+cellPad))
	// Инвертируем по вертикали: row=0 (кнопки 0-7) физически внизу → рисуем снизу
	y := float32(marginTop + (gridSize-1-row)*(cellSize+cellPad))
	w := float32(cellSize)
	h := float32(cellSize)

	// Цвета
	bgColor := color.RGBA{22, 22, 38, 255}        // тёмный фон квадрата
	colorLow := color.RGBA{25, 60, 130, 255}      // синий (слабое нажатие)
	colorMid := color.RGBA{50, 150, 230, 255}     // голубой (среднее)
	colorHigh := color.RGBA{130, 230, 255, 255}   // светло-голубой (сильное)
	borderIdle := color.RGBA{45, 45, 75, 255}     // рамка в покое
	borderActive := color.RGBA{80, 180, 255, 255} // рамка при нажатии

	// Фон квадрата
	vector.DrawFilledRect(screen, x, y, w, h, bgColor, true)

	// Заполнение снизу вверх (процент нажатия), горизонтальными полосками — градиент
	fillHeight := h * float32(value)
	if fillHeight > h {
		fillHeight = h
	}

	const strips = 32
	if fillHeight > 0 {
		stripH := fillHeight / strips
		for s := 0; s < strips; s++ {
			// t=0 внизу, t=1 вверху заполненной части
			t := float64(s) / float64(strips-1)

			// Цвет полоски: интерполируем low→mid→high
			var stripColor color.RGBA
			if t < 0.5 {
				stripColor = lerpColor(colorLow, colorMid, t*2)
			} else {
				stripColor = lerpColor(colorMid, colorHigh, (t-0.5)*2)
			}
			// Яркость зависит от общего value (чем сильнее нажато — тем ярче)
			brightness := 0.3 + value*0.7
			stripColor.R = uint8(math.Min(255, float64(stripColor.R)*brightness))
			stripColor.G = uint8(math.Min(255, float64(stripColor.G)*brightness))
			stripColor.B = uint8(math.Min(255, float64(stripColor.B)*brightness))

			// Рисуем снизу вверх
			sy := y + h - fillHeight + float32(s)*stripH
			vector.DrawFilledRect(screen, x, sy, w, stripH+1, stripColor, true)
		}
	}

	// Peak hold линия — падающая горизонтальная полоса
	if peak > 0.01 {
		peakY := y + h - float32(peak)*h - 2
		if peakY < y {
			peakY = y
		}
		// Цвет линии: яркий белый с синеватым оттенком
		peakLineColor := color.RGBA{220, 240, 255, 230}
		vector.DrawFilledRect(screen, x+1, peakY, w-2, 3, peakLineColor, true)
	}

	// Рамка квадрата
	borderColor := borderIdle
	if value > 0.05 {
		borderColor = lerpColor(borderIdle, borderActive, math.Min(1.0, value*3))
	}
	vector.StrokeRect(screen, x, y, w, h, 1.5, borderColor, true)

	// Номер кнопки (маленький текст в верхнем левом углу)
	if fontFaceSmall != nil {
		idx := row*gridSize + col
		label := fmt.Sprintf("%d", idx)
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(x)+3, float64(y)+1)
		labelAlpha := uint8(60)
		if value > 0.05 {
			labelAlpha = 180
		}
		op.ColorScale.ScaleWithColor(color.RGBA{200, 200, 220, labelAlpha})
		text.Draw(screen, label, fontFaceSmall, op)

		// Процент нажатия (по центру внизу квадрата) если нажато
		if value > 0.02 {
			pct := fmt.Sprintf("%d%%", int(math.Round(value*100)))
			op2 := &text.DrawOptions{}
			op2.GeoM.Translate(float64(x)+float64(w)/2-12, float64(y)+float64(h)-15)
			op2.ColorScale.ScaleWithColor(color.RGBA{220, 240, 255, 220})
			text.Draw(screen, pct, fontFaceSmall, op2)
		}
	}
}

type Game struct{}

func (g *Game) Update() error {
	// Обновляем пики и MIDI события
	valueMutex.Lock()

	// Собираем MIDI события без отправки внутри лока
	type midiEvent struct {
		noteOn bool
		note   uint8
		vel    uint8
	}
	var events []midiEvent

	for i := 0; i < numButtons; i++ {
		val := buttonValues[i]

		// Peak hold логика
		if val >= peakValues[i] {
			peakValues[i] = val
			peakHold[i] = peakHoldTicks
			peakVelocity[i] = 0
		} else {
			if peakHold[i] > 0 {
				peakHold[i]--
			} else {
				peakVelocity[i] += peakGravity
				peakValues[i] -= peakVelocity[i]
				if peakValues[i] < 0 {
					peakValues[i] = 0
					peakVelocity[i] = 0
				}
			}
		}

		// MIDI Note ON/OFF логика
		note := uint8(midiBaseNote + i)
		if !buttonPressed[i] && val >= midiNoteThreshold {
			// Новое нажатие → Note ON
			vel := uint8(val * 127)
			if vel < 1 {
				vel = 1
			}
			buttonPressed[i] = true
			events = append(events, midiEvent{noteOn: true, note: note, vel: vel})
		} else if buttonPressed[i] && val < midiNoteThreshold {
			// Отпускание → Note OFF
			buttonPressed[i] = false
			events = append(events, midiEvent{noteOn: false, note: note, vel: 0})
		}
	}
	valueMutex.Unlock()

	// Отправляем MIDI события вне мьютекса
	for _, e := range events {
		if e.noteOn {
			sendMIDI(midi.NoteOn(0, e.note, e.vel))
		} else {
			sendMIDI(midi.NoteOff(0, e.note))
		}
	}

	return nil
}

func (g *Game) Draw(screen *ebiten.Image) {
	// Читаем значения безопасно
	valueMutex.RLock()
	var vals [numButtons]float64
	var peaks [numButtons]float64
	copy(vals[:], buttonValues[:])
	copy(peaks[:], peakValues[:])
	valueMutex.RUnlock()

	// Фон
	screen.Fill(color.RGBA{18, 18, 30, 255})

	// Заголовок
	if fontFaceSmall != nil {
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(marginLeft), 20)
		op.ColorScale.ScaleWithColor(color.RGBA{180, 200, 255, 255})
		text.Draw(screen, "SensorFlow — 64 Button Pad (Hall Matrix, CC14 pressure)", fontFaceSmall, op)
	}

	// Рисуем 8x8 сетку кнопок
	for row := 0; row < gridSize; row++ {
		for col := 0; col < gridSize; col++ {
			idx := row*gridSize + col
			drawButton(screen, col, row, vals[idx], peaks[idx])
		}
	}
}

func (g *Game) Layout(outsideWidth, outsideHeight int) (int, int) {
	return screenWidth, screenHeight
}

// Чтение данных с COM порта
func readSerialData() {
	mode := &serial.Mode{
		BaudRate: baudRate,
	}
	port, err := serial.Open(comPort, mode)
	if err != nil {
		log.Printf("Ошибка открытия COM порта %s: %v", comPort, err)
		log.Println("Программа работает без железа. Данных с устройства нет.")
		return
	}
	defer port.Close()

	log.Printf("COM порт %s открыт успешно", comPort)

	scanner := bufio.NewScanner(port)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		parseBatchLine(line)
	}

	if err := scanner.Err(); err != nil {
		log.Printf("Ошибка чтения COM порта: %v", err)
	}
}

// parseBatchLine парсит строку батч-протокола SuperSynth V4:
//
//	"B <chan>:<cc>:<value> <chan>:<cc>:<value> ..."
//
// Кнопки Hall-матрицы: chan=1..2, cc=0..31
//
//	sourceId = (chan-1)*32 + cc  → 0..63
//
// Остальные события (энкодеры, push-оси: cc >= 32) — игнорируются.
func parseBatchLine(line string) {
	// Ожидаем строки вида "B ..."
	if !strings.HasPrefix(line, "B ") {
		return
	}

	events := strings.Fields(line[2:]) // убираем "B " и разбиваем по пробелу

	valueMutex.Lock()
	defer valueMutex.Unlock()

	for _, evt := range events {
		fields := strings.Split(evt, ":")
		if len(fields) != 3 {
			continue
		}

		ch, err1 := strconv.Atoi(fields[0])
		cc, err2 := strconv.Atoi(fields[1])
		val, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}

		// Только кнопки Hall-матрицы: chan 1 или 2, cc 0..31
		if (ch != 1 && ch != 2) || cc < 0 || cc > 31 {
			continue
		}

		globalIndex := (ch-1)*32 + cc
		if globalIndex < 0 || globalIndex >= numButtons {
			continue
		}

		state := pipelines[globalIndex].Process(val)
		buttonValues[globalIndex] = state.Value
	}
}

func loadFont() {
	paths := []string{
		"IBMPlexMono-Medium.ttf",
		"../example3/IBMPlexMono-Medium.ttf",
		"cmd/example3/IBMPlexMono-Medium.ttf",
	}

	for _, fontPath := range paths {
		fontFile, err := os.Open(fontPath)
		if err != nil {
			continue
		}
		defer fontFile.Close()

		face, err := text.NewGoTextFaceSource(fontFile)
		if err != nil {
			log.Printf("Ошибка создания шрифта %s: %v", fontPath, err)
			continue
		}

		fontFaceSmall = &text.GoTextFace{
			Source: face,
			Size:   11,
		}
		log.Printf("Шрифт загружен: %s", fontPath)
		return
	}
	log.Println("Шрифт не найден — текст будет без него")
}

func main() {
	initPipelines()
	initMIDI()
	loadFont()

	go readSerialData()

	ebiten.SetWindowSize(screenWidth, screenHeight)
	ebiten.SetWindowTitle("SensorFlow — 64 Pad Button Grid")
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)

	if err := ebiten.RunGame(&Game{}); err != nil {
		log.Fatal(err)
	}
}
