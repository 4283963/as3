package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"video-transcoder/ffmpeg"
)

type VideoQualityInfo struct {
	Resolution string `json:"resolution"`
	FilePath   string `json:"file_path"`
	Bitrate    string `json:"bitrate"`
}

type StatusReport struct {
	OriginalFile string             `json:"original_file"`
	CoverPath    string             `json:"cover_path"`
	Duration     float64            `json:"duration"`
	Status       string             `json:"status"`
	Message      string             `json:"message,omitempty"`
	Qualities    []VideoQualityInfo `json:"qualities"`
	Timestamp    int64              `json:"timestamp"`
}

type APIResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type Reporter struct {
	APIURL     string
	HTTPClient *http.Client
}

func NewReporter(apiURL string) *Reporter {
	return &Reporter{
		APIURL: apiURL,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func BuildReport(originalFile string, results []*ffmpeg.TranscodeResult, err error) *StatusReport {
	report := &StatusReport{
		OriginalFile: originalFile,
		Timestamp:    time.Now().Unix(),
	}

	var qualities []VideoQualityInfo
	var duration float64
	var coverPath string
	hasSuccess := false
	hasCover := false

	for _, result := range results {
		if result.Success {
			qualities = append(qualities, VideoQualityInfo{
				Resolution: result.Resolution.Name,
				FilePath:   result.OutputFile,
				Bitrate:    result.Resolution.Bitrate,
			})
			if result.Duration > duration {
				duration = result.Duration
			}
			if !hasCover && result.CoverPath != "" {
				coverPath = result.CoverPath
				hasCover = true
			}
			hasSuccess = true
		}
	}

	report.Qualities = qualities
	report.Duration = duration
	report.CoverPath = coverPath

	if hasSuccess && err == nil {
		report.Status = "success"
		report.Message = "all resolutions transcoded successfully"
	} else if hasSuccess {
		report.Status = "partial_success"
		report.Message = fmt.Sprintf("partial success: %s", err.Error())
	} else {
		report.Status = "failed"
		if err != nil {
			report.Message = err.Error()
		} else {
			report.Message = "all resolutions failed"
		}
	}

	return report
}

func (r *Reporter) Report(ctx context.Context, report *StatusReport) error {
	payload, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("marshal report failed: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", r.APIURL, bytes.NewBuffer(payload))
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "video-transcoder/1.0")

	resp, err := r.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("send report failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response failed: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("server returned non-success status %d: %s", resp.StatusCode, string(body))
	}

	var apiResp APIResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil
	}

	if apiResp.Code != 0 {
		return fmt.Errorf("server returned error code %d: %s", apiResp.Code, apiResp.Message)
	}

	return nil
}

func (r *Reporter) ReportWithRetry(ctx context.Context, report *StatusReport, maxRetries int) error {
	var lastErr error
	backoff := time.Second

	for i := 0; i <= maxRetries; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		err := r.Report(ctx, report)
		if err == nil {
			return nil
		}

		lastErr = err
		if i < maxRetries {
			time.Sleep(backoff)
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}

	return fmt.Errorf("report failed after %d retries: %w", maxRetries, lastErr)
}
