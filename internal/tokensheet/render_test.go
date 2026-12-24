package tokensheet

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const notRendered = "GitHub-style diff image could not be rendered"

func replaceRenderer(t *testing.T, script string) (folder string) {
	t.Helper()
	folder = t.TempDir()
	if script != "" {
		if err := os.WriteFile(filepath.Join(folder, renderer), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder+":/usr/bin:/bin")
	if script == "" {
		t.Setenv("PATH", folder)
	}
	return folder
}

func TestTheRendererGetsThePictureOnItsInput(t *testing.T) {
	folder := replaceRenderer(t, `echo "$@" > "$(dirname "$0")/arguments"; cat > "$(dirname "$0")/input"; printf 'PNG'`)
	image, err := (&Service{}).DiffPNG(testkit.Context(t), token, "Old", "Current")
	if err != nil || string(image) != "PNG" {
		t.Fatalf("%q %v", image, err)
	}
	arguments, err := os.ReadFile(filepath.Join(folder, "arguments"))
	if err != nil || string(arguments) != "--format png\n" {
		t.Fatalf("%q %v", arguments, err)
	}
	input, err := os.ReadFile(filepath.Join(folder, "input"))
	if err != nil || string(input) != diffSVG(token, "Old", "Current") {
		t.Fatalf("%q %v", input, err)
	}
}

func TestAPictureThatCannotBeDrawnIsAnError(t *testing.T) {
	for name, script := range map[string]string{"absent": "", "failing": "cat > /dev/null; exit 1"} {
		t.Run(name, func(t *testing.T) {
			replaceRenderer(t, script)
			_, err := (&Service{}).DiffPNG(testkit.Context(t), token, "Old", "Current")
			if fault.KindOf(err) != string(fault.RuntimeError) || err.Error() != notRendered {
				t.Fatal(err)
			}
		})
	}
}

func TestACancelledPictureIsNotAFailureOfTheRenderer(t *testing.T) {
	ctx, cancel := context.WithCancel(testkit.Context(t))
	cancel()
	if _, err := (&Service{}).DiffPNG(ctx, token, "Old", "Current"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTheRealRendererDrawsThePicture(t *testing.T) {
	before := strings.Repeat("Old line & <more>\n", diffMaxRows/2)
	image, err := (&Service{}).DiffPNG(testkit.Context(t), token, before, strings.ReplaceAll(before, "Old", "New"))
	if err != nil {
		t.Fatal(err)
	}
	size, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || size.Width != diffWidth || size.Height < 100+diffRowHeight*(diffMaxRows/2) || size.Width+size.Height > 10_000 {
		t.Fatalf("%+v %v", size, err)
	}
}
