// Command train generates and validates segmentation datasets; it cannot yet train U-Net.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"dieza-omr/internal/ml"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("train", flag.ContinueOnError)
	flags.SetOutput(stderr)
	data := flags.String("data", "../ml_data", "directory with tile.png + tile_label.png pairs")
	check := flags.Bool("check-data", false, "validate pairs and report class coverage without training")
	source := flags.String("synth-musicxml", "", "engrave one MusicXML file into a synthetic image/mask pair in a new -data directory")
	page := flags.Int("page", 1, "Verovio page to engrave (1-based; synthetic mode)")
	seed := flags.Int64("seed", 42, "deterministic engraving seed (synthetic mode)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "train: unexpected positional arguments; see -help")
		return 2
	}
	if *source != "" {
		if *check {
			fmt.Fprintln(stderr, "train: -check-data and -synth-musicxml are mutually exclusive")
			return 2
		}
		explicitData := false
		flags.Visit(func(f *flag.Flag) { explicitData = explicitData || f.Name == "data" })
		if !explicitData || *data == "" {
			fmt.Fprintln(stderr, "train: -synth-musicxml requires an explicit -data directory")
			return 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := ml.GenerateSyntheticPage(ctx, *source, *data, *page, *seed); err != nil {
			fmt.Fprintf(stderr, "train: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "synthetic pairs=1 page=%d seed=%d data=%q\n", *page, *seed, *data)
		return 0
	}
	if !*check {
		fmt.Fprintln(stderr, "train: optimizer/backpropagation and ONNX export are not implemented; use -check-data or -synth-musicxml")
		return 1
	}
	summary, err := ml.InspectTrainingData(*data)
	if err != nil {
		fmt.Fprintf(stderr, "train: %v\n", err)
		return 1
	}
	var total uint64
	present := 0
	for _, count := range summary.ClassPixels {
		total += count
		if count > 0 {
			present++
		}
	}
	fmt.Fprintf(stdout, "pairs=%d pixels=%d classes_present=%d/%d (structural validation only)\n", summary.Pairs, total, present, ml.NClasses)
	for id, count := range summary.ClassPixels {
		fmt.Fprintf(stdout, "%02d %s %d\n", id, ml.ClassNames[id], count)
	}
	return 0
}
