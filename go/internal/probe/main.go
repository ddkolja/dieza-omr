package main

import (
	"fmt"
	"os"

	"dieza-omr/internal/dieza"
)

func main() {
	sheets, err := dieza.ReadProject(os.Args[1])
	if err != nil {
		fmt.Println("ERR", err)
		return
	}
	fmt.Fprintln(os.Stderr, "sheets:", len(sheets))
	for si, sh := range sheets {
		fmt.Fprintln(os.Stderr, "sheet", si, "systems:", len(sh.Systems), "syms:", len(sh.SymsList), "rels:", len(sh.Rel))
	}
	measures, _ := dieza.BuildScore(sheets, nil, false)
	fmt.Fprintln(os.Stderr, "measures:", len(measures))
	if len(measures) > 0 {
		fmt.Fprintln(os.Stderr, "voices0:", len(measures[0].Voices))
	}
	dieza.DebugSums(os.Args[1])
}
