// Command dieza-dump — отладочный дамп стадий конвейера.
package main

import (
	"log"
	"os"

	"dieza-omr/internal/dieza"
)

func main() {
	mode := "chords"
	args := os.Args[1:]
	if len(args) > 1 {
		mode = args[0]
		args = args[1:]
	}
	var err error
	switch mode {
	case "chords":
		err = dieza.DebugChords(args[0])
	case "sums":
		err = dieza.DebugSums(args[0])
	case "merge":
		err = dieza.DebugMerge(args[0])
	case "events":
		err = dieza.DebugEvents(args[0])
	case "stage":
		err = dieza.DebugStage(args[0])
	}
	if err != nil {
		log.Fatal(err)
	}
}
