package ml

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	ort "github.com/yalue/onnxruntime_go"
)

// DefaultModelPath — относительный путь к ONNX-весам U-Net по умолчанию.
const DefaultModelPath = "models/dieza-unet-v3.onnx"

// ResolveModelPath возвращает путь к ONNX-модели: OMR_MODEL_PATH → ./models/dieza-unet-v3.onnx →
// <рядом с бинарником>/../models/dieza-unet-v3.onnx.
func ResolveModelPath() string {
	if modelPath := os.Getenv("OMR_MODEL_PATH"); modelPath != "" {
		return modelPath
	}
	if _, err := os.Stat(DefaultModelPath); err == nil {
		return DefaultModelPath
	}
	execPath, err := os.Executable()
	if err != nil {
		return DefaultModelPath
	}
	return filepath.Join(filepath.Dir(execPath), "..", "models", "dieza-unet-v3.onnx")
}

// CheckModelAvailable проверяет наличие ONNX-модели на диске.
func CheckModelAvailable() error {
	modelPath := ResolveModelPath()
	if _, err := os.Stat(modelPath); err != nil {
		return fmt.Errorf("файл %s: %w", modelPath, err)
	}
	return nil
}

// ONNXSession wraps onnxruntime session for U-Net inference
type ONNXSession struct {
	session    *ort.DynamicAdvancedSession
	inputName  string
	outputName string
}

// sessionOptions задаёт явный intra-op параллелизм вместо дефолта ORT: замер на
// проде показал, что без этого используется лишь часть логических CPU (~4.4 из 8).
// OMR_ORT_INTRA_THREADS переопределяет число потоков для экспериментов без пересборки.
// Возвращает nil при ошибке создания опций — тогда ORT откатится на свои дефолты.
// Вызывающий код отвечает за Destroy() после создания сессии.
func sessionOptions() *ort.SessionOptions {
	opts, err := ort.NewSessionOptions()
	if err != nil {
		return nil
	}
	n := runtime.NumCPU()
	if v := os.Getenv("OMR_ORT_INTRA_THREADS"); v != "" {
		if parsed, perr := strconv.Atoi(v); perr == nil && parsed > 0 {
			n = parsed
		}
	} else {
		// По умолчанию 1: тайлы страницы обрабатываются параллельно пулом
		// воркеров (см. PredictONNX), и бенчмарк на проде показал, что много
		// однопоточных инференсов конкурентно быстрее, чем ORT-шный intra-op
		// параллелизм внутри одного вызова (4.92x на 8 тайлах: 25.5s -> 5.2s).
		n = 1
	}
	if n > 0 {
		// Fall back to ONNX Runtime default thread count if configuring intra-op threads fails.
		_ = opts.SetIntraOpNumThreads(n)
	}
	return opts
}

// NewONNXSession creates a new ONNX inference session
func NewONNXSession(modelPath string) (*ONNXSession, error) {
	if modelPath == "" {
		modelPath = ResolveModelPath()
	}
	// Путь к libonnxruntime: ORT_SHARED_LIBRARY_PATH или системный дефолт
	if p := os.Getenv("ORT_SHARED_LIBRARY_PATH"); p != "" {
		ort.SetSharedLibraryPath(p)
	}

	// Инициализация ORT-окружения (один раз)
	if !ort.IsInitialized() {
		if err := ort.InitializeEnvironment(); err != nil {
			return nil, fmt.Errorf("ort init: %w", err)
		}
	}

	modelPath, err := filepath.Abs(modelPath)
	if err != nil {
		return nil, fmt.Errorf("model path: %w", err)
	}

	if _, err := os.Stat(modelPath); err != nil {
		return nil, fmt.Errorf("model not found: %w", err)
	}

	opts := sessionOptions()
	session, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"input"},  // input names
		[]string{"logits"}, // output names
		opts,
	)
	if opts != nil {
		opts.Destroy()
	}
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	return &ONNXSession{
		session:    session,
		inputName:  "input",
		outputName: "logits",
	}, nil
}

// PredictUint8 runs U-Net inference on a tile with uint8 input
// gray: []uint8 [0,255], size h*w
// Returns logits [nClasses, H, W]
func (s *ONNXSession) PredictUint8(gray []uint8, h, w, nClasses int) ([]float32, error) {
	// Convert uint8 to float32 [0,1]
	tile := make([]float32, len(gray))
	for i, v := range gray {
		tile[i] = float32(v) / 255.0
	}
	return s.Predict(tile, h, w, nClasses)
}

// Predict runs U-Net inference on a tile
// gray: []float32 normalized [0,1], size h*w
// Returns logits [nClasses, H, W]
func (s *ONNXSession) Predict(tile []float32, h, w, nClasses int) ([]float32, error) {
	// Input shape: [1, 1, H, W]
	inputShape := ort.NewShape(1, 1, int64(h), int64(w))
	inputTensor, err := ort.NewTensor(inputShape, tile)
	if err != nil {
		return nil, fmt.Errorf("create input tensor: %w", err)
	}
	defer inputTensor.Destroy()

	outputShape := ort.NewShape(1, int64(nClasses), int64(h), int64(w))
	outputTensor, err := ort.NewEmptyTensor[float32](outputShape)
	if err != nil {
		return nil, fmt.Errorf("create output tensor: %w", err)
	}
	defer outputTensor.Destroy()

	err = s.session.Run([]ort.Value{inputTensor}, []ort.Value{outputTensor})
	if err != nil {
		return nil, fmt.Errorf("run inference: %w", err)
	}

	// Get output data
	data := outputTensor.GetData()
	// Shape: [1, nClasses, H, W] -> we want [nClasses, H, W]
	if len(data) != nClasses*h*w {
		return nil, fmt.Errorf("unexpected output size: got %d, expected %d", len(data), nClasses*h*w)
	}

	// Remove batch dimension (first dim is 1)
	return data, nil
}

// Close releases the session
func (s *ONNXSession) Close() {
	if s.session != nil {
		s.session.Destroy()
		s.session = nil
	}
}
