package ml

import (
	"fmt"

	ort "github.com/yalue/onnxruntime_go"
)

// ORTPredictor wraps onnxruntime-go for U-Net inference
type ORTPredictor struct {
	session  *ort.DynamicAdvancedSession
	inputName  string
	outputName string
}

// NewORTPredictor creates a new ONNX Runtime predictor
func NewORTPredictor(modelPath string) (*ORTPredictor, error) {
	// Initialize ORT environment
	err := ort.InitializeEnvironment()
	if err != nil {
		return nil, fmt.Errorf("ort init: %w", err)
	}

	// Create session options
	sessOpts, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("session opts: %w", err)
	}
	defer sessOpts.Destroy()

	// Set graph optimization level
	sessOpts.SetGraphOptimizationLevel(ort.GraphOptimizationLevelEnableAll)

	// Create session
	session, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"input"},
		[]string{"logits"},
		sessOpts,
	)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	return &ORTPredictor{
		session:    session,
		inputName:  "input",
		outputName: "logits",
	}, nil
}

// Predict runs U-Net inference on grayscale image
// gray: []uint8, H*W (row-major), values 0-255
// Returns cls []uint8 (H*W) and head probabilities []float32 (H*W)
func (p *ORTPredictor) Predict(gray []uint8, h, w int) ([]uint8, []float32, error) {
	// Pad to multiple of 32
	ph := h % 32
	pw := w % 32
	if ph != 0 {
		ph = 32 - ph
	}
	if pw != 0 {
		pw = 32 - pw
	}
	Hh, Ww := h+ph, w+pw

	// Pad with 255 (white)
	padded := make([]float32, Hh*Ww)
	for y := 0; y < Hh; y++ {
		for x := 0; x < Ww; x++ {
			v := float32(255)
			if y < h && x < w {
				v = float32(gray[y*w+x])
			}
			padded[y*Ww+x] = v / 255.0
		}
	}

	// Create input tensor [1, 1, H, W]
	inputShape := ort.NewShape(1, 1, int64(Hh), int64(Ww))
	inputTensor, err := ort.NewTensor(inputShape, padded)
	if err != nil {
		return nil, nil, fmt.Errorf("input tensor: %w", err)
	}
	defer inputTensor.Destroy()

	// Run inference
	inputValues := []ort.Value{inputTensor}
	outputValues := make([]ort.Value, 1) // pre-allocate for 1 output
	err = p.session.Run(inputValues, outputValues)
	if err != nil {
		return nil, nil, fmt.Errorf("run: %w", err)
	}
	defer outputValues[0].Destroy()

	// Get output: [1, 24, H, W]
	outputTensor := outputValues[0].(*ort.Tensor[float32])
	logits := outputTensor.GetData()
	
	// Softmax + argmax per pixel
	cls := make([]uint8, h*w)
	head := make([]float32, h*w)
	
	const NClasses = 24
	const ClassHeadBlack = 11
	const ClassHeadHalf = 12
	const ClassHeadWhole = 13

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := y*Ww + x
			best := 0
			bestV := float32(-1)
			var hv float32
			for c := 0; c < NClasses; c++ {
				v := logits[c*Hh*Ww + p]
				if c >= ClassHeadBlack && c <= ClassHeadWhole {
					hv += v
				}
				if v > bestV {
					bestV = v
					best = c
				}
			}
			cls[y*w+x] = uint8(best)
			head[y*w+x] = hv
		}
	}

	return cls, head, nil
}

// Close releases resources
func (p *ORTPredictor) Close() error {
	if p.session != nil {
		p.session.Destroy()
		p.session = nil
	}
	return nil
}