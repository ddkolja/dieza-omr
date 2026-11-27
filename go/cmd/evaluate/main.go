// Command evaluate compares two MusicXML files without running recognition.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"dieza-omr/internal/evaluate"
)

var sets = []string{"choir", "guitar", "klavier", "manuscript", "piano", "scan"}

func main() {
	set := flag.String("set", "", "Проверить наличие пар в наборе (choir, guitar, klavier, manuscript, piano, scan)")
	all := flag.Bool("all", false, "Проверить наличие пар во всех шести наборах")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Использование: evaluate ACTUAL.musicxml REFERENCE.musicxml | evaluate -set NAME | evaluate -all")
		flag.PrintDefaults()
	}
	flag.Parse()

	switch {
	case *set == "" && !*all && flag.NArg() == 2:
		result, err := evaluate.EvaluateFile(flag.Arg(0), flag.Arg(1))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Ноты: %d/%d\nТакты: %d/%d\n", result.CorrectNotes, result.TotalNotes, result.CorrectMeasures, result.TotalMeasures)
	case !*all && slices.Contains(sets, *set) && flag.NArg() == 0:
		fmt.Fprintf(os.Stderr, "%s: %v\n", *set, evaluate.SetDiagnostic(filepath.Join("testsets", *set)))
		os.Exit(1)
	case *all && *set == "" && flag.NArg() == 0:
		for _, name := range sets {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, evaluate.SetDiagnostic(filepath.Join("testsets", name)))
		}
		os.Exit(1)
	default:
		flag.Usage()
		os.Exit(2)
	}
}
