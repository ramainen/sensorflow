# **Go Sensor Flow 🎛️**

**Go Sensor Flow** — это DSP-пайплайн для нормализации, стабилизации и осмысления данных с физических сенсоров.  
Библиотека превращает "шумный" поток цифр (например, с ADC, MIDI или Serial) в чистые, музыкальные события и значения. Идеально для создания синтезаторов, MIDI-контроллеров, игровых джойстиков и умных интерфейсов на Go.

---

## 📋 Содержание

- [Установка](#установка)
- [Философия: "Сигнал как поток"](#философия-сигнал-как-поток)
- [Быстрый старт](#быстрый-старт)
- [Структура проекта](#структура-проекта)
- [API Reference](#api-reference)
  - [Основные типы](#основные-типы)
  - [Блоки обработки сигнала](#блоки-обработки-сигнала)
- [Примеры использования](#примеры-использования)
- [Тестирование](#тестирование)
- [Лицензия](#лицензия)

---

## **Установка**

```bash
go get github.com/ramainen/sensorflow
```

---

## **Философия: "Сигнал как поток"**

Вместо того чтобы писать сотни if/else для обработки дребезга и порогов, вы конструируете **Пайплайн**. Сырое значение входит в трубу, проходит через фильтры, кривые и триггеры, и на выходе вы получаете чистое состояние.

```
Сырые данные (ADC) → [Clamp] → [Normalize] → [DeadZone] → [Curve] → [Kinematics] → Чистый State
```

---

## **Быстрый старт**

```go
package main

import (
    "fmt"
    "github.com/ramainen/sensorflow"
    "github.com/ramainen/sensorflow/blocks"
)

func main() {
    // Создаем пайплайн для потенциометра
    knob := sensorflow.New(
        blocks.Clamp(0, 16384),       // Ограничиваем диапазон
        blocks.Normalize(0, 16384),   // Нормализуем в 0.0 - 1.0
        blocks.Hysteresis(0.005),     // Убираем шум
    )

    // Обрабатываем сырое значение
    state := knob.Process(8192)
    
    if state.Changed {
        fmt.Printf("Value: %.2f\n", state.Value)
    }
}
```

---

## **Структура проекта**

```
sensorflow/
├── sensorflow.go        # Основные типы: State, Block, Pipeline
├── sensorflow_test.go   # Тесты
├── blocks/
│   ├── transform.go     # Clamp, Normalize, DeadZone
│   ├── filters.go       # Hysteresis
│   ├── curves.go        # Curve и пресеты кривых
│   └── kinematics.go    # Kinematics для расчёта Velocity
└── cmd/
    ├── example/         # Пример: одиночная клавиша пианино
    └── example2/        # Пример: полный синтезатор (88 клавиш + 8 крутилок)
```

---

## **API Reference**

### **Основные типы**

#### Pipeline

```go
// New создает новый пайплайн с заданным набором блоков.
func New(blocks ...Block) *Pipeline

// Process прогоняет сырое значение через все блоки.
func (p *Pipeline) Process(raw int) State
```

#### Block

```go
// Block — это интерфейс любого обработчика в цепочке.
type Block interface {
    Process(s State) State
}
```

#### State (Выходные данные)

Метод `Process(int)` возвращает структуру, которая описывает всё, что произошло с датчиком:

```go
type State struct {
    // Значения
    Raw       int     // Исходное "грязное" значение (обычно 0-16384)
    Value     float64 // Обработанное значение (обычно 0.0 - 1.0)
    Velocity  float64 // Скорость нажатия (0.0 - 1.0), вычисляется блоком Kinematics
    
    // Флаги событий
    Changed      bool // Изменилось ли значение Value в этом тике?
    IsPressed    bool // Находится ли датчик в зоне "нажатия"?
    JustPressed  bool // Событие: только что нажали (один тик)
    JustReleased bool // Событие: только что отпустили (один тик)
    
    // Время
    Timestamp int64   // Время обработки (Unix Nano)
}
```

---

### **Блоки обработки сигнала**

#### 📦 Трансформация (blocks/transform.go)

##### Clamp

Жёсткое ограничение значений входным диапазоном.

```go
blocks.Clamp(min, max int) *ClampBlock
```

**Параметры:**
- `min` — минимальное значение (всё ниже будет обрезано)
- `max` — максимальное значение (всё выше будет обрезано)

**Пример:**
```go
blocks.Clamp(100, 16300) // Обрезаем шум на краях АЦП
```

---

##### Normalize

Преобразование входного диапазона (int) в нормализованный диапазон 0.0 - 1.0.

```go
blocks.Normalize(min, max int) *NormalizeBlock
```

**Параметры:**
- `min` — значение, которое станет 0.0
- `max` — значение, которое станет 1.0

**Формула:** `(value - min) / (max - min)`

**Пример:**
```go
blocks.Normalize(100, 16300) // 100 → 0.0, 16300 → 1.0
```

---

##### DeadZone

Создаёт "мёртвые зоны" по краям диапазона. Сигнал в этих зонах считается 0 или 1 соответственно.

```go
blocks.DeadZone(bottom, top float64) *DeadZoneBlock
```

**Параметры:**
- `bottom` — размер мёртвой зоны внизу (0.0 - 1.0)
- `top` — размер мёртвой зоны вверху (0.0 - 1.0)

**Поведение:**
- Значения ≤ `bottom` → 0.0
- Значения ≥ `(1.0 - top)` → 1.0
- Остальные значения растягиваются на весь диапазон

**Пример:**
```go
blocks.DeadZone(0.05, 0.05) // 5% мёртвых зон по краям
```

---

##### Scale

Масштабирует нормализованное значение (0.0-1.0) в произвольный диапазон.

```go
blocks.Scale(min, max float64) *ScaleBlock
```

**Параметры:**
- `min` — минимальное значение выходного диапазона
- `max` — максимальное значение выходного диапазона

**Формула:** `min + value * (max - min)` (линейная интерполяция)

**Пример:**
```go
blocks.Scale(0, 127)    // Для MIDI CC: 0.0 → 0, 1.0 → 127
blocks.Scale(-1.0, 1.0) // Для джойстика: 0.0 → -1.0, 1.0 → 1.0
blocks.Scale(20, 20000) // Для частоты фильтра: 0.0 → 20Hz, 1.0 → 20kHz
```

---

##### Invert

Переворачивает нормализованное значение (0.0 становится 1.0 и наоборот).

```go
blocks.Invert() *InvertBlock
```

**Формула:** `1.0 - value`

**Пример:**
```go
// Инвертированный потенциометр
knob := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.Invert(), // Теперь минимум физического хода = 1.0
)

// Инвертированная педаль экспрессии
blocks.Invert() // 0.0 → 1.0, 0.3 → 0.7, 1.0 → 0.0
```

---

##### Quantize

«Примагничивает» значение к дискретной сетке шагов. Идеально для энкодеров и эмуляции «щелчков».

```go
blocks.Quantize(steps int) *QuantizeBlock
```

**Параметры:**
- `steps` — количество делений на всём диапазоне 0.0-1.0

**Формула:** `round(value * steps) / steps`

**Поведение:**
- Значение всегда «прилипает» к ближайшему шагу
- Игнорирует микро-шум между шагами
- Для 360 градусов → `steps=360`, каждое значение будет ровно 1°

**Пример:**
```go
blocks.Quantize(360) // Для 360 градусов — прилипает к целому градусу
blocks.Quantize(12)  // Переключатель на 12 позиций (полутонов)
blocks.Quantize(100) // Шкала 0-100%

// Энкодер с "щелчками" на каждый градус
encoder := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.OneEuroFilter(1.0, 0.005), // Плавно при движении
    blocks.Quantize(360),              // Прилипает к градусам
)

// Переключатель режимов (8 позиций)
modeSwitch := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.Quantize(8), // 0, 0.125, 0.25, 0.375, 0.5, 0.625, 0.75, 0.875, 1.0
)
```

---

#### 🔇 Фильтрация (blocks/filters.go)

##### Hysteresis

Обновляет значение только если изменение превысило заданный порог. Идеально для устранения дребезга.

```go
blocks.Hysteresis(threshold float64) *HysteresisBlock
```

**Параметры:**
- `threshold` — минимальное изменение для обновления (0.0 - 1.0)

**Поведение:**
- Если `|новое_значение - старое_значение| > threshold` → обновляем и ставим `Changed = true`
- Иначе возвращаем старое значение с `Changed = false`

**Пример:**
```go
blocks.Hysteresis(0.005) // Игнорируем изменения менее 0.5%
blocks.Hysteresis(0.05)  // Игнорируем изменения менее 5%
```

---

##### SlidingWindow

Сглаживает сигнал методом скользящего среднего. Добавляет латентность, но делает сигнал очень плавным.

```go
blocks.SlidingWindow(size int) *SlidingWindowBlock
```

**Параметры:**
- `size` — количество семплов для усреднения

**Поведение:**
- Хранит буфер из последних `size` значений
- Возвращает среднее арифметическое всех значений в буфере
- Пока буфер не заполнен, усредняет только имеющиеся значения

**Пример:**
```go
blocks.SlidingWindow(5)  // Усредняем по 5 последним значениям
blocks.SlidingWindow(10) // Более плавный, но с большей задержкой

// Сглаживание показаний акселерометра
accel := sensorflow.New(
    blocks.Normalize(0, 1024),
    blocks.SlidingWindow(8), // Плавное движение
)
```

---

##### JitterFilter

Обнуляет младшие биты в значении (применяется к целочисленным данным). Эффективно устраняет шум АЦП на аппаратном уровне.

```go
blocks.JitterFilter(bits int) *JitterFilterBlock
```

**Параметры:**
- `bits` — количество бит, которые считаются шумом (обычно 2-4)

**Поведение:**
- Применяет битовую маску, обнуляя младшие биты
- Должен использоваться **в начале цепочки**, пока Value ещё близко к Raw

**Пример:**
```go
// 14-битный АЦП с 2 битами шума
pipeline := sensorflow.New(
    blocks.JitterFilter(2),    // Маскируем 2 младших бита
    blocks.Normalize(0, 16384),
    blocks.Hysteresis(0.005),
)

// 12-битный АЦП с 3 битами шума
blocks.JitterFilter(3) // Значения 0-7 станут 0, 8-15 станут 8, и т.д.
```

---

##### MedianFilter

Убирает случайные выбросы (spikes), выбирая медианное значение из окна. Это «убийца пиков» — идеален как самый первый блок для глючного датчика.

```go
blocks.MedianFilter(size int) *MedianFilterBlock
```

**Параметры:**
- `size` — размер окна (обычно 3 или 5). Нечетные числа работают лучше.

**Поведение:**
- Хранит буфер из последних `size` значений
- Возвращает медиану (середину отсортированного списка)
- Игнорирует экстремальные выбросы, даже если они повторяются 1-2 раза

**Пример:**
```go
blocks.MedianFilter(3) // Минимальный фильтр, убивает одиночные spikes
blocks.MedianFilter(5) // Более агрессивный, убивает пары spikes

// Для глючного датчика — ставим самым первым!
pipeline := sensorflow.New(
    blocks.MedianFilter(5),     // Убиваем выбросы ДО математики
    blocks.Normalize(0, 16384),
    blocks.Hysteresis(0.005),
)
```

---

##### OneEuroFilter

Адаптивный фильтр, который автоматически балансирует между плавностью (когда медленно вращаешь) и скоростью (когда резко дёргаешь). Идеален для энкодеров и крутилок.

```go
blocks.OneEuroFilter(minCutoff, beta float64) *OneEuroFilterBlock
```

**Параметры:**
- `minCutoff` — минимальная частота среза (для покоя). Меньше = плавнее. Рекомендуется 1.0.
- `beta` — коэффициент скорости. Больше = отзывчивее. Рекомендуется 0.005-0.01.

**Поведение:**
- При медленном движении: сильная фильтрация, нет дрожания
- При быстром движении: почти без фильтрации, минимальная латентность
- Автоматически подстраивается под скорость изменения

**Пример:**
```go
blocks.OneEuroFilter(1.0, 0.005) // Стандартные настройки

// Для плавной крутилки громкости
knob := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.OneEuroFilter(1.0, 0.007), // Плавно в покое, быстро при повороте
)

// Для быстрого отклика (игровой джойстик)
blocks.OneEuroFilter(1.0, 0.02) // Более отзывчивый beta
```

---

#### 📈 Кривые отклика (blocks/curves.go)

##### Curve

Применяет математическую функцию к значению для изменения характера отклика.

```go
blocks.Curve(fn CurveFunc) *CurveBlock

type CurveFunc func(float64) float64
```

**Параметры:**
- `fn` — функция преобразования, принимающая и возвращающая значение 0.0-1.0

**Встроенные пресеты:**

| Функция | Описание | Формула |
|---------|----------|---------|
| `blocks.Linear` | Линейная (без изменений) | `x` |
| `blocks.EaseInQuad` | Квадратичная (медленный старт) | `x²` |
| `blocks.EaseOutQuad` | Квадратичная (быстрый старт) | `1 - (1-x)²` |
| `blocks.Exponential` | Экспоненциальная (кубическая) | `x³` |

**Пример:**
```go
blocks.Curve(blocks.EaseOutQuad) // Чувствительность в начале хода

// Своя кривая
blocks.Curve(func(x float64) float64 {
    return math.Pow(x, 2.5)
})
```

---

#### 🔘 Логика и триггеры (blocks/logic.go)

##### Gate

Простейший компаратор (пороговый детектор). Если значение выше порога — `IsPressed = true`.

```go
blocks.Gate(threshold float64) *GateBlock
```

**Параметры:**
- `threshold` — порог срабатывания (0.0 - 1.0)

**Поведение:**
- Если `Value >= threshold` → `IsPressed = true`
- При переходе через порог вверх → `JustPressed = true`
- При переходе через порог вниз → `JustReleased = true`

**Пример:**
```go
// Простая кнопка с порогом 50%
button := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.Gate(0.5), // Срабатывает при >= 50%
)

state := button.Process(rawValue)
if state.JustPressed {
    fmt.Println("Кнопка нажата!")
}
```

---

##### SchmittTrigger

Триггер Шмитта с гистерезисом для переключения логического состояния. Включается при пересечении верхнего порога, выключается только при падении ниже нижнего порога. Предотвращает «дребезг» логического уровня.

```go
blocks.SchmittTrigger(high, low float64) *SchmittTriggerBlock
```

**Параметры:**
- `high` — верхний порог (точка включения)
- `low` — нижний порог (точка выключения)

**Поведение:**
- В выключенном состоянии: ждёт `Value >= high` для включения
- Во включенном состоянии: ждёт `Value <= low` для выключения
- Исключает ложные срабатывания при колебании сигнала между порогами

**Пример:**
```go
// Педаль сустейна с гистерезисом
sustain := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.SchmittTrigger(0.6, 0.4), // Включается при 60%, выключается при 40%
)

state := sustain.Process(rawValue)
if state.JustPressed {
    EnableSustain()
}
if state.JustReleased {
    DisableSustain()
}

// Датчик присутствия с защитой от дребезга
blocks.SchmittTrigger(0.7, 0.3) // Широкий гистерезис для надежности
```

**Сравнение Gate и SchmittTrigger:**

| Характеристика | Gate | SchmittTrigger |
|----------------|------|----------------|
| Порог включения | threshold | high |
| Порог выключения | threshold | low |
| Защита от дребезга | ❌ | ✅ |
| Применение | Точное срабатывание | Надёжное переключение |

---

##### RapidTrigger

Динамическая точка срабатывания (Dynamic Actuation) — технология, популярная в игровых клавиатурах с датчиками Холла. Вместо фиксированного порога, точка срабатывания «следует» за пальцем, реагируя на относительное движение.

```go
blocks.RapidTrigger(sensitivity float64) *RapidTriggerBlock
```

**Параметры:**
- `sensitivity` — расстояние (0.0 - 1.0), которое нужно пройти для переключения состояния

**Поведение:**
- Клавиша **нажимается**, когда палец опускается на `sensitivity` ниже текущего минимума (локальной верхней точки)
- Клавиша **отпускается**, когда палец поднимается на `sensitivity` выше текущего максимума (локальной нижней точки)
- Якорь (точка отсчёта) постоянно «подтягивается» за движением пальца

**⚠️ ВАЖНО:** Этот блок очень чувствителен к шуму! Крайне рекомендуется использовать **после фильтров стабилизации**.

**Пример:**
```go
// Базовое использование с рекомендуемыми фильтрами
key := sensorflow.New(
    blocks.Normalize(0, 16384),
    blocks.MedianFilter(5),           // Убиваем выбросы
    blocks.OneEuroFilter(1.0, 0.007), // Сглаживаем шум
    blocks.RapidTrigger(0.01),        // 1% хода для срабатывания
)

// Более агрессивный RapidTrigger для шутеров
blocks.RapidTrigger(0.005) // Сверхбыстрый отклик (0.5% хода)

// Консервативный вариант для уменьшения ложных срабатываний
blocks.RapidTrigger(0.03) // 3% хода
```

**Как это работает:**

```
Физический ход клавиши:
   0%  ████████████████████████████ 100%
       ↑                          ↓
   Отпущено                   Нажато

Классический триггер (фиксированный порог 50%):
   ──────────────────┼────────────────
                     50%
   Нажатие фиксируется только здесь

RapidTrigger (sensitivity = 0.01):
   Якорь следует за пальцем!
   
   Палец идёт вниз:   ↓↓↓
   Якорь отстаёт на 1%, при достижении → НАЖАТО
   
   Палец идёт вверх:  ↑↑↑  
   Якорь отстаёт на 1%, при достижении → ОТПУЩЕНО
```

**Сравнение с традиционными триггерами:**

| Характеристика | Gate | SchmittTrigger | RapidTrigger |
|----------------|------|----------------|--------------|
| Тип порога | Фиксированный | Два фиксированных | Динамический |
| Точка срабатывания | Любая | Любая | Следует за пальцем |
| Скорость реакции | Средняя | Средняя | Мгновенная |
| Защита от дребезга | ❌ | ✅ | ⚠️ (требует фильтров) |
| Применение | Кнопки | Педали, переключатели | Игровые клавиатуры |

**Типичные сценарии использования:**
- Игровые клавиатуры для шутеров (мгновенный отклик на WASD)
- Музыкальные клавиатуры (чувствительность к микродвижениям)
- Аналоговые стики с «быстрым возвратом»

---

#### ⚡ Кинематика и события (blocks/kinematics.go)

##### Kinematics

Рассчитывает нажатия, отпускания и скорость удара (Velocity) — идеально для MIDI-клавиатур.

```go
blocks.Kinematics(cfg KeyPhysics) *KinematicsBlock

type KeyPhysics struct {
    ActivationPoint float64 // Точка срабатывания (0.0-1.0)
    ResetPoint      float64 // Точка отпускания (обычно ниже Activation)
    VelocityStart   float64 // Точка начала замера скорости
}
```

**Параметры:**
- `ActivationPoint` — при достижении этого значения срабатывает `JustPressed`
- `ResetPoint` — при опускании ниже этого значения срабатывает `JustReleased` (эффект триггера Шмитта)
- `VelocityStart` — с какой точки начинать замер времени для расчёта Velocity

**Выходные данные в State:**
- `IsPressed` — клавиша в данный момент нажата
- `JustPressed` — клавиша только что нажата (один тик)
- `JustReleased` — клавиша только что отпущена (один тик)
- `Velocity` — сила удара 0.0-1.0 (чем быстрее нажатие, тем выше)

**Расчёт Velocity:**
- 10мс и быстрее → 1.0 (максимум)
- 200мс и медленнее → ~0.01 (минимум)

**Пример:**
```go
blocks.Kinematics(blocks.KeyPhysics{
    ActivationPoint: 0.5, // Срабатывает на середине хода
    ResetPoint:      0.4, // Отпускает чуть раньше (гистерезис)
    VelocityStart:   0.1, // Замер скорости с 10% хода
})
```

---

##### DefaultPiano

Готовый пресет `KeyPhysics` для стандартной взвешенной клавиатуры фортепианного типа.

```go
var blocks.DefaultPiano = KeyPhysics{
    ActivationPoint: 0.5,  // Срабатывание на середине хода
    ResetPoint:      0.45, // Отпускание чуть раньше
    VelocityStart:   0.15, // Замер скорости с 15% хода
}
```

**Значения пресета:**
- `ActivationPoint: 0.5` — нота срабатывает на половине хода клавиши
- `ResetPoint: 0.45` — небольшой гистерезис (5%) для предотвращения «дребезга»
- `VelocityStart: 0.15` — замер скорости начинается после 15% хода (игнорирует начальный люфт)

**Использование:**
```go
// Стандартная клавиша пианино с пресетом
key := sensorflow.New(
    blocks.Normalize(200, 16000),
    blocks.Curve(blocks.EaseOutQuad),
    blocks.Kinematics(blocks.DefaultPiano), // Готовые настройки
)

// 88-клавишная клавиатура
for i := 0; i < 88; i++ {
    keys[i] = sensorflow.New(
        blocks.Normalize(200, 16000),
        blocks.Kinematics(blocks.DefaultPiano),
    )
}
```

**Когда использовать свои настройки:**
- Для синтезаторных клавиатур с коротким ходом — уменьшите `ActivationPoint`
- Для органных клавиатур — увеличьте `VelocityStart` для более мягкого отклика
- Для барабанных пэдов — уменьшите все значения для мгновенного срабатывания

---

## **Примеры использования**

### **1. Простая «Крутилка» (Потенциометр)**

Задача: Убрать шум, сделать мёртвые зоны по краям и получить значение от 0.0 до 1.0.

```go
package main

import (
    "fmt"
    "github.com/ramainen/sensorflow"
    "github.com/ramainen/sensorflow/blocks"
)

func main() {
    knob := sensorflow.New(
        blocks.Clamp(100, 16300),     // 1. Ограничиваем физический диапазон
        blocks.Normalize(100, 16300), // 2. Нормализуем в 0.0 - 1.0
        blocks.DeadZone(0.02, 0.02),  // 3. Мёртвые зоны 2% по краям
        blocks.Hysteresis(0.005),     // 4. Фильтр дребезга 0.5%
    )

    rawValues := []int{105, 108, 104, 500, 8000, 16350}
    
    for _, raw := range rawValues {
        state := knob.Process(raw)
        
        if state.Changed {
            fmt.Printf("Volume: %.1f%%\n", state.Value * 100)
        }
    }
}
```

---

### **2. Клавиша пианино с Velocity**

Задача: Клавиша фортепиано с логарифмическим ощущением нажатия и вычислением силы удара.

```go
key := sensorflow.New(
    blocks.Clamp(200, 16000),
    blocks.Normalize(200, 16000),
    blocks.Curve(blocks.EaseOutQuad),  // Музыкальная кривая
    blocks.Kinematics(blocks.KeyPhysics{
        ActivationPoint: 0.5,
        ResetPoint:      0.4,
        VelocityStart:   0.1,
    }),
)

state := key.Process(currentSensorValue)

if state.JustPressed {
    midiVelocity := uint8(state.Velocity * 127)
    PlayNote(60, midiVelocity)
}

if state.JustReleased {
    StopNote(60)
}

// Aftertouch (дожатие)
if state.IsPressed && state.Changed {
    ApplyAftertouch(state.Value)
}
```

---

### **3. Полная MIDI-клавиатура (60 клавиш)**

Задача: Обрабатывать 60 клавиш одновременно с независимыми состояниями.

```go
package main

import (
    "fmt"
    "github.com/ramainen/sensorflow"
    "github.com/ramainen/sensorflow/blocks"
)

type Keyboard struct {
    Keys [60]*sensorflow.Pipeline
}

func NewKeyboard() *Keyboard {
    kb := &Keyboard{}
    
    for i := 0; i < 60; i++ {
        kb.Keys[i] = sensorflow.New(
            blocks.Clamp(150, 16000),
            blocks.Normalize(150, 16000),
            blocks.Curve(blocks.EaseOutQuad),
            blocks.Hysteresis(0.003),
            blocks.Kinematics(blocks.KeyPhysics{
                ActivationPoint: 0.5,
                ResetPoint:      0.4,
                VelocityStart:   0.1,
            }),
        )
    }
    return kb
}

func (kb *Keyboard) ProcessAll(sensorData [60]int) {
    for i := 0; i < 60; i++ {
        state := kb.Keys[i].Process(sensorData[i])
        midiNote := uint8(36 + i)
        
        if state.JustPressed {
            velocity := uint8(state.Velocity * 127)
            fmt.Printf("Note ON: %d, Velocity: %d\n", midiNote, velocity)
        }
        
        if state.JustReleased {
            fmt.Printf("Note OFF: %d\n", midiNote)
        }
    }
}
```

---

### **4. Полный синтезатор (88 клавиш + крутилки)**

Смотрите полный пример в [cmd/example2/main.go](cmd/example2/main.go):

```go
type SynthControls struct {
    Knobs [8]*sensorflow.Pipeline   // 8 энкодеров
    Pads  [8]*sensorflow.Pipeline   // 8 пэдов
    Keys  [88]*sensorflow.Pipeline  // 88 клавиш
}
```

Этот пример демонстрирует:
- Инициализацию сотен независимых пайплайнов
- Разную логику для крутилок и клавиш
- Обработку событий в реальном времени

---

## **Запуск примеров**

### Пример 1: Демо одиночной клавиши

```bash
cd cmd/example
go run main.go
```

**Вывод:**
```
--- SensorFlow Demo ---
Raw:     0 -> 0.00
Raw:    50 -> 0.00
Raw:   100 -> 0.00
Raw:  2000 -> 0.12
Raw:  4000 -> 0.34
Raw:  8000 -> 0.68
🎹 NOTE ON!  (Vel: 0.87)
Raw: 16000 -> 1.00
...
🔇 NOTE OFF
```

### Пример 2: Демо синтезатора

```bash
cd cmd/example2
go run main.go
```

**Вывод:**
```
=== SensorFlow Architecture Demo ===
Hardware initialized: 8 Knobs, 8 Pads, 88 Keys active.

--- Simulation Start ---

> User rotates Knob 3:
[Knob #3] 0.00
[Knob #3] 0.49
[Knob #3] 1.00

> User strikes Key 42:
🎹 Key #42 ON  | Vel: 0.95

> User releases Key 42:
🔇 Key #42 OFF
```

---

## **Тестирование**

```bash
go test -v
```

Тесты проверяют:
- Работу гистерезиса с шумом
- Логику триггера Шмитта (ActivationPoint / ResetPoint)
- События JustPressed / JustReleased
- Корректность Clamp и Normalize

---

## **Масштабируемость**

Библиотека спроектирована для обработки сотен сенсоров без нагрузки на GC:

```go
type Synth struct {
    Keys [88]*sensorflow.Pipeline
}

func NewSynth() *Synth {
    s := &Synth{}
    
    pianoConfig := []sensorflow.Block{
        blocks.Normalize(200, 15000),
        blocks.Curve(blocks.EaseOutQuad),
        blocks.Kinematics(blocks.KeyPhysics{
            ActivationPoint: 0.5,
            ResetPoint:      0.4,
            VelocityStart:   0.1,
        }),
    }
    
    for i := 0; i < 88; i++ {
        s.Keys[i] = sensorflow.New(pianoConfig...)
    }
    return s
}
```

---

## **Лицензия**

MIT License. Создано для музыкантов и инженеров. 🎹
