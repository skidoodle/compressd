package engine

import (
	"fmt"
	"os"
	"strings"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/skidoodle/compressd/engine/vips_bridge"
	"github.com/skidoodle/compressd/logger"
)

// ProcessImage loads, resizes, encodes, and saves the image to the target path.
// It uses a temporary file and renames it at the end to ensure the update is atomic.
// If maxEdge is greater than zero, the image is downscaled (never upscaled) so
// that its longest edge fits within maxEdge pixels.
func ProcessImage(srcPath string, targetPath string, format string, quality int, maxEdge int) error {
	fi, err := os.Stat(srcPath)
	if err != nil {
		return fmt.Errorf("failed to stat source file: %w", err)
	}
	expectedSize := fi.Size()

	// #nosec G304 -- processing user-supplied image paths from the target
	// directory scan is the entire purpose of this tool.
	buf, err := os.ReadFile(srcPath)
	if err != nil {
		return fmt.Errorf("failed to read source file: %w", err)
	}

	actualSize := int64(len(buf))
	if actualSize != expectedSize {
		logger.LogWarn(srcPath, fmt.Sprintf("file size mismatch: OS says %d bytes, but read %d bytes", expectedSize, actualSize))
	}

	img, err := vips.NewImageFromBuffer(buf)
	if err != nil {
		return fmt.Errorf("failed to load image: %w", err)
	}
	defer img.Close()

	// Downscale-only resize before encoding: shrink the longest edge to
	// maxEdge with Lanczos3. Images already smaller than the preset are
	// left untouched.
	if maxEdge > 0 {
		longest := img.Width()
		if img.Height() > longest {
			longest = img.Height()
		}
		if longest > maxEdge {
			scale := float64(maxEdge) / float64(longest)
			if err := img.Resize(scale, vips.KernelLanczos3); err != nil {
				return fmt.Errorf("failed to resize image: %w", err)
			}
		}
	}

	width := img.Width()
	height := img.Height()

	format = strings.ToLower(format)
	format = strings.TrimPrefix(format, ".")

	switch format {
	case "webp":
		// WebP has a hard limit of 16383px on either dimension.
		if width > 16383 || height > 16383 {
			return fmt.Errorf("dimensions (%dx%d) exceed maximum WebP limit of 16383px", width, height)
		}
	case "avif":
		// AVIF/AV1 bitstream maxes out at 65535px.
		if width > 65535 || height > 65535 {
			return fmt.Errorf("dimensions (%dx%d) exceed maximum AVIF limit of 65535px", width, height)
		}
	case "jpeg":
		// The JPEG specification caps images at 65535px.
		if width > 65535 || height > 65535 {
			return fmt.Errorf("dimensions (%dx%d) exceed maximum JPEG limit of 65535px", width, height)
		}
	case "jxl", "png", "tiff":
		// These formats have no practical dimension limit.
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}

	// Including the format in the extension helps libvips pick the right saver automatically.
	tmpPath := fmt.Sprintf("%s.tmp.%s", targetPath, format)

	// Use our C bridge to save the file. This avoids bringing the heavy image data
	// into the Go heap and works around some AVIF buffer export bugs in libvips.
	if err := vips_bridge.SaveToVipsFile(img, tmpPath, format, quality); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to replace file: %w", err)
	}

	return nil
}
