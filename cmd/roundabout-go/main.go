package main

import (
	"context"
	"os"

	"github.com/rajparekh07/roundabout-go/internal/roundabout"
)

func main() {
	os.Exit(roundabout.RunCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
