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

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"github.com/ramainen/sensorflow"
	"github.com/ramainen/sensorflow/blocks"
	"go.bug.st/serial"
)

const (
	screenWidth  = 1100
	screenHeight = 500
	comPort      = "COM19"
	baudRate     = 115200
)

var (
	// Текущие значения (потокобезопасные)
	encoderValue         float64 // 0.0-1.0 (нормализованное, с гистерезисом)
	encoderValueSmooth   float64 // 0.0-1.0 (со скользящим средним)
	encoderValueRaw      float64 // 0.0-1.0 (чистое, без обработки)
	encoderValueOneEuro  float64 // 0.0-1.0 (адаптивный 1 Euro Filter)
	encoderValueQuantize float64 // 0.0-1.0 (квантованное к градусам)
	pressureValue        float64 // 0.0-1.0 (нормализованное)
	isPressed            bool    // Флаг нажатия
	valueMutex           sync.RWMutex

	// Пайплайны sensorflow для устранения дребезга
	encoderPipeline         *sensorflow.Pipeline
	encoderSmoothPipeline   *sensorflow.Pipeline
	encoderRawPipeline      *sensorflow.Pipeline
	encoderOneEuroPipeline  *sensorflow.Pipeline
	encoderQuantizePipeline *sensorflow.Pipeline
	pressurePipeline        *sensorflow.Pipeline

	// Шрифт
	fontFace      *text.GoTextFace
	fontFaceSmall *text.GoTextFace
)

// Инициализация пайплайнов sensorflow
func initPipelines() {
	// Пайплайн для энкодера (стандартный с гистерезисом)
	encoderPipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		blocks.Hysteresis(0.002), // Фильтр дребезга 0.2%
	)

	// Пайплайн для энкодера (плавный со скользящим средним)
	encoderSmoothPipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		blocks.SlidingWindow(8), // Скользящее среднее по 8 семплам
		blocks.Hysteresis(0.001),
	)

	// Пайплайн для энкодера ("чистый" - только нормализация)
	encoderRawPipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		// Без дополнительной обработки
	)

	// Пайплайн для энкодера (адаптивный 1 Euro Filter)
	// Плавный в покое, быстрый при резких движениях
	encoderOneEuroPipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		blocks.OneEuroFilter(1.0, 0.005), // minCutoff=1.0, beta=0.005
	)

	// Пайплайн для энкодера (квантование к 360 градусам)
	// "Прилипает" к целым градусам, эмулируя щелчки энкодера
	encoderQuantizePipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		//	blocks.OneEuroFilter(1.0, 0.005), // Сначала адаптивная фильтрация
		blocks.Hysteresis(0.002),
		blocks.Quantize(15), // Затем квантование к градусам
	)

	// Пайплайн для давления (с детекцией нажатия)
	pressurePipeline = sensorflow.New(
		blocks.Clamp(0, 16384),
		blocks.Normalize(0, 16384),
		blocks.DeadZone(0.02, 0.02),
		blocks.Hysteresis(0.005),
		blocks.SchmittTrigger(0.15, 0.10), // Срабатывает при 15%, отпускает при 10%
	)
}

type Game struct{}

func (g *Game) Update() error {
	return nil
}

func (g *Game) Draw(screen *ebiten.Image) {
	// Получаем текущие значения
	valueMutex.RLock()
	encVal := encoderValue
	encValSmooth := encoderValueSmooth
	encValRaw := encoderValueRaw
	encValOneEuro := encoderValueOneEuro
	encValQuantize := encoderValueQuantize
	pressVal := pressureValue
	pressed := isPressed
	valueMutex.RUnlock()

	// Цвета
	bgColor := color.RGBA{30, 30, 40, 255}
	circleColor := color.RGBA{70, 70, 90, 255}
	indicatorColor := color.RGBA{100, 200, 255, 255}
	indicatorSmoothColor := color.RGBA{150, 255, 150, 255}
	indicatorRawColor := color.RGBA{255, 200, 100, 255}
	indicatorOneEuroColor := color.RGBA{255, 100, 255, 255}  // Пурпурный
	indicatorQuantizeColor := color.RGBA{255, 255, 100, 255} // Желтый
	barBgColor := color.RGBA{70, 70, 90, 255}
	barFillColor := color.RGBA{255, 150, 100, 255}
	barPressedColor := color.RGBA{80, 200, 120, 255}
	textColor := color.RGBA{220, 220, 230, 255}
	pressedBgColor := color.RGBA{40, 80, 50, 255}

	// Заливаем фон
	screen.Fill(bgColor)

	// === ЭНКОДЕР 1: СТАНДАРТНЫЙ (с гистерезисом) ===
	drawEncoder(screen, 100, 200, encVal, "Hysteresis", indicatorColor, circleColor, textColor, fontFace, false)

	// === ЭНКОДЕР 2: ПЛАВНЫЙ (со SlidingWindow) ===
	drawEncoder(screen, 260, 200, encValSmooth, "Smooth", indicatorSmoothColor, circleColor, textColor, fontFace, false)

	// === ЭНКОДЕР 3: ЧИСТЫЙ (без обработки) ===
	drawEncoder(screen, 420, 200, encValRaw, "Raw", indicatorRawColor, circleColor, textColor, fontFace, true)

	// === ЭНКОДЕР 4: 1 EURO FILTER (адаптивный) ===
	drawEncoder(screen, 580, 200, encValOneEuro, "1 Euro", indicatorOneEuroColor, circleColor, textColor, fontFace, false)

	// === ЭНКОДЕР 5: QUANTIZE (квантование к градусам) ===
	drawEncoder(screen, 740, 200, encValQuantize, "Quantize", indicatorQuantizeColor, circleColor, textColor, fontFace, false)

	// === ПРЯМОУГОЛЬНИК СИЛЫ НАЖАТИЯ ===
	barX := float32(920)
	barY := float32(80)
	barWidth := float32(80)
	barHeight := float32(240)

	// Фон области (зеленый при нажатии)
	if pressed {
		// Рисуем зеленый фон за баром
		paddingX := float32(15)
		paddingY := float32(15)
		vector.DrawFilledRect(screen, barX-paddingX, barY-paddingY, barWidth+paddingX*2, barHeight+paddingY*2+50, pressedBgColor, true)
	}

	// Фон прямоугольника
	vector.DrawFilledRect(screen, barX, barY, barWidth, barHeight, barBgColor, true)

	// Заполнение сверху вниз
	pressurePercent := pressVal * 100.0
	if pressurePercent > 100 {
		pressurePercent = 100
	}
	fillHeight := barHeight * float32(pressurePercent) / 100.0
	if fillHeight > 0 {
		fillColor := barFillColor
		if pressed {
			fillColor = barPressedColor
		}
		vector.DrawFilledRect(screen, barX, barY, barWidth, fillHeight, fillColor, true)
	}

	// Обводка прямоугольника
	outlineColor := indicatorColor
	if pressed {
		outlineColor = barPressedColor
	}
	vector.StrokeRect(screen, barX, barY, barWidth, barHeight, 3, outlineColor, true)

	// === ТЕКСТ ПРОЦЕНТА НАЖАТИЯ ===
	if fontFace != nil {
		pressureInt := int(math.Round(pressurePercent))
		pressureText := fmt.Sprintf("%d%%", pressureInt)
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(barX)+15, float64(barY)+float64(barHeight)+20)
		op.ColorScale.ScaleWithColor(textColor)
		text.Draw(screen, pressureText, fontFace, op)
	}

	// === ЗАГОЛОВОК PRESSURE ===
	if fontFace != nil {
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(barX)-5, 40)
		labelColor := textColor
		if pressed {
			labelColor = barPressedColor
		}
		op.ColorScale.ScaleWithColor(labelColor)
		text.Draw(screen, "Pressure", fontFace, op)
	}

	// === Статус нажатия ===
	if fontFaceSmall != nil {
		statusText := "Released"
		statusColor := color.RGBA{150, 150, 150, 255}
		if pressed {
			statusText = "PRESSED"
			statusColor = barPressedColor
		}
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(barX)+5, float64(barY)+float64(barHeight)+50)
		op.ColorScale.ScaleWithColor(statusColor)
		text.Draw(screen, statusText, fontFaceSmall, op)
	}

	// === ЛЕГЕНДА ВНИЗУ (две строки) ===
	if fontFaceSmall != nil {
		y1 := float64(screenHeight - 50)
		y2 := float64(screenHeight - 25)
		drawLegendItem(screen, 30, y1, indicatorColor, "Hysteresis: быстрый отклик")
		drawLegendItem(screen, 250, y1, indicatorSmoothColor, "Smooth: плавный (латенси)")
		drawLegendItem(screen, 480, y1, indicatorRawColor, "Raw: без фильтрации")
		drawLegendItem(screen, 30, y2, indicatorOneEuroColor, "1 Euro: адаптивный (плавный в покое, быстрый при движении)")
		drawLegendItem(screen, 480, y2, indicatorQuantizeColor, "Quantize: прилипает к 360°")
	}
}

// Рисует энкодер с индикатором угла
func drawEncoder(screen *ebiten.Image, centerX, centerY float32, value float64, title string, indicatorColor, circleColor, textColor color.Color, font *text.GoTextFace, showDecimal bool) {
	radius := float32(70)

	// Конвертируем значение в градусы
	degrees := value * 360.0
	if degrees >= 360 {
		degrees = degrees - 360
	}

	// Рисуем круг (фон)
	vector.DrawFilledCircle(screen, centerX, centerY, radius, circleColor, true)

	// Рисуем обводку круга
	drawCircleOutline(screen, centerX, centerY, radius, indicatorColor, 3)

	// Рисуем индикатор угла (палочка)
	angleRad := (degrees - 90) * math.Pi / 180.0
	endX := centerX + float32(math.Cos(angleRad))*radius*0.85
	endY := centerY + float32(math.Sin(angleRad))*radius*0.85

	vector.StrokeLine(screen, centerX, centerY, endX, endY, 4, indicatorColor, true)

	// Рисуем точку в центре
	vector.DrawFilledCircle(screen, centerX, centerY, 6, indicatorColor, true)

	// Рисуем маленький кружок на конце индикатора
	vector.DrawFilledCircle(screen, endX, endY, 5, indicatorColor, true)

	// === ТЕКСТ ГРАДУСОВ ===
	if font != nil {
		var degreesText string
		if showDecimal {
			// Для Raw показываем с десятыми
			degreesText = fmt.Sprintf("%.1f°", degrees)
		} else {
			degreesInt := int(math.Round(degrees)) % 360
			degreesText = fmt.Sprintf("%d°", degreesInt)
		}
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(centerX)-25, float64(centerY)+90)
		op.ColorScale.ScaleWithColor(textColor)
		text.Draw(screen, degreesText, font, op)
	}

	// === ЗАГОЛОВОК ===
	if font != nil {
		op := &text.DrawOptions{}
		op.GeoM.Translate(float64(centerX)-40, 40)
		op.ColorScale.ScaleWithColor(indicatorColor)
		text.Draw(screen, title, font, op)
	}
}

// Рисуем элемент легенды
func drawLegendItem(screen *ebiten.Image, x, y float64, clr color.Color, labelText string) {
	// Квадратик цвета
	vector.DrawFilledRect(screen, float32(x), float32(y), 12, 12, clr, true)

	// Текст
	if fontFaceSmall != nil {
		op := &text.DrawOptions{}
		op.GeoM.Translate(x+18, y-2)
		op.ColorScale.ScaleWithColor(color.RGBA{180, 180, 190, 255})
		text.Draw(screen, labelText, fontFaceSmall, op)
	}
}

func (g *Game) Layout(outsideWidth, outsideHeight int) (int, int) {
	return screenWidth, screenHeight
}

// Рисуем обводку круга
func drawCircleOutline(screen *ebiten.Image, cx, cy, radius float32, clr color.Color, strokeWidth float32) {
	segments := 64
	for i := 0; i < segments; i++ {
		angle1 := float64(i) * 2 * math.Pi / float64(segments)
		angle2 := float64(i+1) * 2 * math.Pi / float64(segments)

		x1 := cx + radius*float32(math.Cos(angle1))
		y1 := cy + radius*float32(math.Sin(angle1))
		x2 := cx + radius*float32(math.Cos(angle2))
		y2 := cy + radius*float32(math.Sin(angle2))

		vector.StrokeLine(screen, x1, y1, x2, y2, strokeWidth, clr, true)
	}
}

// Читаем данные с COM порта
func readSerialData() {
	// Настройки порта
	mode := &serial.Mode{
		BaudRate: baudRate,
	}

	port, err := serial.Open(comPort, mode)
	if err != nil {
		log.Printf("Ошибка открытия COM порта %s: %v", comPort, err)
		log.Println("Программа будет работать без данных с устройства")
		return
	}
	defer port.Close()

	log.Printf("COM порт %s открыт успешно", comPort)

	scanner := bufio.NewScanner(port)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		parseSerialLine(line)
	}

	if err := scanner.Err(); err != nil {
		log.Printf("Ошибка чтения с COM порта: %v", err)
	}
}

// Парсим строку данных и обрабатываем через sensorflow
func parseSerialLine(line string) {
	parts := strings.Fields(line)
	if len(parts) != 4 {
		return
	}

	// Проверяем формат CC14 1 XX YYYY
	if parts[0] != "CC14" || parts[1] != "1" {
		return
	}

	dataType := parts[2]
	valueStr := parts[3]

	rawValue, err := strconv.Atoi(valueStr)
	if err != nil {
		return
	}

	valueMutex.Lock()
	defer valueMutex.Unlock()

	switch dataType {
	case "71": // Энкодер (угол поворота)
		// Обрабатываем через все пайплайны
		state := encoderPipeline.Process(rawValue)
		if state.Changed {
			encoderValue = state.Value
		}

		stateSmooth := encoderSmoothPipeline.Process(rawValue)
		encoderValueSmooth = stateSmooth.Value // Всегда обновляем

		stateRaw := encoderRawPipeline.Process(rawValue)
		encoderValueRaw = stateRaw.Value // Всегда обновляем

		stateOneEuro := encoderOneEuroPipeline.Process(rawValue)
		encoderValueOneEuro = stateOneEuro.Value // Всегда обновляем

		stateQuantize := encoderQuantizePipeline.Process(rawValue)
		encoderValueQuantize = stateQuantize.Value // Всегда обновляем

	case "79": // Нажатие
		state := pressurePipeline.Process(rawValue)
		if state.Changed {
			pressureValue = state.Value
		}
		isPressed = state.IsPressed
	}
}

func loadFont() {
	// Пробуем загрузить шрифт
	fontPath := "IBMPlexMono-Medium.ttf"
	fontFile, err := os.Open(fontPath)
	if err != nil {
		log.Printf("Не удалось открыть шрифт %s: %v", fontPath, err)
		return
	}
	defer fontFile.Close()

	face, err := text.NewGoTextFaceSource(fontFile)
	if err != nil {
		log.Printf("Ошибка создания шрифта: %v", err)
		return
	}

	fontFace = &text.GoTextFace{
		Source: face,
		Size:   24,
	}

	fontFaceSmall = &text.GoTextFace{
		Source: face,
		Size:   14,
	}
	log.Println("Шрифт загружен успешно")
}

func main() {
	// Инициализируем пайплайны sensorflow
	initPipelines()

	// Загружаем шрифт
	loadFont()

	// Запускаем чтение COM порта в отдельной горутине
	go readSerialData()

	// Настраиваем окно
	ebiten.SetWindowSize(screenWidth, screenHeight)
	ebiten.SetWindowTitle("SensorFlow Demo: Encoder Comparison & Pressure Detection")
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)

	// Запускаем игровой цикл
	if err := ebiten.RunGame(&Game{}); err != nil {
		log.Fatal(err)
	}
}
