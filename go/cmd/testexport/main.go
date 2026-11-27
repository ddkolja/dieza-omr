package main

import (
	"fmt"
	"dieza-omr/internal/engine/export"
)

func main() {
	score := &export.Score{
		Title: "Test Score",
		Parts: []export.Part{
			{ID: "P1", Name: "Music"},
		},
		Measures: []export.Measure{
			{
				Number: 1,
				Voices: map[string][]export.Note{
					"P1": {
						{
							Pitch:    export.Pitch{Step: "C", Octave: 4, Alter: 0},
							Duration: 4,
							Type:     "quarter",
						},
						{
							Pitch:    export.Pitch{Step: "D", Octave: 4, Alter: 0},
							Duration: 4,
							Type:     "quarter",
						},
					},
				},
			},
		},
	}

	if err := export.MusicXML(score, "/tmp/test.musicxml"); err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Println("OK: MusicXML exported to /tmp/test.musicxml")
}
