package main

import (
	"context"
	"os"

	"github.com/freQuensy23-coder/Tank/internal/compare"
)

func main() {
	os.Exit(compare.Main(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
