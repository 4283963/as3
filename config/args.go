package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	InputDir    string
	OutputDir   string
	APIURL      string
	FFmpegPath  string
	FFprobePath string
	APIPath     string
	VideoExts   []string
}

func ParseArgs() (*Config, error) {
	envFFmpeg := os.Getenv("FFMPEG_PATH")
	if envFFmpeg == "" {
		envFFmpeg = "ffmpeg"
	}
	envFFprobe := os.Getenv("FFPROBE_PATH")
	if envFFprobe == "" {
		envFFprobe = "ffprobe"
	}

	inputDir := flag.String("input", "./videos", "Directory containing input video files")
	outputDir := flag.String("output", "./output", "Directory for transcoded output files")
	apiURL := flag.String("api", "http://localhost:8080", "Main site backend API base URL")
	ffmpegPath := flag.String("ffmpeg", envFFmpeg, "Path to FFmpeg executable (env: FFMPEG_PATH)")
	ffprobePath := flag.String("ffprobe", envFFprobe, "Path to FFprobe executable (env: FFPROBE_PATH)")
	apiPath := flag.String("apipath", "/api/v1/video/status", "API endpoint path for status reporting")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Video Batch Transcoder - Batch process user-uploaded videos for short video platform\n\n")
		fmt.Fprintf(os.Stderr, "Usage: %s [options]\n\n", filepath.Base(os.Args[0]))
		fmt.Fprintf(os.Stderr, "Environment variables:\n")
		fmt.Fprintf(os.Stderr, "  FFMPEG_PATH   Path to FFmpeg executable\n")
		fmt.Fprintf(os.Stderr, "  FFPROBE_PATH  Path to FFprobe executable\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	cfg := &Config{
		InputDir:    *inputDir,
		OutputDir:   *outputDir,
		APIURL:      *apiURL,
		FFmpegPath:  *ffmpegPath,
		FFprobePath: *ffprobePath,
		APIPath:     *apiPath,
		VideoExts:   []string{".mp4", ".mov", ".avi", ".mkv", ".flv", ".webm"},
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func (c *Config) validate() error {
	if _, err := os.Stat(c.InputDir); os.IsNotExist(err) {
		return fmt.Errorf("input directory does not exist: %s", c.InputDir)
	}

	if err := os.MkdirAll(c.OutputDir, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	return nil
}

func (c *Config) IsVideoFile(filename string) bool {
	ext := filepath.Ext(filename)
	for _, v := range c.VideoExts {
		if ext == v {
			return true
		}
	}
	return false
}

func (c *Config) FullAPIURL() string {
	return c.APIURL + c.APIPath
}
