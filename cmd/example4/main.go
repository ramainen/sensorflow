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
	"sync/atomic"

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
	marginTop    = 96 // увеличен для панели Serial Stats
	screenWidth  = gridSize*(cellSize+cellPad) + marginLeft*2
	screenHeight = gridSize*(cellSize+cellPad) + marginTop + 40

	comPort  = "COM20"
	baudRate = 921600
)

const (
	peakHoldTicks = 40        // задержка на вершине (~0.67 сек при 60fps) перед началом падения
	peakGravity   = 0.0000035 // ускорение падения (прибавляется к скорости каждый тик)
)

// Порог нажатия для MIDI Note ON/OFF
const midiNoteThreshold = 0.03

// Базовая нота для кнопки 0 (C2 = MIDI 36, как на Ableton Push/Launchpad)
const midiBaseNote = 36

// Максимальная пропускная способность канала в байтах/сек
// 921600 baud / 10 бит на байт (1 старт + 8 данных + 1 стоп) = 92 160 байт/сек
const serialCapacityBps = float64(baudRate) / 10.0

// midiEvent — событие MIDI из serial-потока
type midiEvent struct {
	noteOn bool
	note   uint8
	vel    uint8
}

var (
	buttonValues    [numButtons]float64 // 0.0–1.0 (нормализованное, плавное)
	buttonIsPressed [numButtons]bool    // IsPressed из Kinematics (визуал и MIDI)
	buttonVelocity  [numButtons]uint8   // последний velocity нажатия (0-127)
	peakValues      [numButtons]float64 // пиковые значения для falling peak indicator
	peakHold        [numButtons]int     // счётчик тиков удержания пика
	peakVelocity    [numButtons]float64 // текущая скорость падения (нарастает как гравитация)
	pipelines       [numButtons]*sensorflow.Pipeline
	valueMutex      sync.RWMutex

	// Очередь MIDI-событий из serial-потока (заполняется в parseBatchLine)
	midiQueue   []midiEvent
	midiQueueMu sync.Mutex

	midiSend func(msg midi.Message) error // функция отправки MIDI
	midiMu   sync.Mutex                   // защита midiSend

	fontFaceSmall *text.GoTextFace

	// --- Атомарные счётчики Serial (накопленные с последнего сброса) ---
	atomicBytes  atomic.Int64 // входящих байт
	atomicLines  atomic.Int64 // строк/пакетов
	atomicEvents atomic.Int64 // событий кнопок

	// --- Текущие рассчитанные метрики (обновляются раз в секунду) ---
	statsMu           sync.Mutex
	statsBytesPerSec  float64
	statsLinesPerSec  float64
	statsEventsPerSec float64
	statsAvgPerLine   float64
	statsLoadPct      float64
	statsPeakLoadPct  float64
	statsTickAcc      int // счётчик тиков для сброса раз в секунду (~60)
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
			blocks.Clamp(0, 16383),
			blocks.Normalize(0, 16383),

			blocks.DeadZone(0.05, 0.05),
			blocks.Hysteresis(0.01), // убираем мелкий дребезг
			blocks.Kinematics(blocks.KeyPhysics{
				ActivationPoint: 0.45, // срабатывание ~45% хода
				ResetPoint:      0.30, // отпускание ~30% (гистерезис)
				VelocityStart:   0.05, // замер с 5% хода
			}),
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
// pressed — кнопка активна (IsPressed из Kinematics), velocity — последний velocity (0-127)
func drawButton(screen *ebiten.Image, col, row int, value, peak float64, pressed bool, velocity uint8) {
	x := float32(marginLeft + col*(cellSize+cellPad))
	// Инвертируем по вертикали: row=0 (кнопки 0-7) физически внизу → рисуем снизу
	y := float32(marginTop + (gridSize-1-row)*(cellSize+cellPad))
	w := float32(cellSize)
	h := float32(cellSize)

	// Цвета заливки
	bgColor := color.RGBA{22, 22, 38, 255}      // тёмный фон квадрата
	colorLow := color.RGBA{25, 60, 130, 255}    // синий (слабое нажатие)
	colorMid := color.RGBA{50, 150, 230, 255}   // голубой (среднее)
	colorHigh := color.RGBA{130, 230, 255, 255} // светло-голубой (сильное)

	// Цвета рамки
	borderIdle := color.RGBA{45, 45, 75, 255}     // рамка в покое
	borderActive := color.RGBA{80, 180, 255, 255} // рамка при аналоговом нажатии
	borderPressed := color.RGBA{60, 220, 80, 255} // зелёная рамка — MIDI Note ON активен
	innerPressed := color.RGBA{20, 60, 25, 200}   // тёмно-зелёный фон вставки при Note ON

	// Фон квадрата
	vector.DrawFilledRect(screen, x, y, w, h, bgColor, true)

	// Если Note ON активен — зелёный внутренний фон (тонкий слой поверх bg, под заливкой)
	if pressed {
		const inset = float32(3)
		vector.DrawFilledRect(screen, x+inset, y+inset, w-inset*2, h-inset*2, innerPressed, true)
	}

	// Заполнение снизу вверх (аналоговый уровень давления), горизонтальными полосками — градиент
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
			// Яркость зависит от общего value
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
		peakLineColor := color.RGBA{220, 240, 255, 230}
		vector.DrawFilledRect(screen, x+1, peakY, w-2, 3, peakLineColor, true)
	}

	// Рамка квадрата
	// Приоритет: Note ON (зелёная) > аналоговая активность (синяя) > idle (тёмная)
	var borderColor color.RGBA
	if pressed {
		// Яркость зелёной рамки зависит от velocity: чем выше — тем ярче
		velT := float64(velocity) / 127.0
		dim := color.RGBA{30, 120, 40, 255}
		borderColor = lerpColor(dim, borderPressed, velT)
	} else if value > 0.05 {
		borderColor = lerpColor(borderIdle, borderActive, math.Min(1.0, value*3))
	} else {
		borderColor = borderIdle
	}
	borderW := float32(1.5)
	if pressed {
		borderW = 3.0 // толще при активном Note ON — лучше видно
	}
	vector.StrokeRect(screen, x, y, w, h, borderW, borderColor, true)

	// Текст
	if fontFaceSmall != nil {
		idx := row*gridSize + col
		label := fmt.Sprintf("%d", idx)
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(x)+3, float64(y)+1)
		labelAlpha := uint8(60)
		if value > 0.05 || pressed {
			labelAlpha = 200
		}
		op.ColorScale.ScaleWithColor(color.RGBA{200, 200, 220, labelAlpha})
		text.Draw(screen, label, fontFaceSmall, op)

		// Строка состояния внизу квадрата:
		// Если нажата: "V:87" (velocity) + процент давления
		// Если только аналог: процент давления
		if pressed && velocity > 0 {
			// Показываем velocity крупно по центру
			velStr := fmt.Sprintf("V:%d", velocity)
			op3 := &text.DrawOptions{}
			op3.GeoM.Translate(float64(x)+float64(w)/2-14, float64(y)+float64(h)-28)
			op3.ColorScale.ScaleWithColor(color.RGBA{100, 255, 120, 240})
			text.Draw(screen, velStr, fontFaceSmall, op3)
		}

		if value > 0.02 {
			pct := fmt.Sprintf("%d%%", int(math.Round(value*100)))
			op2 := &text.DrawOptions{}
			op2.GeoM.Translate(float64(x)+float64(w)/2-12, float64(y)+float64(h)-15)
			textColor := color.RGBA{220, 240, 255, 220}
			if pressed {
				textColor = color.RGBA{180, 255, 190, 230}
			}
			op2.ColorScale.ScaleWithColor(textColor)
			text.Draw(screen, pct, fontFaceSmall, op2)
		}
	}
}

// drawSerialStats рисует панель мониторинга Serial в верхней части экрана
func drawSerialStats(screen *ebiten.Image) {
	statsMu.Lock()
	bps := statsBytesPerSec
	lps := statsLinesPerSec
	eps := statsEventsPerSec
	avg := statsAvgPerLine
	load := statsLoadPct
	peak := statsPeakLoadPct
	statsMu.Unlock()

	panelX := float32(marginLeft)
	panelY := float32(8)
	panelW := float32(screenWidth - marginLeft*2)
	panelH := float32(83)

	// Фон панели
	bgPanel := color.RGBA{14, 14, 26, 255}
	borderCol := color.RGBA{50, 55, 90, 255}
	vector.DrawFilledRect(screen, panelX, panelY, panelW, panelH, bgPanel, true)
	vector.StrokeRect(screen, panelX, panelY, panelW, panelH, 1, borderCol, true)

	if fontFaceSmall == nil {
		return
	}

	// ── Строка 1: заголовок + скорость + load
	titleStr := fmt.Sprintf("Serial Monitor  %s  %d baud", comPort, baudRate)
	drawText(screen, titleStr, float64(panelX)+8, float64(panelY)+5, color.RGBA{120, 130, 170, 255})

	bpsStr := fmt.Sprintf("%.0f B/s  /  cap %.0f B/s", bps, serialCapacityBps)
	drawText(screen, bpsStr, float64(panelX)+float64(panelW)/2, float64(panelY)+5, color.RGBA{170, 180, 220, 255})

	// ── Строка 2: прогресс-бар загрузки
	barX := panelX + 8
	barY := panelY + 20
	barW := panelW - 16
	barH := float32(14)

	// Фон бара
	vector.DrawFilledRect(screen, barX, barY, barW, barH, color.RGBA{30, 30, 50, 255}, true)

	// Заполнение бара
	fillW := barW * float32(math.Min(1.0, load/100.0))
	barColor := loadColor(load)
	if fillW > 0 {
		vector.DrawFilledRect(screen, barX, barY, fillW, barH, barColor, true)
	}

	// Пиковая метка на баре
	if peak > 0 {
		peakX := barX + barW*float32(math.Min(1.0, peak/100.0))
		vector.DrawFilledRect(screen, peakX-1, barY, 2, barH, color.RGBA{255, 255, 100, 220}, true)
	}

	// Рамка бара
	vector.StrokeRect(screen, barX, barY, barW, barH, 1, color.RGBA{60, 65, 100, 255}, true)

	// Текст поверх бара
	barLabelLoad := fmt.Sprintf("%.1f%%", load)
	barLabelPeak := fmt.Sprintf("peak %.1f%%", peak)
	barLabelFull := fmt.Sprintf("%s  |  %s", barLabelLoad, barLabelPeak)
	drawText(screen, barLabelFull, float64(barX)+4, float64(barY)+1, color.RGBA{230, 235, 255, 240})

	// ── Строка 3: Lines/s, Events/s, Avg
	row3Y := float64(panelY) + 40
	lpsStr := fmt.Sprintf("Lines/s: %.0f", lps)
	epsStr := fmt.Sprintf("Events/s: %.0f", eps)
	avgStr := fmt.Sprintf("Avg evts/line: %.1f", avg)
	drawText(screen, lpsStr, float64(panelX)+8, row3Y, color.RGBA{160, 200, 160, 255})
	drawText(screen, epsStr, float64(panelX)+150, row3Y, color.RGBA{160, 200, 160, 255})
	drawText(screen, avgStr, float64(panelX)+310, row3Y, color.RGBA{160, 200, 160, 255})

	// ── Строка 4: справочные проценты для аккордов
	row4Y := float64(panelY) + 56

	// Расчёт: строка "B 1:31:16383\n" ≈ "B " + N×"1:31:16383 " + "\n"
	// Одно событие: "1:31:16383 " = 11 символов, 2 символа "B ", 1 символ "\n" = 3 + N×11
	// При 60 fps:
	calc1btn := (3 + 1*11) * 60
	calc8btn := (3 + 8*11) * 60
	calc64btn := (3 + 64*11) * 60
	pct1 := float64(calc1btn) / serialCapacityBps * 100
	pct8 := float64(calc8btn) / serialCapacityBps * 100
	pct64 := float64(calc64btn) / serialCapacityBps * 100

	refStr := fmt.Sprintf("@ 60fps:  1btn=%.1f%%  8btn=%.1f%%  64btn=%.1f%%  (theoretical)", pct1, pct8, pct64)
	drawText(screen, refStr, float64(panelX)+8, row4Y, color.RGBA{100, 110, 150, 255})
}

// loadColor возвращает цвет прогресс-бара: зелёный → жёлтый → красный
func loadColor(pct float64) color.RGBA {
	if pct <= 0 {
		return color.RGBA{30, 100, 50, 255}
	}
	green := color.RGBA{40, 180, 80, 255}
	yellow := color.RGBA{220, 200, 40, 255}
	red := color.RGBA{220, 60, 50, 255}
	if pct <= 50 {
		return lerpColor(green, yellow, pct/50.0)
	}
	return lerpColor(yellow, red, (pct-50)/50.0)
}

// drawText рисует строку текста маленьким шрифтом
func drawText(screen *ebiten.Image, str string, x, y float64, clr color.RGBA) {
	if fontFaceSmall == nil {
		return
	}
	op := &text.DrawOptions{}
	op.GeoM.Translate(x, y)
	op.ColorScale.ScaleWithColor(clr)
	text.Draw(screen, str, fontFaceSmall, op)
}

type Game struct{}

func (g *Game) Update() error {
	// Обновляем статистику раз в секунду (~60 тиков)
	statsTickAcc++
	if statsTickAcc >= 60 {
		statsTickAcc = 0

		b := atomicBytes.Swap(0)
		l := atomicLines.Swap(0)
		e := atomicEvents.Swap(0)

		bps := float64(b)
		lps := float64(l)
		eps := float64(e)
		var avg float64
		if l > 0 {
			avg = float64(e) / float64(l)
		}
		load := bps / serialCapacityBps * 100.0

		statsMu.Lock()
		statsBytesPerSec = bps
		statsLinesPerSec = lps
		statsEventsPerSec = eps
		statsAvgPerLine = avg
		statsLoadPct = load
		if load > statsPeakLoadPct {
			statsPeakLoadPct = load
		}
		statsMu.Unlock()
	}

	// Обновляем peak hold — только визуальный эффект
	valueMutex.Lock()
	for i := 0; i < numButtons; i++ {
		val := buttonValues[i]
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
	}
	valueMutex.Unlock()

	// Дренируем очередь MIDI-событий, накопленных в parseBatchLine
	midiQueueMu.Lock()
	pending := midiQueue
	midiQueue = nil
	midiQueueMu.Unlock()

	for _, e := range pending {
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
	var pressed [numButtons]bool
	var vels [numButtons]uint8
	copy(vals[:], buttonValues[:])
	copy(peaks[:], peakValues[:])
	copy(pressed[:], buttonIsPressed[:])
	copy(vels[:], buttonVelocity[:])
	valueMutex.RUnlock()

	// Фон
	screen.Fill(color.RGBA{18, 18, 30, 255})

	// Панель Serial Stats вместо заголовка
	drawSerialStats(screen)

	// Рисуем 8x8 сетку кнопок
	for row := 0; row < gridSize; row++ {
		for col := 0; col < gridSize; col++ {
			idx := row*gridSize + col
			drawButton(screen, col, row, vals[idx], peaks[idx], pressed[idx], vels[idx])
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
		line := scanner.Text()
		// Считаем байты: длина строки + 1 байт на '\n'
		atomicBytes.Add(int64(len(line) + 1))
		atomicLines.Add(1)
		parseBatchLine(strings.TrimSpace(line))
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

	var evtCount int64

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
		buttonIsPressed[globalIndex] = state.IsPressed

		note := uint8(midiBaseNote + globalIndex)

		if state.JustPressed {
			vel := uint8(state.Velocity * 127)
			if vel < 1 {
				vel = 1
			}
			buttonVelocity[globalIndex] = vel
			// Добавляем Note ON в очередь (без захвата midiQueueMu — он отдельный)
			ev := midiEvent{noteOn: true, note: note, vel: vel}
			midiQueueMu.Lock()
			midiQueue = append(midiQueue, ev)
			midiQueueMu.Unlock()
		} else if state.JustReleased {
			ev := midiEvent{noteOn: false, note: note, vel: 0}
			midiQueueMu.Lock()
			midiQueue = append(midiQueue, ev)
			midiQueueMu.Unlock()
		}

		evtCount++
	}

	if evtCount > 0 {
		atomicEvents.Add(evtCount)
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
