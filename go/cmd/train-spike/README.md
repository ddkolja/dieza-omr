# Exact v3 GoMLX training spike

This standalone Go 1.27 module imports the existing owned `models/dieza-unet-v3.onnx`, runs one full-network SGD step (all 46 initializers), and validates a separate candidate with ONNX Runtime. It does not change the worker, production model, or `go/go.mod`.

## Run locally

Use Go 1.27.4 or newer, a CGO toolchain, `patch`, and a native ONNX Runtime shared library with C API 31 (tested on macOS arm64 with ORT 1.32.0; no Python runtime is used). Set `ORT_SHARED_LIBRARY_PATH` to the absolute dylib/so path. Use the aligned, seed-42 synthetic PNG pair under `.local-data/synth-go-seed42`; if absent, generate it using [the documented command](../../../docs/go-training.md#синтетическая-пара-из-musicxml), which requires both `verovio` and `resvg` on PATH. The existing pair was structurally validated, not independently annotated. `resvg` was not on PATH for this run, so the pair was reused.

From the repository root:

```sh
cd go/cmd/train-spike
# With ORT_SHARED_LIBRARY_PATH already exported:
sh ./with-converter-patch.sh test -count=1 -v
sh ./with-converter-patch.sh run . \
  -model ../../../models/dieza-unet-v3.onnx \
  -data ../../../.local-data/synth-go-seed42 \
  -out ../../../.local-data/gomlx-spike/candidate.onnx
```

The output must be a new path; the command does not overwrite files. An output left by a failed verification is not a verified candidate. The shell wrapper downloads the pinned converter through Go modules, patches a fresh copy under `.local-data/gomlx-spike/`, and uses a temporary `-modfile` replacement to leave both tracked modules and the global module cache unchanged. Scratch copies are retained for inspection. An unpatched control, `GOWORK=off go test -count=1 -v` with the same ORT path, passes forward parity but **fails** backward graph construction with `failed to set up reverse Convolve() for gradient: spatial dimension 0 outputDimStart=1 > 0, which is out-of-bounds`.

## Result and boundary

Go 1.27.4 darwin/arm64; `onnx-gomlx` v0.5.34 **with the local patch**, GoMLX v0.28.37, Go CPU `compute` and `compute-onnx` v0.1.31, and `onnxruntime_go` v1.38.0. The unpatched v0.5.35 / GoMLX v0.28.38 / compute v0.1.32 control failed with the same error. The patch replaces the converter's input-dilated convolution lowering of `ConvTranspose` with explicit zero insertion and edge padding, then a valid convolution. Only the GoMLX lowering changes; the candidate retains the entire original protobuf except for initializer raw bytes.

Measured CLI run (32×32 at x=1264, y=128; 759 BG, 54 Staff, 96 HeadBlack, 115 Other):

```text
parsed original: IR=8 nodes=49 initializers=46
GoMLX loss_before=0.192694888 elapsed=35.845042ms
original ORT=1.32.0 logits_max_abs=1.71661377e-05 tolerance=0.001 ORT_loss=0.192694930
SGD loss=0.192694888 lr=0.01 grad_l2=2.93230247 elapsed=114.819ms
GoMLX loss_after=0.138902321
initializer ups.0.weight raw_sha256 1b8032bc4b9a684e2c8e4e074bfbcbe2ccc876ebdd1feb05c94f236ab7ef86ea -> 3a7e8f3c66fb59a910d9d0a5b7443fe97652c111e0365a66d8f692241d742e5a
changed_initializers=46/46; ONNX otherwise identical
candidate ORT=1.32.0 logits_max_abs=1.71661377e-05 tolerance=0.001 ORT_loss=0.138902335
ORT original_vs_candidate logits_max_abs=4.04720306 total=319.979667ms
```

The CLI took 1.944s wall including build/wrapper. This verifies one update of the existing graph on one synthetic crop, not training from scratch, recognition quality, another input shape, support for arbitrary `ConvTranspose` attributes, or production readiness. Before integrating, get the backward fix upstream with small operator-level forward and finite-difference gradient tests and verify additional tile shapes and independent real-scan masks.
