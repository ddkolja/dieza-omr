// Command dieza-run — CLI конвейера dieza_engine (перенос run.py):
// dieza-run project.omr out.musicxml [--title T] [--brief]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"

	"dieza-omr/internal/dieza"
)

func main() {
	brief := flag.Bool("brief", false, "не печатать список расхождений")
	flag.Parse()
	args := flag.Args()
	if len(args) < 2 {
		log.Fatal("usage: dieza-run project.omr out.musicxml [--title T] [--brief]")
	}
	omr, out := args[0], args[1]
	title := "Score"
	for i := 2; i < len(args)-1; i++ {
		if args[i] == "--title" {
			title = args[i+1]
		}
	}
	rep, err := dieza.Run(omr, out, title)
	if err != nil {
		log.Fatal(err)
	}
	data, _ := json.MarshalIndent(rep, "", " ")
	if *brief {
		var b map[string]any
		_ = json.Unmarshal(data, &b)
		delete(b, "mismatches")
		data, _ = json.MarshalIndent(b, "", " ")
	}
	fmt.Println(string(data))
}
