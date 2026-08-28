package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/skidoodle/compressd/logger"
)

// sizePresets maps friendly names to a maximum longest-edge pixel value.
var sizePresets = map[string]int{
	"small":  1280,
	"medium": 1920,
	"large":  2560,
	"xlarge": 3840,
}

// Config stores our command-line settings.
type Config struct {
	Jobs      int
	Format    string
	Quality   int
	MaxEdge   int
	Extension bool
	CacheDir  string
	Verbose   bool
	Silent    bool
	TargetDir string
}

// parseFlags reads command-line arguments and validates them.
func parseFlags() (*Config, error) {
	var jFlag, jobsFlag int
	var fFlag, formatFlag string
	var qFlag, qualityFlag int
	var rFlag, resizeFlag string
	var eFlag, extensionFlag bool
	var cFlag, cacheFlag string
	var vFlag, verboseFlag bool
	var sFlag, silentFlag bool
	var versionFlag bool

	fs := flag.NewFlagSet("compressd", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: compressd [OPTIONS] <TARGET_DIRECTORY>\n\nOPTIONS:\n")
		fmt.Fprintf(os.Stderr, "  -j, --jobs <int>       Number of parallel processing tasks (default: %d)\n", runtime.NumCPU())
		fmt.Fprintf(os.Stderr, "  -f, --format <str>     Output format: webp, avif, jxl, jpeg, png or tiff (default: \"webp\")\n")
		fmt.Fprintf(os.Stderr, "  -q, --quality <int>    Image quality [1-100] (default: 75)\n")
		fmt.Fprintf(os.Stderr, "  -r, --resize <preset>  Max edge preset: small (1280), medium (1920), large (2560), xlarge (3840)\n")
		fmt.Fprintf(os.Stderr, "  -e, --extension        Rename the file extension to match the output format\n")
		fmt.Fprintf(os.Stderr, "  -c, --cache <path>     Where to store the persistent cache index\n")
		fmt.Fprintf(os.Stderr, "  -v, --verbose          Enable detailed logging\n")
		fmt.Fprintf(os.Stderr, "  -s, --silent           Suppress progress bar and non-essential output (for cron/logging)\n")
		fmt.Fprintf(os.Stderr, "      --version          Print version information\n")
	}

	fs.IntVar(&jFlag, "j", 0, "")
	fs.IntVar(&jobsFlag, "jobs", 0, "")
	fs.StringVar(&fFlag, "f", "webp", "")
	fs.StringVar(&formatFlag, "format", "webp", "")
	fs.IntVar(&qFlag, "q", 75, "")
	fs.IntVar(&qualityFlag, "quality", 75, "")
	fs.StringVar(&rFlag, "r", "", "")
	fs.StringVar(&resizeFlag, "resize", "", "")
	fs.BoolVar(&eFlag, "e", false, "")
	fs.BoolVar(&extensionFlag, "extension", false, "")
	fs.StringVar(&cFlag, "c", "", "")
	fs.StringVar(&cacheFlag, "cache", "", "")
	fs.BoolVar(&vFlag, "v", false, "")
	fs.BoolVar(&verboseFlag, "verbose", false, "")
	fs.BoolVar(&sFlag, "s", false, "")
	fs.BoolVar(&silentFlag, "silent", false, "")
	fs.BoolVar(&versionFlag, "version", false, "")

	if len(os.Args) == 1 {
		fs.Usage()
		os.Exit(0)
	}

	if err := fs.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			os.Exit(0)
		}
		return nil, err
	}

	if versionFlag {
		fmt.Println(Version)
		os.Exit(0)
	}

	cfg := &Config{}

	// Determine concurrency level.
	if jFlag != 0 {
		cfg.Jobs = jFlag
	} else if jobsFlag != 0 {
		cfg.Jobs = jobsFlag
	} else {
		cfg.Jobs = runtime.NumCPU()
	}

	// Validate output format, normalizing accepted aliases.
	if fFlag != "webp" {
		cfg.Format = fFlag
	} else {
		cfg.Format = formatFlag
	}
	cfg.Format = strings.ToLower(cfg.Format)
	switch cfg.Format {
	case "jpg":
		cfg.Format = "jpeg"
	case "tif":
		cfg.Format = "tiff"
	}
	switch cfg.Format {
	case "webp", "avif", "jxl", "jpeg", "png", "tiff":
	default:
		return nil, fmt.Errorf("invalid format: %s (must be webp, avif, jxl, jpeg, png or tiff)", cfg.Format)
	}

	// Validate quality range.
	if qFlag != 75 {
		cfg.Quality = qFlag
	} else {
		cfg.Quality = qualityFlag
	}
	if cfg.Quality < 1 || cfg.Quality > 100 {
		return nil, fmt.Errorf("invalid quality: %d (must be [1-100])", cfg.Quality)
	}
	if cfg.Quality != 75 && (cfg.Format == "png" || cfg.Format == "tiff") {
		fmt.Fprintln(os.Stderr, "compressd: warning: quality is ignored for lossless formats (png, tiff)")
	}

	cfg.Extension = eFlag || extensionFlag

	// Resolve the resize preset into a maximum longest-edge pixel value.
	// An empty value disables resizing entirely.
	var rawResize string
	if rFlag != "" {
		rawResize = rFlag
	} else {
		rawResize = resizeFlag
	}
	if rawResize != "" {
		px, ok := sizePresets[strings.ToLower(rawResize)]
		if !ok {
			return nil, fmt.Errorf("invalid size: %s (must be small, medium, large or xlarge)", rawResize)
		}
		cfg.MaxEdge = px
	}

	// Set up the cache directory. Defaults to ~/.cache/compressd if not provided.
	var rawCache string
	if cFlag != "" {
		rawCache = cFlag
	} else {
		rawCache = cacheFlag
	}
	if rawCache == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("unable to determine user home directory for default cache path: %w", err)
		}
		rawCache = filepath.Join(home, ".cache", "compressd")
	}
	absCache, err := filepath.Abs(rawCache)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve absolute path for cache: %w", err)
	}
	cfg.CacheDir = absCache

	cfg.Verbose = vFlag || verboseFlag
	cfg.Silent = sFlag || silentFlag
	logger.Verbose = cfg.Verbose
	logger.Silent = cfg.Silent

	// The last argument must be the target directory.
	args := fs.Args()
	if len(args) < 1 {
		return nil, fmt.Errorf("missing target directory")
	}
	if len(args) > 1 {
		return nil, fmt.Errorf("too many arguments")
	}
	targetDir := args[0]
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve absolute path for target directory: %w", err)
	}
	cfg.TargetDir = absTarget

	return cfg, nil
}

// handleSignals listens for termination signals and kicks off a graceful shutdown.
func handleSignals(cancel context.CancelFunc, stop func()) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigCh
		logger.LogWarn("", "Interrupted! Shutting down gracefully...")

		// Stop discovering new files.
		cancel()

		// Finish current work and flush remaining data.
		stop()

		os.Exit(0)
	}()
}
