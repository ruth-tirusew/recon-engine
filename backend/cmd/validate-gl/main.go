package main

import (
	"fmt"
	"os"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/ingestion"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/validate-gl <csv>")
		os.Exit(1)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()

	result, err := ingestion.ParseGL(uuid.New(), f)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("rows: %d errors: %d\n", len(result.Rows), len(result.Errors))
	for i, e := range result.Errors {
		if i >= 5 {
			fmt.Printf("... and %d more errors\n", len(result.Errors)-5)
			break
		}
		fmt.Printf("  row %d col %s: %s\n", e.Row, e.Column, e.Message)
	}
	if len(result.Errors) > 0 {
		os.Exit(1)
	}
}
