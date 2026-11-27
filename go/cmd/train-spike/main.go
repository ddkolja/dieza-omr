package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/gomlx/compute-onnx/support/protos"
	"github.com/gomlx/compute/gobackend"
	. "github.com/gomlx/gomlx/core/graph"
	"github.com/gomlx/gomlx/core/tensors"
	"github.com/gomlx/gomlx/ml/model"
	"github.com/gomlx/gomlx/ml/train/loss"
	"github.com/gomlx/onnx-gomlx/onnx/parser"
	ort "github.com/yalue/onnxruntime_go"
	"google.golang.org/protobuf/proto"
)

const side, classes = 32, 24
const lr, parityTol = 1e-2, 1e-3
const exactV3SHA = "648ac69dd775599963f0dfe6012b2e6c20a2f24b4662ccde0fb528fc1bace10d"

type result struct {
	before, after, ortDelta float64
	changed                 int
}

func main() {
	source := flag.String("model", "", "existing owned Dieza v3 ONNX")
	pair := flag.String("data", "", "directory with tile.png and tile_label.png")
	dest := flag.String("out", "", "new candidate path (must not exist)")
	flag.Parse()
	if _, err := run(*source, *pair, os.Getenv("ORT_SHARED_LIBRARY_PATH"), *dest); err != nil {
		log.Fatal(err)
	}
}

func gray(path string) (*image.Gray, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	g, ok := img.(*image.Gray)
	if !ok {
		return nil, fmt.Errorf("%s: expected 8-bit grayscale", path)
	}
	return g, nil
}

func crop(dir string) ([]float32, []int32, error) {
	img, err := gray(filepath.Join(dir, "tile.png"))
	if err != nil {
		return nil, nil, err
	}
	mask, err := gray(filepath.Join(dir, "tile_label.png"))
	if err != nil {
		return nil, nil, err
	}
	b := img.Bounds()
	if b != mask.Bounds() {
		return nil, nil, fmt.Errorf("image/mask bounds differ")
	}
	for y := b.Min.Y; y+side <= b.Max.Y; y += side / 2 {
		for x := b.Min.X; x+side <= b.Max.X; x += side / 2 {
			var hist [classes]int
			inputs := make([]float32, side*side)
			labels := make([]int32, side*side)
			for i := range inputs {
				px, py := x+i%side, y+i/side
				id := mask.GrayAt(px, py).Y
				if id >= classes {
					return nil, nil, fmt.Errorf("invalid class %d at (%d,%d)", id, px, py)
				}
				hist[id]++
				labels[i] = int32(id)
				inputs[i] = float32(img.GrayAt(px, py).Y) / 255
			}
			if hist[0] > 0 && hist[1] > 0 && hist[3] >= 32 {
				fmt.Printf("crop x=%d y=%d size=%dx%d histogram=%v\n", x, y, side, side, hist)
				return inputs, labels, nil
			}
		}
	}
	return nil, nil, fmt.Errorf("no crop containing background, staff and at least 32 black-head pixels")
}

func readModel(path, expectedSHA string) (*protos.ModelProto, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if expectedSHA != "" && fmt.Sprintf("%x", sha256.Sum256(raw)) != expectedSHA {
		return nil, fmt.Errorf("%s: expected exact v3 SHA-256 %s", path, expectedSHA)
	}
	m := new(protos.ModelProto)
	if err = proto.Unmarshal(raw, m); err != nil {
		return nil, err
	}
	return m, nil
}

func initializers(before, after *protos.ModelProto) (int, error) {
	a, b := before.GetGraph().GetInitializer(), after.GetGraph().GetInitializer()
	if len(a) != 46 || len(b) != len(a) {
		return 0, fmt.Errorf("unexpected initializer counts: %d -> %d", len(a), len(b))
	}
	changed := 0
	for i, old := range a {
		rawA, rawB := old.RawData, b[i].RawData
		if len(rawA) == 0 || len(rawA) != len(rawB) {
			return 0, fmt.Errorf("unexpected raw data length for %s", old.Name)
		}
		hashA, hashB := sha256.Sum256(rawA), sha256.Sum256(rawB)
		if hashA != hashB {
			if changed == 0 {
				fmt.Printf("initializer %s raw_sha256 %x -> %x\n", old.Name, hashA, hashB)
			}
			changed++
		}
		old.RawData = nil
		b[i].RawData = nil
	}
	if !proto.Equal(before, after) {
		return 0, fmt.Errorf("ONNX differs outside initializer raw data")
	}
	if changed != len(a) {
		return 0, fmt.Errorf("expected all %d initializers to change, got %d", len(a), changed)
	}
	fmt.Printf("changed_initializers=%d/%d; ONNX otherwise identical\n", changed, len(a))
	return changed, nil
}

func ortLogits(path string, data []float32) ([]float32, error) {
	x, err := ort.NewTensor(ort.NewShape(1, 1, side, side), data)
	if err != nil {
		return nil, err
	}
	defer x.Destroy()
	y, err := ort.NewEmptyTensor[float32](ort.NewShape(1, classes, side, side))
	if err != nil {
		return nil, err
	}
	defer y.Destroy()
	s, err := ort.NewAdvancedSession(path, []string{"input"}, []string{"logits"}, []ort.Value{x}, []ort.Value{y}, nil)
	if err != nil {
		return nil, err
	}
	defer s.Destroy()
	if err = s.Run(); err != nil {
		return nil, err
	}
	return append([]float32(nil), y.GetData()...), nil
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
func maxDiff(a, b []float32) (float64, error) {
	if len(a) != classes*side*side || len(a) != len(b) {
		return 0, fmt.Errorf("wrong logit lengths %d/%d", len(a), len(b))
	}
	var result float64
	for i, x := range a {
		d := math.Abs(float64(x) - float64(b[i]))
		if !finite(d) {
			return 0, fmt.Errorf("nonfinite logits at %d", i)
		}
		result = max(result, d)
	}
	return result, nil
}

// Independent float64 cross-entropy on NCHW logits, using log-sum-exp.
func ortCE(logits []float32, ids []int32) float64 {
	var total float64
	for i, id := range ids {
		hi := math.Inf(-1)
		for c := range classes {
			hi = max(hi, float64(logits[c*len(ids)+i]))
		}
		var expSum float64
		for c := range classes {
			expSum += math.Exp(float64(logits[c*len(ids)+i]) - hi)
		}
		total += hi + math.Log(expSum) - float64(logits[int(id)*len(ids)+i])
	}
	return total / float64(len(ids))
}

func run(source, pair, dylib, dest string) (r result, err error) {
	if source == "" || pair == "" || dylib == "" || dest == "" {
		return r, fmt.Errorf("require -model, -data, -out and ORT_SHARED_LIBRARY_PATH")
	}
	started := time.Now()
	pixels, ids, err := crop(pair)
	if err != nil {
		return r, err
	}
	original, err := readModel(source, exactV3SHA)
	if err != nil {
		return r, err
	}
	m, err := parser.ParseFile(source)
	if err != nil {
		return r, err
	}
	defer m.Close()
	m.DisableFusion()
	fmt.Printf("parsed original: IR=%d nodes=%d initializers=%d\n", original.IrVersion, len(original.Graph.Node), len(original.Graph.Initializer))
	backend, err := gobackend.New("")
	if err != nil {
		return r, err
	}
	defer backend.Finalize()
	store := model.NewStore()
	defer store.Finalize()
	if err = m.VariablesToScope(store.RootScope()); err != nil {
		return r, err
	}
	x := tensors.FromFlatDataAndDimensions(pixels, 1, 1, side, side)
	defer x.FinalizeAll()
	y := tensors.FromFlatDataAndDimensions(ids, 1, side, side, 1)
	defer y.FinalizeAll()
	forward := func(scope *model.Scope, x, y *Node) (logits, ce *Node) {
		logits = m.CallGraph(scope, x.Graph(), map[string]*Node{"input": x}, "logits")[0]
		ce = loss.SparseCategoricalCrossEntropyLogits([]*Node{y}, []*Node{TransposeAllDims(logits, 0, 2, 3, 1)})
		return
	}
	eval, err := model.NewExec(backend, store, forward)
	if err != nil {
		return r, err
	}
	evalPair := func() ([]float32, float64, error) {
		o, err := eval.Exec(x, y)
		if err != nil {
			return nil, 0, err
		}
		defer o[0].FinalizeAll()
		defer o[1].FinalizeAll()
		flat, err := tensors.CopyFlatData[float32](o[0])
		return flat, float64(tensors.ToScalar[float32](o[1])), err
	}
	start := time.Now()
	before, ce, err := evalPair()
	if err != nil {
		return r, fmt.Errorf("GoMLX forward/loss: %w", err)
	}
	r.before = ce
	fmt.Printf("GoMLX loss_before=%.9f elapsed=%s\n", ce, time.Since(start))
	ort.SetSharedLibraryPath(dylib)
	if err = ort.InitializeEnvironment(); err != nil {
		return r, err
	}
	defer ort.DestroyEnvironment()
	known, err := ortLogits(source, pixels)
	if err != nil {
		return r, err
	}
	compare := func(label string, a, b []float32, ce float64) error {
		d, err := maxDiff(a, b)
		if err != nil {
			return err
		}
		ref := ortCE(b, ids)
		fmt.Printf("%s ORT=%s logits_max_abs=%.9g tolerance=%.9g ORT_loss=%.9f\n", label, ort.GetVersion(), d, parityTol, ref)
		if d > parityTol || !finite(ce) || math.Abs(ref-ce) > parityTol {
			return fmt.Errorf("%s numerical parity failed", label)
		}
		return nil
	}
	if err = compare("original", before, known, r.before); err != nil {
		return r, err
	}
	step, err := model.NewExec(backend, store, func(scope *model.Scope, x, y *Node) (*Node, *Node) {
		_, ce := forward(scope, x, y)
		var vars []*model.Variable
		var nodes []*Node
		for v := range scope.IterVariables() {
			vars = append(vars, v)
			nodes = append(nodes, v.ValueGraph(x))
		}
		if len(vars) != 46 {
			panic(fmt.Sprintf("expected 46 gradient targets, got %d", len(vars)))
		}
		grads := Gradient(ce, nodes...)
		sq := Scalar(x.Graph(), x.DType(), 0)
		for i, v := range vars {
			sq = Add(sq, ReduceAllSum(Square(grads[i])))
			v.SetValueGraph(Sub(nodes[i], MulScalar(grads[i], lr)))
		}
		return ce, Sqrt(sq)
	})
	if err != nil {
		return r, err
	}
	defer eval.Finalize()
	defer step.Finalize()
	start = time.Now()
	out, err := step.Exec(x, y)
	if err != nil {
		return r, fmt.Errorf("GoMLX backward/SGD: %w", err)
	}
	defer out[0].FinalizeAll()
	defer out[1].FinalizeAll()
	stepCE, norm := float64(tensors.ToScalar[float32](out[0])), float64(tensors.ToScalar[float32](out[1]))
	fmt.Printf("SGD loss=%.9f lr=%g grad_l2=%.9g elapsed=%s\n", stepCE, lr, norm, time.Since(start))
	if !finite(stepCE) || math.Abs(stepCE-r.before) > parityTol || !finite(norm) || norm <= 0 {
		return r, fmt.Errorf("invalid backward values")
	}
	after, ce, err := evalPair()
	if err != nil {
		return r, err
	}
	r.after = ce
	fmt.Printf("GoMLX loss_after=%.9f\n", ce)
	if !finite(ce) || ce >= r.before {
		return r, fmt.Errorf("loss did not decrease")
	}
	if err = m.ScopeToONNX(store.RootScope()); err != nil {
		return r, err
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return r, err
	}
	writeErr := m.Write(f)
	closeErr := f.Close()
	if writeErr != nil {
		return r, writeErr
	}
	if closeErr != nil {
		return r, closeErr
	}
	candidate, err := readModel(dest, "")
	if err != nil {
		return r, err
	}
	r.changed, err = initializers(original, candidate)
	if err != nil {
		return r, err
	}
	updated, err := ortLogits(dest, pixels)
	if err != nil {
		return r, err
	}
	if err = compare("candidate", after, updated, r.after); err != nil {
		return r, err
	}
	r.ortDelta, err = maxDiff(known, updated)
	if err != nil {
		return r, err
	}
	if r.ortDelta <= parityTol {
		return r, fmt.Errorf("ORT candidate unchanged within tolerance")
	}
	fmt.Printf("ORT original_vs_candidate logits_max_abs=%.9g total=%s\n", r.ortDelta, time.Since(started))
	return r, nil
}
