package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"video-transcoder/api"
	"video-transcoder/config"
	"video-transcoder/ffmpeg"
)

type Job struct {
	InputFile string
}

type Result struct {
	Video    string
	Results  []*ffmpeg.TranscodeResult
	Err      error
	Reported bool
}

func main() {
	logger := log.New(os.Stdout, "[video-transcoder] ", log.LstdFlags)

	cfg, err := config.ParseArgs()
	if err != nil {
		logger.Fatalf("Failed to parse arguments: %v", err)
	}

	logger.Printf("Starting video batch transcoder...")
	logger.Printf("Input directory: %s", cfg.InputDir)
	logger.Printf("Output directory: %s", cfg.OutputDir)
	logger.Printf("API URL: %s", cfg.FullAPIURL())
	logger.Printf("FFmpeg path: %s", cfg.FFmpegPath)
	logger.Printf("FFprobe path: %s", cfg.FFprobePath)

	transcoder := ffmpeg.NewTranscoder(cfg.FFmpegPath, cfg.FFprobePath, cfg.OutputDir)
	ffmpegPath, ffprobePath, err := transcoder.CheckToolsAvailable()
	if err != nil {
		logger.Fatalf("Tool check failed: %v\n\n"+
			"Troubleshooting:\n"+
			"  1. Install FFmpeg: https://ffmpeg.org/download.html\n"+
			"  2. Specify paths via CLI: -ffmpeg /path/to/ffmpeg -ffprobe /path/to/ffprobe\n"+
			"  3. Or set environment variables: FFMPEG_PATH=/path/to/ffmpeg FFPROBE_PATH=/path/to/ffprobe\n"+
			"  4. Ensure FFmpeg is in your PATH: echo $PATH", err)
	}
	logger.Printf("FFmpeg found at: %s", ffmpegPath)
	logger.Printf("FFprobe found at: %s", ffprobePath)

	reporter := api.NewReporter(cfg.FullAPIURL())

	videoFiles, err := scanVideoFiles(cfg)
	if err != nil {
		logger.Fatalf("Failed to scan video files: %v", err)
	}

	if len(videoFiles) == 0 {
		logger.Println("No video files found in input directory, exiting")
		return
	}

	logger.Printf("Found %d video file(s) to process", len(videoFiles))

	jobs := make(chan Job, len(videoFiles))
	results := make(chan Result, len(videoFiles))
	var wg sync.WaitGroup

	workerCount := 2
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go worker(i+1, jobs, results, transcoder, reporter, logger, &wg)
	}

	for _, file := range videoFiles {
		jobs <- Job{InputFile: file}
	}
	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	var successCount, failCount int
	for res := range results {
		if res.Err != nil {
			failCount++
			logger.Printf("[FAIL] %s: %v", res.Video, res.Err)
		} else {
			successCount++
			logger.Printf("[SUCCESS] %s: %d resolutions transcoded, reported=%v",
				res.Video, len(res.Results), res.Reported)
			for _, r := range res.Results {
				if r.Success {
					if r.CoverPath != "" {
						logger.Printf("  -> Cover: %s", r.CoverPath)
						break
					}
				}
			}
			for _, r := range res.Results {
				if r.Success {
					logger.Printf("  -> %s: %s (%.2fs)", r.Resolution.Name, r.OutputFile, r.Duration)
				}
			}
		}
	}

	logger.Printf("Processing complete: %d succeeded, %d failed", successCount, failCount)
	if failCount > 0 {
		os.Exit(1)
	}
}

func scanVideoFiles(cfg *config.Config) ([]string, error) {
	var videoFiles []string

	err := filepath.Walk(cfg.InputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if cfg.IsVideoFile(path) {
			videoFiles = append(videoFiles, path)
		}
		return nil
	})

	return videoFiles, err
}

func worker(id int, jobs <-chan Job, results chan<- Result,
	transcoder *ffmpeg.Transcoder, reporter *api.Reporter,
	logger *log.Logger, wg *sync.WaitGroup) {
	defer wg.Done()

	for job := range jobs {
		logger.Printf("[Worker %d] Processing: %s", id, job.InputFile)

		transcodeResults, err := transcoder.TranscodeAll(job.InputFile)

		report := api.BuildReport(job.InputFile, transcodeResults, err)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		reported := false
		if len(report.Qualities) > 0 {
			if reportErr := reporter.ReportWithRetry(ctx, report, 3); reportErr != nil {
				logger.Printf("[Worker %d] Failed to report status for %s: %v",
					id, job.InputFile, reportErr)
			} else {
				reported = true
				logger.Printf("[Worker %d] Status reported successfully for %s",
					id, job.InputFile)
			}
		}
		cancel()

		results <- Result{
			Video:    job.InputFile,
			Results:  transcodeResults,
			Err:      err,
			Reported: reported,
		}
	}
}
