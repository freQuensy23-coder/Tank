package main

import (
	"context"
	"os"

	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

func main() {
	os.Exit(tank.RunCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, tank.ServiceSpec{DotEnv: ".env"}))
}
