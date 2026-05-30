package ffmpeg

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Resolution struct {
	Name    string
	Width   int
	Height  int
	Bitrate string
}

type TranscodeResult struct {
	OriginalFile string
	OutputFile   string
	CoverPath    string
	Resolution   Resolution
	Duration     float64
	Success      bool
	Error        string
}

var Resolutions = []Resolution{
	{Name: "1080p", Width: 1920, Height: 1080, Bitrate: "5000k"},
	{Name: "720p", Width: 1280, Height: 720, Bitrate: "2500k"},
	{Name: "480p", Width: 854, Height: 480, Bitrate: "1000k"},
}

type Transcoder struct {
	FFmpegPath  string
	FFprobePath string
	OutputDir   string
	env         []string
}

func NewTranscoder(ffmpegPath, ffprobePath, outputDir string) *Transcoder {
	return &Transcoder{
		FFmpegPath:  ffmpegPath,
		FFprobePath: ffprobePath,
		OutputDir:   outputDir,
		env:         os.Environ(),
	}
}

func resolveToolPath(toolName, userPath string) (string, error) {
	if filepath.IsAbs(userPath) {
		if _, err := os.Stat(userPath); err != nil {
			return "", fmt.Errorf("absolute path not found: %s", userPath)
		}
		return userPath, nil
	}

	if strings.Contains(userPath, string(os.PathSeparator)) {
		absPath, err := filepath.Abs(userPath)
		if err != nil {
			return "", fmt.Errorf("resolve relative path failed: %w", err)
		}
		if _, err := os.Stat(absPath); err != nil {
			return "", fmt.Errorf("relative path not found: %s", userPath)
		}
		return absPath, nil
	}

	resolved, err := exec.LookPath(userPath)
	if err != nil {
		pathEnv := os.Getenv("PATH")
		return "", fmt.Errorf("%s not found in PATH. Current PATH: %s", toolName, pathEnv)
	}
	return resolved, nil
}

func (t *Transcoder) CheckToolsAvailable() (string, string, error) {
	ffmpegPath, err := resolveToolPath("FFmpeg", t.FFmpegPath)
	if err != nil {
		return "", "", fmt.Errorf("FFmpeg check failed: %w", err)
	}

	ffprobePath, err := resolveToolPath("FFprobe", t.FFprobePath)
	if err != nil {
		return ffmpegPath, "", fmt.Errorf("FFprobe check failed: %w", err)
	}

	return ffmpegPath, ffprobePath, nil
}

func (t *Transcoder) prepareCommand(ctx context.Context, toolPath string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, toolPath, args...)
	cmd.Env = t.env
	cmd.SysProcAttr = nil
	return cmd
}

func (t *Transcoder) ProbeDuration(inputFile string) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ffprobePath, err := resolveToolPath("FFprobe", t.FFprobePath)
	if err != nil {
		return 0, err
	}

	args := []string{
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		inputFile,
	}

	cmd := t.prepareCommand(ctx, ffprobePath, args...)
	var stderr, stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return t.probeDurationWithFFmpeg(inputFile)
	}

	output := strings.TrimSpace(stdout.String())
	if output == "" {
		return t.probeDurationWithFFmpeg(inputFile)
	}

	duration, err := strconv.ParseFloat(output, 64)
	if err != nil {
		return 0, fmt.Errorf("parse duration failed: %w, output: %s", err, output)
	}

	return duration, nil
}

func (t *Transcoder) probeDurationWithFFmpeg(inputFile string) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ffmpegPath, err := resolveToolPath("FFmpeg", t.FFmpegPath)
	if err != nil {
		return 0, err
	}

	args := []string{
		"-i", inputFile,
		"-v", "info",
		"-f", "null", "-",
	}

	cmd := t.prepareCommand(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()

	return parseDurationFromFFmpeg(stderr.String())
}

func parseDurationFromFFmpeg(stderr string) (float64, error) {
	re := regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+\.\d+)`)
	matches := re.FindStringSubmatch(stderr)
	if len(matches) != 4 {
		return 0, fmt.Errorf("duration not found in output")
	}

	hours, _ := strconv.Atoi(matches[1])
	minutes, _ := strconv.Atoi(matches[2])
	seconds, _ := strconv.ParseFloat(matches[3], 64)

	return float64(hours*3600+minutes*60) + seconds, nil
}

func (t *Transcoder) buildFFmpegArgs(inputFile, outputFile string, res Resolution) []string {
	return []string{
		"-y",
		"-i", inputFile,
		"-vf", fmt.Sprintf("scale=%d:%d", res.Width, res.Height),
		"-c:v", "libx264",
		"-b:v", res.Bitrate,
		"-c:a", "aac",
		"-b:a", "128k",
		"-movflags", "+faststart",
		outputFile,
	}
}

func (t *Transcoder) Transcode(inputFile string, res Resolution) (*TranscodeResult, error) {
	baseName := strings.TrimSuffix(filepath.Base(inputFile), filepath.Ext(inputFile))
	outputFile := filepath.Join(t.OutputDir, fmt.Sprintf("%s_%s.mp4", baseName, res.Name))

	ffmpegPath, err := resolveToolPath("FFmpeg", t.FFmpegPath)
	if err != nil {
		return &TranscodeResult{
			OriginalFile: inputFile,
			OutputFile:   outputFile,
			Resolution:   res,
			Success:      false,
			Error:        err.Error(),
		}, err
	}

	args := t.buildFFmpegArgs(inputFile, outputFile, res)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	cmd := t.prepareCommand(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return &TranscodeResult{
			OriginalFile: inputFile,
			OutputFile:   outputFile,
			Resolution:   res,
			Success:      false,
			Error:        fmt.Sprintf("transcode failed: %v, stderr: %s", err, stderr.String()),
		}, err
	}

	duration, err := t.ProbeDuration(inputFile)
	if err != nil {
		duration = 0
	}

	return &TranscodeResult{
		OriginalFile: inputFile,
		OutputFile:   outputFile,
		Resolution:   res,
		Duration:     duration,
		Success:      true,
	}, nil
}

func (t *Transcoder) selectCoverTimestamp(duration float64) float64 {
	if duration <= 0 {
		return 1.0
	}
	candidates := []float64{
		1.0,
		duration * 0.5,
		0.0,
	}
	for _, ts := range candidates {
		if ts < duration {
			return ts
		}
	}
	return 0.0
}

func (t *Transcoder) ExtractCover(inputFile string, duration float64) (string, error) {
	baseName := strings.TrimSuffix(filepath.Base(inputFile), filepath.Ext(inputFile))
	coverPath := filepath.Join(t.OutputDir, fmt.Sprintf("%s_cover.jpg", baseName))

	ffmpegPath, err := resolveToolPath("FFmpeg", t.FFmpegPath)
	if err != nil {
		return "", err
	}

	timestamp := t.selectCoverTimestamp(duration)

	args := []string{
		"-y",
		"-ss", fmt.Sprintf("%.3f", timestamp),
		"-i", inputFile,
		"-vframes", "1",
		"-q:v", "2",
		"-vf", "scale=w=1920:h=1080:force_original_aspect_ratio=decrease,pad=1920:1080:(ow-iw)/2:(oh-ih)/2:black",
		coverPath,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := t.prepareCommand(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("extract cover failed at %.2fs: %v, stderr: %s", timestamp, err, stderr.String())
	}

	if _, err := os.Stat(coverPath); err != nil {
		return "", fmt.Errorf("cover file not generated: %w", err)
	}

	return coverPath, nil
}

func (t *Transcoder) TranscodeAll(inputFile string) ([]*TranscodeResult, error) {
	var results []*TranscodeResult
	var errors []string

	duration, _ := t.ProbeDuration(inputFile)

	coverPath, coverErr := t.ExtractCover(inputFile, duration)

	for _, res := range Resolutions {
		result, err := t.Transcode(inputFile, res)
		if err != nil {
			errors = append(errors, result.Error)
		} else {
			result.Duration = duration
			if coverErr == nil {
				result.CoverPath = coverPath
			}
		}
		results = append(results, result)
	}

	if coverErr != nil {
		errors = append(errors, fmt.Sprintf("cover extraction failed: %v", coverErr))
	}

	if len(errors) > 0 {
		return results, fmt.Errorf("some resolutions failed: %s", strings.Join(errors, "; "))
	}

	return results, nil
}

func (t *Transcoder) CheckFFmpegAvailable() error {
	_, _, err := t.CheckToolsAvailable()
	return err
}
