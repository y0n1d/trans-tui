package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/ocr"
)

const usage = `Usage: trans-ocr [-c config] <image-file | ->

Perform OCR on an image and output recognized text to stdout.

Arguments:
  <image-file>  Path to an image file (PNG, JPEG, etc.)
  -             Read image from stdin (binary)

Options:
  -c, --config PATH  Path to config file (default: $XDG_CONFIG_HOME/trans-tui/config.toml)
  -h, --help         Show this help message

Examples:
  trans-ocr screenshot.png
  cat image.png | trans-ocr -
  grim -g "$(slurp)" - | trans-ocr - | trans-tui

Configuration:
  OCR settings are read from [ocr] section of the config file.
  API keys are provided via environment variables (names configurable).
`

type cliOptions struct {
	showHelp bool
	cfgPath  string
	input    string
}

var (
	errMissingConfigArg = errors.New("-c requires an argument")
	errWrongArgCount    = errors.New("exactly one argument required (image file path or -)")
)

func parseArgs(args []string) (cliOptions, error) {
	var opts cliOptions
	var positional []string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			opts.showHelp = true
			return opts, nil
		case "-c", "--config":
			if i+1 < len(args) {
				opts.cfgPath = args[i+1]
				i++
			} else {
				return cliOptions{}, errMissingConfigArg
			}
		default:
			positional = append(positional, args[i])
		}
	}

	if len(positional) != 1 {
		return cliOptions{}, errWrongArgCount
	}

	opts.input = positional[0]
	return opts, nil
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		if errors.Is(err, errWrongArgCount) {
			fmt.Fprint(stderr, usage)
		}
		return 1
	}

	if opts.showHelp {
		fmt.Fprint(stdout, usage)
		return 0
	}

	// Load config.
	cfg, err := config.Load(opts.cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error loading config: %v\n", err)
		return 1
	}

	// Convert config.OCR to ocr.Config.
	ocrCfg := ocr.Config{
		Provider:     cfg.OCR.Provider,
		Model:        cfg.OCR.Model,
		LanguageType: cfg.OCR.LanguageType,
		Timeout:      cfg.OCR.Timeout,
		Baidu: ocr.BaiduConfig{
			BaseURL:      cfg.OCR.Baidu.BaseURL,
			APIKeyEnv:    cfg.OCR.Baidu.APIKeyEnv,
			SecretKeyEnv: cfg.OCR.Baidu.SecretKeyEnv,
		},
	}

	// Create OCR provider.
	provider, err := ocr.NewProvider(ocrCfg)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	// Read image data.
	var imageData []byte
	if opts.input == "-" {
		imageData, err = io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "Error: failed to read from stdin: %v\n", err)
			return 1
		}
	} else {
		imageData, err = os.ReadFile(opts.input)
		if err != nil {
			fmt.Fprintf(stderr, "Error: failed to read file: %v\n", err)
			return 1
		}
	}

	// Perform OCR.
	text, err := provider.Recognize(ctx, imageData)
	if err != nil {
		fmt.Fprintf(stderr, "Error: OCR failed: %v\n", err)
		return 1
	}

	// Output recognized text to stdout.
	fmt.Fprintln(stdout, text)
	return 0
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
