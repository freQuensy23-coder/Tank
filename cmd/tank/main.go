package main

import (
	"context"
	"os"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/cli"
)

func main() {
	os.Exit(cli.Main(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, app.Options{DotEnv: ".env"}))
}
