package engine

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/davidbyttow/govips/v2/vips"
)

// libvips cannot be stopped and restarted within one process,
// so both tests share a single engine lifetime.
var vipsReady bool

func ensureEngine(t *testing.T) {
	t.Helper()
	if !vipsReady {
		if err := Init(false); err != nil {
			t.Fatalf("failed to initialize engine: %v", err)
		}
		vipsReady = true
	}
}

func TestMain(m *testing.M) {
	code := m.Run()
	if vipsReady {
		Shutdown()
	}
	os.Exit(code)
}

func TestProcessImage(t *testing.T) {
	ensureEngine(t)

	// 1x1 pixel transparent GIF
	gifData := []byte{
		0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00,
		0x01, 0x00, 0x80, 0x00, 0x00, 0xff, 0xff, 0xff,
		0x00, 0x00, 0x00, 0x21, 0xf9, 0x04, 0x01, 0x00,
		0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00,
		0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
		0x01, 0x00, 0x3b,
	}

	tempDir := t.TempDir()
	tempFile := filepath.Join(tempDir, "test.gif")
	if err := os.WriteFile(tempFile, gifData, 0644); err != nil {
		t.Fatalf("failed to write test GIF: %v", err)
	}

	// Test WebP conversion.
	webpFile := filepath.Join(tempDir, "test.webp")
	if err := ProcessImage(tempFile, webpFile, "webp", 75, 0); err != nil {
		t.Fatalf("ProcessImage webp failed: %v", err)
	}

	fi, err := os.Stat(webpFile)
	if err != nil {
		t.Fatalf("failed to stat processed file: %v", err)
	}
	if fi.Size() == 0 {
		t.Error("processed file is empty")
	}

	// Test AVIF conversion.
	support := GetSupport()
	if support.AvifSave {
		tempFile2 := filepath.Join(tempDir, "test2.gif")
		if err := os.WriteFile(tempFile2, gifData, 0644); err != nil {
			t.Fatalf("failed to write test GIF 2: %v", err)
		}

		avifFile := filepath.Join(tempDir, "test2.avif")
		if err := ProcessImage(tempFile2, avifFile, "avif", 75, 0); err != nil {
			t.Fatalf("ProcessImage avif failed: %v", err)
		}

		fi2, err := os.Stat(avifFile)
		if err != nil {
			t.Fatalf("failed to stat processed file 2: %v", err)
		}
		if fi2.Size() == 0 {
			t.Error("processed file 2 is empty")
		}
	} else {
		t.Log("Skipping AVIF test because it is not supported in this build")
	}
}

func TestProcessImageResize(t *testing.T) {
	ensureEngine(t)

	// Build a 200x100 PNG.
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			src.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}

	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "big.png")
	f, err := os.Create(srcFile)
	if err != nil {
		t.Fatalf("failed to create test PNG: %v", err)
	}
	if err := png.Encode(f, src); err != nil {
		_ = f.Close()
		t.Fatalf("failed to encode test PNG: %v", err)
	}
	_ = f.Close()

	tempFile3 := filepath.Join(tempDir, "small.png")
	if err := os.WriteFile(tempFile3, mustPNG(t, image.NewRGBA(image.Rect(0, 0, 10, 4))), 0644); err != nil {
		t.Fatalf("failed to write small test PNG: %v", err)
	}

	outBig := filepath.Join(tempDir, "big.webp")
	if err := ProcessImage(srcFile, outBig, "webp", 75, 100); err != nil {
		t.Fatalf("ProcessImage with maxEdge failed: %v", err)
	}

	w, h, err := loadDimensions(outBig)
	if err != nil {
		t.Fatalf("failed to inspect resized output: %v", err)
	}
	if w != 100 || h != 50 {
		t.Errorf("expected downscaled dimensions 100x50, got %dx%d", w, h)
	}

	// Downscale only: an image already smaller than the preset passes through.
	outSmall := filepath.Join(tempDir, "small.webp")
	if err := ProcessImage(tempFile3, outSmall, "webp", 75, 1280); err != nil {
		t.Fatalf("ProcessImage passthrough failed: %v", err)
	}

	w, h, err = loadDimensions(outSmall)
	if err != nil {
		t.Fatalf("failed to inspect passthrough output: %v", err)
	}
	if w != 10 || h != 4 {
		t.Errorf("expected untouched dimensions 10x4, got %dx%d", w, h)
	}
}

func TestProcessImageOutputFormats(t *testing.T) {
	ensureEngine(t)
	support := GetSupport()

	// Build a small opaque source image.
	src := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			src.Set(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 16), B: 64, A: 255})
		}
	}

	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "src.png")
	f, err := os.Create(srcFile)
	if err != nil {
		t.Fatalf("failed to create source image: %v", err)
	}
	if err := png.Encode(f, src); err != nil {
		_ = f.Close()
		t.Fatalf("failed to encode source image: %v", err)
	}
	_ = f.Close()

	formats := []struct {
		name      string
		supported bool
	}{
		{"webp", support.WebpSave},
		{"avif", support.AvifSave},
		{"jpeg", support.JpegSave},
		{"png", support.PngSave},
		{"tiff", support.TiffSave},
		{"jxl", support.JxlSave},
	}

	for _, format := range formats {
		t.Run(format.name, func(t *testing.T) {
			if !format.supported {
				t.Skipf("skipping %s because it is not supported in this build", format.name)
			}

			outFile := filepath.Join(t.TempDir(), "out."+format.name)
			if err := ProcessImage(srcFile, outFile, format.name, 75, 0); err != nil {
				t.Fatalf("ProcessImage %s failed: %v", format.name, err)
			}

			fi, err := os.Stat(outFile)
			if err != nil {
				t.Fatalf("failed to stat %s output: %v", format.name, err)
			}
			if fi.Size() == 0 {
				t.Errorf("%s output is empty", format.name)
			}

			w, h, err := loadDimensions(outFile)
			if err != nil {
				t.Fatalf("failed to load %s output: %v", format.name, err)
			}
			if w != 16 || h != 16 {
				t.Errorf("expected dimensions 16x16, got %dx%d", w, h)
			}
		})
	}
}

func mustPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode PNG: %v", err)
	}
	return buf.Bytes()
}

func loadDimensions(path string) (int, int, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	img, err := vips.NewImageFromBuffer(buf)
	if err != nil {
		return 0, 0, err
	}
	defer img.Close()
	return img.Width(), img.Height(), nil
}
